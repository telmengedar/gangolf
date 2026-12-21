package processor_test

import (
	"fmt"
	"reflect"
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

func lines(chat processor.Chat) []string {
	return strings.Split(chat.Transcript, "\n")
}

func TestRenderChat_EarlierLinesOwnLabelAndPendingMarker(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	r.answer("Ada", "first question", "first reply")
	r.say("Bea", "next question")
	r.say("Cy", "and one more")
	chat := processor.RenderChat(r.take(), "")
	want := "Ada: first question\nGangolf (you): first reply\n>>> Bea: next question\n>>> Cy: and one more"
	if chat.Transcript != want {
		t.Fatalf("transcript = %q, want %q", chat.Transcript, want)
	}
	wantLines := []processor.ChatLine{{Speaker: "Ada", Text: "first question"}, {Text: "first reply", Own: true}, {Speaker: "Bea", Text: "next question", Pending: true}, {Speaker: "Cy", Text: "and one more", Pending: true}}
	if !reflect.DeepEqual(chat.Lines, wantLines) {
		t.Fatalf("lines = %+v, want %+v", chat.Lines, wantLines)
	}
}

func TestRenderChat_OneLinePerMessage(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	r.answer("Ada", "earlier\r\nline", "own\nreply")
	r.say("Bea", "first\nsecond\rthird")
	chat := processor.RenderChat(r.take(), "")
	want := "Ada: earlier  line\nGangolf (you): own reply\n>>> Bea: first second third"
	if chat.Transcript != want || strings.HasSuffix(chat.Transcript, "\n") || len(lines(chat)) != 3 {
		t.Fatalf("transcript = %q, want %q", chat.Transcript, want)
	}
}

func TestRenderChat_AddresseesFirstAppearance(t *testing.T) {
	t.Parallel()
	for name, scenario := range map[string]struct {
		speakers []string
		want     string
	}{
		"one writer":                 {[]string{"Ada"}, "Ada"},
		"two writers":                {[]string{"Ada", "Bea"}, "Ada and Bea"},
		"repeated writer stays once": {[]string{"Bea", "Ada", "Bea", "Cy", "Ada"}, "Bea and Ada and Cy"},
		"same writer twice in a row": {[]string{"Ada", "Ada"}, "Ada"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newProjectionRig(t)
			for i, speaker := range scenario.speakers {
				r.say(speaker, fmt.Sprintf("line %d", i))
			}
			batch := r.take()
			if len(batch.Lines) != len(scenario.speakers) {
				t.Fatalf("scenario did not build %d pending lines: %d", len(scenario.speakers), len(batch.Lines))
			}
			if got := processor.RenderChat(batch, "").Addressees; got != scenario.want {
				t.Fatalf("addressees = %q, want %q", got, scenario.want)
			}
		})
	}
}

func TestRenderChat_MuteNoticeParagraph(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	r.say("Ada", "hello")
	batch := r.take()
	plain := processor.RenderChat(batch, "")
	muted := processor.RenderChat(batch, "You are muted.")
	if plain.Transcript != ">>> Ada: hello" || muted.Transcript != ">>> Ada: hello\n\nYou are muted." {
		t.Fatalf("transcripts = %q and %q", plain.Transcript, muted.Transcript)
	}
	if muted.Addressees != plain.Addressees || !reflect.DeepEqual(muted.Lines, plain.Lines) {
		t.Fatalf("the notice changed the lines or the addressees: %+v", muted)
	}
}

func TestRenderChat_FallbackReplies_StayOutAndNearFallbackStays(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	r.answer("Ada", "q1", processor.SafeFallback)
	r.answer("Ada", "q2", processor.ConversationalFallback)
	r.answer("Ada", "q3", strings.ToUpper(processor.SafeFallback))
	r.say("Ada", "q4")
	batch := r.take()
	if len(batch.Recent) != 6 {
		t.Fatalf("scenario did not build six earlier lines: %+v", batch.Recent)
	}
	want := "Ada: q1\nAda: q2\nAda: q3\nGangolf (you): " + strings.ToUpper(processor.SafeFallback) + "\n>>> Ada: q4"
	if got := processor.RenderChat(batch, "").Transcript; got != want {
		t.Fatalf("transcript = %q, want %q", got, want)
	}
}

func TestRenderChat_UserLineEqualToAFallback_StaysTheirLine(t *testing.T) {
	t.Parallel()
	r := newProjectionRig(t)
	r.say("Ada", processor.SafeFallback)
	r.say("Bea", processor.ConversationalFallback)
	r.w.MarkAllAnswered()
	r.answer("Cy", "q1", "a reply")
	quote := "you said: " + processor.SafeFallback
	r.say("Ada", quote)
	batch := r.take()
	if len(batch.Recent) != 4 {
		t.Fatalf("scenario did not build four earlier lines: %+v", batch.Recent)
	}
	want := "Ada: " + processor.SafeFallback + "\nBea: " + processor.ConversationalFallback + "\nCy: q1\nGangolf (you): a reply\n>>> Ada: " + quote
	if got := processor.RenderChat(batch, "").Transcript; got != want {
		t.Fatalf("transcript = %q, want %q", got, want)
	}
}

func TestRenderChat_SameLineSpanAsExchanges(t *testing.T) {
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
		for _, row := range strings.Split(exchange.Input, "\n") {
			want = append(want, row)
		}
		if exchange.Reply != "" {
			want = append(want, "Gangolf (you): "+exchange.Reply)
		}
	}
	want = append(want, ">>> Cara: now")
	if got := lines(processor.RenderChat(batch, "")); !reflect.DeepEqual(got, want) {
		t.Fatalf("transcript lines = %v, want the newest four exchanges' %v", got, want)
	}
}
