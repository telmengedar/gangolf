package core

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

const (
	chatID, memoryID, sheetID, otherSheetID = 81, 82, 91, 92

	fishSheet = "lookup-sheet\t1\tTwitch\t101\nperson\t1\tAda\nhabit\th-1\twrites zorpHi more often than is usual here\nstatement\ts-1\tlikes carp\tcarp\nchannel\tc-1\tFNORP turns the lights green\tFNORP\nend\t4\n"
	noEntries = "lookup-sheet\t1\tTwitch\t101\nend\t0\n"
)

type processCall struct {
	id   int64
	body string
	args map[string]any
}

type sheetServer struct {
	mu    sync.Mutex
	calls []processCall
	mode  string
	sheet string
	reply func(id int64) string
	hook  func()
}

func (s *sheetServer) received() []processCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]processCall{}, s.calls...)
}

func (s *sheetServer) ids() []int64 {
	ids := []int64{}
	for _, call := range s.received() {
		ids = append(ids, call.id)
	}
	return ids
}

func (s *sheetServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var request struct {
		ProcessID int64          `json:"processId"`
		Arguments map[string]any `json:"arguments"`
	}
	json.Unmarshal(body, &request)
	s.mu.Lock()
	s.calls = append(s.calls, processCall{request.ProcessID, string(body), request.Arguments})
	s.mu.Unlock()
	var output string
	if request.ProcessID >= sheetID {
		if s.hook != nil {
			s.hook()
		}
		switch s.mode {
		case "graph_unavailable", "process_not_found":
			w.WriteHeader(http.StatusUnprocessableEntity)
			io.WriteString(w, `{"status":"failed","error":{"code":"`+s.mode+`"}}`)
			return
		case "slow":
			<-r.Context().Done()
			return
		case "unreadable":
			io.WriteString(w, `{"status":`)
			return
		}
		encoded, _ := json.Marshal(s.sheet)
		output = `{"sheet":{"content":` + string(encoded) + `}}`
		if s.mode == "read_failed" {
			output = `{"sheet":{"error":"read_failed"}}`
		}
	} else {
		reply := "a fresh answer " + strconv.FormatInt(request.ProcessID, 10)
		if s.reply != nil {
			reply = s.reply(request.ProcessID)
		}
		if reply == "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			io.WriteString(w, `{"status":"failed","error":{"code":"no_answer"}}`)
			return
		}
		encoded, _ := json.Marshal(reply)
		output = `{"reply":` + string(encoded) + `,"silent":false}`
	}
	io.WriteString(w, `{"process":{"id":`+strconv.FormatInt(request.ProcessID, 10)+`,"name":"p","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":`+output+`}`)
}

func sheetChannel() window.Key { return window.Key{Service: "Twitch", Channel: "101"} }

func sheetOn() map[window.Key]int64 { return map[window.Key]int64{sheetChannel(): sheetID} }

func sheetCore(t *testing.T, fake *sheetServer, readers map[window.Key]int64, logs io.Writer) (*Core, *processSink) {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	cfg := Config{SheetReaders: map[window.Key]SheetReader{}, MemoryRunner: processor.NewProcess(server.URL, memoryID, processor.DefaultModel, server.Client())}
	for key, id := range readers {
		cfg.SheetReaders[key] = processor.NewSheetProcess(server.URL, id, processor.DefaultModel, server.Client())
	}
	sink := &processSink{}
	now := time.Now()
	c := New(cfg, sink, processor.NewProcess(server.URL, chatID, processor.DefaultModel, server.Client()), slog.New(slog.NewTextHandler(logs, nil)), func() time.Time { return now })
	return c, sink
}

func say(c *Core, key window.Key, id, speaker, text string) {
	now := c.now()
	c.windows.Ingest([]window.Line{{ID: id, Key: key, Speaker: speaker, Text: text, Time: now}}, now)
}

func oneTurn(t *testing.T, fake *sheetServer, readers map[window.Key]int64, logs io.Writer) *processSink {
	t.Helper()
	c, sink := sheetCore(t, fake, readers, logs)
	say(c, sheetChannel(), "1", "Ada", "Gangolf, is carp a fish?")
	c.turn(context.Background(), sheetChannel())
	return sink
}

