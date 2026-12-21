package main

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/telmengedar/gangolf/ai-core/internal/core"
)

type gateEntry struct {
	call    int
	outcome string
	repeat  bool
}

type gateRecorder struct {
	slog.Handler
	turn    *atomic.Int64
	gates   map[int][]gateEntry
	reasons map[int]string
}

func (g *gateRecorder) Handle(ctx context.Context, record slog.Record) error {
	turn := int(g.turn.Load())
	switch record.Message {
	case core.ChatFactLog:
		entry := gateEntry{}
		record.Attrs(func(attr slog.Attr) bool {
			switch attr.Key {
			case "call":
				entry.call = int(attr.Value.Int64())
			case "outcome":
				entry.outcome = attr.Value.String()
			case "repeat":
				entry.repeat = attr.Value.Bool()
			}
			return true
		})
		g.gates[turn] = append(g.gates[turn], entry)
	case core.ReaskLog:
		record.Attrs(func(attr slog.Attr) bool {
			if attr.Key == "reason" {
				g.reasons[turn] = attr.Value.String()
			}
			return true
		})
	}
	return g.Handler.Handle(ctx, record)
}
