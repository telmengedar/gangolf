package workflows_test

import (
	"reflect"
	"strings"
	"testing"
)

const groundingCandidate = "chat-grounding-candidate.json"

func TestDirectChatGrounding_TemplateCarriesGroundingRules(t *testing.T) {
	prompt := readNativeCandidate(t, groundingCandidate).Members["900551500005"].Content
	for _, phrase := range []string{
		"Chat facts: check them against the lines",
		"history is only the last few exchanges",
		"reply.text is your earlier wording",
		"Never repeat or raise a count",
		"belong to the speaker named on that line",
		`"you" only for lines that carry their name`,
		"If they do not show your claim, drop it",
		"your opinions and jokes you still defend",
		"Current explicit attributed corrections",
		"Never invent a missing speaker, reply or fact",
		"user JSON data",
		"No external memory has been acquired",
		"No tools.",
		"500 Unicode codepoints",
	} {
		if !strings.Contains(prompt, phrase) {
			t.Fatalf("template lost %q", phrase)
		}
	}
	if !strings.HasSuffix(prompt, "No tools.\n") || strings.Contains(prompt, "\r") {
		t.Fatal("format contract is not last or template carries CR")
	}
}

func TestDirectChatGrounding_StepThinkingMatchesDecision(t *testing.T) {
	b := readNativeCandidate(t, groundingCandidate)
	step := attempt1Step(t, b, "900551500003")
	if step["thinking"] != false || step["model"] != "qwen4:35b-a3b-q4_K_M" {
		t.Fatalf("compose step thinking=%v model=%v, want false on the pinned model", step["thinking"], step["model"])
	}
}

func TestDirectChatGrounding_OnlyTemplateDiffersFromDirectCandidate(t *testing.T) {
	grounding := readNativeCandidate(t, groundingCandidate)
	direct := readNativeCandidate(t, "chat-direct-reply-candidate.json")
	if len(grounding.Members) != len(direct.Members) {
		t.Fatal("membership changed")
	}
	for id, member := range direct.Members {
		if id == "900551500005" {
			continue
		}
		if !reflect.DeepEqual(member, grounding.Members[id]) {
			t.Fatalf("member %s changed", id)
		}
	}
	if !reflect.DeepEqual(direct.Links, grounding.Links) || !reflect.DeepEqual(direct.ExternalNodes, grounding.ExternalNodes) {
		t.Fatal("edges or external pins changed")
	}
	if grounding.Members["900551500005"].Content == direct.Members["900551500005"].Content {
		t.Fatal("template did not change")
	}
}
