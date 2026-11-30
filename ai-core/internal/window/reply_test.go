package window_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func replyBatch(w *window.Windows, key window.Key, id string, at time.Time) window.Batch {
	w.Ingest([]window.Line{{ID: id, Key: key, Speaker: "Mara", Text: "input " + id, Time: at}}, at)
	return w.Take(key)
}

func replyHistory(w *window.Windows, key window.Key, at time.Time) []window.Exchange {
	w.Ingest([]window.Line{{ID: "next", Key: key, Speaker: "Mara", Text: "next", Time: at}}, at)
	return w.Take(key).History
}

func TestWindow_ReplyEchoBeforeAndAfterAcceptance_RetainsOriginalOnce(t *testing.T) {
	for _, submitted := range []bool{false, true} {
		for _, before := range []bool{false, true} {
			t.Run(fmt.Sprintf("submitted_%t_before_%t", submitted, before), func(t *testing.T) {
				w := window.New("")
				batch := replyBatch(w, channel, "1", base)
				text, provider := "original\n  exact\ttext", "provider-1"
				echo := window.Line{ID: "2", Key: channel, Own: true, Speaker: "RenamedBot", SourceMessageID: provider, Text: "provider changed text", Time: base.Add(2 * time.Second)}
				if submitted {
					provider = ""
					echo.Text = "original exact text"
				}
				if before {
					w.Ingest([]window.Line{echo}, base.Add(3*time.Second))
				}
				if !w.RecordReply(batch, text, provider, submitted, base.Add(time.Second), base.Add(3*time.Second)) {
					t.Fatal("active origin rejected")
				}
				if !before {
					w.Ingest([]window.Line{echo}, base.Add(3*time.Second))
				}
				if got := w.Ingest([]window.Line{echo}, base.Add(4*time.Second)); got != 0 {
					t.Fatal("matched echo replay bypassed graph-ID dedupe")
				}
				got := replyHistory(w, channel, base.Add(5*time.Second))
				if len(got) != 1 || got[0].Input != "Mara: input 1" || got[0].Reply != text {
					t.Fatalf("original reply not retained once: %+v", got)
				}
			})
		}
	}
}

func TestWindow_ReplyEchoDoesNotMatchUnrelatedObservation_PreservesIndependentLine(t *testing.T) {
	for _, scenario := range []string{"other_room", "other_service", "not_own", "wrong_provider", "pre_post", "after_interval", "different_text", "single_use"} {
		t.Run(scenario, func(t *testing.T) {
			w := window.New("")
			batch := replyBatch(w, channel, "1", base)
			submitted := scenario != "wrong_provider"
			provider := ""
			if !submitted {
				provider = "provider-1"
			}
			w.RecordReply(batch, "reply", provider, submitted, base.Add(time.Second), base.Add(2*time.Second))
			echo := window.Line{ID: "2", Key: channel, Own: true, SourceMessageID: "other-provider", Speaker: "RenamedBot", Text: "reply", Time: base.Add(3 * time.Second)}
			switch scenario {
			case "other_room":
				echo.Channel = "other"
			case "other_service":
				echo.Service = "other"
			case "not_own":
				echo.Own = false
			case "pre_post":
				echo.Time = base.Add(time.Millisecond)
			case "after_interval":
				echo.Time = base.Add(window.MaxAge + 3*time.Second)
			case "different_text":
				echo.Text = "Reply"
			case "single_use":
				first := echo
				first.ID = "first-echo"
				w.Ingest([]window.Line{first}, base.Add(3*time.Second))
			}
			if echo.Key != channel {
				replyBatch(w, echo.Key, "other-input", base)
			}
			w.Ingest([]window.Line{echo}, base.Add(4*time.Second))
			w.MarkAllAnswered()
			history := replyHistory(w, echo.Key, base.Add(5*time.Second))
			if !echo.Own {
				if len(history) != 2 || !strings.Contains(history[1].Input, echo.Text) {
					t.Fatalf("non-own observation suppressed: %+v", history)
				}
			} else if len(history) == 0 || !strings.Contains(history[0].Reply, echo.Text) || echo.Key == channel && history[0].Reply == "reply" {
				t.Fatalf("independent own observation suppressed: %+v", history)
			}
		})
	}
}

