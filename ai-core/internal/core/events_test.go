package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/core"
	"github.com/telmengedar/gangolf/ai-core/internal/messages"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

type eventRunner func(context.Context, string, []window.Exchange, processor.Chat) (processor.Result, error)

func (f eventRunner) Run(ctx context.Context, input string, history []window.Exchange, chat processor.Chat) (processor.Result, error) {
	return f(ctx, input, history, chat)
}

type liveRig struct {
	mu         sync.Mutex
	streams    map[string]chan string
	current    string
	rows       []map[string]any
	history    atomic.Int64
	posts      atomic.Int64
	fences     atomic.Int64
	opens      atomic.Int64
	ready      chan int64
	posted     chan struct{}
	postGate   chan struct{}
	holdPost   atomic.Bool
	failPost   atomic.Bool
	holdFence  atomic.Bool
	submission atomic.Bool
	targets    []string
	clock      atomic.Int64
	host       *httptest.Server
	logs       *memoryLog
	cancel     context.CancelFunc
	done       chan struct{}
}

func newLiveRig(t *testing.T, runner core.Runner, reviewer core.MemoryReviewer) *liveRig {
	t.Helper()
	return newRoutedLiveRig(t, runner, reviewer, selfRoutes(window.Key{Service: "Twitch", Channel: "101"}, window.Key{Service: "Twitch", Channel: "202"}))
}
func newRoutedLiveRig(t *testing.T, runner core.Runner, reviewer core.MemoryReviewer, routes map[window.Key][]window.Key) *liveRig {
	t.Helper()
	f := &liveRig{streams: make(map[string]chan string), ready: make(chan int64, 64), posted: make(chan struct{}, 8), done: make(chan struct{}), logs: &memoryLog{}}
	f.host = httptest.NewServer(http.HandlerFunc(f.serve))
	channels := make([]window.Key, 0, len(routes))
	for key := range routes {
		channels = append(channels, key)
	}
	client := messages.New(f.host.URL, "private.test-key", "900", channels, f.host.Client(), slog.New(slog.NewTextHandler(f.logs, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	first, second := window.Key{Service: "Twitch", Channel: "101"}, window.Key{Service: "Twitch", Channel: "202"}
	reviewers := map[window.Key]core.MemoryReviewer{}
	if reviewer != nil {
		reviewers[first], reviewers[second] = reviewer, reviewer
	}
	c := core.New(core.Config{Routes: routes, BotName: "GangolfBot", MemoryReviewers: reviewers}, client, runner, slog.New(slog.NewTextHandler(f.logs, nil)), func() time.Time { return time.Now().Add(time.Duration(f.clock.Load())) })
	go func() { defer close(f.done); c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-f.done:
		case <-time.After(3 * time.Second):
			t.Error("event core shutdown deadline")
		}
		f.host.Close()
	})
	f.waitFence(t, 1)
	return f
}
func (f *liveRig) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer private.test-key" {
		w.WriteHeader(401)
		return
	}
	switch r.URL.Path {
	case "/v3/events":
		id := fmt.Sprintf("%032x", f.opens.Add(1))
		frames := make(chan string, 256)
		f.mu.Lock()
		f.streams[id] = frames
		f.current = id
		f.mu.Unlock()
		defer func() { f.mu.Lock(); delete(f.streams, id); f.mu.Unlock() }()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: stream.ready\ndata: {\"schemaVersion\":1,\"replay\":false,\"resyncRequired\":true,\"streamId\":%q}\n\n", id)
		w.(http.Flusher).Flush()
		for {
			select {
			case frame := <-frames:
				if frame == "disconnect" {
					return
				}
				io.WriteString(w, frame)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	case "/v3/messages":
		if r.Method == "GET" {
			f.history.Add(1)
			f.mu.Lock()
			rows := append([]map[string]any{}, f.rows...)
			f.mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{"result": rows, "total": len(rows), "continue": nil})
			return
		}
		f.posts.Add(1)
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.targets = append(f.targets, fmt.Sprintf("%v/%v", body["service"], body["channel"]))
		f.mu.Unlock()
		if f.holdPost.Load() {
			select {
			case f.posted <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		}
		if f.failPost.Load() {
			w.WriteHeader(503)
			return
		}
		if f.postGate != nil {
			f.posted <- struct{}{}
			select {
			case <-f.postGate:
			case <-r.Context().Done():
				return
			}
		}
		state := "sent"
		delivery := map[string]any{"state": state, "messageId": "provider-id", "requestKey": r.Header.Get("Idempotency-Key")}
		if f.submission.Load() {
			delivery = map[string]any{"state": "submitted", "transport": "irc", "requestKey": r.Header.Get("Idempotency-Key")}
		}
		body["id"] = "999"
		body["delivery"] = delivery
		body["source"] = nil
		body["replyTo"] = nil
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(body)
		select {
		case f.posted <- struct{}{}:
		default:
		}
	case "/v3/events/fence":
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(400)
			return
		}
		f.mu.Lock()
		stream := f.streams[body["streamId"]]
		f.mu.Unlock()
		if stream == nil {
			w.WriteHeader(404)
			return
		}
		stream <- "event: stream.fence\ndata: {\"schemaVersion\":1,\"requestId\":\"" + body["requestId"] + "\"}\n\n"
		n := f.fences.Add(1)
		f.ready <- n
		if f.holdFence.Load() {
			<-r.Context().Done()
			return
		}
		json.NewEncoder(w).Encode(body)
	default:
		w.WriteHeader(404)
	}
}
func liveRow(id, text string) map[string]any {
	return liveRowAt("101", "700", id, text, time.Now())
}
func liveRowAt(channel, serviceID, id, text string, at time.Time) map[string]any {
	return map[string]any{"id": id, "service": "Twitch", "channel": channel, "time": at.UTC().Format(time.RFC3339Nano), "source": map[string]string{"kind": "twitch", "transport": "irc"}, "user": map[string]string{"service": "Twitch", "serviceId": serviceID, "name": "Mara"}, "chunks": []map[string]any{{"type": 0, "data": text}}}
}
func (f *liveRig) keptLogs() []string {
	var kept []string
	for _, line := range strings.Split(f.logs.String(), "\n") {
		if strings.Contains(line, "kept a line written during the run as context") {
			kept = append(kept, line)
		}
	}
	return kept
}
func blockFirstRun(release <-chan struct{}, calls chan<- call) eventRunner {
	var runs atomic.Int64
	return func(_ context.Context, input string, _ []window.Exchange, _ processor.Chat) (processor.Result, error) {
		calls <- call{input: input}
		n := runs.Add(1)
		if n == 1 {
			<-release
		}
		return processor.Result{Reply: fmt.Sprintf("reply %d", n)}, nil
	}
}
func (f *liveRig) push(t *testing.T, kind string, row map[string]any) {
	t.Helper()
	data, _ := json.Marshal(map[string]any{"schemaVersion": 1, "id": "epoch:" + row["id"].(string), "type": kind, "data": map[string]any{"resourceVersion": 3, "message": row}})
	f.mu.Lock()
	stream := f.streams[f.current]
	f.mu.Unlock()
	select {
	case stream <- "event: " + kind + "\ndata: " + string(data) + "\n\n":
	case <-time.After(time.Second):
		t.Fatal("live fixture has no subscribed stream")
	}
}
func (f *liveRig) waitFence(t *testing.T, n int64) {
	t.Helper()
	for {
		select {
		case got := <-f.ready:
			if got >= n {
				return
			}
		case <-time.After(4 * time.Second):
			t.Fatal("ordered fence did not arrive")
		}
	}
}
func awaitLiveRun(t *testing.T, calls <-chan call) call {
	t.Helper()
	select {
	case got := <-calls:
		return got
	case <-time.After(4 * time.Second):
		t.Fatal("producer event did not start settled turn")
	}
	return call{}
}
func TestEventRunIdleAndHealthyTurnsNeverDiscoverThroughHistory(t *testing.T) {
	calls := make(chan call, 4)
	f := newLiveRig(t, eventRunner(func(_ context.Context, input string, history []window.Exchange, _ processor.Chat) (processor.Result, error) {
		calls <- call{input: input, history: history}
		return processor.Result{Reply: "fresh reply"}, nil
	}), nil)
	f.clock.Store(int64(time.Hour))
	time.Sleep(30 * time.Millisecond)
	if f.history.Load() != 1 || f.posts.Load() != 0 {
		t.Fatal("idle healthy stream performed discovery or posted")
	}
	f.push(t, "message.created", liveRow("1", "hello event"))
	if got := awaitLiveRun(t, calls); got.input != "Mara: hello event" {
		t.Fatal("event payload not used by turn")
	}
	f.waitFence(t, 2)
	if f.history.Load() != 1 || f.posts.Load() != 1 {
		t.Fatalf("history=%d posts=%d", f.history.Load(), f.posts.Load())
	}
	f.push(t, "message.updated", liveRow("1", "old edit must not retrigger"))
	select {
	case <-calls:
		t.Fatal("readable resource edit triggered another run")
	case <-time.After(30 * time.Millisecond):
	}
}
func localLiveRow(channel, id, text string) map[string]any {
	return map[string]any{"id": id, "service": "localhost", "channel": channel, "time": time.Now().UTC().Format(time.RFC3339Nano), "user": map[string]string{"service": "localhost", "serviceId": "host", "name": "Rugenforth"}, "chunks": []map[string]any{{"type": 0, "data": text}}}
}
func TestEventRunOneWordLocalLineIsAnsweredInItsRoutedTwitchChannel(t *testing.T) {
	calls := make(chan call, 4)
	stream := window.Key{Service: "Twitch", Channel: "101"}
	f := newRoutedLiveRig(t, eventRunner(func(_ context.Context, input string, history []window.Exchange, _ processor.Chat) (processor.Result, error) {
		calls <- call{input: input, history: history}
		return processor.Result{Reply: "fresh reply"}, nil
	}), nil, map[window.Key][]window.Key{{Service: "localhost", Channel: "host"}: {stream}, stream: {stream}})
	f.push(t, "message.created", localLiveRow("elsewhere", "1", "unlisted words"))
	f.push(t, "message.created", localLiveRow("host", "2", "hallo"))
	if got := awaitLiveRun(t, calls); got.input != "Rugenforth: hallo" {
		t.Fatalf("input=%q", got.input)
	}
	f.waitFence(t, 2)
	if !strings.Contains(f.logs.String(), "ignoring a channel that is not in GANGOLF_CHANNELS") {
		t.Fatal("unlisted local line never reached the client")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.Join(f.targets, ",") != "Twitch/101" {
		t.Fatalf("posts=%v", f.targets)
	}
}
func TestEventRunUnlistedLinesDuringARunDoNotStopTheAnswer(t *testing.T) {
	calls := make(chan call, 4)
	release := make(chan struct{})
	f := newLiveRig(t, blockFirstRun(release, calls), nil)
	f.push(t, "message.created", liveRow("1", "first trigger"))
	awaitLiveRun(t, calls)
	for i := 0; i < 80; i++ {
		f.push(t, "message.created", localLiveRow("elsewhere", fmt.Sprint(i+10), "unlisted words"))
	}
	f.push(t, "message.created", localLiveRow("last", "100", "unlisted words"))
	deadline := time.Now().Add(4 * time.Second)
	for !strings.Contains(f.logs.String(), "channel=last") {
		if time.Now().After(deadline) {
			t.Fatal("unlisted lines were not read during the run")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	f.waitFence(t, 2)
	if f.posts.Load() != 1 || f.opens.Load() != 1 {
		t.Fatalf("posts=%d streams=%d", f.posts.Load(), f.opens.Load())
	}
}
func TestEventRunClosingFenceConsumesInRunLinesAndHeldHTTPResponse(t *testing.T) {
	calls := make(chan call, 4)
	release := make(chan struct{})
	var runs atomic.Int64
	f := newLiveRig(t, eventRunner(func(_ context.Context, input string, history []window.Exchange, _ processor.Chat) (processor.Result, error) {
		calls <- call{input: input, history: history}
		if runs.Add(1) == 1 {
			<-release
		}
		return processor.Result{Reply: fmt.Sprintf("reply %d", runs.Load())}, nil
	}), nil)
	f.push(t, "message.created", liveRow("1", "first trigger"))
	awaitLiveRun(t, calls)
	f.push(t, "message.created", liveRow("2", "during blocked model"))
	f.holdFence.Store(true)
	close(release)
	f.waitFence(t, 2)
	f.push(t, "message.created", liveRow("3", "after producer fence"))
	got := awaitLiveRun(t, calls)
	if got.input != "Mara: after producer fence" {
		t.Fatal("in-run queued line became follow-up input")
	}
	found := false
	for _, exchange := range got.history {
		found = found || strings.Contains(exchange.Input, "during blocked model")
	}
	if !found || f.history.Load() != 1 {
		t.Fatal("closing fence lost context or fetched history")
	}
}
func TestEventRunClosingFenceKeepsDuringRunLineAsContextAndLogsItsId(t *testing.T) {
	calls := make(chan call, 4)
	release := make(chan struct{})
	f := newLiveRig(t, eventRunner(func(_ context.Context, _ string, _ []window.Exchange, _ processor.Chat) (processor.Result, error) {
		calls <- call{}
		<-release
		return processor.Result{Reply: "reply"}, nil
	}), nil)
	f.push(t, "message.created", liveRow("1", "first trigger"))
	awaitLiveRun(t, calls)
	f.push(t, "message.created", liveRow("2", "during blocked model"))
	close(release)
	f.waitFence(t, 2)
	select {
	case <-calls:
		t.Fatal("a line written during the run started a follow-up run")
	case <-time.After(2500 * time.Millisecond):
	}
	if !strings.Contains(f.logs.String(), "kept a line written during the run as context") || !strings.Contains(f.logs.String(), "id=2") {
		t.Fatalf("logs = %s, want the consumed line id logged", f.logs.String())
	}
	if strings.Contains(f.logs.String(), "during blocked model") {
		t.Fatalf("logs = %s, want no chat text", f.logs.String())
	}
}
func TestEventRunClosingFenceConsumesEachInRunLineOnItsOwnAndLogsItsId(t *testing.T) {
	calls := make(chan call, 4)
	release := make(chan struct{})
	f := newLiveRig(t, blockFirstRun(release, calls), nil)
	f.push(t, "message.created", liveRow("1", "first trigger"))
	awaitLiveRun(t, calls)
	f.push(t, "message.created", liveRow("2", "first during"))
	f.push(t, "message.created", liveRow("3", "second during"))
	f.push(t, "message.created", liveRowAt("101", "900", "4", "bot echo", time.Now()))
	close(release)
	f.waitFence(t, 2)
	f.push(t, "message.created", liveRow("5", "after"))
	if got := awaitLiveRun(t, calls); got.input != "Mara: after" {
		t.Fatalf("second run input = %q, want only the line written after the run", got.input)
	}
	kept := f.keptLogs()
	if len(kept) != 2 || !strings.HasSuffix(kept[0], "id=2") || !strings.HasSuffix(kept[1], "id=3") {
		t.Fatalf("kept logs = %q, want one entry each for the two human lines", kept)
	}
	for _, line := range kept {
		if !strings.Contains(line, "service=Twitch") || !strings.Contains(line, "channel=101") || strings.Contains(line, "Mara") || strings.Contains(line, "first during") || strings.Contains(line, "second during") {
			t.Fatalf("kept log = %q, want service, channel and id only", line)
		}
	}
}
func TestEventRunClosingFenceNeverLogsTheBotEcho(t *testing.T) {
	calls := make(chan call, 4)
	release := make(chan struct{})
	f := newLiveRig(t, blockFirstRun(release, calls), nil)
	f.push(t, "message.created", liveRow("1", "first trigger"))
	awaitLiveRun(t, calls)
	f.push(t, "message.created", liveRowAt("101", "900", "2", "bot echo", time.Now()))
	close(release)
	f.waitFence(t, 2)
	f.push(t, "message.created", liveRow("3", "after"))
	if got := awaitLiveRun(t, calls); got.input != "Mara: after" {
		t.Fatalf("second run input = %q", got.input)
	}
	if kept := f.keptLogs(); len(kept) != 0 {
		t.Fatalf("kept logs = %q, want none for the bot echo", kept)
	}
}
func TestEventRunLineStampedBeforeTheRunButReadAfterItStartedIsKeptAsContext(t *testing.T) {
	for _, skew := range []time.Duration{-3 * time.Second, 0, 3 * time.Second, 10 * time.Second} {
		t.Run(skew.String(), func(t *testing.T) {
			calls := make(chan call, 4)
			release := make(chan struct{})
			f := newLiveRig(t, blockFirstRun(release, calls), nil)
			f.clock.Store(int64(skew))
			f.push(t, "message.created", liveRow("1", "first trigger"))
			awaitLiveRun(t, calls)
			f.push(t, "message.created", liveRowAt("101", "700", "2", "stamped before", time.Now().Add(-time.Second)))
			close(release)
			f.waitFence(t, 2)
			f.push(t, "message.created", liveRow("3", "after"))
			if got := awaitLiveRun(t, calls); got.input != "Mara: after" {
				t.Fatalf("second run input = %q, want the line read during the run kept as context", got.input)
			}
			if kept := f.keptLogs(); len(kept) != 1 || !strings.HasSuffix(kept[0], "id=2") {
				t.Fatalf("kept logs = %q, want the line stamped before the run", kept)
			}
		})
	}
}
func TestEventRunHistoryLoadedOnReconnectIsNotLoggedAsKeptDuringTheRun(t *testing.T) {
	calls := make(chan call, 4)
	f := newLiveRig(t, eventRunner(func(_ context.Context, input string, history []window.Exchange, _ processor.Chat) (processor.Result, error) {
		calls <- call{input: input, history: history}
		return processor.Result{Reply: "reply"}, nil
	}), nil)
	f.mu.Lock()
	f.rows = []map[string]any{liveRowAt("101", "700", "1", "loaded history", time.Now())}
	f.mu.Unlock()
	f.mu.Lock()
	f.streams[f.current] <- "disconnect"
	f.mu.Unlock()
	f.waitFence(t, 2)
	f.push(t, "message.created", liveRow("2", "after"))
	got := awaitLiveRun(t, calls)
	loaded := false
	for _, exchange := range got.history {
		loaded = loaded || strings.Contains(exchange.Input, "loaded history")
	}
	if !loaded || got.input != "Mara: after" {
		t.Fatalf("input = %q history = %v, want the reconnect history as context and only the new line pending", got.input, got.history)
	}
	if kept := f.keptLogs(); len(kept) != 0 {
		t.Fatalf("kept logs = %q, want none for history loaded on a reconnect", kept)
	}
}
func (f *liveRig) readDelayLogs() []string {
	var read []string
	for _, line := range strings.Split(f.logs.String(), "\n") {
		if strings.Contains(line, "read a live line") {
			read = append(read, line)
		}
	}
	return read
}
func TestReadDelayIsLoggedOncePerLiveHumanLine(t *testing.T) {
	calls := make(chan call, 4)
	release := make(chan struct{})
	f := newLiveRig(t, blockFirstRun(release, calls), nil)
	f.mu.Lock()
	f.rows = []map[string]any{liveRowAt("101", "700", "1", "loaded history", time.Now())}
	f.streams[f.current] <- "disconnect"
	f.mu.Unlock()
	f.waitFence(t, 2)
	f.push(t, "message.created", liveRowAt("101", "900", "2", "bot line", time.Now()))
	f.push(t, "message.created", liveRowAt("101", "700", "3", "human line", time.Now().Add(-90*time.Second)))
	f.push(t, "message.created", liveRowAt("101", "700", "3", "human line", time.Now().Add(-90*time.Second)))
	awaitLiveRun(t, calls)
	f.push(t, "message.created", liveRow("4", "during the run"))
	f.push(t, "message.created", liveRowAt("202", "700", "5", "other channel during the run", time.Now()))
	close(release)
	f.waitFence(t, 3)
	f.push(t, "message.created", liveRow("6", "after the run"))
	awaitLiveRun(t, calls)
	if kept := f.keptLogs(); len(kept) != 1 || !strings.HasSuffix(kept[0], "id=4") {
		t.Fatalf("kept logs = %q, want the line read in the closing fence", kept)
	}
	read := f.readDelayLogs()
	if len(read) != 2 || !strings.Contains(read[0], " id=3 ") || !strings.Contains(read[1], " id=6 ") {
		t.Fatalf("read logs = %q, want one entry each for the two live human lines", read)
	}
	for i, least := range []int{90000, 0} {
		_, value, _ := strings.Cut(read[i], "delayMs=")
		delay, err := strconv.Atoi(value)
		if err != nil || delay < least || delay > least+5000 {
			t.Fatalf("read log = %q, want a delay of about %d ms", read[i], least)
		}
		if !strings.Contains(read[i], "service=Twitch channel=101") || strings.Contains(read[i], "Mara") || strings.Contains(read[i], "human line") || strings.Contains(read[i], "after the run") {
			t.Fatalf("read log = %q, want service, channel, id and delay only", read[i])
		}
	}
}
func TestEventRunEachTurnClosesOnlyItsOwnFence(t *testing.T) {
	calls := make(chan call, 4)
	releases := []chan struct{}{make(chan struct{}), make(chan struct{})}
	var runs atomic.Int64
	f := newLiveRig(t, eventRunner(func(_ context.Context, input string, _ []window.Exchange, _ processor.Chat) (processor.Result, error) {
		calls <- call{input: input}
		n := runs.Add(1)
		if n <= 2 {
			<-releases[n-1]
		}
		return processor.Result{Reply: fmt.Sprintf("reply %d", n)}, nil
	}), nil)
	f.push(t, "message.created", liveRow("1", "trigger"))
	awaitLiveRun(t, calls)
	f.push(t, "message.created", liveRow("2", "during first"))
	close(releases[0])
	f.waitFence(t, 2)
	f.push(t, "message.created", liveRow("3", "between"))
	if got := awaitLiveRun(t, calls); got.input != "Mara: between" {
		t.Fatalf("second run input = %q, want only the line written after the first run", got.input)
	}
	f.push(t, "message.created", liveRow("4", "during second"))
	close(releases[1])
	f.waitFence(t, 3)
	f.push(t, "message.created", liveRow("5", "last"))
	if got := awaitLiveRun(t, calls); got.input != "Mara: last" {
		t.Fatalf("third run input = %q, want only the line written after the second run", got.input)
	}
	kept := f.keptLogs()
	if len(kept) != 2 || !strings.HasSuffix(kept[0], "id=2") || !strings.HasSuffix(kept[1], "id=4") {
		t.Fatalf("kept logs = %q, want one entry per turn", kept)
	}
}
func TestEventRunReDeliveredLineInTheClosingFenceIsNeitherConsumedTwiceNorLogged(t *testing.T) {
	calls := make(chan call, 4)
	release := make(chan struct{})
	f := newLiveRig(t, blockFirstRun(release, calls), nil)
	f.push(t, "message.created", liveRow("1", "first trigger"))
	awaitLiveRun(t, calls)
	row := liveRow("2", "during")
	f.push(t, "message.created", row)
	f.push(t, "message.updated", row)
	close(release)
	f.waitFence(t, 2)
	f.push(t, "message.created", liveRow("3", "after"))
	if got := awaitLiveRun(t, calls); got.input != "Mara: after" {
		t.Fatalf("second run input = %q", got.input)
	}
	if kept := f.keptLogs(); len(kept) != 1 || !strings.HasSuffix(kept[0], "id=2") {
		t.Fatalf("kept logs = %q, want one entry for the re-delivered line", kept)
	}
}
func TestEventRunLineOnAnotherChannelInTheClosingFenceStaysPending(t *testing.T) {
	calls := make(chan call, 4)
	release := make(chan struct{})
	f := newLiveRig(t, blockFirstRun(release, calls), nil)
	f.push(t, "message.created", liveRow("1", "first trigger"))
	awaitLiveRun(t, calls)
	f.push(t, "message.created", liveRowAt("202", "700", "2", "elsewhere", time.Now()))
	close(release)
	f.waitFence(t, 2)
	if got := awaitLiveRun(t, calls); got.input != "Mara: elsewhere" {
		t.Fatalf("second run input = %q, want the line of the other channel", got.input)
	}
	if kept := f.keptLogs(); len(kept) != 0 {
		t.Fatalf("kept logs = %q, want none for a line on another channel", kept)
	}
}
func TestEventRunOverflowCancelsLateModelWithoutPostOrPrivateReview(t *testing.T) {
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	reviewer := &fakeReviewer{calls: make(chan reviewCall, 4)}
	f := newLiveRig(t, eventRunner(func(ctx context.Context, _ string, _ []window.Exchange, _ processor.Chat) (processor.Result, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return processor.Result{Reply: "late unsafe reply"}, nil
	}), reviewer)
	f.push(t, "message.created", liveRow("1", "begin"))
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		t.Fatal("model was not entered")
	}
	for i := 2; i < 67; i++ {
		f.push(t, "message.created", liveRow(fmt.Sprint(i), "queued while blocked"))
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("reader overflow did not cancel active generation")
	}
	close(release)
	f.waitFence(t, 2)
	if f.posts.Load() != 0 {
		t.Fatal("late canceled model invoked public post")
	}
	select {
	case <-reviewer.calls:
		t.Fatal("canceled model offered private review")
	default:
	}
	if f.history.Load() != 2 {
		t.Fatal("gap did not establish exactly one finite reconnect episode")
	}
}
func TestEventRunAcceptedIRCSubmissionOffersReviewExactlyOnce(t *testing.T) {
	calls := make(chan call, 2)
	reviewer := &fakeReviewer{calls: make(chan reviewCall, 4)}
	f := newLiveRig(t, eventRunner(func(_ context.Context, input string, history []window.Exchange, _ processor.Chat) (processor.Result, error) {
		calls <- call{input: input, history: history}
		return processor.Result{Reply: "accepted submission"}, nil
	}), reviewer)
	f.submission.Store(true)
	f.push(t, "message.created", liveRow("1", "speaker evidence"))
	awaitLiveRun(t, calls)
	review := receiveReview(t, reviewer.calls)
	if review.input != "Mara: speaker evidence" {
		t.Fatal("event review lost original speaker input")
	}
	f.waitFence(t, 2)
	f.push(t, "message.updated", liveRow("1", "edited speaker evidence"))
	select {
	case <-reviewer.calls:
		t.Fatal("recovery/edit replayed private review")
	case <-time.After(30 * time.Millisecond):
	}
	if f.posts.Load() != 1 || f.history.Load() != 1 {
		t.Fatal("accepted submission replayed post or polled")
	}
}

func TestEventRunPostGapDoesNotReplayUnknownPublicAttempt(t *testing.T) {
	reviewer := &fakeReviewer{calls: make(chan reviewCall, 4)}
	f := newLiveRig(t, eventRunner(func(context.Context, string, []window.Exchange, processor.Chat) (processor.Result, error) {
		return processor.Result{Reply: "single attempt"}, nil
	}), reviewer)
	f.holdPost.Store(true)
	f.push(t, "message.created", liveRow("1", "start public attempt"))
	select {
	case <-f.posted:
	case <-time.After(4 * time.Second):
		t.Fatal("public attempt was not dispatched")
	}
	f.mu.Lock()
	stream := f.streams[f.current]
	f.mu.Unlock()
	stream <- "disconnect"
	f.waitFence(t, 2)
	if f.posts.Load() != 1 {
		t.Fatal("unknown public outcome was replayed after reconnect")
	}
	select {
	case <-reviewer.calls:
		t.Fatal("unknown public outcome offered private review")
	default:
	}
}
func TestEventRunUnreadableUpdatesAndRecoveryHistoryAreContextSafe(t *testing.T) {
	calls := make(chan call, 4)
	f := newLiveRig(t, eventRunner(func(_ context.Context, input string, history []window.Exchange, _ processor.Chat) (processor.Result, error) {
		calls <- call{input: input, history: history}
		return processor.Result{Silent: true, Chosen: true}, nil
	}), nil)
	blank := liveRow("1", "  ")
	readable := liveRow("1", "first readable observation")
	readable["time"] = blank["time"]
	f.push(t, "message.created", blank)
	f.push(t, "message.updated", readable)
	if got := awaitLiveRun(t, calls); got.input != "Mara: first readable observation" {
		t.Fatal("first readable transition lost")
	}
	f.waitFence(t, 2)
	f.mu.Lock()
	f.rows = []map[string]any{readable, liveRow("2", "outage message")}
	stream := f.streams[f.current]
	f.mu.Unlock()
	stream <- "disconnect"
	f.waitFence(t, 3)
	f.push(t, "message.updated", liveRow("999", "unknown old edit"))
	f.push(t, "message.created", liveRow("3", "post recovery reaction"))
	got := awaitLiveRun(t, calls)
	if got.input != "Mara: post recovery reaction" {
		t.Fatal("outage history or unknown update became new pending work")
	}
	found := false
	for _, entry := range got.history {
		found = found || strings.Contains(entry.Input, "outage message")
	}
	if !found {
		t.Fatal("finite reconnect history was not retained as context")
	}
	if f.history.Load() != 2 || f.posts.Load() != 0 {
		t.Fatal("recovery added discovery polling or silent public post")
	}
}
func TestEventRunSilentAndFailedOutcomesDoNotOfferPrivateReview(t *testing.T) {
	for _, mode := range []string{"silent", "run failed", "post failed"} {
		t.Run(mode, func(t *testing.T) {
			reviewer := &fakeReviewer{calls: make(chan reviewCall, 4)}
			f := newLiveRig(t, eventRunner(func(context.Context, string, []window.Exchange, processor.Chat) (processor.Result, error) {
				if mode == "run failed" {
					return processor.Result{}, errors.New("synthetic failure")
				}
				if mode == "silent" {
					return processor.Result{Silent: true, Chosen: true}, nil
				}
				return processor.Result{Reply: "outcome reply"}, nil
			}), reviewer)
			f.failPost.Store(mode == "post failed")
			f.push(t, "message.created", liveRow("1", "outcome trigger"))
			f.waitFence(t, 2)
			select {
			case <-reviewer.calls:
				t.Fatal("unsuccessful turn offered review")
			default:
			}
			want := int64(1)
			if mode == "silent" {
				want = 0
			}
			if f.posts.Load() != want || f.history.Load() != 1 {
				t.Fatal("failed/silent event turn posted or polled unexpectedly")
			}
		})
	}
}
