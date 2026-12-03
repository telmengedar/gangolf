package core

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

// SafeFallback is the authored workflow's exact operational failure notice.
const SafeFallback = "I couldn't produce a reliable reply just now. Please try again."

func cancelledRun(err error) bool {
	return errors.Is(err, context.Canceled)
}

func (c *Core) prepareReply(key window.Key, result processor.Result, err error, failureMessage string) (text string, silent, fallback bool) {
	if err != nil {
		fields := []any{"service", key.Service, "channel", key.Channel, "outcome", "workflow-error"}
		c.log.Error(failureMessage, append(fields, processFailureFields(err)...)...)
		return SafeFallback, false, true
	}
	if result.Silent {
		return "", true, false
	}
	text = sanitize(result.Reply, c.labels)
	reason := unsafeReplyReason(text)
	if reason != "" {
		c.log.Warn("unsafe reply replaced", "service", key.Service, "channel", key.Channel, "reason", reason, "replyBytes", len(text))
		return SafeFallback, false, true
	}
	return text, false, text == SafeFallback
}

func unsafeReplyReason(text string) string {
	switch {
	case !utf8.ValidString(text):
		return "invalid-utf8"
	case strings.TrimSpace(text) == "":
		return "blank"
	case strings.ContainsAny(text, "\r\n\x00"):
		return "control-character"
	case utf8.RuneCountInString(text) > 500:
		return "too-long"
	default:
		return ""
	}
}
