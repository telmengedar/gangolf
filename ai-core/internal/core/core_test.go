package core_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/core"
	"github.com/telmengedar/gangolf/ai-core/internal/messages"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

const (
	settleTime   = 2 * time.Second
	overlapTime  = 10 * time.Second
	sevenMinutes = 7 * time.Minute
	pollInterval = 2 * time.Second
)

var (
	start   = time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	channel = window.Key{Service: "twitch", Channel: "stream"}
)

type posted struct {
	key  window.Key
	text string
}

type call struct {
	input   string
	history []window.Exchange
	chat    processor.Chat
}

type fakeMessages struct {
	clock     *time.Time
	store     []window.Line
	froms     []time.Time
	posts     []posted
	listErr   error
	listErrs  int
	postErr   error
	onList    func(n int)
	onPost    func()
	echoPosts bool
}

func (f *fakeMessages) List(_ context.Context, from time.Time) ([]window.Line, error) {
	f.froms = append(f.froms, from)
	if f.onList != nil {
		f.onList(len(f.froms))
	}
	if f.listErrs > 0 {
		f.listErrs--
		return nil, errors.New("list failed")
	}
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []window.Line
	for _, line := range f.store {
		if !line.Time.Before(from) {
			out = append(out, line)
		}
	}
	return out, nil
}

func (f *fakeMessages) Post(_ context.Context, key window.Key, text string) (messages.Receipt, error) {
	f.posts = append(f.posts, posted{key: key, text: text})
	if f.onPost != nil {
		f.onPost()
	}
	if f.postErr != nil {
		var submission *messages.UnconfirmedSubmission
		if errors.As(f.postErr, &submission) {
			return messages.Receipt{ID: submission.ID, RequestKey: submission.RequestKey}, f.postErr
		}
		return messages.Receipt{}, f.postErr
	}
	if f.echoPosts {
		f.store = append(f.store, window.Line{Key: key, Own: true, SourceMessageID: fmt.Sprintf("fixture-%d", len(f.posts)), Speaker: "GangolfBot", Text: text, Time: *f.clock})
	}
	return messages.Receipt{MessageID: fmt.Sprintf("fixture-%d", len(f.posts))}, nil
}

func (f *fakeMessages) add(key window.Key, speaker, text string, at time.Time) {
	f.store = append(f.store, window.Line{Key: key, Own: strings.EqualFold(speaker, "GangolfBot"), Speaker: speaker, Text: text, Time: at})
}

type fakeRunner struct {
	calls   []call
	result  processor.Result
	results []processor.Result
	err     error
	during  func()
}

func (f *fakeRunner) Run(_ context.Context, input string, history []window.Exchange, chat processor.Chat) (processor.Result, error) {
	f.calls = append(f.calls, call{input: input, history: history, chat: chat})
	if f.during != nil {
		f.during()
	}
	if f.err != nil {
		return processor.Result{}, f.err
	}
	if len(f.results) > 0 {
		result := f.results[0]
		f.results = f.results[1:]
		return result, nil
	}
	if f.result.Reply == "an answer" && len(f.calls) > 1 {
		return processor.Result{Reply: fmt.Sprintf("mock answer %d", len(f.calls))}, nil
	}
	return f.result, nil
}

type rig struct {
	clock    time.Time
	messages *fakeMessages
	runner   *fakeRunner
	core     *core.Core
	logs     *bytes.Buffer
}

func selfRoutes(keys ...window.Key) map[window.Key][]window.Key {
	routes := make(map[window.Key][]window.Key, len(keys))
	for _, key := range keys {
		routes[key] = []window.Key{key}
	}
	return routes
}

func newRig(t *testing.T, channels ...window.Key) *rig {
	t.Helper()
	if len(channels) == 0 {
		channels = []window.Key{channel}
	}
	return newRoutedRig(t, selfRoutes(channels...))
}

