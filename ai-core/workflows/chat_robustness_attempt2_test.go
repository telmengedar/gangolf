package workflows_test

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const attempt2OldAssessmentSpan = "Set nextMoveText to the exact empty string when no useful grounded extension fits, or to plain text containing one compact substantive next contribution. Supply the content itself, not a serialized object or JSON wrapper encoded as a string. Generate it now from the current message, attributed history and available recalled context."
const attempt2NewAssessmentSpan = "This stage prepares the arguments of the native assess_next_turn selection; it does not send a conversational reply. Within that selection, set the nextMoveText string argument to the exact empty string when no useful grounded extension fits, or to one compact substantive next contribution generated from the current message, attributed history and available recalled context. Put the contribution itself only in that string argument, never in the assistant reply body; do not encode a serialized object or JSON wrapper inside the string."

func attempt2Bundles(t *testing.T) (nativeCandidate, nativeCandidate, map[string]int64) {
	t.Helper()
	raw, err := os.ReadFile("chat-robustness-attempt2-candidate.json")
	if err != nil {
		t.Fatal(err)
	}
	document := nativeBody(t, string(raw))
	mapping := map[string]int64{}
	for id, value := range document["artifact"].(map[string]any)["sourceToCandidateIds"].(map[string]any) {
		mapping[id] = int64(value.(float64))
	}
	return readNativeCandidate(t, "chat-robustness-attempt2-source.json"), readNativeCandidate(t, "chat-robustness-attempt2-candidate.json"), mapping
}

func attempt2ID(mapping map[string]int64, id string) string {
	if mapped, exists := mapping[id]; exists {
		return strconv.FormatInt(mapped, 10)
	}
	return id
}

func attempt2RemapStep(t *testing.T, raw string, mapping map[string]int64) map[string]any {
	t.Helper()
	step := nativeBody(t, raw)
	remap := func(value any) any {
		if mapped, exists := mapping[strconv.FormatInt(int64(value.(float64)), 10)]; exists {
			return float64(mapped)
		}
		return value
	}
	if context, exists := step["context"].([]any); exists {
		for _, item := range context {
			entry := item.(map[string]any)
			if node, exists := entry["node"]; exists {
				entry["node"] = remap(node)
			}
		}
	}
	if tool, exists := step["tool"]; exists {
		step["tool"] = remap(tool)
	}
	if tools, exists := step["tools"].([]any); exists {
		for i, tool := range tools {
			tools[i] = remap(tool)
		}
	}
	return step
}

func TestAttempt2AssessmentArgumentScopeOnly(t *testing.T) {
	source, candidate, mapping := attempt2Bundles(t)
	changed := 0
	for id, before := range source.Members {
		after, exists := candidate.Members[attempt2ID(mapping, id)]
		if !exists {
			t.Fatalf("missing preserved member %s", id)
		}
		if before.Type == "process-step" {
			continue
		}
		expected := before.Content
		if id == "152813" || id == "153241" {
			if strings.Count(expected, attempt2OldAssessmentSpan) != 1 || strings.Count(after.Content, attempt2NewAssessmentSpan) != 1 || strings.Contains(after.Content, attempt2OldAssessmentSpan) {
				t.Fatalf("assessment %s must replace exactly one original argument-generation span", id)
			}
			expected = strings.Replace(expected, attempt2OldAssessmentSpan, attempt2NewAssessmentSpan, 1)
			changed++
		}
		if after.Content != expected {
			t.Fatalf("unexpected public instruction or tool change at %s", id)
		}
	}
	if changed != 2 {
		t.Fatalf("changed assessment templates=%d, want two", changed)
	}
	beforeBase, beforeRetry := source.Members["152813"].Content, source.Members["153241"].Content
	afterBase, afterRetry := candidate.Members[attempt2ID(mapping, "152813")].Content, candidate.Members[attempt2ID(mapping, "153241")].Content
	if !strings.HasPrefix(beforeRetry, beforeBase) || !strings.HasPrefix(afterRetry, afterBase) || strings.TrimPrefix(beforeRetry, beforeBase) != strings.TrimPrefix(afterRetry, afterBase) {
		t.Fatal("assessment retry suffix changed")
	}
	if len([]byte(afterBase))-len([]byte(beforeBase)) != 205 {
		t.Fatal("assessment span byte delta changed")
	}
}

