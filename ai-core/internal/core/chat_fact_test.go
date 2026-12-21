package core_test

import (
	"strings"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
)

func answerTurn(r *rig, text string) {
	r.advance(2 * settleTime)
	r.messages.add(channel, "vesper", text, r.clock)
	r.tick()
	r.settle()
}

func TestChatFactGate_TrimmedDraftIsPostedAndOnlyItIsRemembered(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Reply: "Six messages of this. Keep going."}, {Reply: "A fine answer."}}
	answerTurn(r, "first question")
	answerTurn(r, "second question")

	if len(r.messages.posts) != 2 || r.messages.posts[0].text != "Keep going." || r.messages.posts[1].text != "A fine answer." {
		t.Fatalf("posts = %+v, want the trimmed remainder then the next answer", r.messages.posts)
	}
	second := r.runner.calls[1]
	if len(second.history) != 1 || second.history[0].Reply != "Keep going." || len(second.chat.Transcript) != 2 || second.chat.Transcript[1].Text != "Keep going." || !second.chat.Transcript[1].Own {
		t.Fatalf("second call = %+v, want only the delivered text remembered as the own line", second)
	}
	logs := r.logs.String()
	if !strings.Contains(logs, "msg=\"chat-fact gate\"") || !strings.Contains(logs, "outcome=trimmed") || !strings.Contains(logs, "classes=[frequency]") || strings.Contains(logs, "Six messages") {
		t.Fatalf("logs = %s, want the outcome and classes without draft text", logs)
	}
}

func TestChatFactGate_WithholdRecordsNoReply(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Reply: "Six messages in a row."}, {Reply: "A fine answer."}}
	answerTurn(r, "first question")
	if len(r.runner.calls) != 1 || len(r.messages.posts) != 0 {
		t.Fatalf("calls = %d, posts = %+v, want one run and nothing posted", len(r.runner.calls), r.messages.posts)
	}
	answerTurn(r, "second question")

	second := r.runner.calls[1]
	if len(second.history) != 1 || second.history[0].Reply != "" || len(second.chat.Transcript) != 1 || second.chat.Transcript[0].Own {
		t.Fatalf("second call = %+v, want the withheld draft absent from history", second)
	}
	if logs := r.logs.String(); !strings.Contains(logs, "outcome=withheld") || !strings.Contains(logs, "outcome=chat-fact-withheld") {
		t.Fatalf("logs = %s, want the withheld outcome", logs)
	}
}

func TestCore_DeliveryGateOrder(t *testing.T) {
	t.Run("a repeated draft is re-asked before the gate trims the retry", func(t *testing.T) {
		r := newRig(t)
		r.messages.add(channel, "vesper", "old question", r.clock.Add(-time.Minute))
		r.messages.add(channel, "GangolfBot", "We have this already!", r.clock.Add(-time.Minute+time.Second))
		r.bootstrap(t)
		r.runner.results = []processor.Result{{Reply: "Gangolf: we have this already"}, {Reply: "Gangolf: Six messages of this. Fresh take."}}
		answerTurn(r, "new question")
		if len(r.runner.calls) != 2 || len(r.messages.posts) != 1 || r.messages.posts[0].text != "Fresh take." {
			t.Fatalf("calls = %d, posts = %+v, want a re-ask and the sanitized, trimmed retry", len(r.runner.calls), r.messages.posts)
		}
	})
	t.Run("the repeat guard sees the draft before the gate trims it", func(t *testing.T) {
		r := newRig(t)
		r.messages.add(channel, "vesper", "old question", r.clock.Add(-time.Minute))
		r.messages.add(channel, "GangolfBot", "We have this already!", r.clock.Add(-time.Minute+time.Second))
		r.bootstrap(t)
		r.runner.results = []processor.Result{{Reply: "Six messages of this. We have this already!"}}
		answerTurn(r, "new question")
		if len(r.runner.calls) != 1 || len(r.messages.posts) != 1 || r.messages.posts[0].text != "We have this already!" {
			t.Fatalf("calls = %d, posts = %+v, want one run and the trimmed remainder", len(r.runner.calls), r.messages.posts)
		}
	})
}

func TestChatFactGate_FallbackIsNotGated(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Failed: true, Silent: true}, {Failed: true, Silent: true}}
	answerTurn(r, "first question")
	if len(r.messages.posts) != 1 || r.messages.posts[0].text != processor.ConversationalFallback || strings.Contains(r.logs.String(), "chat-fact gate") {
		t.Fatalf("posts = %+v, want the authored fallback untouched by the gate", r.messages.posts)
	}
}
