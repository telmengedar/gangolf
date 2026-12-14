package processor_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func TestModelHistory_OperationalNoticesOmittedWithoutChangingEvidence(t *testing.T) {
	for _, mode := range []string{"chat", "thought"} {
		t.Run(mode, func(t *testing.T) {
			history := []window.Exchange{
				{Input: "oldest outside model window", Reply: "oldest ordinary answer"},
				{Input: "Ada: quoted notice: " + processor.SafeFallback, Reply: processor.SafeFallback},
				{Input: "Bea: preserve similar reply whitespace", Reply: processor.SafeFallback + " "},
				{Input: "Cam: preserve similar reply", Reply: strings.ToUpper(processor.SafeFallback)},
				{Input: "Dee: quoted neutral: " + processor.ConversationalFallback, Reply: processor.ConversationalFallback},
			}
			original := slices.Clone(history)
			var arguments map[string]any
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "POST" || r.URL.Path != "/process-runs" {
					t.Error("unexpected model-facing route")
				}
				var req struct {
					Arguments map[string]any `json:"arguments"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				arguments = req.Arguments
				if mode == "chat" {
					io.WriteString(w, processReply(`{"reply":"useful answer","silent":false}`))
				} else {
					json.NewEncoder(w).Encode(thoughtResponse("abstained"))
				}
			}))
			defer server.Close()
			message := "User deliberately quoted: " + processor.SafeFallback
			if mode == "chat" {
				result, err := processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client()).Run(context.Background(), message, history)
				if err != nil || result.Reply != "useful answer" {
					t.Fatalf("actual chat failed: %v", err)
				}
				if arguments["message"] != message {
					t.Fatal("current user quote filtered")
				}
			} else {
				result, err := processor.NewThoughtProcess(server.URL, 81, processor.DefaultModel, server.Client()).Review(context.Background(), []window.Utterance{{Speaker: "Ada", Text: message}}, history, "current ordinary delivered answer")
				if err != nil || result.State != "abstained" {
					t.Fatalf("actual thought failed: %v", err)
				}
				if arguments["assistantReply"] != "current ordinary delivered answer" || arguments["latest"].([]any)[0].(map[string]any)["text"] != message {
					t.Fatal("current thought evidence changed")
				}
			}
			if calls != 1 {
				t.Fatalf("calls=%d", calls)
			}
			got, ok := arguments["history"].([]any)
			if !ok || len(got) != 4 {
				t.Fatalf("history length/type=%v", arguments["history"])
			}
			for i, item := range history[1:] {
				want := map[string]any{"input": item.Input}
				if i == 1 || i == 2 {
					want["reply"] = map[string]any{"role": "assistant", "author": "Gangolf", "text": item.Reply}
				}
				if !reflect.DeepEqual(got[i], want) {
					t.Fatalf("model history at %d: got=%v want=%v", i, got[i], want)
				}
			}
			if !reflect.DeepEqual(history, original) {
				t.Fatal("model projection mutated caller history")
			}
		})
	}
}
