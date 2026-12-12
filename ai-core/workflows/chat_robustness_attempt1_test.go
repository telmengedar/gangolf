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

const (
	attempt1Root               = "153064"
	attempt1Participation      = "153071"
	attempt1Assessment         = "153066"
	attempt1ParticipationRetry = "900419320004"
	attempt1AssessmentRetry    = "900419320005"
	attempt1ChoiceTool         = "900419320003"
)

func attempt1Bundles(t *testing.T) (nativeCandidate, nativeCandidate) {
	t.Helper()
	return readNativeCandidate(t, "chat-robustness-attempt1-source.json"), readNativeCandidate(t, "chat-robustness-attempt1-candidate.json")
}

func attempt1Step(t *testing.T, b nativeCandidate, id string) map[string]any {
	t.Helper()
	n, ok := b.Members[id]
	if !ok || n.Type != "process-step" {
		t.Fatalf("missing process step %s", id)
	}
	return nativeBody(t, n.Content)
}

func attempt1Binding(path, source string) map[string]any {
	return map[string]any{"path": path, "source": source}
}

func attempt1References(t *testing.T, b nativeCandidate, target string, role string) []int64 {
	t.Helper()
	var ids []int64
	for _, edge := range b.Links {
		if strconv.FormatInt(edge.Target, 10) != target {
			continue
		}
		marker := nativeBody(t, edge.Context)
		if marker["kind"] == "process-reference" && marker["role"] == role {
			ids = append(ids, edge.Source)
		}
	}
	return ids
}

// This selects artifact predicates for contract examples; it is not an Engine substitute.
func attempt1Next(t *testing.T, b nativeCandidate, id string, value map[string]any) int64 {
	t.Helper()
	var fallback int64
	var matched []int64
	for _, edge := range b.Links {
		if strconv.FormatInt(edge.Source, 10) != id {
			continue
		}
		marker := nativeBody(t, edge.Context)
		if marker["kind"] != "process-transition" {
			continue
		}
		if marker["default"] == true {
			fallback = edge.Target
			continue
		}
		when := marker["when"].(map[string]any)
		got, present := attempt1Path(value, when["path"].(string))
		if present && reflect.DeepEqual(got, when["equals"]) {
			matched = append(matched, edge.Target)
		}
	}
	if len(matched) == 1 {
		return matched[0]
	}
	if len(matched) == 0 {
		return fallback
	}
	t.Fatal("ambiguous artifact predicates")
	return 0
}

func attempt1Path(value any, path string) (any, bool) {
	if path == "" {
		return value, true
	}
	for _, key := range strings.Split(path, ".") {
		object, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		value, ok = object[key]
		if !ok {
			return nil, false
		}
	}
	return value, true
}

func TestAttempt1ParticipationBooleanBranches(t *testing.T) {
	_, b := attempt1Bundles(t)
	tool, ok := b.Members[attempt1ChoiceTool]
	if !ok || tool.Type != "process-tool" {
		t.Fatal("boolean choose_participation tool is missing")
	}
	body := nativeBody(t, tool.Content)
	want := nativeBody(t, `{"builtin":"select","description":"Choose whether Gangolf should reply under the participation rules: true means REPLY; false means SILENCE.","name":"choose_participation","schema":{"additionalProperties":false,"properties":{"reply":{"type":"boolean"}},"required":["reply"],"type":"object"},"version":2}`)
	if !reflect.DeepEqual(body, want) {
		t.Fatal("participation carrier must be the exact public boolean selection contract")
	}
	for _, id := range []string{attempt1Participation, attempt1ParticipationRetry} {
		if !reflect.DeepEqual(attempt1References(t, b, id, "tool"), []int64{900419320003}) {
			t.Fatalf("%s must offer exactly the participation selection", id)
		}
		step := attempt1Step(t, b, id)
		if !reflect.DeepEqual(step["exports"], map[string]any{"policy": attempt1Binding("policy", "transport")}) {
			t.Fatalf("participation %s must preserve policy for the retry", id)
		}
		for _, tc := range []struct {
			reply bool
			want  int64
		}{{true, 153073}, {false, 153072}} {
			value := map[string]any{"kind": "tool", "toolId": float64(900419320003), "args": map[string]any{"reply": tc.reply}}
			if got := attempt1Next(t, b, id, value); got != tc.want {
				t.Fatalf("%s reply=%t target=%d want=%d", id, tc.reply, got, tc.want)
			}
		}
	}
	for _, plain := range []string{"REPLY", "SILENCE", "A nonprotocol explanation"} {
		value := map[string]any{"kind": "reply", "reply": plain}
		if attempt1Next(t, b, attempt1Participation, value) != 900419320004 || attempt1Next(t, b, attempt1ParticipationRetry, value) != 153074 {
			t.Fatal("accepted plain text must get one retry then the existing operational notice")
		}
	}
	if !reflect.DeepEqual(attempt1Step(t, b, "153072")["output"], map[string]any{"reply": "", "silent": true}) {
		t.Fatal("boolean false must remain intentional silence")
	}
}

