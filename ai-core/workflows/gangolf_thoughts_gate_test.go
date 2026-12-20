package workflows_test

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"testing"
)

const thoughtGateCandidate = "gangolf-thoughts-gate-candidate.json"
const thoughtGateSource = "gangolf-thoughts-gate-source.json"

func gateStep(t *testing.T, b nativeCandidate, key string) (int64, map[string]any) {
	t.Helper()
	for id, member := range b.Members {
		if member.Type != "process-step" {
			continue
		}
		body := nativeBody(t, member.Content)
		if body["key"] == key {
			parsed, err := strconv.ParseInt(id, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return parsed, body
		}
	}
	t.Fatalf("missing step %s", key)
	return 0, nil
}

func gateTransitions(t *testing.T, b nativeCandidate, source int64) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, edge := range b.Links {
		marker := nativeBody(t, edge.Context)
		if edge.Source != source || marker["kind"] != "process-transition" {
			continue
		}
		label := "default"
		if name, ok := marker["name"].(string); ok {
			label = "name:" + name
		} else if when, ok := marker["when"].(map[string]any); ok {
			label = "when:" + when["path"].(string) + "=" + when["equals"].(string)
		}
		if _, duplicate := out[label]; duplicate {
			t.Fatalf("duplicate %s edge", label)
		}
		out[label] = edge.Target
	}
	return out
}

func TestThoughtGate_CheckInsightIncomingRoute_RunsOnlyThroughScreenCandidate(t *testing.T) {
	b := readNativeCandidate(t, thoughtGateCandidate)
	create, _ := gateStep(t, b, "create_insight")
	screen, _ := gateStep(t, b, "screen_candidate")
	check, _ := gateStep(t, b, "check_insight")
	if !reflect.DeepEqual(gateTransitions(t, b, create), map[string]int64{"when:reply=SKIP": mustStep(t, b, "return_abstained"), "default": screen}) {
		t.Fatal("create_insight must leave only through the skip exit or the gate")
	}
	var into []int64
	for _, edge := range b.Links {
		if edge.Target == check && nativeBody(t, edge.Context)["kind"] == "process-transition" {
			into = append(into, edge.Source)
		}
	}
	if !reflect.DeepEqual(into, []int64{screen}) {
		t.Fatalf("check_insight is reachable from %v", into)
	}
}

func mustStep(t *testing.T, b nativeCandidate, key string) int64 {
	t.Helper()
	id, _ := gateStep(t, b, key)
	return id
}

func TestThoughtGate_ScreenCandidate_IsACodeStepWithExactlyPassAndRejectEdges(t *testing.T) {
	b := readNativeCandidate(t, thoughtGateCandidate)
	screen, body := gateStep(t, b, "screen_candidate")
	if body["kind"] != "code" {
		t.Fatal("gate must be a code step")
	}
	want := map[string]int64{"name:pass": mustStep(t, b, "check_insight"), "name:reject": mustStep(t, b, "return_screened")}
	if !reflect.DeepEqual(gateTransitions(t, b, screen), want) {
		t.Fatal("gate must expose exactly the named pass and reject edges")
	}
	if !reflect.DeepEqual(body["input"], map[string]any{"candidate": attempt1Binding("candidate", "transport")}) {
		t.Fatal("gate must read only the candidate")
	}
	if !reflect.DeepEqual(body["exports"], map[string]any{"candidate": attempt1Binding("candidate", "local"), "existingThoughts": attempt1Binding("existingThoughts", "transport")}) {
		t.Fatal("gate must export the screened candidate and pass the recalled thoughts through")
	}
	code := attempt1References(t, b, strconv.FormatInt(screen, 10), "code")
	if len(code) != 1 || b.Members[strconv.FormatInt(code[0], 10)].Type != "process-step-code" {
		t.Fatal("gate must reference exactly one code member")
	}
}

func TestThoughtGate_ReturnScreened_OutputEqualsReturnAbstained(t *testing.T) {
	b := readNativeCandidate(t, thoughtGateCandidate)
	_, screened := gateStep(t, b, "return_screened")
	_, abstained := gateStep(t, b, "return_abstained")
	if screened["kind"] != "return" || !reflect.DeepEqual(screened["output"], abstained["output"]) {
		t.Fatal("a screened candidate must end with the abstained output")
	}
}

