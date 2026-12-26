package workflows_test

import (
	"reflect"
	"strconv"
	"testing"
)

const (
	recallCandidate = "chat-recall-candidate.json"
	memoryCandidate = "chat-memory-candidate.json"
	recallSearch    = "900661600002"
)

func TestChatRecall_ReadsOnlyOwnChannelAnchor(t *testing.T) {
	step := attempt1Step(t, readNativeCandidate(t, recallCandidate), recallSearch)
	clean := memorizeTarget(t, readNativeCandidate(t, thoughtCleanCandidate))
	want := map[string]any{"type": []any{"thought"}, "rootNodeId": clean["root"], "linkedto": []any{clean["anchor"]}}
	if got := step["input"].(map[string]any)["filter"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("filter = %v, want %v", got, want)
	}
}

func TestChatRecall_FailedSearchIsNotEmpty(t *testing.T) {
	b := readNativeCandidate(t, recallCandidate)
	next := attempt1Next(t, b, recallSearch, map[string]any{"ok": false})
	got := attempt1Step(t, b, strconv.FormatInt(next, 10))["output"]
	if want := (map[string]any{"thoughts": map[string]any{"error": "search_failed"}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("failed search returns %v, want %v", got, want)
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

func TestMemoryChat_PromptsAreTheDesignedTexts(t *testing.T) {
	b := readNativeCandidate(t, memoryCandidate)
	for id, want := range map[string]string{
		"900661700005": "1dda5be6255e2fc19c5e07f08e95809e59fe93cb914eca970953d4fde8477006",
		"900661700006": "a97e2c04484e251bfc1f055186db9530464779e4128aece679b8e6d8a6077231",
	} {
		if got := nativeHash(b.Members[id].Content); got != want {
			t.Errorf("template %s sha256 = %s", id, got)
		}
	}
}
