package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func userTemplate(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../workflows/chat-plain-text-candidate.json")
	if err != nil {
		t.Fatal(err)
	}
	var candidate struct {
		Members map[string]struct {
			Content string `json:"content"`
		} `json:"members"`
	}
	if err := json.Unmarshal(raw, &candidate); err != nil {
		t.Fatal(err)
	}
	return candidate.Members["900551500006"].Content
}

func TestRenderChat_MatchesArmBGenerator(t *testing.T) {
	t.Parallel()
	template := userTemplate(t)
	for name, turns := range map[string]int{"F1": 4, "F2": 4, "F3": 3, "F4": 13} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile("testdata/script-" + name + ".user.json")
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			if err := json.Unmarshal(raw, &want); err != nil {
				t.Fatal(err)
			}
			script := readScript(t, name)
			fake := newFakeProcessor(t, nil)
			result := replayScript(t, fake, script.History, script.Turns)
			requests := fake.received()
			if !result.Completed || len(requests) != turns || len(want) != turns {
				t.Fatalf("script did not replay its %d turns: completed=%v requests=%d goldens=%d", turns, result.Completed, len(requests), len(want))
			}
			for i, got := range requests {
				message := strings.NewReplacer("{{context.transcript}}", got.Transcript, "{{context.addressees}}", got.Addressees).Replace(template)
				if message != want[i] {
					t.Errorf("turn %d differs:\nharness: %q\ngolden:  %q", i+1, message, want[i])
				}
			}
		})
	}
}