func newRoutedRig(t *testing.T, routes map[window.Key][]window.Key) *rig {
	t.Helper()
	return newConfiguredRig(t, core.Config{Routes: routes})
}

func newConfiguredRig(t *testing.T, cfg core.Config) *rig {
	t.Helper()
	cfg.BotName = "GangolfBot"
	r := &rig{clock: start, runner: &fakeRunner{result: processor.Result{Reply: "an answer"}}, logs: &bytes.Buffer{}}
	r.messages = &fakeMessages{clock: &r.clock, echoPosts: true}
	log := slog.New(slog.NewTextHandler(r.logs, nil))
	r.core = core.New(cfg, r.messages, r.runner, log, func() time.Time { return r.clock })
	return r
}

func (r *rig) advance(d time.Duration) { r.clock = r.clock.Add(d) }

func (r *rig) bootstrap(t *testing.T) {
	t.Helper()
	if err := r.core.Bootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) tick() { r.core.Tick(context.Background()) }

func (r *rig) settle() {
	r.advance(settleTime)
	r.tick()
}

func TestBurstYieldsOneTurn(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "rugenforth", "hey gangolf", r.clock)
	r.messages.add(channel, "vesper", "he is asleep", r.clock)
	r.messages.add(channel, "dapper", "no he is not", r.clock)

	r.tick()
	r.settle()
	r.advance(pollInterval)
	r.tick()

	if len(r.runner.calls) != 1 {
		t.Fatalf("runs = %d, want one turn for the whole burst", len(r.runner.calls))
	}
	if got := r.runner.calls[0].input; got != "rugenforth: hey gangolf\nvesper: he is asleep\ndapper: no he is not" {
		t.Fatalf("input = %q", got)
	}
	if len(r.messages.posts) != 1 || r.messages.posts[0] != (posted{key: channel, text: "an answer"}) {
		t.Fatalf("posts = %+v, want the reply in the turn's channel", r.messages.posts)
	}
}

func TestNothingIsAnsweredBeforeTheChannelHasSettled(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "hello", r.clock)

	r.tick()
	r.advance(settleTime - time.Nanosecond)
	r.tick()

	if len(r.runner.calls) != 0 {
		t.Fatalf("runs = %d, want none before the settle time", len(r.runner.calls))
	}
	r.advance(time.Nanosecond)
	r.tick()
	if len(r.runner.calls) != 1 {
		t.Fatalf("runs = %d, want one at the settle time", len(r.runner.calls))
	}
}

func TestBootstrapMarksEverythingAnsweredAndKeepsItAsContext(t *testing.T) {
	r := newRig(t)
	r.messages.add(channel, "vesper", "an old question", start.Add(-2*time.Minute))
	r.messages.add(channel, "dapper", "another one", start.Add(-time.Minute))
	r.bootstrap(t)

	r.settle()
	r.settle()
	if len(r.runner.calls) != 0 {
		t.Fatalf("runs = %d, want old lines never answered", len(r.runner.calls))
	}
	r.messages.add(channel, "rugenforth", "fresh question", r.clock)
	r.tick()
	r.settle()

	if len(r.runner.calls) != 1 {
		t.Fatalf("runs = %d, want one", len(r.runner.calls))
	}
	call := r.runner.calls[0]
	if call.input != "rugenforth: fresh question" {
		t.Fatalf("input = %q", call.input)
	}
	if len(call.history) != 1 || call.history[0].Input != "vesper: an old question\ndapper: another one" {
		t.Fatalf("history = %+v, want the old lines as context", call.history)
	}
}

func TestLinesOlderThanSevenMinutesLeaveTheContext(t *testing.T) {
	r := newRig(t)
	r.messages.add(channel, "vesper", "stale chatter", start.Add(-6*time.Minute))
	r.bootstrap(t)
	r.advance(5 * time.Minute)
	r.messages.add(channel, "dapper", "fresh question", r.clock)

	r.tick()
	r.settle()

	if len(r.runner.calls) != 1 || len(r.runner.calls[0].history) != 0 {
		t.Fatalf("calls = %+v, want the stale line gone from the context", r.runner.calls)
	}
}

