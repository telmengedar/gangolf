package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/messages"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

type processSink struct {
	posts     []string
	keys      []window.Key
	afterPost func()
	postError error
}

func (s *processSink) Post(_ context.Context, key window.Key, text string) (messages.Receipt, error) {
	s.posts = append(s.posts, text)
	s.keys = append(s.keys, key)
	if s.afterPost != nil {
		s.afterPost()
	}
	var submission *messages.UnconfirmedSubmission
	if errors.As(s.postError, &submission) {
		return messages.Receipt{ID: submission.ID, RequestKey: submission.RequestKey}, s.postError
	}
	return messages.Receipt{}, s.postError
}

func TestTurn_ProcessOutcomes_PreservesDeliveryAndWithholding(t *testing.T) {
	cases := []struct {
		name, output  string
		status, calls int
		post          string
	}{
		{"reply", `{"reply":"Gangolf: supported correction","silent":false}`, 200, 1, "supported correction"},
		{"silence", `{"reply":"","silent":true}`, 200, 1, ""},
		{"malformed", `{"reply":"leaking draft","silent":true}`, 200, 2, SafeFallback},
		{"final reject", `{"reply":"leaking draft","silent":false}`, 422, 2, SafeFallback},
		{"sanitized empty", `{"reply":"Gangolf:","silent":false}`, 200, 2, SafeFallback},
		{"duplicate", `{"reply":"previous reply","silent":false}`, 200, 2, SafeFallback},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests []struct {
				Arguments struct {
					Message       []window.Said `json:"message"`
					History       []window.Said `json:"history"`
					PreviousReply []string      `json:"previous_reply"`
				} `json:"arguments"`
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/process-runs" {
					t.Error("legacy fallback requested")
				}
				var req struct {
					Arguments struct {
						Message       []window.Said `json:"message"`
						History       []window.Said `json:"history"`
						PreviousReply []string      `json:"previous_reply"`
					} `json:"arguments"`
				}
				json.NewDecoder(r.Body).Decode(&req)
				requests = append(requests, req)
				w.WriteHeader(tc.status)
				if tc.status != 200 {
					io.WriteString(w, `{"status":"failed","error":{"code":"invalid_transition","message":"private checker feedback"},"output":`+tc.output+`}`)
					return
				}
				io.WriteString(w, `{"process":{"id":81,"name":"private","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":`+tc.output+`}`)
			}))
			defer server.Close()
			sink := &processSink{}
			var logs strings.Builder
			now := time.Now()
			key := window.Key{Service: "Twitch", Channel: "101"}
			c := New(Config{BotName: "GangolfBot"}, sink, processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client()), slog.New(slog.NewTextHandler(&logs, nil)), func() time.Time { return now })
			c.windows.Ingest([]window.Line{{ID: "1", Key: key, Speaker: "Mara", Text: "Ada lives in Bonn", Time: now.Add(-time.Minute)}, {ID: "2", Key: key, Own: true, Speaker: "GangolfBot", Text: "previous reply", Time: now.Add(-50 * time.Second)}}, now)
			c.windows.MarkAllAnswered()
			c.windows.Ingest([]window.Line{{ID: "3", Key: key, Speaker: "Ada", Text: "correction: I live in Köln", Time: now.Add(-4 * time.Second)}, {ID: "4", Key: key, Speaker: "Mara", Text: "Gangolf, where does Ada live?", Time: now.Add(-3 * time.Second)}}, now)
			if !c.turn(context.Background(), key) {
				t.Fatal("turn did not execute")
			}
			wantMessage := []window.Said{{Speaker: "Ada", Text: "correction: I live in Köln"}, {Speaker: "Mara", Text: "Gangolf, where does Ada live?"}}
			if len(requests) != tc.calls || !reflect.DeepEqual(requests[0].Arguments.Message, wantMessage) || len(requests[0].Arguments.History) != 1 {
				t.Fatalf("actual workflow input/calls=%+v", requests)
			}
			if requests[0].Arguments.History[0] != (window.Said{Speaker: "Mara", Text: "Ada lives in Bonn"}) || !slices.Equal(requests[0].Arguments.PreviousReply, []string{"previous reply"}) {
				t.Fatal("trusted own reply provenance lost in actual core request")
			}
			if tc.calls == 2 && !reflect.DeepEqual(requests[1].Arguments.Message, requests[0].Arguments.Message) {
				t.Fatal("repeat reask contract lost")
			}
			if tc.post != "" {
				if len(sink.posts) != 1 || sink.posts[0] != tc.post || sink.keys[0] != key {
					t.Fatalf("posts=%v keys=%v", sink.posts, sink.keys)
				}
			} else if len(sink.posts) != 0 {
				t.Fatalf("withheld output posted=%v", sink.posts)
			}
			c.windows.Ingest([]window.Line{{ID: "5", Key: key, Speaker: "Mara", Text: "follow up", Time: now}}, now)
			next := c.windows.Take(key)
			if got := next.History[len(next.History)-1].Reply; got != tc.post {
				t.Fatalf("retained reply=%q want accepted post=%q", got, tc.post)
			}
			if strings.Contains(logs.String(), "private checker feedback") || strings.Contains(logs.String(), "leaking draft") {
				t.Fatal("failure diagnostic leaked product text")
			}
			if tc.name == "silence" && !strings.Contains(logs.String(), "chose-silence") {
				t.Fatalf("chosen silence lost: %s", logs.String())
			}
			if tc.status != 200 && !strings.Contains(logs.String(), "invalid_transition") {
				t.Fatal("typed failure diagnostics lost")
			}
		})
	}
}

