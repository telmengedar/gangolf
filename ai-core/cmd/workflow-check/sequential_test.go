package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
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
	Transcript string `json:"transcript"`
	Addressees string `json:"addressees"`
}

func (r recordedRequest) earlier() []string {
	var rows []string
	for _, row := range strings.Split(r.Transcript, "\n") {
		if !strings.HasPrefix(row, ">>> ") {
			rows = append(rows, row)
		}
	}
	return rows
}

func (r recordedRequest) pending() []string {
	var rows []string
	for _, row := range strings.Split(r.Transcript, "\n") {
		if strings.HasPrefix(row, ">>> ") {
			rows = append(rows, row)
		}
	}
	return rows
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
	input, err := json.Marshal(request{BaseURL: fake.server.URL, ProcessID: 81, LiveProcessIDs: []int64{7001, 7002}, TimeoutSeconds: seconds, History: history, Turns: turns})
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
	result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "first"}}, {{Speaker: "Ada", Text: "second", AtMs: 10000}}, {{Speaker: "Ada", Text: "third", AtMs: 20000}}})
	requests := fake.received()
	if !result.Completed || len(requests) != 3 || len(result.Posts) != 3 {
		t.Fatalf("scenario did not run three turns: completed=%v requests=%d posts=%d", result.Completed, len(requests), len(result.Posts))
	}
	for i, want := range []string{
		">>> Ada: first",
		"Ada: first\nGangolf (you): answer-1\n>>> Ada: second",
		"Ada: first\nGangolf (you): answer-1\nAda: second\nGangolf (you): answer-2\n>>> Ada: third",
	} {
		if requests[i].Transcript != want || requests[i].Addressees != "Ada" {
			t.Fatalf("turn %d transcript = %q, addressees = %q, want %q", i+1, requests[i].Transcript, requests[i].Addressees, want)
		}
	}
}

func TestWorkflowCheckSequential_InRunLineBecomesContextOnly(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name           string
		inRun          bool
		wantTranscript string
		wantAddressees string
	}{
		{"line marked as arriving during the run", true, "Ada: first\nBob: arrived mid-run\nGangolf (you): answer-1\n>>> Cara: second", "Cara"},
		{"same line unmarked arrives with its turn", false, "Ada: first\nGangolf (you): answer-1\n>>> Bob: arrived mid-run\n>>> Cara: second", "Bob and Cara"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessor(t, nil)
			result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "first"}}, {{Speaker: "Bob", Text: "arrived mid-run", AtMs: 500, InRun: scenario.inRun}, {Speaker: "Cara", Text: "second", AtMs: 5000}}, {{Speaker: "Ada", Text: "third", AtMs: 9000}}})
			requests := fake.received()
			if !result.Completed || len(requests) != 3 {
				t.Fatalf("scenario did not run three turns: completed=%v requests=%d", result.Completed, len(requests))
			}
			if requests[1].Transcript != scenario.wantTranscript || requests[1].Addressees != scenario.wantAddressees {
				t.Fatalf("second turn input:\ntranscript %q\naddressees %q", requests[1].Transcript, requests[1].Addressees)
			}
		})
	}
}

func TestWorkflowCheckSequential_InRunLineBeyondSettleStandsBeforeTheReply(t *testing.T) {
	t.Parallel()
	fake := newFakeProcessor(t, nil)
	result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "first"}}, {{Speaker: "Bob", Text: "arrived mid-run", AtMs: 5900, InRun: true}, {Speaker: "Cara", Text: "second", AtMs: 9000}}, {{Speaker: "Ada", Text: "third", AtMs: 20000}}})
	requests := fake.received()
	if !result.Completed || len(requests) != 3 || !strings.Contains(requests[1].Transcript, "Bob: arrived mid-run") {
		t.Fatalf("scenario did not run three turns with the in-run line: completed=%v requests=%+v", result.Completed, requests)
	}
	want := []string{
		"Ada: first\nBob: arrived mid-run\nGangolf (you): answer-1\n>>> Cara: second",
		"Ada: first\nBob: arrived mid-run\nGangolf (you): answer-1\nCara: second\nGangolf (you): answer-2\n>>> Ada: third",
	}
	if requests[1].Transcript != want[0] || requests[2].Transcript != want[1] {
		t.Fatalf("transcripts:\n%q\n%q\nwant:\n%q\n%q", requests[1].Transcript, requests[2].Transcript, want[0], want[1])
	}
}