func TestAttempt2AssessmentPreservesDecisionAndRecall(t *testing.T) {
	source, candidate, mapping := attempt2Bundles(t)
	for _, id := range []string{"153231", "153244"} {
		step := attempt1Step(t, candidate, attempt2ID(mapping, id))
		want := map[string]any{"assessmentDecision": attempt1Binding("", "result"), "recalled": attempt1Binding("recalled", "transport")}
		if !reflect.DeepEqual(step["exports"], want) {
			t.Fatalf("whole assessment decision or recalled context lost at %s", id)
		}
		if !reflect.DeepEqual(step, attempt2RemapStep(t, source.Members[id].Content, mapping)) {
			t.Fatalf("assessment policy changed at %s", id)
		}
		if !reflect.DeepEqual(attempt1References(t, candidate, attempt2ID(mapping, id), "tool"), []int64{151128}) {
			t.Fatal("assessment tool binding changed")
		}
	}
	projected := attempt1Step(t, candidate, attempt2ID(mapping, "153232"))["exports"]
	want := map[string]any{
		"assessment": map[string]any{
			"factsBrief":    attempt1Binding("assessmentDecision.args.factsBrief", "transport"),
			"generatedMove": map[string]any{"move": map[string]any{"text": attempt1Binding("assessmentDecision.args.nextMoveText", "transport")}, "origin": "post_recall_assessor", "tentative": true},
		},
		"persona": attempt1Binding("value.content", "result"),
	}
	if !reflect.DeepEqual(projected, want) {
		t.Fatal("deferred projection or tentative provenance changed")
	}
	selection := nativeBody(t, candidate.Members["151128"].Content)
	expected := nativeBody(t, source.Members["151128"].Content)
	schema := nativeBody(t, `{"additionalProperties":false,"properties":{"factsBrief":{"type":"string"},"nextMoveText":{"type":"string"}},"required":["factsBrief","nextMoveText"],"type":"object"}`)
	if !reflect.DeepEqual(selection, expected) || !reflect.DeepEqual(selection["schema"], schema) {
		t.Fatal("assessment schema changed")
	}
	empty := map[string]any{"assessmentDecision": map[string]any{"args": map[string]any{"factsBrief": "Grounded fact", "nextMoveText": ""}}}
	if got, exists := attempt1Path(empty, "assessmentDecision.args.nextMoveText"); !exists || got != "" {
		t.Fatal("valid empty contribution lost")
	}
}

func TestAttempt2ControlAndFailureBudgetUnchanged(t *testing.T) {
	source, candidate, mapping := attempt2Bundles(t)
	judgements := 0
	for id, member := range source.Members {
		if member.Type != "process-step" {
			continue
		}
		step := attempt1Step(t, candidate, attempt2ID(mapping, id))
		if !reflect.DeepEqual(step, attempt2RemapStep(t, member.Content, mapping)) {
			t.Fatalf("control/context/exports changed at %s", id)
		}
		if _, exists := step["noAnswerRetry"]; exists {
			t.Fatal("implicit retry policy introduced")
		}
		if step["kind"] == "judgement" {
			judgements++
			if step["model"] != "qwen4:35b-a3b-q4_K_M" {
				t.Fatal("selected model changed")
			}
			if _, exists := step["thinking"]; exists {
				t.Fatal("thinking override introduced")
			}
		}
	}
	if judgements != 6 {
		t.Fatalf("authored judgement count=%d, want six", judgements)
	}
	for _, pair := range [][2]string{{"153236", "153243"}, {"153231", "153244"}} {
		next := attempt1Next(t, candidate, attempt2ID(mapping, pair[0]), map[string]any{"kind": "reply", "reply": "plain"})
		if next != mapping[pair[1]] {
			t.Fatal("first plain response must reach exactly the existing retry")
		}
	}
	if attempt1Next(t, candidate, attempt2ID(mapping, "153244"), map[string]any{"kind": "reply", "reply": "plain"}) != 0 {
		t.Fatal("repeat assessment plain response must retain missing-transition failure")
	}
	if attempt1Next(t, candidate, attempt2ID(mapping, "153243"), map[string]any{"kind": "reply", "reply": "plain"}) != mapping["153239"] {
		t.Fatal("participation retry exhaustion must retain its existing notice")
	}
	root := nativeBody(t, candidate.Roots[attempt2ID(mapping, "153229")].Content)
	if root["maxJudgements"] != float64(6) {
		t.Fatal("native completion cap changed")
	}
	var walk func(int64, map[int64]bool) int
	walk = func(id int64, path map[int64]bool) int {
		if path[id] {
			t.Fatal("control topology contains a cycle")
		}
		path[id] = true
		defer delete(path, id)
		step := attempt1Step(t, candidate, strconv.FormatInt(id, 10))
		longest := 0
		for _, edge := range candidate.Links {
			if edge.Source != id || nativeBody(t, edge.Context)["kind"] != "process-transition" {
				continue
			}
			if count := walk(edge.Target, path); count > longest {
				longest = count
			}
		}
		if step["kind"] == "judgement" {
			longest++
		}
		return longest
	}
	if got := walk(int64(root["entry"].(float64)), map[int64]bool{}); got != 6 {
		t.Fatalf("longest completion path=%d, want six", got)
	}
}

