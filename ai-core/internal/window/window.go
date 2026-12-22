package window

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxLines is how many of the newest lines a channel window keeps.
	MaxLines = 10
	// MaxAge is how old a line may get before it leaves the window.
	MaxAge = 7 * time.Minute
	// PendingCap is how many pending lines one turn answers at most.
	PendingCap = 10
	// ExchangeLimit is how many of the newest earlier exchanges a workflow sees.
	ExchangeLimit = 4
)

// Key identifies one chat channel on one service.
type Key struct {
	Service string
	Channel string
}

// Line is one chat message as the window stores it.
type Line struct {
	ID  string
	Own bool
	Key
	SourceMessageID string
	Speaker         string
	Text            string
	Time            time.Time
	CannotStartRun  bool
}

// Exchange is one earlier turn: what was said and, when Gangolf answered, the answer.
type Exchange struct {
	Input string
	Reply string
}

// Said is one earlier chat line in time order; Own marks Gangolf's own message.
type Said struct {
	Speaker string
	Text    string
	Own     bool
}

// Utterance is one pending line as a speaker and a text.
type Utterance struct {
	ID             string
	Speaker        string
	Text           string
	CannotStartRun bool
}

// Batch is one turn's material: the lines to answer and the conversation before them.
type Batch struct {
	Input   string
	Lines   []Utterance
	History []Exchange
	Recent  []Said
	Pending int
	Dropped int
	owner   *Windows
	origin  *entry
}

type entry struct {
	Line
	arrived time.Time
	bot     bool
	pending bool
	reply   *acceptedReply
}

// Windows holds the per-channel line windows and the dedupe memory of one core.
type Windows struct {
	seen   map[string]time.Time
	lines  map[Key][]*entry
	roster map[Key]map[string]bool
}

// New returns empty conversation windows.
func New(_ string) *Windows {
	return &Windows{
		seen:   make(map[string]time.Time),
		lines:  make(map[Key][]*entry),
		roster: make(map[Key]map[string]bool),
	}
}

// Ingest adds lines not seen before, marks non-bot lines pending and returns how many were new.
func (w *Windows) Ingest(lines []Line, now time.Time) int {
	added := 0
	for _, line := range lines {
		fp := fingerprint(line)
		if _, known := w.seen[fp]; known {
			continue
		}
		w.seen[fp] = line.Time
		bot := line.Own
		if !bot {
			w.remember(line.Key, line.Speaker)
		}
		w.lines[line.Key] = append(w.lines[line.Key], &entry{
			Line:    line,
			arrived: now,
			bot:     bot,
			pending: !bot,
		})
		added++
	}
	for _, entries := range w.lines {
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].Time.Equal(entries[j].Time) && entries[i].ID != "" && entries[j].ID != "" {
				a, _ := strconv.ParseInt(entries[i].ID, 10, 64)
				b, _ := strconv.ParseInt(entries[j].ID, 10, 64)
				return a < b
			}
			return entries[i].Time.Before(entries[j].Time)
		})
	}
	for key := range w.lines {
		w.reconcileEchoes(key, now)
	}
	return added
}

func (w *Windows) remember(key Key, speaker string) {
	if w.roster[key] == nil {
		w.roster[key] = make(map[string]bool)
	}
	w.roster[key][strings.ToLower(speaker)] = true
}

// Roster returns the lower-cased names of every non-bot speaker ingested on a channel.
func (w *Windows) Roster(key Key) []string {
	names := make([]string, 0, len(w.roster[key]))
	for name := range w.roster[key] {
		names = append(names, name)
	}
	return names
}

// MarkAllAnswered clears every pending line.
func (w *Windows) MarkAllAnswered() {
	for _, entries := range w.lines {
		for _, e := range entries {
			e.pending = false
		}
	}
}

// MarkLineAnswered clears the pending line with the given id on one channel and reports whether it changed.
func (w *Windows) MarkLineAnswered(key Key, id string) bool {
	for _, e := range w.lines[key] {
		if e.pending && e.ID == id {
			e.pending = false
			return true
		}
	}
	return false
}

// Forget drops dedupe memory of lines stamped before the given time.
func (w *Windows) Forget(before time.Time) {
	for fp, stamp := range w.seen {
		if stamp.Before(before) {
			delete(w.seen, fp)
		}
	}
}

// Evict applies the line-count and age limits; pending lines are exempt from both.
func (w *Windows) Evict(now time.Time) {
	for key, entries := range w.lines {
		kept := make([]*entry, 0, len(entries))
		rank := 0
		for i := len(entries) - 1; i >= 0; i-- {
			rank++
			e := entries[i]
			if e.reply != nil {
				rank++
			}
			if e.pending || (rank <= MaxLines && now.Sub(e.Time) <= MaxAge) {
				kept = append(kept, e)
			}
		}
		for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
			kept[i], kept[j] = kept[j], kept[i]
		}
		w.lines[key] = kept
	}
}