func TestWorkflowCheckSequential_ReplyStandsAfterTheLatestInRunLineOfTheFollowingTurn(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name  string
		turns [][]line
		want  []string
	}{
		{
			"two in-run lines with the second past Settle",
			[][]line{{{Speaker: "Ada", Text: "first"}}, {{Speaker: "Bob", Text: "mid one", AtMs: 3000, InRun: true}, {Speaker: "Bea", Text: "mid two", AtMs: 6000, InRun: true}, {Speaker: "Cara", Text: "second", AtMs: 9000}}, {{Speaker: "Ada", Text: "third", AtMs: 20000}}},
			[]string{
				">>> Ada: first",
				"Ada: first\nBob: mid one\nBea: mid two\nGangolf (you): answer-1\n>>> Cara: second",
				"Ada: first\nBob: mid one\nBea: mid two\nGangolf (you): answer-1\nCara: second\nGangolf (you): answer-2\n>>> Ada: third",
			},
		},
		{
			"in-run line in the final turn",
			[][]line{{{Speaker: "Moss", Text: "first"}}, {{Speaker: "Moss", Text: "mid", AtMs: 5900, InRun: true}, {Speaker: "Kestrel", Text: "second", AtMs: 12000}}},
			[]string{
				">>> Moss: first",
				"Moss: first\nMoss: mid\nGangolf (you): answer-1\n>>> Kestrel: second",
			},
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessor(t, nil)
			result := replayScript(t, fake, nil, scenario.turns)
			requests := fake.received()
			if !result.Completed || len(requests) != len(scenario.want) || strings.Count(strings.Join(scenario.want, "\n"), "mid") == 0 {
				t.Fatalf("scenario did not replay its turns: completed=%v requests=%d", result.Completed, len(requests))
			}
			for i, want := range scenario.want {
				if requests[i].Transcript != want {
					t.Errorf("turn %d transcript = %q, want %q", i+1, requests[i].Transcript, want)
				}
			}
		})
	}
}

func TestWorkflowCheckSequential_RecordsRawAndDelivered(t *testing.T) {
	t.Parallel()
	replies := []string{"Plain answer.", "SOME MESSAGE", "A usable retry."}
	fake := newFakeProcessorReplying(t, nil, func(answer int) string { return replies[answer-1] })
	result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "one"}}, {{Speaker: "Ada", Text: "two", AtMs: 10000}}})
	if !result.Completed || len(result.Calls) != 3 || len(result.Posts) != 2 {
		t.Fatalf("scenario did not run three calls and deliver two: completed=%v calls=%d posts=%d", result.Completed, len(result.Calls), len(result.Posts))
	}
	for i, want := range []struct{ raw, delivered, outcome string }{
		{"Plain answer.", "Plain answer.", "delivered"},
		{"SOME MESSAGE", "", ""},
		{"A usable retry.", "A usable retry.", "delivered"},
	} {
		got := result.Calls[i]
		if got.Result["reply"] != want.raw || got.Delivered != want.delivered || got.Outcome != want.outcome {
			t.Fatalf("call %d recorded raw=%v delivered=%q outcome=%q, want %+v", i, got.Result["reply"], got.Delivered, got.Outcome, want)
		}
	}
	wantChat := processor.Chat{
		Lines:      []processor.ChatLine{{Speaker: "Ada", Text: "one"}, {Text: "Plain answer.", Own: true}, {Speaker: "Ada", Text: "two", Pending: true}},
		Transcript: "Ada: one\nGangolf (you): Plain answer.\n>>> Ada: two",
		Addressees: "Ada",
	}
	for _, i := range []int{1, 2} {
		if !reflect.DeepEqual(result.Calls[i].Chat, wantChat) {
			t.Fatalf("call %d did not record the rendered input: %+v", i, result.Calls[i].Chat)
		}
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
	for i, want := range []struct{ delivered, outcome string }{{"Same answer.", "delivered"}, {"", ""}, {"Different answer.", "delivered"}} {
		got := result.Calls[i]
		if got.Delivered != want.delivered || got.Outcome != want.outcome {
			t.Fatalf("call %d recorded delivered=%q outcome=%q, want %+v", i, got.Delivered, got.Outcome, want)
		}
	}
}

