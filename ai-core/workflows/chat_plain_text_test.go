package workflows_test

import (
	"encoding/json"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	plainTextCandidate = "chat-plain-text-candidate.json"
	plainTextRoot      = "900551500001"
	plainTextCompose   = "900551500003"
	plainTextSystem    = "900551500005"
	plainTextUser      = "900551500006"

	systemTemplateSHA256 = "47c5f01100424bd4af0cfd5b893eb0e277e0a63e460b1c6ef0defe892a5792ed"
	userTemplateFrame    = "Chat so far, oldest first. The line marked >>> is the new one you answer.\n\n{{context.transcript}}\n\nYour turn, Gangolf: reply to {{context.addressees}}."
)

func TestChatWorkflow_SystemTemplateIsArmB(t *testing.T) {
	member := readNativeCandidate(t, plainTextCandidate).Members[plainTextSystem]
	if nativeHash(member.Content) != systemTemplateSHA256 || member.SHA256 != systemTemplateSHA256 || len(member.Content) != 2472 {
		t.Fatalf("system template sha256 = %s, bytes = %d, want the measured text", nativeHash(member.Content), len(member.Content))
	}
	if strings.Contains(member.Content, "{{") || strings.Contains(member.Content, "}}") || strings.Contains(member.Content, "\r") {
		t.Fatal("system template carries a placeholder or CR")
	}
}

func TestChatWorkflow_UserTemplateFrame(t *testing.T) {
	b := readNativeCandidate(t, plainTextCandidate)
	if got := b.Members[plainTextUser].Content; got != userTemplateFrame {
		t.Fatalf("user template = %q, want %q", got, userTemplateFrame)
	}
	if !reflect.DeepEqual(attempt1References(t, b, plainTextCompose, "prompt"), []int64{900551500005}) || !reflect.DeepEqual(attempt1References(t, b, plainTextCompose, "userPrompt"), []int64{900551500006}) {
		t.Fatal("compose step does not reference the system and the user template")
	}
	for _, id := range []string{plainTextSystem, plainTextUser} {
		if got := b.Members[id].Type; got != "process-prompt-template" {
			t.Fatalf("member %s type = %q, want process-prompt-template", id, got)
		}
	}
	for _, edge := range b.Links {
		if strconv.FormatInt(edge.Source, 10) == plainTextUser && edge.LinkType != "Unidirectional" {
			t.Fatalf("user template edge link type = %q, want Unidirectional", edge.LinkType)
		}
	}
}

func TestChatWorkflow_ContextBindsDeclaredInputsAndTemplatePlaceholders(t *testing.T) {
	b := readNativeCandidate(t, plainTextCandidate)
	inputs := nativeBody(t, b.Roots[plainTextRoot].Content)["inputs"].(map[string]any)
	if !reflect.DeepEqual(inputs, map[string]any{"transcript": map[string]any{"type": "string"}, "addressees": map[string]any{"type": "string"}}) {
		t.Fatalf("declared inputs = %v, want exactly the transcript and the addressees as strings", inputs)
	}
	step := attempt1Step(t, b, plainTextCompose)
	want := []any{
		map[string]any{"key": "transcript", "required": true, "value": attempt1Binding("transcript", "argument")},
		map[string]any{"key": "addressees", "required": true, "value": attempt1Binding("addressees", "argument")},
	}
	if !reflect.DeepEqual(step["context"], want) {
		t.Fatalf("compose context = %v, want both arguments and nothing else", step["context"])
	}
	var referenced []string
	for _, match := range regexp.MustCompile(`\{\{context\.(\w+)\}\}`).FindAllStringSubmatch(b.Members[plainTextUser].Content, -1) {
		referenced = append(referenced, match[1])
	}
	sort.Strings(referenced)
	if !reflect.DeepEqual(referenced, []string{"addressees", "transcript"}) {
		t.Fatalf("user template references %v, want every context item exactly once", referenced)
	}
}

func TestChatWorkflow_LinearPathWithoutPersonaOrTools(t *testing.T) {
	b := readNativeCandidate(t, plainTextCandidate)
	root := nativeBody(t, b.Roots[plainTextRoot].Content)
	if root["maxJudgements"] != float64(1) || strconv.FormatInt(int64(root["entry"].(float64)), 10) != plainTextCompose {
		t.Fatal("inference budget or entry changed")
	}
	step := attempt1Step(t, b, plainTextCompose)
	if step["kind"] != "judgement" || step["model"] != "qwen4:35b-a3b-q4_K_M" || step["thinking"] != false || len(attempt1References(t, b, plainTextCompose, "tool")) != 0 {
		t.Fatalf("compose step = %v, want one tool-free judgement on the pinned model", step)
	}
	next := attempt1Next(t, b, plainTextCompose, map[string]any{})
	final := attempt1Step(t, b, strconv.FormatInt(next, 10))
	if final["kind"] != "return" || !reflect.DeepEqual(final["output"].(map[string]any)["reply"], attempt1Binding("draft", "transport")) || final["output"].(map[string]any)["silent"] != false {
		t.Fatalf("terminal = %v, want the draft returned as a reply", final)
	}
	if len(b.Members) != 4 || len(b.Links) != 3 || len(b.ExternalNodes) != 0 {
		t.Fatalf("members=%d links=%d external=%d, want no persona node, no tool and no borrowed member", len(b.Members), len(b.Links), len(b.ExternalNodes))
	}
}

func TestChatWorkflow_PinsAndEdgeDigestMatchTheMembers(t *testing.T) {
	b := readNativeCandidate(t, plainTextCandidate)
	root := nativeBody(t, b.Roots[plainTextRoot].Content)
	pinned := map[string]bool{}
	for _, value := range root["members"].([]any) {
		member := value.(map[string]any)
		id := strconv.FormatInt(int64(member["id"].(float64)), 10)
		row := b.Members[id]
		if nativeHash(row.Content) != member["sha256"] || row.SHA256 != member["sha256"] {
			t.Fatalf("member %s hash mismatch", id)
		}
		pinned[id] = true
	}
	if len(pinned) != len(b.Members) {
		t.Fatalf("root pins %d members, candidate holds %d", len(pinned), len(b.Members))
	}
	var rows [][]any
	for _, edge := range b.Links {
		if !pinned[strconv.FormatInt(edge.Source, 10)] || !pinned[strconv.FormatInt(edge.Target, 10)] || edge.LinkType != "Unidirectional" {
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
}
