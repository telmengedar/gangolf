package processor_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

var (
	projectionKey   = window.Key{Service: "twitch", Channel: "stream"}
	projectionStart = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
)

type projectionRig struct {
	t      *testing.T
	w      *window.Windows
	clock  time.Time
	nextID int
}

func newProjectionRig(t *testing.T) *projectionRig {
	t.Helper()
	return &projectionRig{t: t, w: window.New(""), clock: projectionStart}
}

func (r *projectionRig) say(speaker, text string) string {
	r.clock = r.clock.Add(time.Second)
	r.nextID++
	id := fmt.Sprint(r.nextID)
	r.w.Ingest([]window.Line{{ID: id, Key: projectionKey, Speaker: speaker, Text: text, Time: r.clock}}, r.clock)
	return id
}

func (r *projectionRig) answer(speaker, text, reply string) {
	r.t.Helper()
	r.say(speaker, text)
	batch := r.w.Take(projectionKey)
	if !r.w.RecordReply(batch, reply, "", false, r.clock, r.clock) {
		r.t.Fatal("reply was not recorded")
	}
}

func (r *projectionRig) take() window.Batch {
	r.t.Helper()
	return r.w.Take(projectionKey)
}

func TestChatProjection_CurrentLinesAttributedOneByOne(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	r.say("Ada", "first line")
	r.say("Bob", "second line")
	batch := r.take()
	chat := processor.ProjectChat(batch)
	if len(batch.Lines) != 2 || strings.Count(batch.Input, "\n") != 1 {
		t.Fatalf("scenario did not produce a two-speaker joined input: %q", batch.Input)
	}
	want := []window.Said{{Speaker: "Ada", Text: "first line"}, {Speaker: "Bob", Text: "second line"}}
	if len(chat.Current) != 2 || chat.Current[0] != want[0] || chat.Current[1] != want[1] {
		t.Fatalf("current entries = %+v, want %+v", chat.Current, want)
	}
}

func TestChatProjection_NoMultiSpeakerEntries(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	unanswered := r.say("Ada", "context only")
	r.w.MarkLineAnswered(projectionKey, unanswered)
	r.answer("Bob", "the question", "the reply")
	r.say("Cara", "next")
	batch := r.take()
	if len(batch.History) != 1 || batch.History[0].Input != "Ada: context only\nBob: the question" {
		t.Fatalf("scenario did not build a two-speaker exchange: %+v", batch.History)
	}
	chat := processor.ProjectChat(batch)
	got := make([]string, len(chat.Transcript))
	for i, entry := range chat.Transcript {
		if strings.Contains(entry.Text, "\n") {
			t.Fatalf("entry %d joins several lines: %q", i, entry.Text)
		}
		got[i] = entry.Speaker + ": " + entry.Text
	}
	want := []string{"Ada: context only", "Bob: the question"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("transcript = %v, want %v", got, want)
	}
}

func TestChatProjection_OwnReplyOutsideTranscript(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	r.answer("Ada", "q1", "first reply")
	r.answer("Ada", "q2", "second reply")
	r.answer("Ada", "q3", "third reply")
	r.answer("Ada", "q4", processor.ConversationalFallback)
	r.answer("Ada", "q5", processor.SafeFallback)
	r.say("Ada", "q6")
	batch := r.take()
	if len(batch.History) != 5 {
		t.Fatalf("scenario did not build five exchanges: %d", len(batch.History))
	}
	chat := processor.ProjectChat(batch)
	if !slices.Equal(chat.PreviousReply, []string{"third reply"}) {
		t.Fatalf("previous reply = %q, want the latest non-fallback reply", chat.PreviousReply)
	}
	var got []string
	for _, entry := range chat.Transcript {
		if entry.Own || entry.Speaker == "Gangolf" || entry.Text == "first reply" || entry.Text == "third reply" || entry.Text == processor.SafeFallback || entry.Text == processor.ConversationalFallback {
			t.Fatalf("own or fallback reply entered the transcript: %+v", entry)
		}
		got = append(got, entry.Text)
	}
	if strings.Join(got, "|") != "q2|q3|q4|q5" {
		t.Fatalf("transcript = %v, want only the lines of others", got)
	}
}

func TestChatProjection_OnlyFallbackReplies_PreviousReplyEmpty(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	r.answer("Ada", "q1", processor.SafeFallback)
	r.answer("Ada", "q2", processor.ConversationalFallback)
	r.say("Ada", "q3")
	batch := r.take()
	if len(batch.History) != 2 {
		t.Fatalf("scenario did not build two exchanges: %d", len(batch.History))
	}
	if chat := processor.ProjectChat(batch); chat.PreviousReply == nil || len(chat.PreviousReply) != 0 {
		t.Fatalf("previous reply = %#v, want an empty non-nil list", chat.PreviousReply)
	}
}

func TestChatProjection_NearFallbackOwnReplyStays(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	r.answer("Ada", "q1", strings.ToUpper(processor.SafeFallback))
	r.say("Ada", "q2")
	chat := processor.ProjectChat(r.take())
	if !slices.Equal(chat.PreviousReply, []string{strings.ToUpper(processor.SafeFallback)}) {
		t.Fatalf("previous reply = %q, want the near-fallback reply kept", chat.PreviousReply)
	}
}

func TestChatProjection_UserQuotingAFallbackStaysInTheMessage(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	r.answer("Ada", "q1", "a reply")
	quote := "you said: " + processor.SafeFallback
	r.say("Ada", quote)
	chat := processor.ProjectChat(r.take())
	if len(chat.Current) != 1 || chat.Current[0].Text != quote || chat.Current[0].Own {
		t.Fatalf("current = %+v, want the user's line kept verbatim", chat.Current)
	}
}

func TestChatProjection_SameLineSpanAsExchanges(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	for i := 1; i <= 6; i++ {
		r.answer("Ada", fmt.Sprintf("q%d", i), fmt.Sprintf("a%d", i))
	}
	r.say("Bob", "extra context")
	r.take()
	r.say("Cara", "now")
	batch := r.take()
	if len(batch.History) <= window.ExchangeLimit {
		t.Fatalf("scenario did not exceed the exchange limit: %d", len(batch.History))
	}
	var want []string
	for _, exchange := range batch.History[len(batch.History)-window.ExchangeLimit:] {
		want = append(want, strings.Split(exchange.Input, "\n")...)
	}
	var got []string
	for _, entry := range processor.ProjectChat(batch).Transcript {
		got = append(got, entry.Speaker+": "+entry.Text)
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("other-speaker lines = %v, want the newest four exchanges' %v", got, want)
	}
}

func TestChatProjection_EmptyBatch_SendsEmptyArrays(t *testing.T) {
	t.Parallel()
	chat := processor.ProjectChat(window.Batch{})
	if chat.Current == nil || chat.Transcript == nil || len(chat.Current) != 0 || len(chat.Transcript) != 0 {
		t.Fatalf("chat = %+v, want non-nil empty slices", chat)
	}
}