func readsTransportCandidate(body map[string]any) bool {
	want := attempt1Binding("candidate", "transport")
	if input, ok := body["input"].(map[string]any); ok {
		for _, value := range input {
			if reflect.DeepEqual(value, want) {
				return true
			}
		}
	}
	context, _ := body["context"].([]any)
	for _, item := range context {
		if reflect.DeepEqual(item.(map[string]any)["value"], want) {
			return true
		}
	}
	return false
}

func TestThoughtGate_StoredText_EqualsWhatCheckInsightJudged(t *testing.T) {
	b := readNativeCandidate(t, thoughtGateCandidate)
	writer := ""
	seen := map[string]string{}
	for _, key := range []string{"create_insight", "screen_candidate", "check_insight", "persist_insight"} {
		_, body := gateStep(t, b, key)
		if readsTransportCandidate(body) {
			seen[key] = writer
		}
		if export, ok := body["exports"].(map[string]any)["candidate"].(map[string]any); ok && export["source"] != "transport" {
			writer = key
		}
	}
	if !reflect.DeepEqual(seen, map[string]string{"screen_candidate": "create_insight", "check_insight": "screen_candidate", "persist_insight": "screen_candidate"}) {
		t.Fatalf("candidate readers and the step that wrote what they read: %v", seen)
	}
}

func TestThoughtGate_BorrowedMembersAndOwnedSteps_EqualTheLiveSnapshot(t *testing.T) {
	source := readNativeCandidate(t, thoughtGateSource)
	b := readNativeCandidate(t, thoughtGateCandidate)
	steps := map[string]string{}
	for _, member := range source.Members {
		if member.Type == "process-step" {
			steps[nativeBody(t, member.Content)["key"].(string)] = member.Content
		}
	}
	checked := 0
	for id, member := range b.Members {
		if original, ok := source.Members[id]; ok {
			if member != original {
				t.Fatalf("borrowed member %s changed", id)
			}
			continue
		}
		if member.Type != "process-step" {
			continue
		}
		if content, ok := steps[nativeBody(t, member.Content)["key"].(string)]; ok {
			checked++
			if member.Content != content {
				t.Fatalf("snapshot step %s changed", id)
			}
		}
	}
	if checked != 8 {
		t.Fatalf("compared %d snapshot steps", checked)
	}
	old := nativeBody(t, source.Roots["153055"].Content)
	root := nativeBody(t, b.Roots["900442140001"].Content)
	pins := func(definition map[string]any) map[float64]any {
		out := map[float64]any{}
		for _, value := range definition["members"].([]any) {
			member := value.(map[string]any)
			if row, known := source.Members[strconv.FormatInt(int64(member["id"].(float64)), 10)]; !known && member["id"].(float64) < 900000000000 || known && row.Type != "process-step" {
				out[member["id"].(float64)] = member["sha256"]
			}
		}
		return out
	}
	if !reflect.DeepEqual(pins(root), pins(old)) || !reflect.DeepEqual(root["inputs"], old["inputs"]) || !reflect.DeepEqual(root["outputs"], old["outputs"]) {
		t.Fatal("templates, tools, persona pins or the caller contract changed")
	}
}

func TestThoughtGate_RootPins_CloseTheMembersAndNativeEdgeDigest(t *testing.T) {
	b := readNativeCandidate(t, thoughtGateCandidate)
	root := nativeBody(t, b.Roots["900442140001"].Content)
	ids := map[int64]bool{}
	for _, value := range root["members"].([]any) {
		member := value.(map[string]any)
		id := int64(member["id"].(float64))
		ids[id] = true
		if row, ok := b.Members[strconv.FormatInt(id, 10)]; ok && (row.SHA256 != member["sha256"] || nativeHash(row.Content) != member["sha256"]) {
			t.Fatalf("member %d hash mismatch", id)
		}
	}
	if len(ids) != 19 || len(b.Members) != 16 || len(b.Links) != 17 {
		t.Fatal("unexpected member or edge count")
	}
	var rows [][]any
	for _, edge := range b.Links {
		if !ids[edge.Source] || !ids[edge.Target] {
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
