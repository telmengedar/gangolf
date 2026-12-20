package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

type recordedExchange struct {
	Input string `json:"input"`
	Reply *struct {
		Role   string `json:"role"`
		Author string `json:"author"`
		Text   string `json:"text"`
	} `json:"reply"`
}

type recordedRequest struct {
	Message string             `json:"message"`
	History []recordedExchange `json:"history"`
}

type fakeProcessor struct {
	server   *httptest.Server
	mu       sync.Mutex
	requests []recordedRequest
}

func newFakeProcessor(t *testing.T, delay func(answer int) time.Duration) *fakeProcessor {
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
		io.WriteString(w, fmt.Sprintf(`{"process":{"id":81,"name":"private","hash":"%s"},"status":"completed","output":{"reply":"answer-%d","silent":false}}`, strings.Repeat("a", 64), answer))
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
	for turn, wantReplies := range [][]string{nil, {"answer-1"}, {"answer-1", "answer-2"}}[1:] {
		history := requests[turn+1].History
		if len(history) != len(wantReplies) {
			t.Fatalf("turn %d history length %d, want %d", turn+2, len(history), len(wantReplies))
		}
		for i, want := range wantReplies {
			reply := history[i].Reply
			if reply == nil || reply.Role != "assistant" || reply.Author != "Gangolf" || reply.Text != want {
				t.Fatalf("turn %d exchange %d lost the fed-forward reply %q: %+v", turn+2, i, want, reply)
			}
		}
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
	if requests[0].Message != "Ada: alpha\nBob: beta" || requests[1].Message != "Cara: gamma" {
		t.Fatalf("turn grouping changed: %q then %q", requests[0].Message, requests[1].Message)
	}
	if len(requests[1].History) != 1 || requests[1].History[0].Input != "Ada: alpha\nBob: beta" {
		t.Fatalf("grouped turn did not stay one exchange in later history: %+v", requests[1].History)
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
				t.Fatalf("history after a %d ms gap has %d exchanges, want %d", scenario.gapMs, len(requests[1].History), scenario.wantHistory)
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
	if len(requests[1].History) != 1 || requests[1].History[0].Input != "Ada: first" {
		t.Fatalf("second turn landing inside the previous settle moved the clock back and kept the aged seed: %+v", requests[1].History)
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
	if !result.Completed || len(requests) != 1 || len(requests[0].History) != 1 || requests[0].History[0].Input != "Mara: seeded" || requests[0].Message != "Ada: live" {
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
		"messages and turns together": head + `"messages":` + turn + `,"turns":[` + turn + `]}`,
		"too many turns":              head + `"turns":[` + many + `]}`,
		"turn over the pending cap":   head + `"turns":[` + eleven + `]}`,
		"empty turn":                  head + `"turns":[[]]}`,
		"offset moving backwards":     head + `"turns":[[{"speaker":"Ada","text":"x","atMs":5}],[{"speaker":"Ada","text":"y","atMs":4}]]}`,
		"negative offset":             head + `"turns":[[{"speaker":"Ada","text":"x","atMs":-1}]]}`,
		"own line as trigger":         head + `"turns":[[{"speaker":"Gangolf","text":"x","own":true}]]}`,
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
		if strings.Count(got.Message, "\n") != window.PendingCap-1 || !strings.HasPrefix(got.Message, fmt.Sprintf("Ada: turn %d line 0", i)) {
			t.Fatalf("turn %d lost lines: %q", i+1, got.Message)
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
