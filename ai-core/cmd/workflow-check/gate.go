package main

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/telmengedar/gangolf/ai-core/internal/core"
)

type gateRecorder struct {
	slog.Handler
	turn     *atomic.Int64
	outcomes map[int]string
}

func (g *gateRecorder) Handle(ctx context.Context, record slog.Record) error {
	if record.Message == core.ChatFactLog {
		record.Attrs(func(attr slog.Attr) bool {
			if attr.Key == "outcome" {
				g.outcomes[int(g.turn.Load())] = attr.Value.String()
			}
			return true
		})
	}
	return g.Handler.Handle(ctx, record)
}