func TestAttempt1AssessmentRetryProjection(t *testing.T) {
	_, b := attempt1Bundles(t)
	wantExports := map[string]any{"assessmentDecision": attempt1Binding("", "result"), "recalled": attempt1Binding("recalled", "transport")}
	for _, id := range []string{attempt1Assessment, attempt1AssessmentRetry} {
		if !reflect.DeepEqual(attempt1References(t, b, id, "tool"), []int64{151128}) {
			t.Fatalf("%s must offer exactly the unchanged assessment selection", id)
		}
		step := attempt1Step(t, b, id)
		if !reflect.DeepEqual(step["exports"], wantExports) {
			t.Fatalf("%s must carry the whole decision rather than bind absent plain-reply args", id)
		}
		if attempt1Next(t, b, id, map[string]any{"kind": "tool", "toolId": float64(151128), "args": map[string]any{"factsBrief": "Supported fact.", "nextMoveText": ""}}) != 153067 {
			t.Fatal("a valid selection with empty nextMoveText must continue")
		}
	}
	plain := map[string]any{"kind": "reply", "reply": `{"factsBrief":"textual JSON is not a native call","nextMoveText":""}`}
	if attempt1Next(t, b, attempt1Assessment, plain) != 900419320005 || attempt1Next(t, b, attempt1AssessmentRetry, plain) != 0 {
		t.Fatal("assessment plain text must retry once then retain a missing-transition failure")
	}
	exports := attempt1Step(t, b, "153067")["exports"].(map[string]any)
	wantAssessment := map[string]any{
		"factsBrief":    attempt1Binding("assessmentDecision.args.factsBrief", "transport"),
		"generatedMove": map[string]any{"move": map[string]any{"text": attempt1Binding("assessmentDecision.args.nextMoveText", "transport")}, "origin": "post_recall_assessor", "tentative": true},
	}
	if !reflect.DeepEqual(exports, map[string]any{"assessment": wantAssessment, "persona": attempt1Binding("value.content", "result")}) {
		t.Fatal("load_persona must defer the exact existing assessment projection and discard temporary data")
	}
	decision := map[string]any{"args": map[string]any{"factsBrief": "Supported fact.", "nextMoveText": ""}}
	transport := map[string]any{"assessmentDecision": decision}
	if got, exists := attempt1Path(transport, "assessmentDecision.args.nextMoveText"); !exists || got != "" {
		t.Fatal("empty nextMoveText was lost by the deferred projection")
	}
}

