package core

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/lookup"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

// SheetTimeout is how long a reply waits for the lookup sheet at most.
const SheetTimeout = 1500 * time.Millisecond

// SheetReader returns the text of one channel's lookup sheet.
type SheetReader interface {
	Read(ctx context.Context, channel window.Key) (string, error)
}

func (c *Core) lookUp(ctx context.Context, key window.Key, lines []processor.ChatLine) []string {
	if c.sheetReaders[key] == nil || ctx.Err() != nil {
		return nil
	}
	started := time.Now()
	sheet, err := c.sheet(ctx, key)
	if ctx.Err() != nil {
		return nil
	}
	var entries []lookup.Entry
	people := 0
	level, result := slog.LevelInfo, "none"
	var refused *lookup.SheetError
	switch {
	case errors.As(err, &refused):
		level, result = slog.LevelWarn, "refused"
	case errors.Is(err, context.DeadlineExceeded):
		level, result = slog.LevelWarn, "slow"
	case err != nil:
		level, result = slog.LevelWarn, "failed"
	default:
		entries, people = sheet.Find(lines)
		if len(entries) > 0 {
			result = "used"
		}
	}
	texts, keys := make([]string, len(entries)), make([]string, len(entries))
	for i, entry := range entries {
		texts[i], keys[i] = entry.Text, entry.Key
	}
	fields := []any{"service", key.Service, "channel", key.Channel, "outcome", result, "tookMs", time.Since(started).Milliseconds(), "people", people, "entries", len(entries), "keys", keys}
	if err != nil {
		fields = append(append(fields, "error", err), processFailureFields(err)...)
		if cause := errors.Unwrap(err); cause != nil {
			fields = append(fields, "cause", cause)
		}
	}
	c.log.Log(ctx, level, "lookup", fields...)
	return texts
}

func (c *Core) sheet(ctx context.Context, key window.Key) (*lookup.Sheet, error) {
	if sheet := c.sheets[key]; sheet != nil {
		return sheet, nil
	}
	readCtx, cancel := context.WithTimeout(ctx, SheetTimeout)
	defer cancel()
	content, err := c.sheetReaders[key].Read(readCtx, key)
	if err != nil {
		return nil, err
	}
	sheet, err := lookup.Parse(content, key)
	if err != nil {
		return nil, err
	}
	c.sheets[key] = sheet
	return sheet, nil
}