func TestBootstrapReachesBackSevenMinutes(t *testing.T) {
	r := newRig(t)

	r.bootstrap(t)

	if len(r.messages.froms) != 1 || !r.messages.froms[0].Equal(start.Add(-sevenMinutes)) {
		t.Fatalf("bootstrap from = %v, want seven minutes before now", r.messages.froms)
	}
}

func TestRunRetriesTheBootstrapUntilItSucceedsBeforeAnsweringAnything(t *testing.T) {
	r := newRig(t)
	r.messages.add(channel, "vesper", "an old question", start.Add(-time.Minute))
	r.messages.listErrs = 2
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.messages.onList = func(n int) {
		r.advance(3 * time.Second)
		if n >= 7 {
			cancel()
		}
	}

	done := make(chan struct{})
	go func() {
		r.core.RunFixture(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop when its context ended")
	}

	if len(r.messages.froms) < 7 {
		t.Fatalf("polls = %d, want the bootstrap retried and ticks to follow", len(r.messages.froms))
	}
	if len(r.runner.calls) != 0 {
		t.Fatalf("runs = %d, want the old line never answered after a retried bootstrap", len(r.runner.calls))
	}
}

func TestCursorFollowsTheNewestServerTimeWithAnOverlap(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	newest := start.Add(30 * time.Second)
	r.messages.add(channel, "vesper", "hello", newest)
	r.advance(time.Minute)

	r.tick()
	r.tick()

	if got := r.messages.froms[len(r.messages.froms)-1]; !got.Equal(newest.Add(-overlapTime)) {
		t.Fatalf("from = %v, want the newest line time minus the overlap", got)
	}
	if got := r.messages.froms[1]; !got.Equal(start.Add(-sevenMinutes)) {
		t.Fatalf("from before any line = %v, want the bootstrap start", got)
	}
}

func TestRepolledLineIsNotAnsweredTwice(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "hello", r.clock)

	r.tick()
	r.settle()
	for i := 0; i < 4; i++ {
		r.advance(pollInterval)
		r.tick()
	}

	if len(r.runner.calls) != 1 {
		t.Fatalf("runs = %d, want the re-polled line answered once", len(r.runner.calls))
	}
	r.advance(20 * time.Second)
	r.messages.add(channel, "rugenforth", "fresh question", r.clock)
	r.tick()
	r.settle()
	if len(r.runner.calls) != 2 || r.runner.calls[1].input != "rugenforth: fresh question" {
		t.Fatalf("calls = %+v, want the next turn to hold only the fresh line", r.runner.calls)
	}
}

func TestLateCommittedRowInsideTheOverlapIsStillAnswered(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.advance(5 * time.Second)
	r.messages.add(channel, "vesper", "newer row", r.clock)
	r.tick()
	r.settle()
	r.messages.add(channel, "dapper", "late row", r.clock.Add(-9*time.Second))

	r.tick()
	r.settle()

	if len(r.runner.calls) != 2 || r.runner.calls[1].input != "dapper: late row" {
		t.Fatalf("calls = %+v, want the late row answered in its own turn", r.runner.calls)
	}
}

func TestCursorNeverMovesBackwards(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	newest := start.Add(30 * time.Second)
	r.messages.add(channel, "vesper", "newest", newest)
	r.messages.add(channel, "dapper", "older", newest.Add(-5*time.Second))
	r.advance(time.Minute)
	r.tick()

	r.tick()

	if got := r.messages.froms[len(r.messages.froms)-1]; !got.Equal(newest.Add(-overlapTime)) {
		t.Fatalf("from = %v, want the cursor to stay at the newest time seen", got)
	}
}

