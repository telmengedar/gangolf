package core_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/core"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

type blockingRunner struct{ entered func() }

func (b *blockingRunner) Run(ctx context.Context, _ string, _ []window.Exchange, _ processor.Chat) (processor.Result, error) {
	b.entered()
	<-ctx.Done()
	return processor.Result{}, ctx.Err()
}

func finishes(t *testing.T, what string, run func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		run()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s", what)
	}
}

func TestRunFailureLogsTheDroppedSurplus(t *testing.T) {
	r := newRig(t)
	r.runner.err = errors.New("model_unavailable")
	r.bootstrap(t)
	r.advance(time.Second)
	for i := 0; i < 12; i++ {
		r.messages.add(channel, "vesper", "flood", r.clock.Add(time.Duration(i)*time.Millisecond))
	}
	r.tick()

	r.settle()

	if !strings.Contains(r.logs.String(), "run failed") || !strings.Contains(r.logs.String(), "dropped=2") {
		t.Fatalf("logs = %s, want the failed run to report the two dropped lines", r.logs.String())
	}
}

func TestShutdownDuringAFailingBootstrapStopsTheLoop(t *testing.T) {
	r := newRig(t)
	r.messages.listErr = errors.New("api down")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.messages.onList = func(n int) {
		if n == 3 {
			cancel()
		}
	}

	finishes(t, "run kept retrying the bootstrap after its context ended", func() { r.core.RunFixture(ctx) })

	if len(r.messages.froms) != 3 {
		t.Fatalf("polls = %d, want the loop to stop right after the cancelled attempt", len(r.messages.froms))
	}
}

func TestShutdownDuringARunStopsTheLoop(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	blocker := &blockingRunner{entered: cancel}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := core.New(core.Config{Routes: selfRoutes(channel), BotName: "GangolfBot"}, r.messages, blocker, log, func() time.Time { return r.clock })
	r.messages.onList = func(n int) {
		switch n {
		case 2:
			r.messages.add(channel, "vesper", "hello", r.clock)
		case 3:
			r.advance(3 * time.Second)
		}
	}

	finishes(t, "run kept waiting on the model after its context ended", func() { c.RunFixture(ctx) })

	if len(r.messages.posts) != 0 {
		t.Fatalf("posts = %+v, want nothing posted for an interrupted run", r.messages.posts)
	}
}
