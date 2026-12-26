package workflows_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

const thoughtCleanCandidate = "gangolf-thoughts-clean-candidate.json"
const thoughtCleanSource = "gangolf-thoughts-clean-source.json"

func soleRoot(t *testing.T, b nativeCandidate) map[string]any {
	t.Helper()
	if len(b.Roots) != 1 {
		t.Fatalf("roots=%d", len(b.Roots))
	}
	for _, root := range b.Roots {
		return nativeBody(t, root.Content)
	}
	return nil
}

func soleMember(t *testing.T, b nativeCandidate, kind string, matches func(string) bool) (float64, string) {
	t.Helper()
	found, content := []float64{}, ""
	for id, member := range b.Members {
		if member.Type != kind || !matches(member.Content) {
			continue
		}
		parsed, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		found, content = append(found, float64(parsed)), member.Content
	}
	if len(found) != 1 {
		t.Fatalf("%s members=%d", kind, len(found))
	}
	return found[0], content
}

func memorizeTarget(t *testing.T, b nativeCandidate) map[string]any {
	t.Helper()
	_, content := soleMember(t, b, "process-tool", func(body string) bool { return nativeBody(t, body)["builtin"] == "memorize" })
	return nativeBody(t, content)["memory"].(map[string]any)
}

func TestThoughtEvidence_RootInputsMatchClient(t *testing.T) {
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		sent = request.Arguments
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	history := []window.Exchange{{Input: "Lena: earlier", Reply: "own reply"}}
	processor.NewThoughtProcess(server.URL, 81, processor.DefaultModel, server.Client()).Review(context.Background(), []window.Utterance{{Speaker: "Lena", Text: "now"}}, history)
	inputs := soleRoot(t, readNativeCandidate(t, thoughtCleanCandidate))["inputs"].(map[string]any)
	if len(sent) == 0 || len(sent) != len(inputs) {
		t.Fatalf("sent=%v declared=%v", sent, inputs)
	}
	for name, value := range sent {
		declared, ok := inputs[name].(map[string]any)
		if _, array := value.([]any); !ok || !array || declared["type"] != "array" {
			t.Fatalf("argument %s is not a declared array input", name)
		}
	}
}

func TestThoughtEvidence_NoStepReadsOwnReply(t *testing.T) {
	b := readNativeCandidate(t, thoughtCleanCandidate)
	judgements := 0
	for _, member := range b.Members {
		if member.Type != "process-step" {
			continue
		}
		body := nativeBody(t, member.Content)
		if body["kind"] != "judgement" {
			continue
		}
		judgements++
		var arguments []string
		for _, item := range body["context"].([]any) {
			value, bound := item.(map[string]any)["value"].(map[string]any)
			if bound && value["source"] == "argument" {
				arguments = append(arguments, value["path"].(string))
			}
		}
		if !reflect.DeepEqual(arguments, []string{"latest", "history"}) {
			t.Fatalf("step %s reads arguments %v", body["key"], arguments)
		}
	}
	if judgements != 3 {
		t.Fatalf("judgements=%d", judgements)
	}
}

func TestThoughtEvidence_RecallAndStoreShareCleanAnchor(t *testing.T) {
	b := readNativeCandidate(t, thoughtCleanCandidate)
	anchor, _ := soleMember(t, b, "gangolf-thought-anchor", func(string) bool { return true })
	_, recall := gateStep(t, b, "recall_thoughts")
	filter := recall["input"].(map[string]any)["filter"].(map[string]any)
	target := memorizeTarget(t, b)
	if !reflect.DeepEqual(filter["linkedto"], []any{anchor}) || target["anchor"] != anchor {
		t.Fatalf("recall=%v store=%v anchor=%v", filter["linkedto"], target["anchor"], anchor)
	}
	if target["anchor"] == memorizeTarget(t, readNativeCandidate(t, thoughtCleanSource))["anchor"] {
		t.Fatal("store still uses the earlier anchor")
	}
	pinned := false
	for _, member := range soleRoot(t, b)["members"].([]any) {
		pinned = pinned || member.(map[string]any)["id"] == anchor
	}
	if !pinned {
		t.Fatal("anchor is not a root member")
	}
}

func TestThoughtEvidence_UnchangedMembersEqualLiveSource(t *testing.T) {
	source := readNativeCandidate(t, thoughtCleanSource)
	b := readNativeCandidate(t, thoughtCleanCandidate)
	code := func(candidate nativeCandidate) string {
		_, content := soleMember(t, candidate, "process-step-code", func(string) bool { return true })
		return content
	}
	if code(b) != code(source) {
		t.Fatal("form gate changed")
	}
	_, screen := gateStep(t, b, "screen_candidate")
	_, liveScreen := gateStep(t, source, "screen_candidate")
	if !reflect.DeepEqual(screen, liveScreen) {
		t.Fatal("form gate step changed")
	}
	persona := func(candidate nativeCandidate) []any {
		var pins []any
		for _, external := range candidate.ExternalNodes {
			for _, step := range []string{"prepare_insight_query", "create_insight", "check_insight"} {
				_, body := gateStep(t, candidate, step)
				for _, item := range body["context"].([]any) {
					if entry := item.(map[string]any); entry["key"] == "persona" && entry["node"] == float64(external.ID) {
						pins = append(pins, []any{step, external.ID, external.SHA256})
					}
				}
			}
		}
		return pins
	}
	if pins := persona(b); len(pins) != 3 || !reflect.DeepEqual(pins, persona(source)) {
		t.Fatalf("persona binding changed: %v", pins)
	}
}