func TestPollFailureKeepsTheCursor(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	newest := start.Add(30 * time.Second)
	r.messages.add(channel, "vesper", "hello", newest)
	r.advance(time.Minute)
	r.tick()
	r.messages.listErr = errors.New("api down")

	r.tick()
	r.messages.listErr = nil
	r.tick()

	if got := r.messages.froms[len(r.messages.froms)-1]; !got.Equal(newest.Add(-overlapTime)) {
		t.Fatalf("from = %v, want the cursor unchanged by the failed poll", got)
	}
	if !strings.Contains(r.logs.String(), "poll failed") {
		t.Fatalf("logs = %s, want the failure logged", r.logs.String())
	}
}

func TestPollFailureStillAnswersWhatHasAlreadySettled(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "hello", r.clock)
	r.tick()
	r.messages.listErr = errors.New("api down")

	r.settle()

	if len(r.runner.calls) != 1 {
		t.Fatalf("runs = %d, want the settled line answered despite the failed poll", len(r.runner.calls))
	}
}

func TestOnlyAllowListedChannelsAreAnswered(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(window.Key{Service: "twitch", Channel: "elsewhere"}, "vesper", "not for you", r.clock)
	r.messages.add(window.Key{Service: "discord", Channel: "stream"}, "vesper", "wrong service", r.clock)

	r.tick()
	r.settle()

	if len(r.runner.calls) != 0 || len(r.messages.posts) != 0 {
		t.Fatalf("runs = %d posts = %d, want none outside the allow-list", len(r.runner.calls), len(r.messages.posts))
	}
}

func TestOtherChannelsStillAdvanceTheCursor(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	newest := start.Add(40 * time.Second)
	r.messages.add(window.Key{Service: "twitch", Channel: "elsewhere"}, "vesper", "busy elsewhere", newest)
	r.advance(time.Minute)
	r.tick()

	r.tick()

	if got := r.messages.froms[len(r.messages.froms)-1]; !got.Equal(newest.Add(-overlapTime)) {
		t.Fatalf("from = %v, want the cursor to follow every channel", got)
	}
}

func TestReplyGoesBackToTheChannelOfTheTurn(t *testing.T) {
	other := window.Key{Service: "discord", Channel: "general"}
	r := newRig(t, channel, other)
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(other, "vesper", "hello from discord", r.clock)

	r.tick()
	r.settle()

	if len(r.messages.posts) != 1 || r.messages.posts[0].key != other {
		t.Fatalf("posts = %+v, want the reply in the discord channel", r.messages.posts)
	}
}

func TestOneChannelIsAnsweredPerTick(t *testing.T) {
	other := window.Key{Service: "discord", Channel: "general"}
	r := newRig(t, channel, other)
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "first channel", r.clock)
	r.messages.add(other, "dapper", "second channel", r.clock.Add(time.Millisecond))
	r.tick()

	r.settle()
	if len(r.runner.calls) != 1 {
		t.Fatalf("runs after one tick = %d, want one", len(r.runner.calls))
	}
	r.advance(pollInterval)
	r.tick()

	if len(r.runner.calls) != 2 {
		t.Fatalf("runs after two ticks = %d, want both channels answered", len(r.runner.calls))
	}
}

func TestTurn_FailedPrimary_ExhaustsOneRecoveryAndConsumesBatch(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "hello", r.clock)
	r.runner.err = errors.New("model_unavailable")
	r.tick()

	r.settle()
	r.advance(pollInterval)
	r.tick()
	r.settle()

	if len(r.runner.calls) != 2 {
		t.Fatalf("runs = %d, want only one bounded recovery", len(r.runner.calls))
	}
	if len(r.messages.posts) != 1 || r.messages.posts[0].text != core.SafeFallback {
		t.Fatalf("posts = %+v, want one exact neutral fallback", r.messages.posts)
	}
	if !strings.Contains(r.logs.String(), "run failed") {
		t.Fatalf("logs = %s, want the failure logged", r.logs.String())
	}
}