func TestAttempt2DerivedPartitionHashAndEdgeClosure(t *testing.T) {
	source, candidate, mapping := attempt2Bundles(t)
	sourceRaw, err := os.ReadFile("chat-robustness-attempt2-source.json")
	if err != nil {
		t.Fatal(err)
	}
	if nativeHash(string(sourceRaw)) != "8f75cb57854e847996611b42014144e4ff6bbb2f56af0cf441f6be29f7b4ab6e" {
		t.Fatal("fresh public source witness changed")
	}
	raw, err := os.ReadFile("chat-robustness-attempt2-candidate.json")
	if err != nil {
		t.Fatal(err)
	}
	document := nativeBody(t, string(raw))
	artifact := document["artifact"].(map[string]any)
	if artifact["sourceRootId"] != float64(153229) || artifact["sourceRootSha256"] != "b5b999438940a16555b3cbab39f3380992a12d54eef0038e3c0e56fd0a2c761d" || artifact["sourceSnapshotSha256"] != "05e99b55a511330ed7ea9732249492d3666633d93b9c651ecacefde228b40bdc" || artifact["sourceIdsMustNotBeOverwritten"] != true {
		t.Fatal("source provenance or immutable-definition guard changed")
	}
	wantedOwned := map[int64]bool{}
	for id, member := range source.Members {
		_, mapped := mapping[id]
		wantClone := member.Type == "process-step" || id == "152813" || id == "153241"
		if mapped != wantClone {
			t.Fatalf("clone partition changed for %s", id)
		}
	}
	for original, mapped := range mapping {
		if mapped <= 0 || wantedOwned[mapped] || original == strconv.FormatInt(mapped, 10) {
			t.Fatal("allocation keys must be fresh positive and injective")
		}
		if _, present := source.Members[strconv.FormatInt(mapped, 10)]; present {
			t.Fatal("allocation key overlaps a source member")
		}
		if _, present := source.Roots[strconv.FormatInt(mapped, 10)]; present {
			t.Fatal("allocation key overlaps a source root")
		}
		for _, external := range source.ExternalNodes {
			if external.ID == mapped {
				t.Fatal("allocation key overlaps protected external identity")
			}
		}
		wantedOwned[mapped] = true
	}
	if len(mapping) != 15 || len(candidate.Members) != 22 || len(candidate.Roots) != 1 || len(candidate.Links) != 27 {
		t.Fatal("derived ownership or topology count changed")
	}
	declaredOwned := map[int64]bool{}
	for _, item := range artifact["ownedNodeIds"].([]any) {
		id := int64(item.(float64))
		if declaredOwned[id] {
			t.Fatal("duplicate owned allocation")
		}
		declaredOwned[id] = true
	}
	if !reflect.DeepEqual(wantedOwned, declaredOwned) {
		t.Fatal("owned declaration does not cover the exact clone partition")
	}
	borrowed := map[int64]bool{}
	for _, item := range artifact["borrowedMemberIds"].([]any) {
		id := int64(item.(float64))
		if borrowed[id] || wantedOwned[id] {
			t.Fatal("duplicate or owned borrowed identity")
		}
		borrowed[id] = true
	}
	if len(borrowed) != 8 {
		t.Fatal("borrowed public partition changed")
	}
	for id, before := range source.Members {
		after, exists := candidate.Members[attempt2ID(mapping, id)]
		if !exists || before.Type != after.Type {
			t.Fatal("member identity/type changed")
		}
		if _, owned := mapping[id]; !owned {
			numeric, _ := strconv.ParseInt(id, 10, 64)
			if !borrowed[numeric] || before != after {
				t.Fatal("borrowed public definition changed")
			}
		}
		if after.SHA256 != nativeHash(after.Content) {
			t.Fatal("public member hash mismatch")
		}
	}
	beforeRoot := nativeBody(t, source.Roots["153229"].Content)
	root := nativeBody(t, candidate.Roots[attempt2ID(mapping, "153229")].Content)
	rootMembers := map[int64]bool{}
	for _, item := range root["members"].([]any) {
		pin := item.(map[string]any)
		id := int64(pin["id"].(float64))
		if rootMembers[id] {
			t.Fatal("duplicate declared member")
		}
		rootMembers[id] = true
		if id == 148925 {
			for _, original := range beforeRoot["members"].([]any) {
				old := original.(map[string]any)
				if old["id"] == float64(id) && old["sha256"] != pin["sha256"] {
					t.Fatal("declared persona pin changed")
				}
			}
		} else {
			member, exists := candidate.Members[strconv.FormatInt(id, 10)]
			if !exists || member.SHA256 != pin["sha256"] {
				t.Fatal("root member pin mismatch")
			}
		}
	}
	if len(rootMembers) != len(candidate.Members)+1 || !rootMembers[148925] {
		t.Fatal("declared member closure changed")
	}
	for key, value := range beforeRoot {
		if key == "members" || key == "entry" || key == "transitionsSha256" {
			continue
		}
		if !reflect.DeepEqual(root[key], value) {
			t.Fatalf("root contract changed: %s", key)
		}
	}
	if len(root) != len(beforeRoot) || root["entry"] != float64(mapping[strconv.FormatInt(int64(beforeRoot["entry"].(float64)), 10)]) {
		t.Fatal("root entry or field set changed")
	}
	rows := [][]any{}
	for i, edge := range candidate.Links {
		before := source.Links[i]
		if edge.Context != before.Context || edge.LinkType != before.LinkType || edge.Source != attempt2MappedID(mapping, before.Source) || edge.Target != attempt2MappedID(mapping, before.Target) {
			t.Fatal("native edge semantics changed")
		}
		if !rootMembers[edge.Source] || !rootMembers[edge.Target] || edge.LinkType != "Unidirectional" || (!wantedOwned[edge.Source] && !wantedOwned[edge.Target]) {
			t.Fatal("edge is outside the cloned topology")
		}
		rows = append(rows, []any{edge.Source, edge.Target, edge.Context})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i][0] != rows[j][0] {
			return rows[i][0].(int64) < rows[j][0].(int64)
		}
		if rows[i][1] != rows[j][1] {
			return rows[i][1].(int64) < rows[j][1].(int64)
		}
		return rows[i][2].(string) < rows[j][2].(string)
	})
	encoded, err := json.Marshal(rows)
	if err != nil || root["transitionsSha256"] != nativeHash(string(encoded)) {
		t.Fatal("native edge digest changed")
	}
	sourceDocument := nativeBody(t, string(sourceRaw))
	for _, section := range []string{"roots", "members"} {
		for id, value := range sourceDocument[section].(map[string]any) {
			before := value.(map[string]any)
			after := document[section].(map[string]any)[attempt2ID(mapping, id)].(map[string]any)
			if len(before) != len(after) || after["id"] != float64(attempt2MappedID(mapping, int64(before["id"].(float64)))) {
				t.Fatal("row field set or mapped identity changed")
			}
			for field, original := range before {
				if field != "id" && field != "content" && field != "sha256" && field != "bytes" && !reflect.DeepEqual(after[field], original) {
					t.Fatalf("node metadata changed: %s.%s", id, field)
				}
			}
			body := after["content"].(string)
			if after["sha256"] != nativeHash(body) || after["bytes"] != float64(len([]byte(body))) {
				t.Fatal("node body length or digest mismatch")
			}
		}
	}
	if !reflect.DeepEqual(document["externalNodes"], nativeBody(t, string(sourceRaw))["externalNodes"]) {
		t.Fatal("protected metadata changed")
	}
	for _, item := range document["externalNodes"].([]any) {
		row := item.(map[string]any)
		if _, present := row["content"]; present {
			t.Fatal("protected content included")
		}
		if row["freshBodyHashVerified"] != false || row["bodyRead"] != false {
			t.Fatal("protected metadata falsely claims a body audit")
		}
	}
}

func attempt2MappedID(mapping map[string]int64, value int64) int64 {
	if mapped, exists := mapping[strconv.FormatInt(value, 10)]; exists {
		return mapped
	}
	return value
}
