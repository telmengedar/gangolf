package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/messages"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

type recoveryRunner func(context.Context, string, []window.Exchange, processor.Chat) (processor.Result, error)

func (f recoveryRunner) Run(ctx context.Context, input string, history []window.Exchange, chat processor.Chat) (processor.Result, error) {
	return f(ctx, input, history, chat)
}

func recoveryCore(t *testing.T, run recoveryRunner, sink *processSink) (*Core, window.Key) {
	t.Helper()
	now := time.Now()
	key := window.Key{Service: "Twitch", Channel: "101"}
	c := New(Config{BotName: "GangolfBot"}, sink, run, slog.New(slog.NewTextHandler(io.Discard, nil)), func() time.Time { return now })
	c.memoryJobs = make(chan memoryJob, 1)
	c.windows.Ingest([]window.Line{{ID: "1", Key: key, Speaker: "Ada", Text: "Gangolf, answer this question", Time: now}}, now)
	return c, key
}

func TestTurn_RecoveryValidatesOutboundAndSkipsMemory(t *testing.T) {
	for _, tc := range []struct {
		name, reply, want string
		err               error
		silent            bool
		chosen            bool
	}{
		{name: "workflow error", err: errors.New("PRIVATE arbitrary failure"), want: SafeFallback},
		{name: "inner timeout with live parent", err: &processor.ProcessError{Code: "transport", Cause: context.DeadlineExceeded}, want: SafeFallback},
		{name: "blank", reply: " \t ", want: SafeFallback},
		{name: "sanitized blank", reply: "Gangolf:", want: SafeFallback},
		{name: "invalid utf8", reply: string([]byte{0xff}), want: SafeFallback},
		{name: "501 unicode runes", reply: strings.Repeat("界", 501), want: SafeFallback},
		{name: "500 unicode runes", reply: strings.Repeat("界", 500), want: strings.Repeat("界", 500)},
		{name: "newline", reply: "PRIVATE first\nsecond", want: SafeFallback},
		{name: "carriage return", reply: "PRIVATE first\rsecond", want: SafeFallback},
		{name: "nul", reply: "PRIVATE first\x00second", want: SafeFallback},
		{name: "authored fallback", reply: SafeFallback, want: SafeFallback},
		{name: "deliberate silence", silent: true, chosen: true},
		{name: "ambiguous silence", silent: true, want: SafeFallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			sink := &processSink{}
			c, key := recoveryCore(t, recoveryRunner(func(context.Context, string, []window.Exchange, processor.Chat) (processor.Result, error) {
				calls++
				return processor.Result{Reply: tc.reply, Silent: tc.silent, Chosen: tc.chosen}, tc.err
			}), sink)
			var logs strings.Builder
			c.log = slog.New(slog.NewTextHandler(&logs, nil))
			wantCalls := 2
			if tc.want != SafeFallback {
				wantCalls = 1
			}
			if !c.turn(context.Background(), key) || calls != wantCalls {
				t.Fatal("scenario did not consume the bounded generation allowance")
			}
			if tc.want == "" {
				if len(sink.posts) != 0 {
					t.Fatal("intentional silence posted")
				}
			} else if len(sink.posts) != 1 || sink.posts[0] != tc.want {
				t.Fatalf("posts=%q", sink.posts)
			}
			if tc.want == SafeFallback && len(c.memoryJobs) != 0 {
				t.Fatal("degraded turn queued memory")
			}
			if tc.want == SafeFallback && !strings.Contains(logs.String(), "outcome=neutral-degraded") {
				t.Fatal("fallback outcome absent")
			}
			if strings.Contains(logs.String(), "PRIVATE") {
				t.Fatal("private data leaked")
			}
			c.windows.Ingest([]window.Line{{ID: "2", Key: key, Speaker: "Ada", Text: "follow up", Time: c.now().Add(time.Second)}}, c.now().Add(time.Second))
			next := c.windows.Take(key)
			if len(next.History) != 1 || next.History[0].Reply != tc.want {
				t.Fatal("actual submitted reply not retained")
			}
		})
	}
}

func TestTurn_RepeatedNeutralGeneration_UsesTwoCallsPerTurn(t *testing.T) {
	calls := 0
	sink := &processSink{}
	c, key := recoveryCore(t, recoveryRunner(func(context.Context, string, []window.Exchange, processor.Chat) (processor.Result, error) {
		calls++
		return processor.Result{Reply: SafeFallback}, nil
	}), sink)
	if !c.turn(context.Background(), key) {
		t.Fatal("first turn absent")
	}
	c.windows.Ingest([]window.Line{{ID: "2", Key: key, Speaker: "Ada", Text: "Gangolf, try again", Time: c.now().Add(time.Second)}}, c.now().Add(time.Second))
	if !c.turn(context.Background(), key) || calls != 4 || len(sink.posts) != 2 {
		t.Fatalf("calls=%d posts=%q", calls, sink.posts)
	}
	if len(c.memoryJobs) != 0 || len(c.violations[key]) != 0 {
		t.Fatal("fallback reviewed or repeat violation recorded")
	}
}

