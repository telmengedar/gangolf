package main

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

func guardRequest(fake *fakeProcessor, processID int64, live []int64) request {
	return request{BaseURL: fake.server.URL, ProcessID: processID, LiveProcessIDs: live, PersonaID: 92, TimeoutSeconds: 10, Turns: [][]line{{{Speaker: "Ada", Text: "one"}}}}
}

func executeRequest(t *testing.T, req request) (string, error) {
	t.Helper()
	input, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	err = execute(strings.NewReader(string(input)), &out)
	return out.String(), err
}

func assertRefusedBeforeNetwork(t *testing.T, fake *fakeProcessor, req request) {
	t.Helper()
	output, err := executeRequest(t, req)
	if err == nil || output != "" || len(fake.received()) != 0 {
		t.Fatalf("binding was not refused before the network: err=%v output=%q requests=%d", err, output, len(fake.received()))
	}
}

func TestWorkflowCheck_RefusesMissingLiveBinding(t *testing.T) {
	t.Parallel()
	for name, live := range map[string][]int64{
		"absent":       nil,
		"empty":        {},
		"zero":         {7001, 0},
		"negative":     {7001, -5},
		"duplicate":    {7001, 7002, 7001},
		"only invalid": {0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessor(t, nil)
			assertRefusedBeforeNetwork(t, fake, guardRequest(fake, 81, live))
		})
	}
}

func TestWorkflowCheck_RefusesDeclaredLiveProcess(t *testing.T) {
	t.Parallel()
	for _, target := range []int64{7001, 7002} {
		t.Run(strconv.FormatInt(target, 10), func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessor(t, nil)
			assertRefusedBeforeNetwork(t, fake, guardRequest(fake, target, []int64{7001, 7002}))
		})
	}
}

func TestWorkflowCheck_RefusesKnownLiveLineage(t *testing.T) {
	t.Parallel()
	for _, target := range []int64{148926, 150080, 150353, 150584, 151111, 152812, 153064, 153229, 153587, 149466, 152800, 153055, 157873} {
		t.Run(strconv.FormatInt(target, 10), func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessor(t, nil)
			assertRefusedBeforeNetwork(t, fake, guardRequest(fake, target, []int64{7001, 7002}))
		})
	}
}

func TestWorkflowCheck_BindingGuardIgnoresEnvironmentAndHost(t *testing.T) {
	fake := newFakeProcessor(t, nil)
	localhost := strings.Replace(fake.server.URL, "127.0.0.1", "localhost", 1)
	live := []int64{7001, 7002}
	for _, scenario := range []struct {
		name   string
		env    string
		target int64
		accept bool
	}{
		{"private target with the environment naming it", "81", 81, true},
		{"private target with the environment naming another process", "7001", 81, true},
		{"private target with the environment unset", "", 81, true},
		{"declared live target with the environment naming it", "7001", 7001, false},
		{"declared live target with the environment unset", "", 7001, false},
		{"floor target with the environment naming it", "153587", 153587, false},
		{"floor target with the environment unset", "", 153587, false},
	} {
		for host, base := range map[string]string{"loopback address": fake.server.URL, "localhost name": localhost} {
			t.Run(scenario.name+" via "+host, func(t *testing.T) {
				t.Setenv("PROCESSOR_URL", fake.server.URL)
				t.Setenv("PROCESSOR_PROCESS_ID", scenario.env)
				if scenario.env == "" {
					os.Unsetenv("PROCESSOR_PROCESS_ID")
					os.Unsetenv("PROCESSOR_URL")
				}
				before := len(fake.received())
				req := guardRequest(fake, scenario.target, live)
				req.BaseURL = base
				output, err := executeRequest(t, req)
				reached := len(fake.received()) - before
				if scenario.accept && (err != nil || !strings.Contains(output, `"completed":true`) || reached != 1) {
					t.Fatalf("private target refused or incomplete: err=%v requests=%d", err, reached)
				}
				if !scenario.accept && (err == nil || output != "" || reached != 0) {
					t.Fatalf("live target was not refused before the network: err=%v requests=%d", err, reached)
				}
			})
		}
	}
}

func TestWorkflowCheck_RecordsLiveBinding(t *testing.T) {
	t.Parallel()
	fake := newFakeProcessor(t, nil)
	output, err := executeRequest(t, guardRequest(fake, 81, []int64{7002, 7001}))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Completed      bool    `json:"completed"`
		LiveProcessIDs []int64 `json:"liveProcessIds"`
	}
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Completed || len(result.LiveProcessIDs) != 2 || result.LiveProcessIDs[0] != 7002 || result.LiveProcessIDs[1] != 7001 {
		t.Fatalf("run did not echo the declared live set: %+v", result)
	}
}
