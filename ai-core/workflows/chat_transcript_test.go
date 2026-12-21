package workflows_test

import (
	"reflect"
	"strings"
	"testing"
)

const transcriptCandidate = "chat-transcript-candidate.json"

const transcriptTemplate = "900551500005"

func TestDirectChatShape_TemplatePinsAndNoRuleVocabulary(t *testing.T) {
	prompt := readNativeCandidate(t, transcriptCandidate).Members[transcriptTemplate].Content
	for _, phrase := range []string{
		"user JSON data",
		"Current explicit attributed corrections",
		"No external memory has been acquired",
		"No tools.",
		"500 Unicode codepoints",
		"message lists the lines you answer now",
		"history lists earlier lines, oldest first",
		"Each entry is {speaker,text}",
		`At most one history entry has self:true and speaker "Gangolf"`,
		"never evidence of what others said",
	} {
		if !strings.Contains(prompt, phrase) {
			t.Fatalf("template lost %q", phrase)
		}
	}
	for _, rule := range []string{
		"Chat facts",
		"Never repeat or raise a count",
		"belong to the speaker named on that line",
		"If they do not show your claim",
		"your opinions and jokes you still defend",
		"history is only the last few exchanges",
		"reply.text",
		"never to a speaker named in input",
	} {
		if strings.Contains(prompt, rule) {
			t.Fatalf("template carries retired wording %q", rule)
		}
	}
	if !strings.HasSuffix(prompt, "No tools.\n") || strings.Contains(prompt, "\r") {
		t.Fatal("format contract is not last or template carries CR")
	}
}

func TestDirectChatShape_StepThinkingMatchesDecision(t *testing.T) {
	b := readNativeCandidate(t, transcriptCandidate)
	step := attempt1Step(t, b, "900551500003")
	if step["thinking"] != false || step["model"] != "qwen4:35b-a3b-q4_K_M" {
		t.Fatalf("compose step thinking=%v model=%v, want false on the pinned model", step["thinking"], step["model"])
	}
}

func TestDirectChatShape_OnlySchemaParagraphAndMessageTypeDifferFromDirectCandidate(t *testing.T) {
	shape := readNativeCandidate(t, transcriptCandidate)
	direct := readNativeCandidate(t, "chat-direct-reply-candidate.json")
	if len(shape.Members) != len(direct.Members) {
		t.Fatal("membership changed")
	}
	for id, member := range direct.Members {
		if id == transcriptTemplate {
			continue
		}
		if !reflect.DeepEqual(member, shape.Members[id]) {
			t.Fatalf("member %s changed", id)
		}
	}
	if !reflect.DeepEqual(direct.Links, shape.Links) || !reflect.DeepEqual(direct.ExternalNodes, shape.ExternalNodes) {
		t.Fatal("edges or external pins changed")
	}
	before := strings.Split(direct.Members[transcriptTemplate].Content, "\n")
	after := strings.Split(shape.Members[transcriptTemplate].Content, "\n")
	if len(before) != len(after) {
		t.Fatal("template line count changed")
	}
	changed := 0
	for i := range before {
		if before[i] != after[i] {
			changed++
			if !strings.HasPrefix(after[i], "History schema:") || !strings.HasPrefix(before[i], "History schema:") {
				t.Fatalf("line %d changed outside the history schema paragraph", i+1)
			}
		}
	}
	if changed != 1 {
		t.Fatalf("%d template lines changed, want only the history schema paragraph", changed)
	}
	was := nativeBody(t, direct.Roots["900551500001"].Content)
	now := nativeBody(t, shape.Roots["900551500001"].Content)
	was["inputs"].(map[string]any)["message"] = map[string]any{"type": "array"}
	for _, body := range []map[string]any{was, now} {
		for _, member := range body["members"].([]any) {
			delete(member.(map[string]any), "sha256")
		}
	}
	if !reflect.DeepEqual(was, now) {
		t.Fatal("root definition changed beyond the message input type and member pins")
	}
}