// Next picks the channel to answer: settled pending lines, oldest waiting first.
func (w *Windows) Next(now time.Time, settle time.Duration) (Key, bool) {
	var best Key
	var bestOldest time.Time
	found := false
	for key, entries := range w.lines {
		var oldest, newestArrival time.Time
		pending := false
		for _, e := range entries {
			if !e.pending {
				continue
			}
			if !pending || e.Time.Before(oldest) {
				oldest = e.Time
			}
			if !pending || e.arrived.After(newestArrival) {
				newestArrival = e.arrived
			}
			pending = true
		}
		if !pending || now.Sub(newestArrival) < settle {
			continue
		}
		if !found || oldest.Before(bestOldest) || (oldest.Equal(bestOldest) && keyLess(key, best)) {
			best, bestOldest, found = key, oldest, true
		}
	}
	return best, found
}

// Take builds the turn for a channel and marks its pending lines answered.
func (w *Windows) Take(key Key) Batch {
	entries := w.lines[key]
	var pending []*entry
	for _, e := range entries {
		if e.pending {
			pending = append(pending, e)
		}
	}
	if len(pending) == 0 {
		return Batch{}
	}
	dropped := 0
	if len(pending) > PendingCap {
		dropped = len(pending) - PendingCap
		for _, e := range pending[:dropped] {
			e.pending = false
		}
		pending = pending[dropped:]
	}
	lines := make([]string, len(pending))
	spoken := make([]Utterance, len(pending))
	for i, e := range pending {
		lines[i] = speak(e)
		spoken[i] = Utterance{ID: e.ID, Speaker: e.Speaker, Text: e.Text, CannotStartRun: e.CannotStartRun}
	}
	batch := Batch{
		Input:   strings.Join(lines, "\n"),
		Lines:   spoken,
		History: history(entries),
		Recent:  recent(entries),
		Pending: len(pending),
		Dropped: dropped,
		owner:   w,
		origin:  pending[len(pending)-1],
	}
	for _, e := range pending {
		e.pending = false
	}
	return batch
}

type botLine struct {
	text string
	at   time.Time
}

type turnGroup struct {
	users []*entry
	bot   []botLine
}

func groups(entries []*entry) []turnGroup {
	var result []turnGroup
	var user []*entry
	var bot []botLine
	flush := func() {
		if len(user) > 0 {
			result = append(result, turnGroup{users: user, bot: bot})
		}
		user, bot = nil, nil
	}
	for _, e := range entries {
		if e.pending {
			continue
		}
		switch {
		case e.bot:
			if len(user) == 0 && len(result) > 0 {
				last := &result[len(result)-1]
				last.bot = append(last.bot, botLine{e.Text, e.Time})
			} else {
				bot = append(bot, botLine{e.Text, e.Time})
			}
		default:
			if len(bot) > 0 {
				flush()
			}
			user = append(user, e)
			if e.reply != nil {
				bot = append(bot, botLine{e.reply.text, e.reply.acceptedAt})
				flush()
			}
		}
	}
	flush()
	return result
}

func history(entries []*entry) []Exchange {
	exchanges := []Exchange{}
	for _, g := range groups(entries) {
		lines := make([]string, len(g.users))
		for i, e := range g.users {
			lines[i] = speak(e)
		}
		replies := make([]string, len(g.bot))
		for i, b := range g.bot {
			replies[i] = b.text
		}
		exchanges = append(exchanges, Exchange{Input: strings.Join(lines, "\n"), Reply: strings.Join(replies, "\n")})
	}
	return exchanges
}

func recent(entries []*entry) []Said {
	type stamped struct {
		said Said
		at   time.Time
	}
	var items []stamped
	all := groups(entries)
	for _, g := range all[max(0, len(all)-ExchangeLimit):] {
		for _, e := range g.users {
			items = append(items, stamped{Said{Speaker: e.Speaker, Text: e.Text}, e.Time})
		}
		for _, b := range g.bot {
			items = append(items, stamped{Said{Text: b.text, Own: true}, b.at})
		}
	}
	slices.SortStableFunc(items, func(a, b stamped) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		switch {
		case a.said.Own == b.said.Own:
			return 0
		case a.said.Own:
			return 1
		}
		return -1
	})
	said := make([]Said, len(items))
	for i, item := range items {
		said[i] = item.said
	}
	return said
}

func speak(e *entry) string {
	return e.Speaker + ": " + e.Text
}

func fingerprint(line Line) string {
	if line.ID != "" {
		return fmt.Sprintf("%s\x00%s\x00%s", line.Service, line.Channel, line.ID)
	}
	return fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%s", line.Service, line.Channel, line.Speaker, line.Time.UnixNano(), line.Text)
}

func keyLess(a, b Key) bool {
	if a.Service != b.Service {
		return a.Service < b.Service
	}
	return a.Channel < b.Channel
}

// PendingAt returns the next actual pending settle deadline.
func (w *Windows) PendingAt(settle time.Duration) (time.Time, bool) {
	var next time.Time
	for _, entries := range w.lines {
		var newest time.Time
		for _, entry := range entries {
			if entry.pending && entry.arrived.After(newest) {
				newest = entry.arrived
			}
		}
		if !newest.IsZero() {
			deadline := newest.Add(settle)
			if next.IsZero() || deadline.Before(next) {
				next = deadline
			}
		}
	}
	return next, !next.IsZero()
}