func TestPostFailureIsLoggedAndNeverRetried(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "hello", r.clock)
	r.messages.postErr = errors.New("post timed out")
	r.tick()

	r.settle()
	r.advance(pollInterval)
	r.tick()
	r.settle()

	if len(r.messages.posts) != 1 {
		t.Fatalf("posts = %d, want exactly one attempt", len(r.messages.posts))
	}
	if !strings.Contains(r.logs.String(), "post failed") {
		t.Fatalf("logs = %s, want the failure logged", r.logs.String())
	}
}

func TestLeadingBangsAreStrippedFromTheReply(t *testing.T) {
	r := newRig(t)
	r.runner.result = processor.Result{Reply: "  !! !shout hello there  "}
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "say it", r.clock)

	r.tick()
	r.settle()

	if len(r.messages.posts) != 1 || r.messages.posts[0].text != "shout hello there" {
		t.Fatalf("posts = %+v, want the reply without leading bangs", r.messages.posts)
	}
}

func TestBangsInsideTheReplyAreKept(t *testing.T) {
	r := newRig(t)
	r.runner.result = processor.Result{Reply: "Hello! Nice to see you!"}
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "hi", r.clock)

	r.tick()
	r.settle()

	if len(r.messages.posts) != 1 || r.messages.posts[0].text != "Hello! Nice to see you!" {
		t.Fatalf("posts = %+v, want inner and trailing bangs untouched", r.messages.posts)
	}
}

func TestAReplyOfOnlyBangsPostsSafeFallback(t *testing.T) {
	r := newRig(t)
	r.runner.result = processor.Result{Reply: "!!!"}
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "hi", r.clock)

	r.tick()
	r.settle()

	if len(r.messages.posts) != 1 || r.messages.posts[0].text != core.SafeFallback {
		t.Fatalf("posts = %+v, want exact fallback for an empty reply", r.messages.posts)
	}
}

func postedFor(t *testing.T, reply string) []posted {
	t.Helper()
	return postedAs(t, "GangolfBot", reply)
}

func postedAs(t *testing.T, botName, reply string) []posted {
	t.Helper()
	r := newRig(t)
	log := slog.New(slog.NewTextHandler(r.logs, nil))
	r.core = core.New(core.Config{Routes: selfRoutes(channel), BotName: botName}, r.messages, r.runner, log, func() time.Time { return r.clock })
	r.runner.result = processor.Result{Reply: reply}
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "hi", r.clock)
	r.tick()
	r.settle()
	return r.messages.posts
}

func TestOwnSpeakerLabelIsStrippedFromTheStartOfTheReply(t *testing.T) {
	cases := map[string]string{
		"Gangolf: what's the point?": "what's the point?",
		"GangolfBot: hello":          "hello",
		"gangolf:hello":              "hello",
		"GANGOLFBOT:   hello":        "hello",
		"  Gangolf: hello  ":         "hello",
		"Gangolf: GangolfBot: hello": "hello",
		"Gangolf: !shout hello":      "shout hello",
		"!Gangolf: hello":            "hello",
		"Gangolf:\n\nhello":          "hello",
	}
	for reply, want := range cases {
		posts := postedFor(t, reply)
		if len(posts) != 1 || posts[0].text != want {
			t.Errorf("reply %q: posts = %+v, want %q", reply, posts, want)
		}
	}
}

func TestSpeakerLabelInsideTheReplyIsKept(t *testing.T) {
	cases := []string{
		"He said Gangolf: hello",
		"Gangolf is here: hello",
		"Gangolfs: hello",
		"Gangolf",
		"Another: Gangolf: hello",
	}
	for _, reply := range cases {
		posts := postedFor(t, reply)
		if len(posts) != 1 || posts[0].text != reply {
			t.Errorf("reply %q: posts = %+v, want it untouched", reply, posts)
		}
	}
}

