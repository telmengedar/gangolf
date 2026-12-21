package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func TestProcessors_AbsentModel_SelectsGangolfDefaultInsteadOfSharedFallback(t *testing.T) {
	for _, workflow := range []bool{false, true} {
		name := "legacy"
		if workflow {
			name = "workflow"
		}
		t.Run(name, func(t *testing.T) {
			var requestedModel string
			var calls int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Model string `json:"model"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				requestedModel = request.Model
				calls++
				selected := request.Model
				if selected == "" {
					selected = "qwen3.8:27b"
				}
				response := map[string]any{"reply": selected, "produced": true, "silent": false}
				if workflow {
					response = map[string]any{
						"process": map[string]any{"id": 81, "name": "unpinned", "hash": strings.Repeat("a", 64)},
						"status":  "completed",
						"output":  map[string]any{"reply": selected, "silent": false},
					}
				}
				json.NewEncoder(w).Encode(response)
			}))
			defer server.Close()
			values := map[string]string{
				"GANGOLF_API_KEY":            "test.key",
				"GANGOLF_TWITCH_BOT_USER_ID": "99",
				"GANGOLF_CHANNELS":           "Twitch/123",
				"PROCESSOR_URL":              server.URL,
				"PROCESSOR_MEMORY_CONFIG":    "7",
			}
			if workflow {
				values["PROCESSOR_PROCESS_ID"] = "81"
				values["PROCESSOR_PERSONA_ID"] = "92"
			}
			cfg, err := loadConfig(env(values))
			if err != nil {
				t.Fatal(err)
			}
			runner, _ := processors(cfg)
			result, err := runner.Run(context.Background(), "Ada: hello", nil, processor.Chat{})
			if err != nil || calls != 1 {
				t.Fatalf("err=%v calls=%d", err, calls)
			}
			if requestedModel != "qwen4:35b-a3b-q4_K_M" || result.Reply != "qwen4:35b-a3b-q4_K_M" {
				t.Fatalf("request.model=%q selected=%q, want Gangolf qwen4 default", requestedModel, result.Reply)
			}
			response, err := http.Post(server.URL+"/runs", "application/json", strings.NewReader(`{"input":"other consumer","config":6}`))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var ordinary map[string]any
			if err := json.NewDecoder(response.Body).Decode(&ordinary); err != nil {
				t.Fatal(err)
			}
			if workflow {
				ordinary = ordinary["output"].(map[string]any)
			}
			if ordinary["reply"] != "qwen3.8:27b" || calls != 2 || requestedModel != "" {
				t.Fatal("Gangolf selection changed the stub's shared fallback")
			}
		})
	}
}

func TestProcessorModel_ExplicitSelectionAndInvalidEnvironment(t *testing.T) {
	for _, value := range []string{"", " ", "\t", " qwen3.8:27b", "qwen3.8:27b ", "qwen\nmodel", "qwen\x00model", "qwen\u0085model", string([]byte{0xff})} {
		t.Run(strings.ReplaceAll(value, "\x00", "NUL"), func(t *testing.T) {
			_, err := loadConfig(env(map[string]string{
				"GANGOLF_API_KEY":            "test.secret",
				"GANGOLF_TWITCH_BOT_USER_ID": "99",
				"GANGOLF_CHANNELS":           "Twitch/123",
				"PROCESSOR_MEMORY_CONFIG":    "7",
				"PROCESSOR_MODEL":            value,
			}))
			if err == nil || !strings.Contains(err.Error(), "PROCESSOR_MODEL") || strings.Contains(err.Error(), "test.secret") || strings.TrimSpace(value) != "" && strings.Contains(err.Error(), value) {
				t.Fatalf("invalid model accepted or exposed in error: %v", err)
			}
		})
	}
	for _, model := range []string{"qwen3.8:27b", "MixedCase/model:Tag"} {
		cfg, err := loadConfig(env(map[string]string{
			"GANGOLF_API_KEY":            "test.key",
			"GANGOLF_TWITCH_BOT_USER_ID": "99",
			"GANGOLF_CHANNELS":           "Twitch/123",
			"PROCESSOR_MEMORY_CONFIG":    "7",
			"PROCESSOR_MODEL":            model,
		}))
		if err != nil || cfg.model != model || !strings.Contains(strings.Join(cfg.set, ","), "PROCESSOR_MODEL") || strings.Contains(strings.Join(cfg.defaulted, ","), "PROCESSOR_MODEL") {
			t.Fatalf("explicit model changed or misclassified: model=%q err=%v", cfg.model, err)
		}
	}
}

func TestProcessorModel_AllCallerPayloads(t *testing.T) {
	for _, mode := range []string{"legacy", "workflow"} {
		for _, override := range []bool{false, true} {
			t.Run(mode+map[bool]string{false: "/default", true: "/override"}[override], func(t *testing.T) {
				wantModel := processor.DefaultModel
				if override {
					wantModel = "qwen3.8:27b"
				}
				var requests []map[string]json.RawMessage
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var body map[string]json.RawMessage
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					requests = append(requests, body)
					if mode == "legacy" {
						if len(requests) == 1 {
							json.NewEncoder(w).Encode(map[string]any{"reply": "ordinary answer", "produced": true})
						} else {
							if r.URL.RawQuery != "verbose=true" || string(body["config"]) != "7" || body["noteSource"] == nil {
								t.Error("legacy review binding or source lost")
							}
							json.NewEncoder(w).Encode(map[string]any{"noteDecision": map[string]any{"state": "abstained"}, "modelCalls": 1})
						}
						return
					}
					output := map[string]any{"reply": "ordinary answer", "silent": false}
					id := 81
					var trace []map[string]any
					if len(requests) == 2 {
						id = 82
						output = map[string]any{"thought": map[string]any{"state": "abstained", "receipt": map[string]any{}}}
						trace = []map[string]any{{"kind": "judgement"}}
					}
					json.NewEncoder(w).Encode(map[string]any{"process": map[string]any{"id": id, "name": "unpinned", "hash": strings.Repeat("a", 64)}, "status": "completed", "output": output, "trace": trace})
				}))
				defer server.Close()
				values := map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123", "PROCESSOR_URL": server.URL, "PROCESSOR_CONFIG": "6", "PROCESSOR_MEMORY_CONFIG": "7"}
				if override {
					values["PROCESSOR_MODEL"] = wantModel
				}
				if mode == "workflow" {
					values["PROCESSOR_PROCESS_ID"] = "81"
					values["PROCESSOR_PERSONA_ID"] = "92"
					values["PROCESSOR_THOUGHT_PROCESS_ID"] = "82"
				}
				cfg, err := loadConfig(env(values))
				if err != nil {
					t.Fatal(err)
				}
				runner, reviewer := processors(cfg)
				history := []window.Exchange{{Input: "Ada: previous input", Reply: "previous ordinary reply"}}
				if _, err := runner.Run(context.Background(), "Ada: current input", history, processor.ProjectChat(window.Batch{Lines: []window.Utterance{{Speaker: "Ada", Text: "current input"}}})); err != nil {
					t.Fatal(err)
				}
				if _, err := reviewer.Review(context.Background(), []window.Utterance{{Speaker: "Ada", Text: "current input"}}, history, "ordinary answer"); err != nil {
					t.Fatal(err)
				}
				if len(requests) != 2 {
					t.Fatalf("requests=%d", len(requests))
				}
				for _, body := range requests {
					if string(body["model"]) != `"`+wantModel+`"` || body["num_ctx"] != nil || body["options"] != nil || body["context_tokens"] != nil {
						t.Fatalf("model selection or context boundary changed: %s", body["model"])
					}
				}
				if mode == "workflow" {
					var args map[string]json.RawMessage
					if err := json.Unmarshal(requests[0]["arguments"], &args); err != nil || len(args) != 4 || string(args["message"]) != `[{"speaker":"Ada","text":"current input"}]` || string(args["persona"]) != "92" || args["model"] != nil {
						t.Fatal("chat admissions changed or model entered arguments")
					}
					args = nil
					if err := json.Unmarshal(requests[1]["arguments"], &args); err != nil || len(args) != 3 || args["latest"] == nil || args["assistantReply"] == nil || string(requests[1]["processId"]) != "82" {
						t.Fatal("thought admissions or binding lost")
					}
				} else if string(requests[0]["config"]) != "6" || string(requests[0]["input"]) != `"Ada: current input"` {
					t.Fatal("legacy chat binding or input changed")
				}
			})
		}
	}
}

func TestProcessorModel_SelectionFailureDoesNotFallback(t *testing.T) {
	for _, workflow := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy", true: "workflow"}[workflow], func(t *testing.T) {
			var models []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Model string `json:"model"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				models = append(models, body.Model)
				w.WriteHeader(http.StatusBadGateway)
				json.NewEncoder(w).Encode(map[string]any{"status": "failed", "error": map[string]any{"code": "model_unavailable", "message": "selection unavailable"}})
			}))
			defer server.Close()
			values := map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123", "PROCESSOR_URL": server.URL, "PROCESSOR_MEMORY_CONFIG": "7", "PROCESSOR_MODEL": "explicit/model:tag"}
			if workflow {
				values["PROCESSOR_PROCESS_ID"] = "81"
				values["PROCESSOR_PERSONA_ID"] = "92"
			}
			cfg, err := loadConfig(env(values))
			if err != nil {
				t.Fatal(err)
			}
			runner, _ := processors(cfg)
			result, err := runner.Run(context.Background(), "Ada: hello", nil, processor.Chat{})
			if err == nil || result.Reply != "" || len(models) != 1 || models[0] != "explicit/model:tag" {
				t.Fatalf("selection failure retried or changed model: models=%v err=%v", models, err)
			}
		})
	}
}
