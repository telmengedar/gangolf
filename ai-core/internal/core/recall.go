package core

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

const (
	// RecallTimeout is how long a reply waits for recall at most.
	RecallTimeout = 1500 * time.Millisecond

	recallThoughts   = 3
	recallQueryBytes = 256
)

// Recaller returns the stored thoughts that fit a query, best first.
type Recaller interface {
	Recall(ctx context.Context, query string) ([]processor.Thought, error)
}

func (c *Core) recall(ctx context.Context, key window.Key, lines []window.Utterance) []string {
	recaller := c.recallers[key]
	if recaller == nil || ctx.Err() != nil {
		return nil
	}
	started := time.Now()
	recallCtx, cancel := context.WithTimeout(ctx, RecallTimeout)
	defer cancel()
	thoughts, err := recaller.Recall(recallCtx, recallQuery(lines))
	if ctx.Err() != nil {
		return nil
	}
	var memories []string
	ids := []int64{}
	level, result := slog.LevelInfo, "none"
	switch {
	case err != nil && recallCtx.Err() != nil:
		level, result = slog.LevelWarn, "slow"
	case err != nil:
		level, result = slog.LevelWarn, "failed"
	default:
		for _, thought := range thoughts {
			text := strings.Join(strings.Fields(thought.Content), " ")
			if text == "" || len(memories) == recallThoughts {
				continue
			}
			memories = append(memories, text)
			ids = append(ids, thought.ID)
		}
		if len(memories) > 0 {
			result = "used"
		}
	}
	fields := []any{"service", key.Service, "channel", key.Channel, "outcome", result, "tookMs", time.Since(started).Milliseconds(), "thoughtIDs", ids}
	if err != nil {
		fields = append(append(fields, "error", err), processFailureFields(err)...)
		if cause := errors.Unwrap(err); cause != nil {
			fields = append(fields, "cause", cause)
		}
	}
	c.log.Log(ctx, level, "recall", fields...)
	return memories
}

func recallQuery(lines []window.Utterance) string {
	rows := make([]string, len(lines))
	for i, line := range lines {
		rows[i] = line.Speaker + ": " + strings.Join(strings.Fields(line.Text), " ")
	}
	for len(rows) > 1 && len(strings.Join(rows, "\n")) > recallQueryBytes {
		rows = rows[1:]
	}
	query := strings.Join(rows, "\n")
	if len(query) <= recallQueryBytes {
		return query
	}
	cut := recallQueryBytes
	for !utf8.RuneStart(query[cut]) {
		cut--
	}
	return query[:cut]
}