func TestAReplyOfOnlyTheSpeakerLabelPostsSafeFallback(t *testing.T) {
	for _, reply := range []string{"Gangolf:", "GangolfBot:  ", "Gangolf: GangolfBot:\n", "Gangolf: !!"} {
		if posts := postedFor(t, reply); len(posts) != 1 || posts[0].text != core.SafeFallback {
			t.Errorf("reply %q: posts = %+v, want exact fallback", reply, posts)
		}
	}
}

func TestConfiguredBotNameLabelIsStripped(t *testing.T) {
	cases := map[string]string{
		"Gandalf: hi":          "hi",
		"gANDALF:hi":           "hi",
		"Gangolf: Gandalf: hi": "hi",
		"GangolfBot: hi":       "GangolfBot: hi",
		"He said Gandalf: hi":  "He said Gandalf: hi",
	}
	for reply, want := range cases {
		posts := postedAs(t, "Gandalf", reply)
		if len(posts) != 1 || posts[0].text != want {
			t.Errorf("reply %q: posts = %+v, want %q", reply, posts, want)
		}
	}
}

func TestLabelMatchIgnoresCaseInAnyPosition(t *testing.T) {
	for _, reply := range []string{"gangolfBot: hi", "GangolfBOT: hi", "gAngolf: hi"} {
		posts := postedFor(t, reply)
		if len(posts) != 1 || posts[0].text != "hi" {
			t.Errorf("reply %q: posts = %+v, want %q", reply, posts, "hi")
		}
	}
}

func TestEmptyBotNameNeverStripsALeadingColon(t *testing.T) {
	posts := postedAs(t, "", ":) hi")
	if len(posts) != 1 || posts[0].text != ":) hi" {
		t.Fatalf("posts = %+v, want the reply untouched", posts)
	}
}

func TestTurn_MixedSilence_RecoversThenConsumesTheBatch(t *testing.T) {
	r := newRig(t)
	r.runner.result = processor.Result{Reply: "Sorry, I could not put an answer together.", Silent: true}
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "hi", r.clock)
	r.tick()

	r.settle()
	r.advance(pollInterval)
	r.tick()
	r.settle()

	if len(r.messages.posts) != 1 || r.messages.posts[0].text != core.SafeFallback {
		t.Fatalf("posts = %+v, want neutral after unsuccessful silence", r.messages.posts)
	}
	if len(r.runner.calls) != 2 {
		t.Fatalf("runs = %d, want one bounded recovery and no new turn", len(r.runner.calls))
	}
}

func turnLogFor(t *testing.T, result processor.Result) (*rig, string) {
	t.Helper()
	r := newRig(t)
	r.runner.result = result
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "hi", r.clock)
	r.tick()
	r.settle()
	for _, line := range strings.Split(r.logs.String(), "\n") {
		if strings.Contains(line, "msg=turn") {
			return r, line
		}
	}
	t.Fatalf("logs = %s, want a turn line", r.logs.String())
	return r, ""
}

func TestTurnLogTellsEveryOutcomeApart(t *testing.T) {
	cases := []struct {
		name   string
		result processor.Result
		want   string
		silent string
		posts  int
	}{
		{"chosen silence", processor.Result{Silent: true, Chosen: true}, "outcome=chose-silence", "silent=true", 0},
		{"failed turn", processor.Result{Reply: "Sorry, I could not put an answer together.", Silent: true, Failed: true}, "outcome=neutral-degraded", "silent=false", 1},
		{"blank reply", processor.Result{Silent: true}, "outcome=neutral-degraded", "silent=false", 1},
		{"reply that sanitises to nothing", processor.Result{Reply: "GangolfBot:"}, "outcome=neutral-degraded", "silent=false", 1},
		{"reply", processor.Result{Reply: "an answer"}, "outcome=replied", "silent=false", 1},
	}
	for _, c := range cases {
		r, line := turnLogFor(t, c.result)
		if !strings.Contains(line, c.want) || !strings.Contains(line, c.silent) {
			t.Errorf("%s: turn line = %s, want %s and %s", c.name, line, c.want, c.silent)
		}
		if len(r.messages.posts) != c.posts {
			t.Errorf("%s: posts = %+v, want %d", c.name, r.messages.posts, c.posts)
		}
	}
}