func TestTurn_RecoveryCancellationForbidsPost(t *testing.T) {
	for _, mode := range []string{"cause canceled", "parent canceled", "repeat canceled"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			sink := &processSink{}
			c, key := recoveryCore(t, recoveryRunner(func(context.Context, string, []window.Exchange, processor.Chat) (processor.Result, error) {
				calls++
				if mode == "repeat canceled" && calls == 1 {
					return processor.Result{Reply: "old reply"}, nil
				}
				if mode == "parent canceled" || mode == "repeat canceled" {
					cancel()
					return processor.Result{Reply: SafeFallback}, nil
				}
				cause := context.Canceled
				return processor.Result{}, &processor.ProcessError{Code: "transport", Cause: fmt.Errorf("wrapped: %w", cause)}
			}), sink)
			if mode == "repeat canceled" {
				c.windows.RecordReply(c.windows.Take(key), "old reply", "", false, c.now(), c.now())
				c.windows.Ingest([]window.Line{{ID: "2", Key: key, Speaker: "Ada", Text: "another question", Time: c.now().Add(time.Second)}}, c.now().Add(time.Second))
			}
			c.turn(ctx, key)
			want := 1
			if mode == "repeat canceled" {
				want = 2
			}
			if calls != want || len(sink.posts) != 0 || len(c.memoryJobs) != 0 {
				t.Fatalf("calls=%d posts=%v memory=%d", calls, sink.posts, len(c.memoryJobs))
			}
		})
	}
}

func TestTurn_FallbackDeliveryNeverRetriesAndRetainsOnlySubmitted(t *testing.T) {
	for _, submitted := range []bool{false, true} {
		t.Run(fmt.Sprint(submitted), func(t *testing.T) {
			calls := 0
			sink := &processSink{postError: errors.New("PRIVATE delivery unknown")}
			if submitted {
				sink.postError = &messages.UnconfirmedSubmission{ID: "7", RequestKey: "fixture-key"}
			}
			c, key := recoveryCore(t, recoveryRunner(func(context.Context, string, []window.Exchange, processor.Chat) (processor.Result, error) {
				calls++
				return processor.Result{}, errors.New("PRIVATE workflow failure")
			}), sink)
			var logs strings.Builder
			c.log = slog.New(slog.NewTextHandler(&logs, nil))
			c.turn(context.Background(), key)
			if calls != 2 || len(sink.posts) != 1 || sink.posts[0] != SafeFallback || len(c.memoryJobs) != 0 {
				t.Fatal("fallback retried or reviewed")
			}
			if submitted && !strings.Contains(logs.String(), "visibility unconfirmed") {
				t.Fatal("visibility semantics lost")
			}
			if strings.Contains(logs.String(), "PRIVATE") {
				t.Fatal("delivery error leaked")
			}
			c.windows.Ingest([]window.Line{{ID: "2", Key: key, Speaker: "Ada", Text: "follow up", Time: c.now().Add(time.Second)}}, c.now().Add(time.Second))
			next := c.windows.Take(key)
			want := ""
			if submitted {
				want = SafeFallback
			}
			if len(next.History) != 1 || next.History[0].Reply != want {
				t.Fatal("ambiguous vs submitted history lost")
			}
		})
	}
}

func TestSafeFallback_IsNeutral_LastResort(t *testing.T) {
	if SafeFallback != "Ich bin da. Was möchtest du besprechen?" {
		t.Fatal("neutral last resort changed")
	}
}

func TestTurn_RepeatRecoveryDoesNotReaskFallback(t *testing.T) {
	for _, reply := range []string{SafeFallback, "", "PRIVATE unsafe\nreply"} {
		t.Run(fmt.Sprintf("bytes_%d", len(reply)), func(t *testing.T) {
			calls := 0
			sink := &processSink{}
			c, key := recoveryCore(t, recoveryRunner(func(context.Context, string, []window.Exchange, processor.Chat) (processor.Result, error) {
				calls++
				if calls == 1 {
					return processor.Result{Reply: "old reply"}, nil
				}
				return processor.Result{Reply: reply}, nil
			}), sink)
			c.windows.RecordReply(c.windows.Take(key), "old reply", "", false, c.now(), c.now())
			c.windows.Ingest([]window.Line{{ID: "2", Key: key, Speaker: "Ada", Text: "Gangolf, another question", Time: c.now().Add(time.Second)}}, c.now().Add(time.Second))
			c.turn(context.Background(), key)
			if calls != 2 || len(sink.posts) != 1 || sink.posts[0] != SafeFallback || len(c.memoryJobs) != 0 || len(c.violations[key]) != 0 {
				t.Fatal("repeat recovery did not deliver neutral line once without memory/reask")
			}
		})
	}
}
