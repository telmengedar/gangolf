package workflows_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func TestDirectChat_LinearPath_RequiresOnlyOneToolFreeCompletion(t *testing.T) {
	b := readNativeCandidate(t, "chat-direct-reply-candidate.json")
	root := nativeBody(t, b.Roots["900551500001"].Content)
	if root["maxJudgements"] != float64(1) || len(root["inputs"].(map[string]any)) != 3 {
		t.Fatal("inference budget or original input ABI changed")
	}
	current := int64(root["entry"].(float64))
	var path []string
	judgements := 0
	for i := 0; i < 4; i++ {
		id := strconv.FormatInt(current, 10)
		step := attempt1Step(t, b, id)
		path = append(path, step["key"].(string))
		if _, present := step["noAnswerRetry"]; present {
			t.Fatal("hidden completion retries added")
		}
		switch step["kind"] {
		case "action":
			if !reflect.DeepEqual(attempt1References(t, b, id, "tool"), []int64{151112}) {
				t.Fatal("policy read became another operation")
			}
		case "judgement":
			judgements++
			if len(attempt1References(t, b, id, "tool")) != 0 || step["model"] != "qwen4:35b-a3b-q4_K_M" || step["thinking"] != false {
				t.Fatal("composition requires a tool or changed the selected model")
			}
		case "return":
			output := step["output"].(map[string]any)
			if output["silent"] != false || !reflect.DeepEqual(output["reply"], attempt1Binding("draft", "transport")) {
				t.Fatal("terminal must return the actual generated draft")
			}
			if judgements != 1 || !reflect.DeepEqual(path, []string{"load_persona", "compose_response", "return_draft"}) {
				t.Fatalf("unexpected execution path: %v", path)
			}
			return
		default:
			t.Fatal("unexpected executable step")
		}
		current = attempt1Next(t, b, id, map[string]any{})
	}
	t.Fatal("chat did not reach a normal reply")
}

func TestDirectChat_OriginalContextAndPins_PreservesAuthorityAndClosedMembership(t *testing.T) {
	for _, scenario := range []struct {
		name, message string
		previous      bool
	}{{"chat-direct-reply-candidate.json", "string", false}, {"chat-transcript-candidate.json", "array", true}} {
		t.Run(scenario.name, func(t *testing.T) { assertDirectChatPins(t, scenario.name, scenario.message, scenario.previous) })
	}
}

func assertDirectChatPins(t *testing.T, name, messageType string, previous bool) {
	t.Helper()
	b := readNativeCandidate(t, name)
	source := readNativeCandidate(t, "chat-direct-reply-source.json")
	root := nativeBody(t, b.Roots["900551500001"].Content)
	oldRoot := nativeBody(t, source.Roots["153229"].Content)
	oldRoot["inputs"].(map[string]any)["message"] = map[string]any{"type": messageType}
	if previous {
		oldRoot["inputs"].(map[string]any)["previous_reply"] = map[string]any{"type": "array"}
	}
	if !reflect.DeepEqual(root["inputs"], oldRoot["inputs"]) || !reflect.DeepEqual(root["outputs"], oldRoot["outputs"]) {
		t.Fatal("caller or output contract changed")
	}
	ids := map[int64]bool{}
	for _, value := range root["members"].([]any) {
		member := value.(map[string]any)
		id := int64(member["id"].(float64))
		ids[id] = true
		if id == 148925 {
			if member["sha256"] != "8485a1e02add66c70d814981da4081458216f3621d2e6fb869022194a8e984d9" {
				t.Fatal("protected declared policy pin changed")
			}
			continue
		}
		row := b.Members[strconv.FormatInt(id, 10)]
		if nativeHash(row.Content) != member["sha256"] || row.SHA256 != member["sha256"] {
			t.Fatal("member content hash mismatch")
		}
	}
	if len(ids) != 6 || len(b.Members) != 5 || len(b.Links) != 4 {
		t.Fatal("unexpected executable or borrowed dependency")
	}
	var rows [][]any
	for _, edge := range b.Links {
		if !ids[edge.Source] || !ids[edge.Target] || edge.LinkType != "Unidirectional" {
			t.Fatal("edge escaped the pinned graph")
		}
		rows = append(rows, []any{edge.Source, edge.Target, edge.Context})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i][0] != rows[j][0] {
			return rows[i][0].(int64) < rows[j][0].(int64)
		}
		return rows[i][1].(int64) < rows[j][1].(int64)
	})
	raw, err := json.Marshal(rows)
	if err != nil || nativeHash(string(raw)) != root["transitionsSha256"] {
		t.Fatal("native edge digest mismatch")
	}
	step := attempt1Step(t, b, "900551500003")
	want := []any{
		map[string]any{"key": "message", "required": true, "value": attempt1Binding("message", "argument")},
		map[string]any{"key": "history", "required": true, "value": attempt1Binding("history", "argument")},
		map[string]any{"key": "persona", "required": true, "value": attempt1Binding("persona", "transport")},
	}
	if previous {
		want = slices.Insert(want, 2, any(map[string]any{"key": "previous_reply", "required": true, "value": attempt1Binding("previous_reply", "argument")}))
	}
	if !reflect.DeepEqual(step["context"], want) {
		t.Fatal("original attributed context or policy binding changed")
	}
	prompt := b.Members["900551500005"].Content
	for _, required := range []string{"user JSON data", "Current explicit attributed corrections", "No external memory has been acquired", "No tools.", "500 Unicode codepoints"} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("missing authority or grounding boundary %q", required)
		}
	}
	for _, external := range b.ExternalNodes {
		if external.Bytes != 0 || external.SHA256 != "" {
			t.Fatal("protected bytes were exported")
		}
	}
}