func lookupLines(logs string) []string {
	var found []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "msg=lookup") {
			found = append(found, line)
		}
	}
	return found
}

func TestTurn_NoKnowledge_SendsTodaysRequest(t *testing.T) {
	today := &sheetServer{}
	oneTurn(t, today, nil, io.Discard)
	if len(today.received()) != 1 || today.received()[0].id != chatID {
		t.Fatalf("baseline calls = %v", today.ids())
	}
	for name, test := range map[string]struct {
		mode, sheet string
		want        []string
	}{
		"nothing fits":     {sheet: noEntries, want: []string{"level=INFO", "outcome=none", "people=0 entries=0 keys=[]"}},
		"other channel":    {sheet: strings.Replace(fishSheet, "101", "102", 1), want: []string{"level=WARN", "outcome=refused", "lookup sheet line 1: another channel"}},
		"damaged":          {sheet: strings.TrimSuffix(fishSheet, "end\t4\n"), want: []string{"level=WARN", "outcome=refused", "lookup sheet line 5: no end line"}},
		"process fails":    {mode: "graph_unavailable", want: []string{"level=WARN", "outcome=failed", "errorCode=graph_unavailable httpStatus=422 processID=91"}},
		"process unknown":  {mode: "process_not_found", want: []string{"level=WARN", "outcome=failed", "errorCode=process_not_found"}},
		"read fails":       {mode: "read_failed", want: []string{"level=WARN", "outcome=failed", "errorCode=read_failed"}},
		"slow":             {mode: "slow", want: []string{"level=WARN", "outcome=slow", "errorCode=transport", "context deadline exceeded"}},
		"unreadable reply": {mode: "unreadable", want: []string{"level=WARN", "outcome=failed", "errorCode=invalid_response"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &sheetServer{mode: test.mode, sheet: test.sheet}
			var logs strings.Builder
			sink := oneTurn(t, fake, sheetOn(), &logs)
			if !reflect.DeepEqual(fake.ids(), []int64{sheetID, chatID}) || len(sink.posts) != 1 {
				t.Fatalf("calls = %v, posts = %q", fake.ids(), sink.posts)
			}
			if got := fake.received()[1].body; got != today.received()[0].body {
				t.Fatalf("request = %s, want %s", got, today.received()[0].body)
			}
			lines := lookupLines(logs.String())
			if len(lines) != 1 || strings.Count(logs.String(), "level=WARN") > 1 {
				t.Fatalf("logs = %s, want one lookup line", logs.String())
			}
			for _, part := range test.want {
				if !strings.Contains(lines[0], part) {
					t.Fatalf("lookup line = %q, want %q", lines[0], part)
				}
			}
		})
	}
}

func TestTurn_ProcessorUnreachable_LogsItsCause(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	var logs strings.Builder
	c, _ := sheetCore(t, &sheetServer{}, nil, &logs)
	c.sheetReaders[sheetChannel()] = processor.NewSheetProcess(gone.URL, sheetID, processor.DefaultModel, nil)
	say(c, sheetChannel(), "1", "Ada", "Gangolf, hello")
	c.turn(context.Background(), sheetChannel())
	if lines := lookupLines(logs.String()); len(lines) != 1 || !strings.Contains(lines[0], "outcome=failed") || !strings.Contains(lines[0], "connection refused") {
		t.Fatalf("lookup lines = %q", lines)
	}
}

func TestTurn_KnowledgeFits_GoesToMemoryChatOneEntryPerLine(t *testing.T) {
	fake := &sheetServer{sheet: fishSheet}
	c, _ := sheetCore(t, fake, sheetOn(), io.Discard)
	say(c, sheetChannel(), "1", "Bea", "FNORP")
	c.windows.RecordReply(c.windows.Take(sheetChannel()), "carp is a fish", "", false, c.now(), c.now())
	say(c, sheetChannel(), "2", "Ada", "Gangolf, hello")
	c.turn(context.Background(), sheetChannel())
	if !reflect.DeepEqual(fake.ids(), []int64{sheetID, memoryID}) {
		t.Fatalf("calls = %v", fake.ids())
	}
	args := fake.received()[1].args
	if got := args["memories"]; got != "FNORP turns the lights green\nAda: likes carp\nAda: writes zorpHi more often than is usual here" {
		t.Fatalf("memories = %q", got)
	}
	if transcript := args["transcript"].(string); !strings.Contains(transcript, "Bea: FNORP") || !strings.Contains(transcript, ">>> Ada: Gangolf, hello") {
		t.Fatalf("transcript = %q", transcript)
	}
}