func TestTurn_ChosenSilenceWithReply_RejectsAttachedReply(t *testing.T) {
	r, line := turnLogFor(t, processor.Result{Reply: "left over text", Silent: true, Chosen: true})

	if len(r.messages.posts) != 1 || r.messages.posts[0].text != core.SafeFallback || !strings.Contains(line, "outcome=neutral-degraded") {
		t.Fatalf("posts = %+v line = %s, want the mixed result replaced by neutral", r.messages.posts, line)
	}
}

func TestTurn_IntentionalSilence_RetainsReplylessHistory(t *testing.T) {
	r := newRig(t)
	r.runner.result = processor.Result{Silent: true, Chosen: true}
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "quiet chatter", r.clock)
	r.tick()
	r.settle()
	r.runner.result = processor.Result{Reply: "now I speak"}
	r.advance(time.Second)
	r.messages.add(channel, "dapper", "gangolf?", r.clock)
	r.tick()

	r.settle()

	if len(r.runner.calls) != 2 {
		t.Fatalf("runs = %d, want two", len(r.runner.calls))
	}
	history := r.runner.calls[1].history
	if len(history) != 1 || history[0].Input != "vesper: quiet chatter" || history[0].Reply != "" {
		t.Fatalf("history = %+v, want the unanswered line as a reply-less exchange", history)
	}
}

func TestKeyNeverReachesTheLogs(t *testing.T) {
	const key = "keyid.topsecretvalue"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "rejected "+r.Header.Get("Authorization"))
	}))
	defer server.Close()
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	client := messages.New(server.URL, key, "GangolfBot", server.Client(), log)
	runner := &fakeRunner{}
	c := core.New(core.Config{Routes: selfRoutes(channel), BotName: "GangolfBot"}, client, runner, log, func() time.Time { return start })

	c.Tick(context.Background())
	_ = c.Bootstrap(context.Background())

	if logs.Len() == 0 {
		t.Fatal("expected the failed poll to be logged")
	}
	if strings.Contains(logs.String(), key) || strings.Contains(logs.String(), "topsecretvalue") {
		t.Fatalf("logs leaked the key: %s", logs.String())
	}
}

func TestTurnLogCarriesCountsButNoMessageText(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "a very private sentence", r.clock)

	r.tick()
	r.settle()

	logs := r.logs.String()
	if !strings.Contains(logs, "inputBytes") || strings.Contains(logs, "private sentence") || strings.Contains(logs, "an answer") {
		t.Fatalf("logs = %s, want sizes only and no message text", logs)
	}
}

func TestRepeatedAnswerGetsOneReaskAndCanThenBePosted(t *testing.T) {
	r := newRig(t)
	r.messages.add(channel, "vesper", "old question", r.clock.Add(-time.Minute))
	r.messages.add(channel, "GangolfBot", "We have this already!", r.clock.Add(-time.Minute+time.Second))
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Reply: "\"we   have this already\"."}, {Reply: "A new answer."}}
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "new question", r.clock)
	r.tick()
	r.settle()

	if len(r.runner.calls) != 2 || r.runner.calls[1].input != r.runner.calls[0].input {
		t.Fatalf("calls = %+v, want a single corrective re-ask", r.runner.calls)
	}
	if len(r.messages.posts) != 1 || r.messages.posts[0].text != "A new answer." {
		t.Fatalf("posts = %+v, want the non-repeated retry", r.messages.posts)
	}
	if !strings.Contains(r.logs.String(), "outcome=repeat-reask") {
		t.Fatalf("logs = %s, want observable re-ask", r.logs.String())
	}
}

