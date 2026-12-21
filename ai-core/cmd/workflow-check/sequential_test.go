package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/core"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

type recordedRequest struct {
	Message       []window.Said `json:"message"`
	History       []window.Said `json:"history"`
	PreviousReply []string      `json:"previous_reply"`
}

func render(lines []window.Said) string {
	rows := make([]string, len(lines))
	for i, row := range lines {
		rows[i] = row.Speaker + ": " + row.Text
	}
	return strings.Join(rows, "\n")
}

type fakeProcessor struct {
	server   *httptest.Server
	mu       sync.Mutex
	requests []recordedRequest
}

func newFakeProcessor(t *testing.T, delay func(answer int) time.Duration) *fakeProcessor {
	t.Helper()
	return newFakeProcessorReplying(t, delay, func(answer int) string { return fmt.Sprintf("answer-%d", answer) })
}

func newFakeProcessorReplying(t *testing.T, delay func(answer int) time.Duration, reply func(answer int) string) *fakeProcessor {
	t.Helper()
	fake := &fakeProcessor{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Arguments recordedRequest `json:"arguments"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		fake.mu.Lock()
		fake.requests = append(fake.requests, body.Arguments)
		answer := len(fake.requests)
		fake.mu.Unlock()
		if delay != nil {
			select {
			case <-time.After(delay(answer)):
			case <-r.Context().Done():
				return
			}
		}
		io.WriteString(w, fmt.Sprintf(`{"process":{"id":81,"name":"private","hash":"%s"},"status":"completed","output":{"reply":%q,"silent":false}}`, strings.Repeat("a", 64), reply(answer)))
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeProcessor) received() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedRequest{}, f.requests...)
}

type replay struct {
	Completed bool   `json:"completed"`
	Calls     []call `json:"calls"`
	Posts     []post `json:"posts"`
}

func replayScript(t *testing.T, fake *fakeProcessor, history []line, turns [][]line) replay {
	t.Helper()
	return replayWithTimeout(t, fake, 10, history, turns)
}

func replayWithTimeout(t *testing.T, fake *fakeProcessor, seconds int, history []line, turns [][]line) replay {
	t.Helper()
	input, err := json.Marshal(request{BaseURL: fake.server.URL, ProcessID: 81, LiveProcessIDs: []int64{7001, 7002}, PersonaID: 92, TimeoutSeconds: seconds, History: history, Turns: turns})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := execute(strings.NewReader(string(input)), &out); err != nil {
		t.Fatal(err)
	}
	var result replay
	if err := json.Unmarshal([]byte(out.String()), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestWorkflowCheckSequential_FeedsEachReplyForward(t *testing.T) {
	t.Parallel()
	fake := newFakeProcessor(t, nil)
	result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "first"}}, {{Speaker: "Ada", Text: "second"}}, {{Speaker: "Ada", Text: "third"}}})
	requests := fake.received()
	if !result.Completed || len(requests) != 3 || len(result.Posts) != 3 {
		t.Fatalf("scenario did not run three turns: completed=%v requests=%d posts=%d", result.Completed, len(requests), len(result.Posts))
	}
	if len(requests[0].History) != 0 {
		t.Fatalf("first turn had history: %+v", requests[0].History)
	}
	if got := render(requests[1].History); got != "Ada: first" || !slices.Equal(requests[1].PreviousReply, []string{"answer-1"}) {
		t.Fatalf("second turn lost the fed-forward reply: history %q, previous reply %q", got, requests[1].PreviousReply)
	}
	if got := render(requests[2].History); got != "Ada: first\nAda: second" || !slices.Equal(requests[2].PreviousReply, []string{"answer-2"}) {
		t.Fatalf("third turn did not keep only the latest own reply: history %q, previous reply %q", got, requests[2].PreviousReply)
	}
}

func TestWorkflowCheckSequential_InRunLineBecomesContextOnly(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name        string
		inRun       bool
		wantMessage string
		wantHistory string
	}{
		{"line marked as arriving during the run", true, "Cara: second", "Ada: first\nBob: arrived mid-run"},
		{"same line unmarked arrives with its turn", false, "Bob: arrived mid-run\nCara: second", "Ada: first"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessor(t, nil)
			result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "first"}}, {{Speaker: "Bob", Text: "arrived mid-run", AtMs: 500, InRun: scenario.inRun}, {Speaker: "Cara", Text: "second", AtMs: 5000}}, {{Speaker: "Ada", Text: "third", AtMs: 9000}}})
			requests := fake.received()
			if !result.Completed || len(requests) != 3 {
				t.Fatalf("scenario did not run three turns: completed=%v requests=%d", result.Completed, len(requests))
			}
			if render(requests[1].Message) != scenario.wantMessage || render(requests[1].History) != scenario.wantHistory {
				t.Fatalf("second turn input:\nmessage %q\nhistory %q", render(requests[1].Message), render(requests[1].History))
			}
		})
	}
}

func TestWorkflowCheckSequential_RecordsRawAndDelivered(t *testing.T) {
	t.Parallel()
	replies := []string{"Plain answer.", "Six messages of this. Keep going.", "Six messages in a row.", "Seven messages in a row."}
	fake := newFakeProcessorReplying(t, nil, func(answer int) string { return replies[answer-1] })
	result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "one"}}, {{Speaker: "Ada", Text: "two"}}, {{Speaker: "Ada", Text: "three"}}})
	if !result.Completed || len(result.Calls) != 4 || len(result.Posts) != 2 {
		t.Fatalf("scenario did not run four calls and deliver two: completed=%v calls=%d posts=%d", result.Completed, len(result.Calls), len(result.Posts))
	}
	for i, want := range []struct{ raw, delivered, gate, reason, outcome string }{
		{"Plain answer.", "Plain answer.", "pass", "", "delivered"},
		{"Six messages of this. Keep going.", "Keep going.", "trimmed", "", "trimmed"},
		{"Six messages in a row.", "", "withheld", "", ""},
		{"Seven messages in a row.", "", "withheld", "chat-fact", "withheld"},
	} {
		got := result.Calls[i]
		if got.Result["reply"] != want.raw || got.Delivered != want.delivered || got.Gate != want.gate || got.Reason != want.reason || got.Outcome != want.outcome {
			t.Fatalf("call %d recorded raw=%v delivered=%q gate=%q reason=%q outcome=%q, want %+v", i, got.Result["reply"], got.Delivered, got.Gate, got.Reason, got.Outcome, want)
		}
	}
	if len(result.Calls[1].Chat.Current) != 1 || result.Calls[1].Chat.Current[0].Text != "two" || render(result.Calls[1].Chat.Transcript) != "Ada: one" || !slices.Equal(result.Calls[1].Chat.PreviousReply, []string{"Plain answer."}) {
		t.Fatalf("call did not record the projected input: %+v", result.Calls[1].Chat)
	}
}

func TestWorkflowCheckSequential_RecordsBothCallsOfARepeatReask(t *testing.T) {
	t.Parallel()
	replies := []string{"Same answer.", "Same answer.", "Different answer."}
	fake := newFakeProcessorReplying(t, nil, func(answer int) string { return replies[answer-1] })
	result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "one"}}, {{Speaker: "Ada", Text: "two"}}})
	if !result.Completed || len(result.Calls) != 3 || len(result.Posts) != 2 {
		t.Fatalf("scenario did not re-ask the repeat: completed=%v calls=%d posts=%d", result.Completed, len(result.Calls), len(result.Posts))
	}
	for i, want := range []struct {
		repeat          bool
		reason, outcome string
	}{{false, "", "delivered"}, {true, "", ""}, {false, "repeat", "delivered"}} {
		got := result.Calls[i]
		if got.Gate != "pass" || got.Repeat != want.repeat || got.Reason != want.reason || got.Outcome != want.outcome {
			t.Fatalf("call %d recorded gate=%q repeat=%v reason=%q outcome=%q, want %+v", i, got.Gate, got.Repeat, got.Reason, got.Outcome, want)
		}
	}
}

func TestWorkflowCheckSequential_LabelsEveryFallbackAsFallback(t *testing.T) {
	t.Parallel()
	for name, scenario := range map[string]struct {
		replies []string
		gate    string
	}{
		"retry repeats the prior reply again": {[]string{"Same answer.", "Same answer.", "Same answer."}, "pass"},
		"retry fails into the fallback":       {[]string{"Plain answer.", processor.SafeFallback, processor.SafeFallback}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessorReplying(t, nil, func(answer int) string { return scenario.replies[answer-1] })
			result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "one"}}, {{Speaker: "Ada", Text: "two"}}})
			if !result.Completed || len(result.Calls) != 3 || len(result.Posts) != 2 || result.Posts[1].Text != core.SafeFallback {
				t.Fatalf("scenario did not end in the fallback: completed=%v calls=%d posts=%+v", result.Completed, len(result.Calls), result.Posts)
			}
			if got := result.Calls[2]; got.Gate != scenario.gate || got.Delivered != core.SafeFallback || got.Outcome != "fallback" {
				t.Fatalf("final call recorded gate=%q delivered=%q outcome=%q, want the fallback label", got.Gate, got.Delivered, got.Outcome)
			}
		})
	}
}

func TestWorkflowCheckSequential_PreservesTurnGrouping(t *testing.T) {
	t.Parallel()
	fake := newFakeProcessor(t, nil)
	result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "alpha"}, {Speaker: "Bob", Text: "beta", AtMs: 1000}}, {{Speaker: "Cara", Text: "gamma", AtMs: 5000}}})
	requests := fake.received()
	if !result.Completed || len(requests) != 2 {
		t.Fatalf("scenario did not run two turns: completed=%v requests=%d", result.Completed, len(requests))
	}
	if render(requests[0].Message) != "Ada: alpha\nBob: beta" || render(requests[1].Message) != "Cara: gamma" {
		t.Fatalf("turn grouping changed: %q then %q", render(requests[0].Message), render(requests[1].Message))
	}
	if got := render(requests[1].History); got != "Ada: alpha\nBob: beta" {
		t.Fatalf("grouped turn did not stay attributed line by line in later history: %q", got)
	}
	if result.Calls[0].Turn != 1 || result.Calls[1].Turn != 2 {
		t.Fatalf("calls not attributed to their turns: %d, %d", result.Calls[0].Turn, result.Calls[1].Turn)
	}
}

func TestWorkflowCheckSequential_VirtualClockEvictsByAge(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name        string
		gapMs       int64
		wantHistory int
	}{{"gap within window age keeps the earlier exchange", 60 * 1000, 1}, {"gap beyond window age clears the earlier exchange", 8 * 60 * 1000, 0}, {"line aged exactly the window age after settling is kept", 7*60*1000 - 2000, 1}, {"line one second past the window age after settling is cleared", 7*60*1000 - 1000, 0}} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessor(t, nil)
			started := time.Now()
			result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "before the gap"}}, {{Speaker: "Ada", Text: "after the gap", AtMs: scenario.gapMs}}})
			requests := fake.received()
			if !result.Completed || len(requests) != 2 || len(requests[0].History) != 0 {
				t.Fatalf("scenario did not run two turns: completed=%v requests=%d", result.Completed, len(requests))
			}
			if len(requests[1].History) != scenario.wantHistory {
				t.Fatalf("history after a %d ms gap has %d lines, want %d", scenario.gapMs, len(requests[1].History), scenario.wantHistory)
			}
			if time.Since(started) > 5*time.Second {
				t.Fatal("virtual clock waited in real time")
			}
		})
	}
}

func TestWorkflowCheckSequential_VirtualClockNeverMovesBackward(t *testing.T) {
	t.Parallel()
	fake := newFakeProcessor(t, nil)
	nearWindowEdge := int64(7*60*1000 - 3000)
	result := replayScript(t, fake, []line{{Speaker: "Mara", Text: "seeded"}}, [][]line{{{Speaker: "Ada", Text: "first", AtMs: nearWindowEdge}}, {{Speaker: "Ada", Text: "second", AtMs: nearWindowEdge + 1000}}})
	requests := fake.received()
	if !result.Completed || len(requests) != 2 || len(requests[0].History) != 1 {
		t.Fatalf("seed line did not survive the first turn: completed=%v requests=%d", result.Completed, len(requests))
	}
	if got := render(requests[1].History); got != "Ada: first" {
		t.Fatalf("second turn landing inside the previous settle moved the clock back and kept the aged seed: %q", got)
	}
}

func TestWorkflowCheckSequential_PostsOnlyToSink(t *testing.T) {
	t.Run("replies are delivered to the private sink only", func(t *testing.T) {
		t.Parallel()
		fake := newFakeProcessor(t, nil)
		result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "one"}}, {{Speaker: "Ada", Text: "two"}}})
		if !result.Completed || len(fake.received()) != 2 || len(result.Posts) != 2 {
			t.Fatalf("scenario did not deliver two replies: completed=%v posts=%d", result.Completed, len(result.Posts))
		}
		for i, delivered := range result.Posts {
			if delivered.Service != "private" || delivered.Channel != "workflow-check" || delivered.Text != fmt.Sprintf("answer-%d", i+1) || delivered.Turn != i+1 {
				t.Fatalf("post %d left the private sink or lost its turn: %+v", i, delivered)
			}
		}
	})
}

func TestExecute_SequentialCalls_RecordElapsedTimePerCall(t *testing.T) {
	t.Parallel()
	fake := newFakeProcessor(t, func(int) time.Duration { return 40 * time.Millisecond })
	result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "one"}}, {{Speaker: "Ada", Text: "two"}}})
	if !result.Completed || len(result.Calls) != 2 {
		t.Fatalf("scenario did not run two calls: completed=%v calls=%d", result.Completed, len(result.Calls))
	}
	for i, recorded := range result.Calls {
		if recorded.ElapsedMs < 40 || recorded.ElapsedMs > 5000 {
			t.Fatalf("call %d elapsed %d ms, want at least the 40 ms the processor took", i, recorded.ElapsedMs)
		}
	}
}

func TestExecute_SeedHistoryAndTurns_ReachFirstTurnAsAttributedHistory(t *testing.T) {
	t.Parallel()
	fake := newFakeProcessor(t, nil)
	result := replayScript(t, fake, []line{{Speaker: "Mara", Text: "seeded", AtMs: 0}}, [][]line{{{Speaker: "Ada", Text: "live", AtMs: 1000}}})
	requests := fake.received()
	if !result.Completed || len(requests) != 1 || render(requests[0].History) != "Mara: seeded" || render(requests[0].Message) != "Ada: live" {
		t.Fatalf("seed line did not precede the first turn as history: completed=%v requests=%+v", result.Completed, requests)
	}
}

func TestExecute_InvalidSequentialScript_RejectsBeforeNetwork(t *testing.T) {
	t.Parallel()
	turn := `[{"speaker":"Ada","text":"x"}]`
	many := strings.TrimSuffix(strings.Repeat(turn+",", maxTurns+1), ",")
	eleven := "[" + strings.TrimSuffix(strings.Repeat(`{"speaker":"Ada","text":"x"},`, 11), ",") + "]"
	head := `{"baseURL":"http://127.0.0.1:1","processId":81,"liveProcessIds":[7001],"personaId":92,"timeoutSeconds":1,`
	for name, raw := range map[string]string{
		"messages and turns together":   head + `"messages":` + turn + `,"turns":[` + turn + `]}`,
		"too many turns":                head + `"turns":[` + many + `]}`,
		"turn over the pending cap":     head + `"turns":[` + eleven + `]}`,
		"empty turn":                    head + `"turns":[[]]}`,
		"offset moving backwards":       head + `"turns":[[{"speaker":"Ada","text":"x","atMs":5}],[{"speaker":"Ada","text":"y","atMs":4}]]}`,
		"negative offset":               head + `"turns":[[{"speaker":"Ada","text":"x","atMs":-1}]]}`,
		"own line as trigger":           head + `"turns":[[{"speaker":"Gangolf","text":"x","own":true}]]}`,
		"in-run line in the first turn": head + `"turns":[[{"speaker":"Ada","text":"x","inRun":true},{"speaker":"Ada","text":"y"}]]}`,
		"turn of in-run lines only":     head + `"turns":[[{"speaker":"Ada","text":"x"}],[{"speaker":"Ada","text":"y","inRun":true}]]}`,
		"in-run line in the seed":       head + `"history":[{"speaker":"Ada","text":"x","inRun":true}],"turns":[[{"speaker":"Ada","text":"y"}]]}`,
	} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			if err := execute(strings.NewReader(raw), &out); err == nil || out.Len() != 0 {
				t.Fatal("invalid sequential script accepted")
			}
		})
	}
}

func TestExecute_SequentialScriptAtEveryBound_CompletesEveryTurn(t *testing.T) {
	t.Parallel()
	fake := newFakeProcessor(t, nil)
	seed := make([]line, window.MaxLines)
	for i := range seed {
		seed[i] = line{Speaker: "Mara", Text: fmt.Sprintf("seed %d", i)}
	}
	turns := make([][]line, maxTurns)
	for i := range turns {
		turns[i] = make([]line, window.PendingCap)
		for j := range turns[i] {
			turns[i][j] = line{Speaker: "Ada", Text: fmt.Sprintf("turn %d line %d", i, j), AtMs: int64(i) * 1000}
		}
	}
	result := replayScript(t, fake, seed, turns)
	requests := fake.received()
	if !result.Completed || len(requests) != maxTurns || len(result.Posts) != maxTurns {
		t.Fatalf("bounded script did not complete: completed=%v requests=%d posts=%d", result.Completed, len(requests), len(result.Posts))
	}
	for i, got := range requests {
		if len(got.Message) != window.PendingCap || got.Message[0].Text != fmt.Sprintf("turn %d line 0", i) {
			t.Fatalf("turn %d lost lines: %q", i+1, render(got.Message))
		}
	}
}

func TestExecute_SequentialTimeout_AppliesToEachTurnNotToTheScript(t *testing.T) {
	t.Parallel()
	fake := newFakeProcessor(t, func(int) time.Duration { return 600 * time.Millisecond })
	result := replayWithTimeout(t, fake, 1, nil, [][]line{{{Speaker: "Ada", Text: "one"}}, {{Speaker: "Ada", Text: "two"}}, {{Speaker: "Ada", Text: "three"}}})
	if !result.Completed || len(fake.received()) != 3 {
		t.Fatalf("three 600 ms turns did not fit a one second per-turn budget: completed=%v requests=%d", result.Completed, len(fake.received()))
	}
}

func TestExecute_SequentialTimeout_HungTurnEndsReplayIncomplete(t *testing.T) {
	t.Parallel()
	fake := newFakeProcessor(t, func(answer int) time.Duration {
		if answer == 2 {
			return time.Minute
		}
		return 0
	})
	result := replayWithTimeout(t, fake, 1, nil, [][]line{{{Speaker: "Ada", Text: "one"}}, {{Speaker: "Ada", Text: "two"}}, {{Speaker: "Ada", Text: "three"}}})
	if result.Completed || len(fake.received()) != 2 || len(result.Posts) != 1 {
		t.Fatalf("hung second turn did not end the replay: completed=%v requests=%d posts=%d", result.Completed, len(fake.received()), len(result.Posts))
	}
}

func TestExecute_SyntheticScripts_ReplayEveryTurnWithTheOwnReplyApart(t *testing.T) {
	t.Parallel()
	for name, turns := range map[string]int{"F1": 4, "F2": 4, "F3": 3, "F4": 13} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile("testdata/script-" + name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var script request
			if err := json.Unmarshal(raw, &script); err != nil {
				t.Fatal(err)
			}
			fake := newFakeProcessor(t, nil)
			result := replayScript(t, fake, script.History, script.Turns)
			requests := fake.received()
			if !result.Completed || len(requests) != turns || len(script.Turns) != turns {
				t.Fatalf("script did not replay its %d turns: completed=%v requests=%d", turns, result.Completed, len(requests))
			}
			for i, got := range requests {
				if i > 0 && !slices.Equal(got.PreviousReply, []string{fmt.Sprintf("answer-%d", i)}) {
					t.Fatalf("turn %d previous reply = %q, want the previous answer", i+1, got.PreviousReply)
				}
				for _, entry := range slices.Concat(got.Message, got.History) {
					if entry.Speaker == "Gangolf" || entry.Own {
						t.Fatalf("turn %d carries an own entry in its lines: %+v", i+1, entry)
					}
				}
			}
		})
	}
}

func TestExecute_SeededOwnReply_ReachesFirstTurnAsPreviousReply(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/script-F3.json")
	if err != nil {
		t.Fatal(err)
	}
	var script request
	if err := json.Unmarshal(raw, &script); err != nil {
		t.Fatal(err)
	}
	var seededOwn []string
	for _, seeded := range script.History {
		if seeded.Own {
			seededOwn = append(seededOwn, seeded.Text)
		}
	}
	fake := newFakeProcessor(t, nil)
	replayScript(t, fake, script.History, script.Turns)
	first := fake.received()[0]
	if len(seededOwn) != 2 || !slices.Equal(first.PreviousReply, seededOwn[1:]) || len(first.History) != 2 || render(first.History[:1]) != "Kestrel: the soup recipe you gave me last week never worked for anyone here" {
		t.Fatalf("seeded own replies = %d, first request previous reply = %q, history = %q", len(seededOwn), first.PreviousReply, render(first.History))
	}
}