func TestWorkflowCheckSequential_LabelsEveryFallbackAsFallback(t *testing.T) {
	t.Parallel()
	for name, replies := range map[string][]string{
		"retry repeats the prior reply again": {"Same answer.", "Same answer.", "Same answer."},
		"retry fails into the fallback":       {"Plain answer.", processor.SafeFallback, processor.SafeFallback},
		"retry is a placeholder":              {"Plain answer.", "SOME MESSAGE", "SOME MESSAGE"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessorReplying(t, nil, func(answer int) string { return replies[answer-1] })
			result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "one"}}, {{Speaker: "Ada", Text: "two"}}})
			if !result.Completed || len(result.Calls) != 3 || len(result.Posts) != 2 || result.Posts[1].Text != core.SafeFallback {
				t.Fatalf("scenario did not end in the fallback: completed=%v calls=%d posts=%+v", result.Completed, len(result.Calls), result.Posts)
			}
			if got := result.Calls[2]; got.Delivered != core.SafeFallback || got.Outcome != "fallback" {
				t.Fatalf("final call recorded delivered=%q outcome=%q, want the fallback label", got.Delivered, got.Outcome)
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
	if requests[0].Transcript != ">>> Ada: alpha\n>>> Bob: beta" || requests[0].Addressees != "Ada and Bob" || requests[1].Transcript != "Ada: alpha\nBob: beta\nGangolf (you): answer-1\n>>> Cara: gamma" || requests[1].Addressees != "Cara" {
		t.Fatalf("turn grouping changed: %+v then %+v", requests[0], requests[1])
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
	}{{"gap within window age keeps the earlier exchange", 60 * 1000, 2}, {"gap beyond window age clears the earlier exchange", 8 * 60 * 1000, 0}, {"line aged exactly the window age after settling is kept", 7*60*1000 - 2000, 2}, {"line one second past the window age after settling is cleared", 7*60*1000 - 1000, 0}} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessor(t, nil)
			started := time.Now()
			result := replayScript(t, fake, nil, [][]line{{{Speaker: "Ada", Text: "before the gap"}}, {{Speaker: "Ada", Text: "after the gap", AtMs: scenario.gapMs}}})
			requests := fake.received()
			if !result.Completed || len(requests) != 2 || len(requests[0].earlier()) != 0 {
				t.Fatalf("scenario did not run two turns: completed=%v requests=%d", result.Completed, len(requests))
			}
			if got := len(requests[1].earlier()); got != scenario.wantHistory {
				t.Fatalf("transcript after a %d ms gap has %d earlier lines, want %d", scenario.gapMs, got, scenario.wantHistory)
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
	if !result.Completed || len(requests) != 2 || requests[0].Transcript != "Mara: seeded\n>>> Ada: first" {
		t.Fatalf("seed line did not survive the first turn: completed=%v requests=%+v", result.Completed, requests)
	}
	if got := requests[1].Transcript; got != "Ada: first\nGangolf (you): answer-1\n>>> Ada: second" {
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

func TestExecute_SeedHistoryAndTurns_ReachFirstTurnAsEarlierTranscriptLines(t *testing.T) {
	t.Parallel()
	fake := newFakeProcessor(t, nil)
	result := replayScript(t, fake, []line{{Speaker: "Mara", Text: "seeded", AtMs: 0}}, [][]line{{{Speaker: "Ada", Text: "live", AtMs: 1000}}})
	requests := fake.received()
	if !result.Completed || len(requests) != 1 || requests[0].Transcript != "Mara: seeded\n>>> Ada: live" || requests[0].Addressees != "Ada" {
		t.Fatalf("seed line did not precede the first turn as history: completed=%v requests=%+v", result.Completed, requests)
	}
}

func TestExecute_InvalidSequentialScript_RejectsBeforeNetwork(t *testing.T) {
	t.Parallel()
	turn := `[{"speaker":"Ada","text":"x"}]`
	many := strings.TrimSuffix(strings.Repeat(turn+",", maxTurns+1), ",")
	eleven := "[" + strings.TrimSuffix(strings.Repeat(`{"speaker":"Ada","text":"x"},`, 11), ",") + "]"
	head := `{"baseURL":"http://127.0.0.1:1","processId":81,"liveProcessIds":[7001],"timeoutSeconds":1,`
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
		if pending := got.pending(); len(pending) != window.PendingCap || pending[0] != fmt.Sprintf(">>> Ada: turn %d line 0", i) {
			t.Fatalf("turn %d lost lines: %q", i+1, pending)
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

func TestExecute_SyntheticScripts_ReplayEveryTurnWithOwnRepliesLabelled(t *testing.T) {
	t.Parallel()
	for name, turns := range map[string]int{"F1": 4, "F2": 4, "F3": 3, "F4": 13} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			script := readScript(t, name)
			fake := newFakeProcessor(t, nil)
			result := replayScript(t, fake, script.History, script.Turns)
			requests := fake.received()
			if !result.Completed || len(requests) != turns || len(script.Turns) != turns {
				t.Fatalf("script did not replay its %d turns: completed=%v requests=%d", turns, result.Completed, len(requests))
			}
			for i, got := range requests {
				if i > 0 && !slices.Contains(got.earlier(), fmt.Sprintf("Gangolf (you): answer-%d", i)) {
					t.Fatalf("turn %d lacks the previous answer as an own line: %q", i+1, got.earlier())
				}
				for _, row := range strings.Split(got.Transcript, "\n") {
					if strings.HasPrefix(row, "Gangolf: ") || strings.HasPrefix(row, "GangolfBot: ") {
						t.Fatalf("turn %d carries an unlabelled own line: %q", i+1, row)
					}
				}
			}
		})
	}
}

func readScript(t *testing.T, name string) request {
	t.Helper()
	raw, err := os.ReadFile("testdata/script-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var script request
	if err := json.Unmarshal(raw, &script); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestExecute_SeededOwnReplies_ReachFirstTurnAsOwnLines(t *testing.T) {
	t.Parallel()
	script := readScript(t, "F3")
	var want []string
	for _, seeded := range script.History {
		if seeded.Own {
			want = append(want, "Gangolf (you): "+seeded.Text)
		} else {
			want = append(want, seeded.Speaker+": "+seeded.Text)
		}
	}
	fake := newFakeProcessor(t, nil)
	replayScript(t, fake, script.History, script.Turns)
	got := fake.received()[0].earlier()
	if len(want) != 4 || strings.Count(strings.Join(want, "\n"), "Gangolf (you): ") != 2 || !slices.Equal(got, want) {
		t.Fatalf("earlier lines = %q, want the seed in order with both own replies labelled: %q", got, want)
	}
}
