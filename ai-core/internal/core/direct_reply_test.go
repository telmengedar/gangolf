package core

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func TestTurn_IntermediateFailure_RecoversWithOriginalAdmissions(t *testing.T) {
	var requests []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Arguments map[string]any `json:"arguments"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			t.Error("invalid request")
		}
		requests = append(requests, request.Arguments)
		if len(requests) == 1 {
			w.WriteHeader(http.StatusUnprocessableEntity)
			io.WriteString(w, `{"status":"failed","error":{"code":"invalid_transition"}}`)
			return
		}
		io.WriteString(w, `{"process":{"id":81,"name":"direct","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":{"reply":"Dann nehmen wir den korrigierten Plan.","silent":false}}`)
	}))
	defer server.Close()
	now := time.Now()
	sink := &processSink{}
	key := window.Key{Service: "Twitch", Channel: "101"}
	c := New(Config{}, sink, processor.NewProcess(server.URL, 81, processor.DefaultModel, server.Client()), slog.New(slog.NewTextHandler(io.Discard, nil)), func() time.Time { return now })
	c.windows.Ingest([]window.Line{{ID: "1", Key: key, Speaker: "Ada", Text: "Gangolf, der korrigierte Plan gilt.", Time: now}}, now)
	c.turn(context.Background(), key)
	if len(requests) != 2 {
		t.Fatalf("workflow failure must reach exactly one direct recovery; requests=%d", len(requests))
	}
	if !reflect.DeepEqual(requests[0], map[string]any{"transcript": ">>> Ada: Gangolf, der korrigierte Plan gilt.", "addressees": "Ada"}) || !reflect.DeepEqual(requests[0], requests[1]) {
		t.Fatalf("recovery changed original admissions or did not select direct generation: %v", requests)
	}
	if len(sink.posts) != 1 || sink.posts[0] != "Dann nehmen wir den korrigierten Plan." {
		t.Fatalf("posts=%q", sink.posts)
	}
}

func TestTurn_UnusablePrimary_UsesOneSharedRecoveryAllowance(t *testing.T) {
	for _, primary := range []string{"invalid_transition", "invalid_decision", "invalid_tool_input", "model_unavailable", "no_answer", "malformed envelope", "malformed output", "blank", "unsafe", "notice", "silence", "duplicate"} {
		for _, secondary := range []string{"generated", "failed", "duplicate", "silence", "notice", "unsafe", "neutral"} {
			t.Run(primary+"/"+secondary, func(t *testing.T) {
				var requests []map[string]any
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var request map[string]any
					if json.NewDecoder(r.Body).Decode(&request) != nil {
						t.Error("bad request")
					}
					requests = append(requests, request)
					mode := primary
					if len(requests) > 1 {
						mode = secondary
					}
					switch mode {
					case "invalid_transition", "invalid_decision", "invalid_tool_input", "model_unavailable", "no_answer", "failed":
						w.WriteHeader(http.StatusUnprocessableEntity)
						if mode == "failed" {
							mode = "no_answer"
						}
						json.NewEncoder(w).Encode(map[string]any{"status": "failed", "error": map[string]any{"code": mode}})
						return
					case "malformed envelope":
						io.WriteString(w, `{"status":`)
						return
					}
					output := map[string]any{"reply": "Der ursprüngliche Vorschlag bleibt bestehen.", "silent": false}
					switch mode {
					case "malformed output":
						output["reply"] = 17
					case "blank":
						output["reply"] = " "
					case "unsafe":
						output["reply"] = "unzulässig\nzweite Zeile"
					case "notice":
						output["reply"] = processor.SafeFallback
					case "silence":
						output["reply"] = "mixed reply"
						output["silent"] = true
					case "duplicate":
						output["reply"] = "Schon besprochen."
					case "neutral":
						output["reply"] = SafeFallback
					}
					json.NewEncoder(w).Encode(map[string]any{"process": map[string]any{"id": 81, "name": "direct", "hash": strings.Repeat("a", 64)}, "status": "completed", "output": output})
				}))
				defer server.Close()
				now := time.Now()
				key := window.Key{Service: "Twitch", Channel: "101"}
				sink := &processSink{}
				c := New(Config{}, sink, processor.NewProcess(server.URL, 81, processor.DefaultModel, server.Client()), slog.New(slog.NewTextHandler(io.Discard, nil)), func() time.Time { return now })
				c.memoryJobs = make(chan memoryJob, 1)
				c.windows.Ingest([]window.Line{{ID: "1", Key: key, Speaker: "Ada", Text: "Der ursprüngliche Vorschlag gilt.", Time: now.Add(-time.Minute)}}, now)
				c.windows.RecordReply(c.windows.Take(key), "Schon besprochen.", "", false, now, now)
				c.windows.Ingest([]window.Line{{ID: "2", Key: key, Speaker: "Bea", Text: "Gangolf, was gilt?", Time: now}}, now)
				c.turn(context.Background(), key)
				if len(requests) != 2 || !reflect.DeepEqual(requests[0], requests[1]) {
					t.Fatalf("bounded identical recovery failed: %d requests", len(requests))
				}
				args := requests[0]["arguments"].(map[string]any)
				wantArgs := map[string]any{"transcript": "Ada: Der ursprüngliche Vorschlag gilt.\nGangolf (you): Schon besprochen.\n>>> Bea: Gangolf, was gilt?", "addressees": "Bea"}
				if !reflect.DeepEqual(args, wantArgs) || requests[0]["processId"] != float64(81) || requests[0]["model"] != processor.DefaultModel {
					t.Fatal("original request ABI or selector changed")
				}
				want := SafeFallback
				if secondary == "generated" {
					want = "Der ursprüngliche Vorschlag bleibt bestehen."
				}
				if len(sink.posts) != 1 || sink.posts[0] != want {
					t.Fatalf("posts=%q", sink.posts)
				}
				if secondary != "generated" && len(c.memoryJobs) != 0 {
					t.Fatal("neutral was treated as useful memory")
				}
			})
		}
	}
}

func TestTurn_ErrorBearingSilence_RecoversInsteadOfAbstaining(t *testing.T) {
	for _, mode := range []string{"error", "failed", "mixed", "ambiguous"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			sink := &processSink{}
			c, key := recoveryCore(t, recoveryRunner(func(context.Context, string, []window.Exchange, processor.Chat) (processor.Result, error) {
				calls++
				if calls == 2 {
					return processor.Result{Reply: "Eine richtige Antwort."}, nil
				}
				result := processor.Result{Silent: true, Chosen: true}
				switch mode {
				case "error":
					return result, &processor.ProcessError{Code: "invalid_transition"}
				case "failed":
					result.Failed = true
				case "mixed":
					result.Reply = "must not be discarded silently"
				case "ambiguous":
					result.Chosen = false
				}
				return result, nil
			}), sink)
			c.turn(context.Background(), key)
			if calls != 2 || len(sink.posts) != 1 || sink.posts[0] != "Eine richtige Antwort." {
				t.Fatalf("calls=%d posts=%q", calls, sink.posts)
			}
		})
	}
}

func TestTurn_RecoveryCancellation_StopsBeforePostAndThirdCall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	sink := &processSink{}
	c, key := recoveryCore(t, recoveryRunner(func(context.Context, string, []window.Exchange, processor.Chat) (processor.Result, error) {
		calls++
		if calls == 1 {
			return processor.Result{}, &processor.ProcessError{Code: "no_answer"}
		}
		cancel()
		return processor.Result{Reply: "Nicht mehr veröffentlichen."}, nil
	}), sink)
	c.turn(ctx, key)
	if calls != 2 || ctx.Err() == nil || len(sink.posts) != 0 || len(c.memoryJobs) != 0 {
		t.Fatal("cancelled recovery escaped its delivery boundary")
	}
}
