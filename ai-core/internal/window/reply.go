package window

import (
	"strings"
	"time"
)

func (w *Windows) RecordReply(batch Batch, text, messageID string, submitted bool, postStarted, acceptedAt time.Time) bool {
	if batch.owner != w || batch.origin == nil || text == "" {
		return false
	}
	entries := w.lines[batch.origin.Key]
	for i, e := range entries {
		if e != batch.origin || !replyOriginActive(entries, i, acceptedAt) {
			continue
		}
		if e.reply != nil {
			return e.reply.text == text
		}
		e.reply = &acceptedReply{text: text, messageID: messageID, submitted: submitted, postStarted: postStarted, acceptedAt: acceptedAt}
		w.reconcileEchoes(e.Key, acceptedAt)
		return true
	}
	return false
}

func replyOriginActive(entries []*entry, i int, now time.Time) bool {
	rank := 0
	for _, e := range entries[i:] {
		rank++
		if e.reply != nil {
			rank++
		}
	}
	return rank <= MaxLines && now.Sub(entries[i].Time) <= MaxAge
}

func (w *Windows) reconcileEchoes(key Key, now time.Time) {
	entries := w.lines[key]
	active := false
	for i := len(entries) - 1; i >= 0 && i >= len(entries)-MaxLines; i-- {
		if entries[i].reply != nil && replyOriginActive(entries, i, now) {
			active = true
			break
		}
	}
	if !active {
		return
	}
	remove := make(map[*entry]*acceptedReply)
	for _, echo := range entries {
		if !echo.bot {
			continue
		}
		for i, origin := range entries {
			if origin.reply != nil && origin.reply.messageID != "" && origin.reply.messageID == echo.SourceMessageID && replyOriginActive(entries, i, now) {
				remove[echo] = origin.reply
				break
			}
		}
		if remove[echo] != nil {
			continue
		}
		var candidate *acceptedReply
		matches := 0
		for i, origin := range entries {
			if submittedEchoMatches(origin, echo, entries, i, now) {
				candidate = origin.reply
				matches++
			}
		}
		if matches != 1 {
			continue
		}
		echoes := 0
		for _, other := range entries {
			if other.bot && !other.Time.Before(candidate.postStarted) && !other.Time.After(candidate.acceptedAt.Add(MaxAge)) && other.Text == strings.Join(strings.Fields(candidate.text), " ") {
				echoes++
			}
		}
		if echoes == 1 {
			remove[echo] = candidate
		}
	}
	kept := entries[:0]
	for _, e := range entries {
		if r := remove[e]; r != nil {
			r.matched = true
			continue
		}
		kept = append(kept, e)
	}
	w.lines[key] = kept
}

func submittedEchoMatches(origin, echo *entry, entries []*entry, i int, now time.Time) bool {
	r := origin.reply
	return r != nil && r.submitted && !r.matched && replyOriginActive(entries, i, now) && !echo.Time.Before(r.postStarted) && !echo.Time.After(r.acceptedAt.Add(MaxAge)) && echo.Text == strings.Join(strings.Fields(r.text), " ")
}