func TestTurn_CancelledProcess_ForbidsDelivery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		cancel()
		io.WriteString(w, `{"process":{"id":81,"name":"private","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":{"reply":"late reply","silent":false}}`)
	}))
	defer server.Close()
	sink := &processSink{}
	now := time.Now()
	key := window.Key{Service: "Twitch", Channel: "101"}
	c := New(Config{BotName: "GangolfBot"}, sink, processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client()), slog.New(slog.NewTextHandler(io.Discard, nil)), func() time.Time { return now })
	c.windows.Ingest([]window.Line{{ID: "1", Key: key, Speaker: "Mara", Text: "Gangolf, answer me", Time: now.Add(-3 * time.Second)}}, now)
	c.turn(ctx, key)
	if calls != 1 || ctx.Err() == nil {
		t.Fatal("process cancellation scenario did not occur")
	}
	if len(sink.posts) != 0 {
		t.Fatal("cancelled reply posted")
	}
	c.windows.Ingest([]window.Line{{ID: "2", Key: key, Speaker: "Mara", Text: "later", Time: now}}, now)
	if next := c.windows.Take(key); len(next.History) != 1 || next.History[0].Reply != "" {
		t.Fatal("canceled result entered own history")
	}
}

func TestTurn_AcceptedPostCancellation_RetainsReply(t *testing.T) {
	for _, submitted := range []bool{false, true} {
		t.Run(fmt.Sprintf("submitted_%t", submitted), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"process":{"id":81,"name":"fixture","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":{"reply":"accepted answer","silent":false}}`)
			}))
			defer server.Close()
			sink := &processSink{afterPost: cancel}
			if submitted {
				sink.postError = &messages.UnconfirmedSubmission{ID: "7", RequestKey: "fixture-key"}
			}
			now := time.Now()
			key := window.Key{Service: "Twitch", Channel: "101"}
			c := New(Config{}, sink, processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client()), slog.New(slog.NewTextHandler(io.Discard, nil)), func() time.Time { return now })
			c.windows.Ingest([]window.Line{{ID: "1", Key: key, Speaker: "Mara", Text: "first", Time: now}}, now)
			c.turn(ctx, key)
			if ctx.Err() == nil || len(sink.posts) != 1 {
				t.Fatal("post-success cancellation not exercised")
			}
			c.windows.Ingest([]window.Line{{ID: "2", Key: key, Speaker: "Mara", Text: "next", Time: now.Add(time.Second)}}, now)
			next := c.windows.Take(key)
			if len(next.History) != 1 || next.History[0].Reply != "accepted answer" {
				t.Fatal("accepted post lost when context canceled after completion")
			}
		})
	}
}

func TestTurn_OperationalNoticeHistoryIsProjectedOnEveryWorkflowRequest(t *testing.T) {
	requests := []map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		requests = append(requests, req.Arguments)
		reply := "previous reply"
		if len(requests) > 1 {
			reply = "fresh supported answer"
		}
		json.NewEncoder(w).Encode(map[string]any{"process": map[string]any{"id": 81, "name": "fixture", "hash": strings.Repeat("a", 64)}, "status": "completed", "output": map[string]any{"reply": reply, "silent": false}})
	}))
	defer server.Close()
	sink := &processSink{}
	now := time.Now()
	key := window.Key{Service: "Twitch", Channel: "101"}
	c := New(Config{}, sink, processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client()), slog.New(slog.NewTextHandler(io.Discard, nil)), func() time.Time { return now })
	c.windows.Ingest([]window.Line{
		{ID: "1", Key: key, Speaker: "Ada", Text: "previous failure question", Time: now.Add(-time.Minute)},
		{ID: "2", Key: key, Own: true, Speaker: "GangolfBot", Text: SafeFallback, Time: now.Add(-50 * time.Second)},
		{ID: "3", Key: key, Speaker: "Bea", Text: "previous ordinary question", Time: now.Add(-40 * time.Second)},
		{ID: "4", Key: key, Own: true, Speaker: "GangolfBot", Text: "previous reply", Time: now.Add(-30 * time.Second)},
	}, now)
	c.windows.MarkAllAnswered()
	c.windows.Ingest([]window.Line{{ID: "5", Key: key, Speaker: "Ada", Text: "Gangolf, answer this question", Time: now}}, now)
	if !c.turn(context.Background(), key) || len(requests) != 2 || len(sink.posts) != 1 || sink.posts[0] != "fresh supported answer" {
		t.Fatal("normal/reask workflow not exercised")
	}
	wantHistory := []any{
		map[string]any{"speaker": "Ada", "text": "previous failure question"},
		map[string]any{"speaker": "Bea", "text": "previous ordinary question"},
	}
	for i, args := range requests {
		if !reflect.DeepEqual(args["history"], wantHistory) || !reflect.DeepEqual(args["previous_reply"], []any{"previous reply"}) {
			t.Fatalf("request %d history=%v, want the operational notice omitted and the ordinary reply kept as the own line", i, args["history"])
		}
	}
	if !reflect.DeepEqual(requests[1]["message"], requests[0]["message"]) {
		t.Fatal("repeat input not exercised")
	}
	c.windows.Ingest([]window.Line{{ID: "6", Key: key, Speaker: "Ada", Text: "follow up", Time: now.Add(time.Second)}}, now.Add(time.Second))
	original := c.windows.Take(key).History
	if len(original) != 3 || original[0].Reply != SafeFallback || original[2].Reply != "fresh supported answer" {
		t.Fatal("model projection changed actual submitted history")
	}
}
