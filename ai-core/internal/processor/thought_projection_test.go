package processor_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func TestThoughtProjection_Unchanged(t *testing.T) {
	var arguments json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		arguments = request.Arguments
		json.NewEncoder(w).Encode(thoughtResponse("stored"))
	}))
	defer server.Close()
	lines := []window.Utterance{{ID: "121", Speaker: "Lena", Text: "first current"}, {ID: "122", Speaker: "Ren", Text: "second current"}}
	history := []window.Exchange{
		{Input: "Old: dropped from the newest four"},
		{Input: "Lena: one", Reply: "own reply one"},
		{Input: "Ren: two\nLena: three", Reply: processor.ConversationalFallback},
		{Input: "Ren: four"},
		{Input: "Lena: five", Reply: "own reply five\nsecond part"},
	}
	if _, err := processor.NewThoughtProcess(server.URL, 81, processor.DefaultModel, server.Client()).Review(context.Background(), lines, history, "delivered reply"); err != nil {
		t.Fatal(err)
	}
	if got := string(arguments); got != `{"assistantReply":"delivered reply","history":[{"input":"Lena: one","reply":{"role":"assistant","author":"Gangolf","text":"own reply one"}},{"input":"Ren: two\nLena: three"},{"input":"Ren: four"},{"input":"Lena: five","reply":{"role":"assistant","author":"Gangolf","text":"own reply five\nsecond part"}}],"latest":[{"id":"121","speaker":"Lena","text":"first current"},{"id":"122","speaker":"Ren","text":"second current"}]}` {
		t.Fatalf("thought arguments changed:\n%s", got)
	}
}