func TestAttempt1ExactPromptsAndPrivateMetadata(t *testing.T) {
	source, b := attempt1Bundles(t)
	const replacement = "Select the offered choose_participation tool exactly once with only reply, a boolean. Set reply to true for REPLY or false for SILENCE according to the participation rules above. This is an internal control decision, not a conversational reply or tool execution. Return no other text, free-text JSON, explanation or private reasoning. Do not add fields or wrap the selection in another object."
	const participationSuffix = "Output-format retry: the previous completion did not select the required native tool. Make exactly one native choose_participation selection now, with only the boolean reply field. Use true for REPLY or false for SILENCE under the same rules above. Plain text, textual JSON, explanations and additional fields are not valid substitutes. Return no other text."
	const assessmentSuffix = "Output-format retry: the previous completion did not select the required native tool. Make exactly one native assess_next_turn selection now, with only factsBrief and nextMoveText as strings, preserving every grounding and content limit above. The exact empty string remains valid for nextMoveText. Plain text, textual JSON, explanations and additional fields are not valid substitutes. Return no other text."
	prefix, _, found := strings.Cut(source.Members["151125"].Content, "Return a native reply whose entire text")
	if !found || b.Members["151125"].Content != prefix+replacement+"\n" {
		t.Fatal("participation policy changed beyond the exact output paragraph replacement")
	}
	if b.Members["900419320001"].Content != strings.TrimRight(b.Members["151125"].Content, "\n")+"\n\n"+participationSuffix+"\n" || b.Members["900419320002"].Content != strings.TrimRight(source.Members["152813"].Content, "\n")+"\n\n"+assessmentSuffix+"\n" {
		t.Fatal("retry prompt differs from the exact complete-template-plus-format-suffix contract")
	}
	for id, prompt := range map[string]int64{attempt1Participation: 151125, attempt1ParticipationRetry: 900419320001, attempt1Assessment: 152813, attempt1AssessmentRetry: 900419320002} {
		if !reflect.DeepEqual(attempt1References(t, b, id, "prompt"), []int64{prompt}) {
			t.Fatalf("unexpected prompt reference for %s", id)
		}
	}
	for _, name := range []string{"chat-robustness-attempt1-source.json", "chat-robustness-attempt1-candidate.json"} {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var artifact map[string]json.RawMessage
		if err := json.Unmarshal(raw, &artifact); err != nil {
			t.Fatal(err)
		}
		var external []map[string]any
		if err := json.Unmarshal(artifact["externalNodes"], &external); err != nil {
			t.Fatal(err)
		}
		if len(external) != 3 {
			t.Fatal("all three protected externals must remain metadata-only")
		}
		for _, row := range external {
			if _, present := row["content"]; present {
				t.Fatal("protected body in source artifact")
			}
			if row["bodyRead"] != false || row["contentOmitted"] != true {
				t.Fatal("private-body provenance changed")
			}
		}
	}
}

func TestAttempt1ConversionErrorsRemainFailures(t *testing.T) {
	_, b := attempt1Bundles(t)
	// These native errors happen before graph traversal; the artifact must not catch them.
	for id, member := range b.Members {
		if member.Type != "process-step" {
			continue
		}
		step := attempt1Step(t, b, id)
		if _, present := step["noAnswerRetry"]; present {
			t.Fatalf("unexpected hidden retry policy on %s", id)
		}
	}
	for _, edge := range b.Links {
		marker := nativeBody(t, edge.Context)
		when, ok := marker["when"].(map[string]any)
		if ok && strings.HasPrefix(when["path"].(string), "error") {
			t.Fatal("native schema/name/multiple-call/length errors must not be routed into retries")
		}
	}
	selection := nativeBody(t, b.Members["151128"].Content)
	wantSchema := nativeBody(t, `{"additionalProperties":false,"properties":{"factsBrief":{"type":"string"},"nextMoveText":{"type":"string"}},"required":["factsBrief","nextMoveText"],"type":"object"}`)
	if selection["name"] != "assess_next_turn" || selection["builtin"] != "select" || !reflect.DeepEqual(selection["schema"], wantSchema) {
		t.Fatal("assessment selection validation must remain unchanged, including empty strings")
	}
}