func TestRepeatComparisonUsesUnicodeCaselessMatching(t *testing.T) {
	r := newRig(t)
	r.messages.add(channel, "vesper", "old question", r.clock.Add(-time.Minute))
	r.messages.add(channel, "GangolfBot", "ΟΣ", r.clock.Add(-time.Minute+time.Second))
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Reply: "οσ"}, {Reply: "a fresh answer"}}
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "new question", r.clock)
	r.tick()
	r.settle()

	if len(r.runner.calls) != 2 || r.runner.calls[1].input != r.runner.calls[0].input {
		t.Fatalf("calls = %+v, want Unicode caseless repeat to trigger a re-ask", r.runner.calls)
	}
	if len(r.messages.posts) != 1 || r.messages.posts[0].text != "a fresh answer" {
		t.Fatalf("posts = %+v, want only the fresh answer", r.messages.posts)
	}
}

func TestRepeatedRetryIsWithheldAndMutesLaterPromptForOneHour(t *testing.T) {
	r := newRig(t)
	r.messages.add(channel, "vesper", "old question", r.clock.Add(-time.Minute))
	r.messages.add(channel, "GangolfBot", "same answer", r.clock.Add(-time.Minute+time.Second))
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Reply: "same answer"}, {Reply: "Same   answer!"}}
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "first new question", r.clock)
	r.tick()
	r.settle()
	if len(r.messages.posts) != 1 || r.messages.posts[0].text != core.SafeFallback || !strings.Contains(r.logs.String(), "outcome=repeat-withheld") || !strings.Contains(r.logs.String(), "violations=1") {
		t.Fatalf("posts = %+v, logs = %s, want repeated content withheld, neutral posted, and one violation", r.messages.posts, r.logs.String())
	}

	r.runner.result = processor.Result{Reply: "another fresh answer"}
	r.advance(time.Second)
	r.messages.add(channel, "vesper", "second new question", r.clock)
	r.tick()
	r.settle()
	if len(r.runner.calls) != 3 || !strings.Contains(r.runner.calls[2].input, "currently muted") || !strings.Contains(r.runner.calls[2].input, "1 times in the last hour") {
		t.Fatalf("third call = %+v, want recent violation notice", r.runner.calls)
	}
	if current := r.runner.calls[2].chat.Current; len(current) != 2 || current[1].Speaker != "Notice" || !strings.Contains(current[1].Text, "1 times in the last hour") {
		t.Fatalf("third call chat = %+v, want the notice as the last current entry", r.runner.calls[2].chat)
	}

	r.advance(time.Hour)
	r.messages.add(channel, "vesper", "after decay", r.clock)
	r.tick()
	r.settle()
	if len(r.runner.calls) != 4 || strings.Contains(r.runner.calls[3].input, "currently muted") || len(r.runner.calls[3].chat.Current) != 1 {
		t.Fatalf("fourth call = %+v, want expired violation notice", r.runner.calls)
	}
}

func TestSanitize_StripsSelfSpeechLabel(t *testing.T) {
	cases := map[string]string{
		"Gangolf said: hello there":         "hello there",
		"GangolfBot says:hello there":       "hello there",
		"gangolf REPLIED: hello there":      "hello there",
		"Gangolf replies:   hello there":    "hello there",
		"Gangolf said: Gangolf: hello":      "hello",
		"Gangolf said hello there":          "Gangolf said hello there",
		"He said Gangolf said: hello there": "He said Gangolf said: hello there",
	}
	for reply, want := range cases {
		posts := postedFor(t, reply)
		if len(posts) != 1 || posts[0].text != want {
			t.Errorf("reply %q: posts = %+v, want %q", reply, posts, want)
		}
	}
}

func TestSanitize_SpeechLabelOverAnEchoIsWithheld(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.runner.result = processor.Result{Reply: "Gangolf said: what do you think about the new game"}
	answerTurn(r, "what do you think about the new game")
	if len(r.runner.calls) != 2 || len(r.messages.posts) != 0 {
		t.Fatalf("calls = %d, posts = %+v, want the stripped echo withheld, re-asked once and not posted", len(r.runner.calls), r.messages.posts)
	}
}