func TestSheet_ReadOnceKeptRetriedAfterFailure(t *testing.T) {
	replies := 0
	fake := &sheetServer{mode: "read_failed", sheet: fishSheet, reply: func(int64) string {
		replies++
		return "answer number " + strconv.Itoa(replies)
	}}
	c, _ := sheetCore(t, fake, sheetOn(), io.Discard)
	turn := func(id string) {
		say(c, sheetChannel(), id, "Ada", "Gangolf, hello "+id)
		c.turn(context.Background(), sheetChannel())
	}
	turn("1")
	fake.mode, fake.sheet = "", strings.Replace(fishSheet, "end\t4", "end\t5", 1)
	turn("2")
	fake.sheet = fishSheet
	turn("3")
	fake.mode = "read_failed"
	turn("4")
	want := []int64{sheetID, chatID, sheetID, chatID, sheetID, memoryID, memoryID}
	if !reflect.DeepEqual(fake.ids(), want) {
		t.Fatalf("calls = %v, want %v", fake.ids(), want)
	}
}

type deadlineReader struct{ atMost time.Duration }

func (r *deadlineReader) Read(ctx context.Context, _ window.Key) (string, error) {
	if deadline, ok := ctx.Deadline(); ok {
		r.atMost = time.Until(deadline)
	}
	return noEntries, nil
}

func TestTurn_Sheet_IsGivenOneAndAHalfSeconds(t *testing.T) {
	c, _ := sheetCore(t, &sheetServer{}, nil, io.Discard)
	stub := &deadlineReader{}
	c.sheetReaders[sheetChannel()] = stub
	say(c, sheetChannel(), "1", "Ada", "Gangolf, hello")
	before := time.Now()
	c.turn(context.Background(), sheetChannel())
	spent := time.Since(before)
	if stub.atMost > 1500*time.Millisecond || stub.atMost < 1500*time.Millisecond-spent {
		t.Fatalf("the read was given %v, want 1.5s (turn took %v)", stub.atMost, spent)
	}
}

func TestTurn_SlowSheet_RepliesWithinLimit(t *testing.T) {
	fake := &sheetServer{mode: "slow"}
	started := time.Now()
	sink := oneTurn(t, fake, sheetOn(), io.Discard)
	took := time.Since(started)
	if len(sink.posts) != 1 || took < 1500*time.Millisecond || took > 2500*time.Millisecond {
		t.Fatalf("posts = %q after %v", sink.posts, took)
	}
}

func TestTurn_KnowledgeReplyFails_RetriesWithout(t *testing.T) {
	for _, mode := range []string{"fails", "repeats"} {
		t.Run(mode, func(t *testing.T) {
			fake := &sheetServer{sheet: fishSheet, reply: func(id int64) string {
				switch {
				case id == chatID:
					return "something else"
				case mode == "fails":
					return ""
				}
				return "Already said."
			}}
			c, sink := sheetCore(t, fake, sheetOn(), io.Discard)
			say(c, sheetChannel(), "1", "Ada", "Gangolf, hello")
			c.windows.RecordReply(c.windows.Take(sheetChannel()), "Already said.", "", false, c.now(), c.now())
			say(c, sheetChannel(), "2", "Ada", "Gangolf, again?")
			c.turn(context.Background(), sheetChannel())
			if !reflect.DeepEqual(fake.ids(), []int64{sheetID, memoryID, chatID}) {
				t.Fatalf("calls = %v", fake.ids())
			}
			retry := fake.received()[2].args
			if _, kept := retry["memories"]; kept || len(retry) != 2 {
				t.Fatalf("retry arguments = %v, want today's two", retry)
			}
			if !reflect.DeepEqual(sink.posts, []string{"something else"}) {
				t.Fatalf("posts = %q", sink.posts)
			}
		})
	}
}

