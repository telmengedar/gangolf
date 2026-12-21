package workflows_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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
		if declared.(map[string]any)["type"] != "string" {
			return errors.New("declared type not mirrored")
		}
		if text, ok := value.(string); !ok || strings.TrimSpace(text) == "" {
			return errors.New("string argument must be nonblank")
		}
	}
	return nil
}

func sentArguments(t *testing.T, batch window.Batch, notice string) map[string]any {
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
	client := processor.NewProcess(server.URL, 81, processor.DefaultModel, server.Client())
	if _, err := client.Run(context.Background(), "", nil, processor.RenderChat(batch, notice)); err != nil {
		t.Fatal(err)
	}
	return sent
}

func TestChatWorkflow_RootInputsMatchClient(t *testing.T) {
	inputs := nativeBody(t, readNativeCandidate(t, plainTextCandidate).Roots[plainTextRoot].Content)["inputs"].(map[string]any)
	line := []window.Utterance{{Speaker: "Ada", Text: "hello there"}}
	for name, scenario := range map[string]struct {
		batch  window.Batch
		notice string
	}{
		"first turn of a window": {window.Batch{Lines: line}, ""},
		"only fallbacks earlier": {window.Batch{Lines: line, Recent: []window.Said{{Text: processor.SafeFallback, Own: true}, {Text: processor.ConversationalFallback, Own: true}}}, ""},
		"an earlier real reply":  {window.Batch{Lines: line, Recent: []window.Said{{Text: "fine then", Own: true}}}, ""},
		"a muted turn":           {window.Batch{Lines: line}, "You are muted."},
	} {
		t.Run(name, func(t *testing.T) {
			arguments := sentArguments(t, scenario.batch, scenario.notice)
			if err := engineRootRule2e56181(inputs, arguments); err != nil {
				t.Fatalf("processor 2e56181 would reject the request: %v (arguments %v)", err, arguments)
			}
		})
	}
}

func TestChatWorkflow_EngineRootRuleMirror_RejectsOtherShapes(t *testing.T) {
	inputs := nativeBody(t, readNativeCandidate(t, plainTextCandidate).Roots[plainTextRoot].Content)["inputs"].(map[string]any)
	valid := map[string]any{"transcript": ">>> Ada: hi", "addressees": "Ada"}
	if err := engineRootRule2e56181(inputs, valid); err != nil {
		t.Fatalf("mirror rejects a valid request: %v", err)
	}
	for name, arguments := range map[string]map[string]any{
		"blank addressees":   {"transcript": ">>> Ada: hi", "addressees": " "},
		"missing transcript": {"addressees": "Ada"},
		"null transcript":    {"transcript": nil, "addressees": "Ada"},
		"extra persona":      {"transcript": ">>> Ada: hi", "addressees": "Ada", "persona": float64(92)},
		"array transcript":   {"transcript": []any{}, "addressees": "Ada"},
	} {
		if engineRootRule2e56181(inputs, arguments) == nil {
			t.Fatalf("mirror accepts %s", name)
		}
	}
}

func userMessage(t *testing.T, chat processor.Chat) string {
	t.Helper()
	template := readNativeCandidate(t, plainTextCandidate).Members[plainTextUser].Content
	return strings.NewReplacer("{{context.transcript}}", chat.Transcript, "{{context.addressees}}", chat.Addressees).Replace(template)
}

func TestChatWorkflow_UserTemplateAroundRenderedChatMatchesLayout(t *testing.T) {
	const header = "Chat so far, oldest first. The line marked >>> is the new one you answer.\n\n"
	for name, scenario := range map[string]struct {
		batch window.Batch
		want  string
	}{
		"one pending line and no earlier line": {
			window.Batch{Lines: []window.Utterance{{Speaker: "Moss", Text: "pass"}}},
			header + ">>> Moss: pass\n\nYour turn, Gangolf: reply to Moss.",
		},
		"earlier lines, an own reply and two writers of three pending lines": {
			window.Batch{
				Recent: []window.Said{{Speaker: "Kestrel", Text: "the soup is cursed"}, {Text: "cursed is a feature", Own: true}, {Speaker: "Moss", Text: "twelve, probably"}},
				Lines:  []window.Utterance{{Speaker: "Kestrel", Text: "scroll up"}, {Speaker: "Moss", Text: "lol"}, {Speaker: "Kestrel", Text: "he is right"}},
			},
			header + "Kestrel: the soup is cursed\nGangolf (you): cursed is a feature\nMoss: twelve, probably\n>>> Kestrel: scroll up\n>>> Moss: lol\n>>> Kestrel: he is right\n\nYour turn, Gangolf: reply to Kestrel and Moss.",
		},
		"line breaks inside texts become one space each": {
			window.Batch{
				Recent: []window.Said{{Speaker: "Moss", Text: "ping"}, {Text: "pong\nagain", Own: true}},
				Lines:  []window.Utterance{{Speaker: "Moss", Text: "ok\r\nnow"}},
			},
			header + "Moss: ping\nGangolf (you): pong again\n>>> Moss: ok  now\n\nYour turn, Gangolf: reply to Moss.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := userMessage(t, processor.RenderChat(scenario.batch, "")); got != scenario.want {
				t.Fatalf("user message = %q, want %q", got, scenario.want)
			}
		})
	}
}
