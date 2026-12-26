package workflows_test

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const (
	recallCandidate = "chat-recall-candidate.json"
	memoryCandidate = "chat-memory-candidate.json"
	recallRead      = "900661600002"
)

func TestChatRecall_SheetIsAPlaceholderOutsideTheCandidate(t *testing.T) {
	b := readNativeCandidate(t, recallCandidate)
	step := attempt1Step(t, b, recallRead)
	if want := (map[string]any{"id": float64(900661600006)}); !reflect.DeepEqual(step["input"], want) {
		t.Fatalf("input = %v, want %v", step["input"], want)
	}
	if _, owned := b.Members["900661600006"]; owned {
		t.Fatal("placeholder is a member")
	}
}

func TestChatRecall_TakesTheChannelAndReturnsContentOrReadFailed(t *testing.T) {
	b := readNativeCandidate(t, recallCandidate)
	for ok, want := range map[bool]map[string]any{
		true:  {"content": attempt1Binding("observation.value.content", "transport")},
		false: {"error": "read_failed"},
	} {
		next := attempt1Next(t, b, recallRead, map[string]any{"ok": ok})
		got := attempt1Step(t, b, strconv.FormatInt(next, 10))["output"]
		if !reflect.DeepEqual(got, map[string]any{"sheet": want}) {
			t.Fatalf("read ok=%v returns %v, want %v", ok, got, want)
		}
	}
	if inputs := soleRoot(t, b)["inputs"]; !reflect.DeepEqual(inputs, map[string]any{"channel": map[string]any{"type": "string"}}) {
		t.Fatalf("inputs = %v, want only the channel", inputs)
	}
}

func TestChatRecall_HasNoJudgement(t *testing.T) {
	b := readNativeCandidate(t, recallCandidate)
	steps := 0
	for id, member := range b.Members {
		if member.Type != "process-step" {
			continue
		}
		steps++
		if kind := attempt1Step(t, b, id)["kind"]; kind != "action" && kind != "return" {
			t.Fatalf("step %s kind = %v", id, kind)
		}
	}
	if steps != 3 {
		t.Fatalf("steps = %d", steps)
	}
}

func TestChatRecall_PinsMatchTheMembers(t *testing.T) {
	for _, name := range []string{recallCandidate, memoryCandidate} {
		b := readNativeCandidate(t, name)
		pinned := soleRoot(t, b)["members"].([]any)
		if len(pinned) != len(b.Members) {
			t.Fatalf("%s pins %d of %d members", name, len(pinned), len(b.Members))
		}
		for _, value := range pinned {
			member := value.(map[string]any)
			row := b.Members[strconv.FormatInt(int64(member["id"].(float64)), 10)]
			if nativeHash(row.Content) != member["sha256"] || row.SHA256 != member["sha256"] {
				t.Fatalf("%s member %v hash mismatch", name, member["id"])
			}
		}
	}
}

func TestMemoryChat_OtherMembersEqualLiveSource(t *testing.T) {
	memory, live := readNativeCandidate(t, memoryCandidate), readNativeCandidate(t, plainTextCandidate)
	if memory.Members["900661700004"].Content != live.Members["900551500004"].Content {
		t.Fatal("return step changed")
	}
	got, want := attempt1Step(t, memory, "900661700003"), attempt1Step(t, live, plainTextCompose)
	want["context"] = append(want["context"].([]any), map[string]any{"key": "memories", "required": true, "value": attempt1Binding("memories", "argument")})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("compose = %v, want %v", got, want)
	}
	root, liveRoot := soleRoot(t, memory), nativeBody(t, live.Roots[plainTextRoot].Content)
	inputs := liveRoot["inputs"].(map[string]any)
	inputs["memories"] = map[string]any{"type": "string"}
	if !reflect.DeepEqual(root["inputs"], inputs) || !reflect.DeepEqual(root["outputs"], liveRoot["outputs"]) || root["maxJudgements"] != liveRoot["maxJudgements"] {
		t.Fatalf("root = %v", root)
	}
}

func TestMemoryChat_PromptsAddOnlyTheKnowledgeToTheLiveOnes(t *testing.T) {
	memory, live := readNativeCandidate(t, memoryCandidate), readNativeCandidate(t, plainTextCandidate)
	if memory.Members["900661700005"].Content != live.Members["900551500005"].Content {
		t.Error("system prompt differs from the live one")
	}
	added, ok := strings.CutSuffix(memory.Members["900661700006"].Content, live.Members["900551500006"].Content)
	if !ok || strings.Count(added, "{{context.memories}}") != 1 {
		t.Errorf("user prompt adds %q to the live one", added)
	}
}
