package window_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func lineWithID(id, speaker, text string, at time.Time) window.Line {
	return window.Line{ID: id, Key: channel, Speaker: speaker, Text: text, Time: at}
}

func TestRecent_ChronologicalOwnRepliesAtPostTime(t *testing.T) {
	t.Run("a line that arrived during a run stands before that run's reply", func(t *testing.T) {
		w := window.New("GangolfBot")
		w.Ingest([]window.Line{lineWithID("1", "Ada", "first", base)}, base)
		answered := w.Take(channel)
		w.Ingest([]window.Line{lineWithID("2", "Bea", "arrived mid-run", base.Add(10*time.Second))}, base.Add(10*time.Second))
		w.MarkLineAnswered(channel, "2")
		if !w.RecordReply(answered, "the reply", "", false, base.Add(18*time.Second), base.Add(19*time.Second)) {
			t.Fatal("reply was not recorded")
		}
		w.Ingest([]window.Line{lineWithID("3", "Cy", "next", base.Add(30*time.Second))}, base.Add(30*time.Second))
		want := []window.Said{{Speaker: "Ada", Text: "first"}, {Speaker: "Bea", Text: "arrived mid-run"}, {Text: "the reply", Own: true}}
		if got := w.Take(channel).Recent; !reflect.DeepEqual(got, want) {
			t.Fatalf("recent = %+v, want %+v", got, want)
		}
	})

	t.Run("a user line and a reply at the same time put the user line first", func(t *testing.T) {
		w := window.New("GangolfBot")
		w.Ingest([]window.Line{lineWithID("1", "Ada", "first", base)}, base)
		answered := w.Take(channel)
		w.Ingest([]window.Line{lineWithID("2", "Bea", "same instant", base.Add(19*time.Second))}, base.Add(19*time.Second))
		w.MarkLineAnswered(channel, "2")
		if !w.RecordReply(answered, "the reply", "", false, base.Add(18*time.Second), base.Add(19*time.Second)) {
			t.Fatal("reply was not recorded")
		}
		w.Ingest([]window.Line{lineWithID("3", "Cy", "next", base.Add(30*time.Second))}, base.Add(30*time.Second))
		want := []window.Said{{Speaker: "Ada", Text: "first"}, {Speaker: "Bea", Text: "same instant"}, {Text: "the reply", Own: true}}
		if got := w.Take(channel).Recent; !reflect.DeepEqual(got, want) {
			t.Fatalf("recent = %+v, want %+v", got, want)
		}
	})

	t.Run("every own message is its own entry", func(t *testing.T) {
		w := window.New("GangolfBot")
		w.Ingest([]window.Line{lineWithID("1", "Ada", "first", base)}, base)
		answered := w.Take(channel)
		if !w.RecordReply(answered, "the reply", "", false, base.Add(2*time.Second), base.Add(3*time.Second)) {
			t.Fatal("reply was not recorded")
		}
		own := lineWithID("2", "GangolfBot", "typed by hand", base.Add(20*time.Second))
		own.Own = true
		w.Ingest([]window.Line{own, lineWithID("3", "Cy", "next", base.Add(30*time.Second))}, base.Add(30*time.Second))
		want := []window.Said{{Speaker: "Ada", Text: "first"}, {Text: "the reply", Own: true}, {Text: "typed by hand", Own: true}}
		if got := w.Take(channel).Recent; !reflect.DeepEqual(got, want) {
			t.Fatalf("recent = %+v, want %+v", got, want)
		}
	})
}
