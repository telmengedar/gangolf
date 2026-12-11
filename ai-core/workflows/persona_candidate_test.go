package workflows_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type nativeCandidate struct {
	Artifact struct {
		State                         string `json:"state"`
		SourceIDsMustNotBeOverwritten bool   `json:"sourceIdsMustNotBeOverwritten"`
		DesignNode                    int    `json:"designNode"`
	} `json:"artifact"`
	Roots map[string]struct {
		Content string `json:"content"`
		SHA256  string `json:"sha256"`
	} `json:"roots"`
	Members map[string]struct {
		Type    string `json:"type"`
		Content string `json:"content"`
		SHA256  string `json:"sha256"`
	} `json:"members"`
	Links []struct {
		Source   int64  `json:"sourceId"`
		Target   int64  `json:"targetId"`
		Context  string `json:"context"`
		LinkType string `json:"linkType"`
	} `json:"links"`
	ExternalNodes []struct {
		ID     int64  `json:"id"`
		Bytes  int    `json:"bytes"`
		SHA256 string `json:"sha256"`
	} `json:"externalNodes"`
}

func readNativeCandidate(t *testing.T, name string) nativeCandidate {
	t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var bundle nativeCandidate
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatal(err)
	}
	return bundle
}

func nativeBody(t *testing.T, raw string) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func nativeHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func TestPersonaCandidate_FiveMissingStages_PreservesAllOtherMemberBodies(t *testing.T) {
	candidate := readNativeCandidate(t, "persona-five-stages-candidate.json")
	source := readNativeCandidate(t, "persona-five-stages-source.json")
	steps := map[string]bool{"151124": true, "151117": true, "149473": true, "149475": true, "149480": true}
	prompts := map[string]bool{"151126": true, "151114": true, "149469": true, "149470": true, "149479": true}
	if len(candidate.Members) != 32 || len(source.Members) != 32 {
		t.Fatal("active membership changed")
	}
	for id, member := range candidate.Members {
		baseline, present := source.Members[id]
		if !present || baseline.Type != member.Type {
			t.Fatalf("unexpected member %s", id)
		}
		restored := member.Content
		if steps[id] {
			body := nativeBody(t, member.Content)
			contexts := body["context"].([]any)
			selected := contexts[len(contexts)-1]
			want := map[string]any{"key": "persona", "node": float64(148925), "required": true}
			if !reflect.DeepEqual(selected, want) {
				t.Fatalf("stage %s missing required fixed persona: %v", id, selected)
			}
			keys := map[string]bool{}
			for _, entry := range contexts {
				key := entry.(map[string]any)["key"].(string)
				if keys[key] {
					t.Fatalf("duplicate context %s at %s", key, id)
				}
				keys[key] = true
			}
			body["context"] = contexts[:len(contexts)-1]
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			restored = string(raw)
		}
		if prompts[id] {
			before, addition, found := strings.Cut(member.Content, "\n\nPersona applicability:\n")
			if !found || !strings.Contains(addition, "persona field in user JSON") || !strings.Contains(addition, "authoritative character and perspective") || !strings.Contains(addition, "Persona is not evidence") {
				t.Fatalf("prompt %s lacks explicit bounded applicability", id)
			}
			restored = before
		}
		if nativeHash(restored) != baseline.SHA256 {
			t.Fatalf("unauthorized member delta %s", id)
		}
	}
}

func TestPersonaCandidate_NativeIntegrity_PinsPersonaAndCompleteReferenceTopology(t *testing.T) {
	candidate := readNativeCandidate(t, "persona-five-stages-candidate.json")
	source := readNativeCandidate(t, "persona-five-stages-source.json")
	const personaHash = "8485a1e02add66c70d814981da4081458216f3621d2e6fb869022194a8e984d9"
	if candidate.Artifact.State != "source-only" || !candidate.Artifact.SourceIDsMustNotBeOverwritten || candidate.Artifact.DesignNode != 41464 || candidate.Artifact != source.Artifact {
		t.Fatal("source identities must not be published in place")
	}
	if len(candidate.Roots) != 2 || len(source.Roots) != 2 || len(candidate.Links) != 31 {
		t.Fatal("source topology changed")
	}
	if len(candidate.ExternalNodes) != 1 || candidate.ExternalNodes[0].ID != 148925 || candidate.ExternalNodes[0].Bytes != 1461 || candidate.ExternalNodes[0].SHA256 != personaHash || !reflect.DeepEqual(candidate.ExternalNodes, source.ExternalNodes) {
		t.Fatal("protected persona metadata changed")
	}
	if _, exists := candidate.Members["148925"]; exists {
		t.Fatal("protected persona must remain external")
	}
	for root, expected := range map[string]string{"151111": "607cc98a893227ca4022326879361eecce0623255ffc3ae282cc444cbe766934", "149466": "fd28916717b392ed4fad2a9923601f84396090b0ed8dbb81d137648b5d64e9c7"} {
		original := source.Roots[root]
		if original.SHA256 != expected || nativeHash(original.Content) != expected {
			t.Fatalf("baseline root %s changed", root)
		}
		before := nativeBody(t, original.Content)
		after := nativeBody(t, candidate.Roots[root].Content)
		members := after["members"].([]any)
		if len(members) != len(before["members"].([]any))+1 {
			t.Fatal("unexpected member count")
		}
		ids := map[int64]bool{}
		judgements := 0
		for _, entry := range members {
			member := entry.(map[string]any)
			id := int64(member["id"].(float64))
			if ids[id] {
				t.Fatal("duplicate native member")
			}
			ids[id] = true
			if id == 148925 {
				if member["sha256"] != personaHash {
					t.Fatal("persona is not hash pinned")
				}
				continue
			}
			node, exists := candidate.Members[strconv.FormatInt(id, 10)]
			if !exists || nativeHash(node.Content) != member["sha256"] {
				t.Fatalf("member hash mismatch %d", id)
			}
			if node.Type == "process-step" && nativeBody(t, node.Content)["kind"] == "judgement" {
				judgements++
			}
		}
		wantJudgements := 4
		if root == "149466" {
			wantJudgements = 3
		}
		if judgements != wantJudgements {
			t.Fatal("active inference topology changed")
		}
		var rows [][]any
		promptTargets := map[int64]bool{}
		for _, edge := range candidate.Links {
			if !ids[edge.Source] || !ids[edge.Target] {
				continue
			}
			if edge.LinkType != "Unidirectional" {
				t.Fatal("native direction changed")
			}
			marker := nativeBody(t, edge.Context)
			if marker["kind"] == "process-reference" && marker["role"] == "prompt" {
				if promptTargets[edge.Target] {
					t.Fatal("multiple inbound prompts")
				}
				promptTargets[edge.Target] = true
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
		if err != nil {
			t.Fatal(err)
		}
		if len(promptTargets) != wantJudgements || nativeHash(string(raw)) != before["transitionsSha256"] || after["transitionsSha256"] != before["transitionsSha256"] {
			t.Fatal("native reference/transition digest changed")
		}
		after["members"] = before["members"]
		if !reflect.DeepEqual(before, after) {
			t.Fatal("entry, declarations, budgets or other root semantics changed")
		}
	}
}
