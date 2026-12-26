package core

import (
	"context"
	"errors"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

// MemoryReviewer privately considers a completed, delivered interaction.
type MemoryReviewer interface {
	Review(context.Context, []window.Utterance, []window.Exchange) (processor.MemoryResult, error)
}

type memoryJob struct {
	key        window.Key
	lines      []window.Utterance
	input      string
	history    []window.Exchange
	replyBytes int
}

func (c *Core) offerMemory(ctx context.Context, key window.Key, batch window.Batch, reply string) {
	if c.memoryReviewers[key] == nil || c.memoryJobs == nil || ctx.Err() != nil {
		return
	}
	job := memoryJob{key: key, lines: append([]window.Utterance(nil), batch.Lines...), input: batch.Input, history: append([]window.Exchange(nil), batch.History...), replyBytes: len(reply)}
	outcome := "queued"
	select {
	case c.memoryJobs <- job:
	default:
		outcome = "busy"
	}
	c.log.Info("memory review", "service", key.Service, "channel", key.Channel, "outcome", outcome,
		"inputBytes", len(job.input), "exchanges", len(job.history), "replyBytes", job.replyBytes)
}

func (c *Core) reviewMemory(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-c.memoryJobs:
			if ctx.Err() != nil {
				return
			}
			started := time.Now()
			reviewCtx, cancel := context.WithTimeout(ctx, processor.MemoryReviewTimeout)
			result, err := c.memoryReviewers[job.key].Review(reviewCtx, job.lines, job.history)
			cancel()
			state := result.State
			if err != nil {
				state = "unknown"
			}
			fields := []any{"service", job.key.Service, "channel", job.key.Channel, "outcome", state, "noteID", result.NoteID, "modelCalls", result.ModelCalls, "inputBytes", len(job.input), "exchanges", len(job.history), "replyBytes", job.replyBytes, "tookMs", time.Since(started).Milliseconds()}
			if result.Thought != nil {
				info := result.Thought
				receiptHash := ""
				if info.Receipt != nil {
					receiptHash = info.Receipt.ContentHash
				}
				var failure *processor.ProcessError
				if errors.As(err, &failure) {
					fields = append(fields, "errorCode", failure.Code, "httpStatus", failure.Status)
				}
				fields = append(fields, "processID", info.ProcessID, "processHash", info.ProcessHash, "inputHash", info.InputHash, "sourceIDs", info.SourceIDs, "contentHash", receiptHash, "repairIDs", info.RepairIDs, "terminalStep", info.TerminalStep)
			}
			c.log.Info("memory review finished", fields...)

		}
	}
}