func TestWindow_ReplyEchoAmbiguity_PreservesCandidates(t *testing.T) {
	for _, scenario := range []string{"two_local_replies", "two_preexisting_echoes"} {
		t.Run(scenario, func(t *testing.T) {
			w := window.New("")
			batch := replyBatch(w, channel, "1", base)
			echo := window.Line{ID: "echo-1", Key: channel, Own: true, Text: "same", Time: base.Add(4 * time.Second)}
			if scenario == "two_preexisting_echoes" {
				other := echo
				other.ID = "echo-2"
				w.Ingest([]window.Line{echo, other}, base.Add(4*time.Second))
			}
			w.RecordReply(batch, "same", "", true, base.Add(time.Second), base.Add(2*time.Second))
			if scenario == "two_local_replies" {
				second := replyBatch(w, channel, "2", base.Add(2*time.Second))
				w.RecordReply(second, "same", "", true, base.Add(2*time.Second), base.Add(3*time.Second))
				w.Ingest([]window.Line{echo}, base.Add(4*time.Second))
			}
			got := replyHistory(w, channel, base.Add(5*time.Second))
			count := 0
			for _, e := range got {
				count += strings.Count(e.Reply, "same")
			}
			if count != 3 {
				t.Fatalf("ambiguous candidate arbitrarily consumed: %+v", got)
			}
		})
	}
}

func TestWindow_ReplyOriginAndBounds_PreservesExistingLimits(t *testing.T) {
	for _, scenario := range []string{"foreign_generation", "age", "count", "idempotent", "pending_cap", "weighted_count"} {
		t.Run(scenario, func(t *testing.T) {
			w := window.New("")
			batch := replyBatch(w, channel, "1", base)
			now := base.Add(3 * time.Second)
			switch scenario {
			case "foreign_generation":
				w = window.New("")
				replyBatch(w, channel, "1", base)
			case "age":
				now = base.Add(window.MaxAge + time.Second)
				w.Evict(now)
			case "count":
				for i := 2; i <= 12; i++ {
					replyBatch(w, channel, fmt.Sprint(i), base.Add(time.Duration(i)*time.Millisecond))
				}
				w.Evict(now)
			case "pending_cap":
				for i := 2; i <= 12; i++ {
					w.Ingest([]window.Line{{ID: fmt.Sprint(i), Key: channel, Speaker: "Mara", Text: fmt.Sprint(i), Time: base.Add(time.Duration(i) * time.Millisecond)}}, base)
				}
				batch = w.Take(channel)
				if batch.Pending != window.PendingCap || batch.Dropped != 1 || len(batch.Lines) != window.PendingCap || batch.Lines[len(batch.Lines)-1].ID != "12" {
					t.Fatal("pending cap changed its selected origin")
				}
			}
			accepted := w.RecordReply(batch, "original", "p", false, base, now)
			want := scenario == "idempotent" || scenario == "pending_cap" || scenario == "weighted_count"
			if accepted != want {
				t.Fatalf("accepted=%t want=%t", accepted, want)
			}
			if scenario == "idempotent" {
				if !w.RecordReply(batch, "original", "different", true, base, now) || w.RecordReply(batch, "replacement", "p", false, base, now) {
					t.Fatal("origin record overwritten or non-idempotent")
				}
				got := replyHistory(w, channel, now)
				if len(got) != 1 || got[0].Reply != "original" {
					t.Fatalf("original changed: %+v", got)
				}
			}
			if scenario == "weighted_count" {
				for i := 2; i <= 6; i++ {
					b := replyBatch(w, channel, fmt.Sprint(i), base.Add(time.Duration(i)*time.Millisecond))
					w.RecordReply(b, "reply "+fmt.Sprint(i), "p"+fmt.Sprint(i), false, base, now)
				}
				w.Evict(now)
				got := replyHistory(w, channel, now)
				if len(got) != window.MaxLines/2 || got[0].Input != "Mara: input 2" {
					t.Fatalf("attached replies bypassed equivalent ten-line budget: %+v", got)
				}
				if w.RecordReply(batch, "resurrect", "p", false, base, now) {
					t.Fatal("evicted anchor resurrected")
				}
			}
		})
	}
}

func TestWindow_EchoAfterReplyExpiry_RetainsIndependentObservation(t *testing.T) {
	for _, age := range []bool{false, true} {
		t.Run(fmt.Sprintf("age_%t", age), func(t *testing.T) {
			w := window.New("")
			batch := replyBatch(w, channel, "1", base)
			w.RecordReply(batch, "reply", "", true, base, base.Add(time.Second))
			now := base.Add(2 * time.Second)
			if age {
				now = base.Add(window.MaxAge + time.Second)
			} else {
				for i := 2; i <= 12; i++ {
					replyBatch(w, channel, fmt.Sprint(i), base.Add(time.Duration(i)*time.Millisecond))
				}
			}
			w.Evict(now)
			replyBatch(w, channel, "fresh", now)
			w.Ingest([]window.Line{{ID: "late-echo", Key: channel, Own: true, Text: "reply", Time: now}}, now)
			got := replyHistory(w, channel, now.Add(time.Second))
			if len(got) == 0 || got[len(got)-1].Reply != "reply" {
				t.Fatalf("evicted local receipt suppressed independent own observation: %+v", got)
			}
			if w.RecordReply(batch, "resurrect", "", true, base, now) {
				t.Fatal("late echo resurrected expired origin")
			}
		})
	}
}