func TestTurn_WithKnowledge_AtMostTwoReplyRuns(t *testing.T) {
	fake := &sheetServer{sheet: fishSheet, reply: func(int64) string { return "" }}
	sink := oneTurn(t, fake, sheetOn(), io.Discard)
	if !reflect.DeepEqual(fake.ids(), []int64{sheetID, memoryID, chatID}) || !reflect.DeepEqual(sink.posts, []string{SafeFallback}) {
		t.Fatalf("calls = %v, posts = %q", fake.ids(), sink.posts)
	}
}

func TestTurn_CancelledDuringRead_SendsNoReplyRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := &sheetServer{mode: "slow", hook: cancel}
	var logs strings.Builder
	c, sink := sheetCore(t, fake, sheetOn(), &logs)
	say(c, sheetChannel(), "1", "Ada", "Gangolf, hello")
	started := time.Now()
	c.turn(ctx, sheetChannel())
	if took := time.Since(started); took > time.Second {
		t.Fatalf("cancelled turn waited %v for the sheet", took)
	}
	if !reflect.DeepEqual(fake.ids(), []int64{sheetID}) || len(sink.posts) != 0 || len(lookupLines(logs.String())) != 0 {
		t.Fatalf("calls = %v, posts = %q, logs = %s", fake.ids(), sink.posts, logs.String())
	}
}

func TestTurn_SlowerRead_IsNotCountedAsReplyTime(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	fake := &sheetServer{sheet: noEntries, hook: func() { now.Add(int64(5 * time.Second)) }}
	var logs strings.Builder
	c, _ := sheetCore(t, fake, sheetOn(), &logs)
	c.now = func() time.Time { return time.Unix(0, now.Load()) }
	say(c, sheetChannel(), "1", "Ada", "Gangolf, hello")
	c.turn(context.Background(), sheetChannel())
	if !strings.Contains(logs.String(), "msg=turn") || !strings.Contains(logs.String(), "tookMs=0 replyBytes") {
		t.Fatalf("logs = %s", logs.String())
	}
}

func TestTurn_SeveralChannels_EachReadsItsOwnSheet(t *testing.T) {
	other := window.Key{Service: "Twitch", Channel: "202"}
	silent := window.Key{Service: "Twitch", Channel: "303"}
	fake := &sheetServer{sheet: fishSheet}
	readers := sheetOn()
	readers[other] = otherSheetID
	c, _ := sheetCore(t, fake, readers, io.Discard)
	for i, key := range []window.Key{sheetChannel(), other, silent} {
		say(c, key, strconv.Itoa(i+1), "Ada", "Gangolf, hello")
		c.turn(context.Background(), key)
	}
	if want := []int64{sheetID, memoryID, otherSheetID, chatID, chatID}; !reflect.DeepEqual(fake.ids(), want) {
		t.Fatalf("calls = %v, want %v", fake.ids(), want)
	}
}

func TestLookupLog_CarriesNoText(t *testing.T) {
	for outcome, sheet := range map[string]string{"used": fishSheet, "refused": strings.Replace(fishSheet, "habit\t", "zorpHi\t", 1)} {
		var logs strings.Builder
		oneTurn(t, &sheetServer{sheet: sheet}, sheetOn(), &logs)
		lines := lookupLines(logs.String())
		if len(lines) != 1 || !strings.Contains(lines[0], "outcome="+outcome) {
			t.Fatalf("scenario: logs = %s", logs.String())
		}
		if outcome == "used" && !strings.Contains(lines[0], `people=1 entries=2 keys="[s-1 h-1]"`) {
			t.Fatalf("lookup line = %q", lines[0])
		}
		for _, private := range []string{"Ada", "carp", "zorpHi", "FNORP"} {
			if strings.Contains(logs.String(), private) {
				t.Fatalf("log carries %q: %s", private, logs.String())
			}
		}
	}
}
