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
	"unicode/utf8"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

const (
	chatID, memoryID, recallID, otherRecallID = 81, 82, 91, 92
	twoHits                                   = `[{"ID":7,"Content":"Ada likes\ncarp","Similarity":0.9},{"ID":8,"Content":"Bea drinks tea"}]`
)

type recallCall struct {
	id   int64
	body string
	args map[string]any
}

type recallServer struct {
	mu     sync.Mutex
	calls  []recallCall
	recall string
	hits   string
	reply  func(id int64) string
	hook   func()
}

func (s *recallServer) received() []recallCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recallCall{}, s.calls...)
}

func (s *recallServer) ids() []int64 {
	ids := []int64{}
	for _, call := range s.received() {
		ids = append(ids, call.id)
	}
	return ids
}

func (s *recallServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var request struct {
		ProcessID int64          `json:"processId"`
		Arguments map[string]any `json:"arguments"`
	}
	json.Unmarshal(body, &request)
	s.mu.Lock()
	s.calls = append(s.calls, recallCall{request.ProcessID, string(body), request.Arguments})
	s.mu.Unlock()
	var output string
	if request.ProcessID >= recallID {
		if s.hook != nil {
			s.hook()
		}
		switch s.recall {
		case "failed", "process_not_found":
			code := "graph_unavailable"
			if s.recall != "failed" {
				code = s.recall
			}
			w.WriteHeader(http.StatusUnprocessableEntity)
			io.WriteString(w, `{"status":"failed","error":{"code":"`+code+`"}}`)
			return
		case "slow":
			<-r.Context().Done()
			return
		case "unreadable":
			io.WriteString(w, `{"status":`)
			return
		}
		output = `{"thoughts":{"hits":` + s.hits + `}}`
		if s.recall == "search_failed" {
			output = `{"thoughts":{"error":"search_failed"}}`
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

var recallKey = window.Key{Service: "Twitch", Channel: "101"}

func recallCore(t *testing.T, fake *recallServer, recallers map[window.Key]int64, logs io.Writer) (*Core, *processSink) {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	cfg := Config{Recallers: map[window.Key]Recaller{}, MemoryRunner: processor.NewProcess(server.URL, memoryID, processor.DefaultModel, server.Client())}
	for key, id := range recallers {
		cfg.Recallers[key] = processor.NewRecallProcess(server.URL, id, processor.DefaultModel, server.Client())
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

func oneTurn(t *testing.T, fake *recallServer, recallers map[window.Key]int64, logs io.Writer) *processSink {
	t.Helper()
	c, sink := recallCore(t, fake, recallers, logs)
	say(c, recallKey, "1", "Ada", "Gangolf, what do I fish for?")
	c.turn(context.Background(), recallKey)
	return sink
}

var recallOn = map[window.Key]int64{recallKey: recallID}

func TestTurn_RecallUnavailable_SendsTodaysRequest(t *testing.T) {
	today := &recallServer{}
	oneTurn(t, today, nil, io.Discard)
	if len(today.received()) != 1 || today.received()[0].id != chatID {
		t.Fatalf("baseline calls = %v", today.ids())
	}
	for _, mode := range []string{"empty", "failed", "search_failed", "slow", "unreadable"} {
		t.Run(mode, func(t *testing.T) {
			fake := &recallServer{recall: mode, hits: "[]"}
			var logs strings.Builder
			sink := oneTurn(t, fake, recallOn, &logs)
			if !reflect.DeepEqual(fake.ids(), []int64{recallID, chatID}) || len(sink.posts) != 1 {
				t.Fatalf("calls = %v, posts = %q", fake.ids(), sink.posts)
			}
			if got := fake.received()[1].body; got != today.received()[0].body {
				t.Fatalf("request = %s, want %s", got, today.received()[0].body)
			}
			want := map[string][]string{
				"empty":         {"level=INFO msg=recall", "outcome=none"},
				"failed":        {"level=WARN msg=recall", "outcome=failed", "errorCode=graph_unavailable"},
				"search_failed": {"level=WARN msg=recall", "outcome=failed", "errorCode=search_failed"},
				"slow":          {"level=WARN msg=recall", "outcome=slow", "errorCode=transport", "context deadline exceeded"},
				"unreadable":    {"level=WARN msg=recall", "outcome=failed", "errorCode=invalid_response"},
			}[mode]
			line := recallLine(logs.String())
			for _, part := range want {
				if !strings.Contains(line, part) {
					t.Fatalf("recall line = %q, want %q", line, part)
				}
			}
			if strings.Count(logs.String(), "msg=recall") != 1 {
				t.Fatalf("logs = %s, want one recall line", logs.String())
			}
		})
	}
}

func recallLine(logs string) string {
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "msg=recall") {
			return line
		}
	}
	return ""
}

func TestRecall_FailedSearch_IsNotNone(t *testing.T) {
	for mode, want := range map[string]string{"search_failed": "outcome=failed", "": "outcome=none"} {
		var logs strings.Builder
		oneTurn(t, &recallServer{recall: mode, hits: "[]"}, recallOn, &logs)
		if line := recallLine(logs.String()); !strings.Contains(line, want) || strings.Contains(line, "errorCode=search_failed") != (mode != "") {
			t.Errorf("mode %q: recall line = %q", mode, line)
		}
	}
}

func TestRecall_DifferentFailures_AreToldApartWithoutText(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	for name, test := range map[string]struct {
		recall string
		client Recaller
		want   []string
	}{
		"unreachable": {client: processor.NewRecallProcess(gone.URL, recallID, processor.DefaultModel, nil), want: []string{"errorCode=transport", "httpStatus=0", "connection refused"}},
		"not found":   {recall: "process_not_found", want: []string{"errorCode=process_not_found", "httpStatus=422", "processID=91"}},
		"graph":       {recall: "failed", want: []string{"errorCode=graph_unavailable", "httpStatus=422"}},
	} {
		t.Run(name, func(t *testing.T) {
			var logs strings.Builder
			c, _ := recallCore(t, &recallServer{recall: test.recall}, recallOn, &logs)
			if test.client != nil {
				c.recallers[recallKey] = test.client
			}
			say(c, recallKey, "1", "Ada", "Gangolf, what do I fish for?")
			c.turn(context.Background(), recallKey)
			line := recallLine(logs.String())
			for _, part := range test.want {
				if !strings.Contains(line, part) {
					t.Fatalf("recall line = %q, want %q", line, part)
				}
			}
			if strings.Contains(logs.String(), "what do I fish") {
				t.Fatalf("log carries chat text: %s", logs.String())
			}
		})
	}
}

type deadlineRecaller struct{ atMost time.Duration }

func (r *deadlineRecaller) Recall(ctx context.Context, _ string) ([]processor.Thought, error) {
	if deadline, ok := ctx.Deadline(); ok {
		r.atMost = time.Until(deadline)
	}
	return nil, nil
}

func TestTurn_Recall_IsGivenOneAndAHalfSeconds(t *testing.T) {
	c, _ := recallCore(t, &recallServer{}, nil, io.Discard)
	stub := &deadlineRecaller{}
	c.recallers[recallKey] = stub
	say(c, recallKey, "1", "Ada", "Gangolf, hello")
	before := time.Now()
	c.turn(context.Background(), recallKey)
	spent := time.Since(before)
	if stub.atMost > 1500*time.Millisecond || stub.atMost < 1500*time.Millisecond-spent {
		t.Fatalf("recall was given %v, want 1.5s (turn took %v)", stub.atMost, spent)
	}
}

func TestTurn_SlowRecall_RepliesWithinLimit(t *testing.T) {
	fake := &recallServer{recall: "slow"}
	started := time.Now()
	sink := oneTurn(t, fake, recallOn, io.Discard)
	took := time.Since(started)
	if len(sink.posts) != 1 || took < 1500*time.Millisecond || took > 2500*time.Millisecond {
		t.Fatalf("posts = %q after %v", sink.posts, took)
	}
}

func TestTurn_RecalledThoughts_GoToMemoryChatAsThreeSingleLines(t *testing.T) {
	fake := &recallServer{hits: `[{"ID":7,"Content":"one\ntwo"},{"ID":8,"Content":"  "},{"ID":9,"Content":"three"},{"ID":10,"Content":"four"},{"ID":11,"Content":"five"}]`}
	var logs strings.Builder
	oneTurn(t, fake, recallOn, &logs)
	if !reflect.DeepEqual(fake.ids(), []int64{recallID, memoryID}) {
		t.Fatalf("calls = %v", fake.ids())
	}
	if got := fake.received()[1].args["memories"]; got != "one two\nthree\nfour" {
		t.Fatalf("memories = %q", got)
	}
	if !strings.Contains(logs.String(), "outcome=used") || !strings.Contains(logs.String(), `thoughtIDs="[7 9 10]"`) {
		t.Fatalf("logs = %s", logs.String())
	}
}

func TestTurn_MemoryReplyFails_RetriesWithoutMemories(t *testing.T) {
	for _, mode := range []string{"fails", "repeats"} {
		t.Run(mode, func(t *testing.T) {
			fake := &recallServer{hits: twoHits, reply: func(id int64) string {
				switch {
				case id == chatID:
					return "something else"
				case mode == "fails":
					return ""
				}
				return "Already said."
			}}
			c, sink := recallCore(t, fake, recallOn, io.Discard)
			say(c, recallKey, "1", "Ada", "Gangolf, hello")
			c.windows.RecordReply(c.windows.Take(recallKey), "Already said.", "", false, c.now(), c.now())
			say(c, recallKey, "2", "Ada", "Gangolf, again?")
			c.turn(context.Background(), recallKey)
			if !reflect.DeepEqual(fake.ids(), []int64{recallID, memoryID, chatID}) {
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

func TestTurn_WithRecall_AtMostTwoReplyRuns(t *testing.T) {
	fake := &recallServer{hits: twoHits, reply: func(int64) string { return "" }}
	sink := oneTurn(t, fake, recallOn, io.Discard)
	if !reflect.DeepEqual(fake.ids(), []int64{recallID, memoryID, chatID}) || !reflect.DeepEqual(sink.posts, []string{SafeFallback}) {
		t.Fatalf("calls = %v, posts = %q", fake.ids(), sink.posts)
	}
}

func TestTurn_CancelledDuringRecall_SendsNoReplyRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := &recallServer{recall: "slow", hook: cancel}
	var logs strings.Builder
	c, sink := recallCore(t, fake, recallOn, &logs)
	say(c, recallKey, "1", "Ada", "Gangolf, hello")
	started := time.Now()
	c.turn(ctx, recallKey)
	if took := time.Since(started); took > time.Second {
		t.Fatalf("cancelled turn waited %v for recall", took)
	}
	if !reflect.DeepEqual(fake.ids(), []int64{recallID}) || len(sink.posts) != 0 || recallLine(logs.String()) != "" {
		t.Fatalf("calls = %v, posts = %q, logs = %s", fake.ids(), sink.posts, logs.String())
	}
}

func TestRecallQuery_OnlyPendingLinesWithinLimit(t *testing.T) {
	long := strings.Repeat("ü", 200)
	for name, test := range map[string]struct {
		lines []string
		want  string
	}{
		"pending lines only": {[]string{"carp\nor pike?", "tea?"}, "Ada: carp or pike?\nAda: tea?"},
		"oldest dropped":     {[]string{strings.Repeat("x", 250), "newest"}, "Ada: newest"},
		"cut at a character": {[]string{long}, "Ada: " + strings.Repeat("ü", 125)},
		"exactly the limit":  {[]string{strings.Repeat("x", 251)}, "Ada: " + strings.Repeat("x", 251)},
		"two lines at limit": {[]string{strings.Repeat("x", 240), "y"}, "Ada: " + strings.Repeat("x", 240) + "\nAda: y"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &recallServer{hits: "[]"}
			c, _ := recallCore(t, fake, recallOn, io.Discard)
			say(c, recallKey, "1", "Bea", "an earlier line")
			c.windows.RecordReply(c.windows.Take(recallKey), "an own reply", "", false, c.now(), c.now())
			c.violations[recallKey] = []time.Time{c.now()}
			for i, text := range test.lines {
				say(c, recallKey, strconv.Itoa(i+2), "Ada", text)
			}
			c.turn(context.Background(), recallKey)
			calls := fake.received()
			if len(calls) != 2 || !strings.Contains(calls[1].args["transcript"].(string), "currently muted") {
				t.Fatalf("scenario: calls = %v", fake.ids())
			}
			query := calls[0].args["query"].(string)
			if query != test.want || len(query) > 256 || !utf8.ValidString(query) {
				t.Fatalf("query = %q, want %q", query, test.want)
			}
		})
	}
}

func TestTurn_SlowerRecall_IsNotCountedAsReplyTime(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	fake := &recallServer{hits: "[]", hook: func() { now.Add(int64(5 * time.Second)) }}
	var logs strings.Builder
	c, _ := recallCore(t, fake, recallOn, &logs)
	c.now = func() time.Time { return time.Unix(0, now.Load()) }
	say(c, recallKey, "1", "Ada", "Gangolf, hello")
	c.turn(context.Background(), recallKey)
	if !strings.Contains(logs.String(), "msg=turn") || !strings.Contains(logs.String(), "tookMs=0 replyBytes") {
		t.Fatalf("logs = %s", logs.String())
	}
}

func TestTurn_RecallUsesOwnChannelProcess(t *testing.T) {
	other := window.Key{Service: "Twitch", Channel: "202"}
	silent := window.Key{Service: "Twitch", Channel: "303"}
	fake := &recallServer{hits: "[]"}
	c, _ := recallCore(t, fake, map[window.Key]int64{recallKey: recallID, other: otherRecallID}, io.Discard)
	for i, key := range []window.Key{other, recallKey, silent} {
		say(c, key, strconv.Itoa(i+1), "Ada", "Gangolf, hello")
		c.turn(context.Background(), key)
	}
	if !reflect.DeepEqual(fake.ids(), []int64{otherRecallID, chatID, recallID, chatID, chatID}) {
		t.Fatalf("calls = %v", fake.ids())
	}
}

func TestRecallLog_CarriesNoThoughtText(t *testing.T) {
	fake := &recallServer{hits: twoHits}
	var logs strings.Builder
	oneTurn(t, fake, recallOn, &logs)
	if !strings.Contains(logs.String(), "outcome=used") {
		t.Fatalf("scenario: logs = %s", logs.String())
	}
	for _, private := range []string{"carp", "drinks tea", "what do I fish"} {
		if strings.Contains(logs.String(), private) {
			t.Fatalf("log carries %q: %s", private, logs.String())
		}
	}
}