func TestAttempt1BudgetsAndPreservation(t *testing.T) {
	source, b := attempt1Bundles(t)
	if len(source.Roots) != 1 || len(b.Roots) != 1 || len(source.Members) != 17 || len(b.Members) != 22 || len(b.Links) != 27 {
		t.Fatal("expected chat-only candidate topology")
	}
	root := nativeBody(t, b.Roots[attempt1Root].Content)
	if root["maxJudgements"] != float64(6) {
		t.Fatal("candidate must cap actual native completions at six")
	}
	beforeRoot := nativeBody(t, source.Roots[attempt1Root].Content)
	for _, key := range []string{"version", "entry", "inputs", "outputs", "maxVisits", "maxDispatches", "exception"} {
		if !reflect.DeepEqual(root[key], beforeRoot[key]) {
			t.Fatalf("non-judgement root contract changed: %s", key)
		}
	}
	changed := map[string]bool{"151125": true, "153071": true, "153066": true, "153067": true}
	for id, original := range source.Members {
		if !changed[id] && original != b.Members[id] {
			t.Fatalf("unrelated source member changed: %s", id)
		}
	}
	for id, original := range map[string]string{attempt1ParticipationRetry: attempt1Participation, attempt1AssessmentRetry: attempt1Assessment} {
		retry, initial := attempt1Step(t, b, id), attempt1Step(t, b, original)
		for _, key := range []string{"context", "model", "thinking", "temperature", "frequencyPenalty", "input", "exports"} {
			if !reflect.DeepEqual(retry[key], initial[key]) {
				t.Fatalf("retry %s changed its original %s", id, key)
			}
		}
	}
	for _, id := range []string{attempt1Assessment, attempt1AssessmentRetry, "153068", "153073"} {
		step := attempt1Step(t, b, id)
		found := false
		for _, item := range step["context"].([]any) {
			context := item.(map[string]any)
			if context["key"] == "persona" && context["node"] == float64(148925) && context["required"] == true {
				found = true
			}
		}
		// Composition selects the already-read persona through transport.
		if id == "153068" {
			found = reflect.DeepEqual(step["context"], attempt1Step(t, source, id)["context"])
		}
		if !found || step["model"] != "qwen4:35b-a3b-q4_K_M" {
			t.Fatalf("required persona or q4 selection lost at %s", id)
		}
	}
	if !reflect.DeepEqual(b.ExternalNodes, source.ExternalNodes) {
		t.Fatal("protected external metadata changed")
	}
	for _, id := range []string{"148925", "149467", "149468", "153055"} {
		if _, present := b.Members[id]; present {
			t.Fatalf("private or thought body included: %s", id)
		}
	}
	state := map[int64]int{}
	var walk func(int64) int
	walk = func(id int64) int {
		if state[id] == 1 {
			t.Fatal("retry topology contains a cycle")
		}
		state[id] = 1
		step := attempt1Step(t, b, strconv.FormatInt(id, 10))
		maxChild := 0
		for _, edge := range b.Links {
			if edge.Source == id && nativeBody(t, edge.Context)["kind"] == "process-transition" {
				if n := walk(edge.Target); n > maxChild {
					maxChild = n
				}
			}
		}
		state[id] = 0
		if step["kind"] == "judgement" {
			return maxChild + 1
		}
		return maxChild
	}
	if got := walk(int64(root["entry"].(float64))); got != 6 {
		t.Fatalf("longest acyclic completion path=%d, want six", got)
	}
	memberIDs := map[int64]bool{}
	for _, item := range root["members"].([]any) {
		pin := item.(map[string]any)
		id := int64(pin["id"].(float64))
		if memberIDs[id] {
			t.Fatal("duplicate native member")
		}
		memberIDs[id] = true
		if member, ok := b.Members[strconv.FormatInt(id, 10)]; ok && pin["sha256"] != nativeHash(member.Content) {
			t.Fatalf("root member hash mismatch %d", id)
		}
	}
	var rows [][]any
	for _, edge := range b.Links {
		if !memberIDs[edge.Source] || !memberIDs[edge.Target] || edge.LinkType != "Unidirectional" {
			t.Fatal("edge escapes declared members or direction")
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
	raw, err := json.Marshal(rows)
	if err != nil || root["transitionsSha256"] != nativeHash(string(raw)) {
		t.Fatal("native transition digest mismatch")
	}
}
