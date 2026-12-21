package workflows_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func engineRootRule2e56181(inputs, arguments map[string]any) error {
	if len(arguments) != len(inputs) {
		return errors.New("argument set does not match declaration")
	}
	for key, declared := range inputs {
		value, present := arguments[key]
		if !present {
			return errors.New("required argument missing")
		}
		switch declared.(map[string]any)["type"] {
		case "nodeRef":
			if number, ok := value.(float64); !ok || number < 1 || number != math.Trunc(number) {
				return errors.New("node reference must be a positive integer")
			}
		case "string":
			if text, ok := value.(string); !ok || strings.TrimSpace(text) == "" {
				return errors.New("string argument must be nonblank")
			}
		case "array":
			if _, ok := value.([]any); !ok {
				return errors.New("expected array")
			}
		default:
			return errors.New("declared type not mirrored")
		}
	}
	return nil
}

func sentArguments(t *testing.T, batch window.Batch) map[string]any {
	t.Helper()
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Arguments map[string]any `json:"arguments"`
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &request); err != nil {
			t.Error(err)
		}
		sent = request.Arguments
		io.WriteString(w, `{"process":{"id":81,"name":"chat","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":{"reply":"ok","silent":false},"trace":[]}`)
	}))
	defer server.Close()
	client := processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client())
	if _, err := client.Run(context.Background(), "", nil, processor.ProjectChat(batch)); err != nil {
		t.Fatal(err)
	}
	return sent
}

func TestChatTranscriptWire_ProjectedRequests_PassEngineRootRule(t *testing.T) {
	inputs := nativeBody(t, readNativeCandidate(t, transcriptCandidate).Roots["900551500001"].Content)["inputs"].(map[string]any)
	line := []window.Utterance{{Speaker: "Ada", Text: "hello there"}}
	for name, scenario := range map[string]struct {
		batch window.Batch
		want  []any
	}{
		"first turn of a window":              {window.Batch{Lines: line}, []any{}},
		"only fallbacks earlier":              {window.Batch{Lines: line, Recent: []window.Said{{Speaker: "Gangolf", Text: processor.SafeFallback, Own: true}, {Speaker: "Gangolf", Text: processor.ConversationalFallback, Own: true}}}, []any{}},
		"an earlier real reply":               {window.Batch{Lines: line, Recent: []window.Said{{Speaker: "Gangolf", Text: "fine then", Own: true}}}, []any{"fine then"}},
		"a real reply before a fallback":      {window.Batch{Lines: line, Recent: []window.Said{{Speaker: "Gangolf", Text: "fine then", Own: true}, {Speaker: "Gangolf", Text: processor.SafeFallback, Own: true}}}, []any{"fine then"}},
		"no pending line and no earlier line": {window.Batch{}, []any{}},
	} {
		t.Run(name, func(t *testing.T) {
			arguments := sentArguments(t, scenario.batch)
			if err := engineRootRule2e56181(inputs, arguments); err != nil {
				t.Fatalf("processor 2e56181 would reject the request: %v (arguments %v)", err, arguments)
			}
			if !reflect.DeepEqual(arguments["previous_reply"], scenario.want) {
				t.Fatalf("previous_reply = %v, want %v", arguments["previous_reply"], scenario.want)
			}
		})
	}
}

func TestChatTranscriptWire_EngineRootRuleMirror_RejectsTheOldAndNullShapes(t *testing.T) {
	inputs := nativeBody(t, readNativeCandidate(t, transcriptCandidate).Roots["900551500001"].Content)["inputs"].(map[string]any)
	valid := map[string]any{"message": []any{}, "history": []any{}, "previous_reply": []any{}, "persona": float64(92)}
	if err := engineRootRule2e56181(inputs, valid); err != nil {
		t.Fatalf("mirror rejects a valid request: %v", err)
	}
	for name, previous := range map[string]any{"blank string": "", "whitespace string": " ", "null": nil, "text": "x"} {
		arguments := map[string]any{"message": []any{}, "history": []any{}, "previous_reply": previous, "persona": float64(92)}
		if engineRootRule2e56181(inputs, arguments) == nil {
			t.Fatalf("mirror accepts %s as previous_reply", name)
		}
	}
	for name, persona := range map[string]any{"zero": float64(0), "fraction": 1.5, "text": "92"} {
		valid["persona"] = persona
		if engineRootRule2e56181(inputs, valid) == nil {
			t.Fatalf("mirror accepts a %s persona reference", name)
		}
	}
}
