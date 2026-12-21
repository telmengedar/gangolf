package core_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/core"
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
	if len(second.history) != 1 || second.history[0].Reply != "Keep going." || !slices.Equal(second.chat.PreviousReply, []string{"Keep going."}) {
		t.Fatalf("second call = %+v, want only the delivered text remembered as the own line", second)
	}
	logs := r.logs.String()
	if !strings.Contains(logs, "msg=\"chat-fact gate\"") || !strings.Contains(logs, "outcome=trimmed") || !strings.Contains(logs, "classes=[frequency]") || strings.Contains(logs, "Six messages") {
		t.Fatalf("logs = %s, want the outcome and classes without draft text", logs)
	}
}

func TestCore_GateWithheldDraftIsReaskedOnce(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Reply: "Six messages in a row."}, {Reply: "Seven messages of this. Fresh take."}}
	answerTurn(r, "first question")
	if len(r.runner.calls) != 2 || len(r.messages.posts) != 1 || r.messages.posts[0].text != "Fresh take." {
		t.Fatalf("calls = %d, posts = %+v, want one re-ask and the trimmed retry posted", len(r.runner.calls), r.messages.posts)
	}
	logs := r.logs.String()
	if !strings.Contains(logs, "outcome=chat-fact-reask") || !strings.Contains(logs, "reason=chat-fact") || strings.Contains(logs, "violations=1") || strings.Contains(logs, "Six messages") {
		t.Fatalf("logs = %s, want the re-ask reason without a violation or draft text", logs)
	}
}

func TestCore_GateWithheldRetryIsSilentWithoutViolation(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Reply: "Six messages in a row."}, {Reply: "Message four again!"}, {Reply: "A third draft."}, {Reply: "A fine answer."}}
	answerTurn(r, "first question")
	if len(r.runner.calls) != 2 || len(r.messages.posts) != 0 {
		t.Fatalf("calls = %d, posts = %+v, want two compose calls and nothing posted", len(r.runner.calls), r.messages.posts)
	}
	answerTurn(r, "second question")

	third := r.runner.calls[2]
	if len(r.messages.posts) != 1 || r.messages.posts[0].text != "A third draft." || len(third.history) != 1 || third.history[0].Reply != "" || len(third.chat.PreviousReply) != 0 {
		t.Fatalf("posts = %+v, third call = %+v, want the withheld turn absent from history", r.messages.posts, third)
	}
	if len(third.chat.Current) != 1 || strings.Contains(third.input, "currently muted") {
		t.Fatalf("third call = %+v, want no violation notice", third)
	}
	if logs := r.logs.String(); !strings.Contains(logs, "outcome=withheld") || !strings.Contains(logs, "outcome=chat-fact-withheld") || strings.Contains(logs, "repeat-withheld") {
		t.Fatalf("logs = %s, want a silent chat-fact withhold", logs)
	}
}

func TestCore_TrimmedRepeatRetryCountsViolation(t *testing.T) {
	r := newRig(t)
	r.messages.add(channel, "vesper", "old question", r.clock.Add(-time.Minute))
	r.messages.add(channel, "GangolfBot", "We have this already!", r.clock.Add(-time.Minute+time.Second))
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Reply: "We have this already!"}, {Reply: "Six messages of this. We have this already!"}}
	answerTurn(r, "new question")
	if len(r.runner.calls) != 2 || len(r.messages.posts) != 1 || r.messages.posts[0].text != core.SafeFallback {
		t.Fatalf("calls = %d, posts = %+v, want the neutral line after a retry that repeats once trimmed", len(r.runner.calls), r.messages.posts)
	}
	if logs := r.logs.String(); !strings.Contains(logs, "outcome=repeat-withheld") || !strings.Contains(logs, "violations=1") || !strings.Contains(logs, "outcome=trimmed") {
		t.Fatalf("logs = %s, want a trimmed retry counted as one violation", logs)
	}
}

func TestChatFactGate_TrimmedTurnIsLoggedAsTrimmed(t *testing.T) {
	r, line := turnLogFor(t, processor.Result{Reply: "Six messages of this. Keep going."})
	if len(r.messages.posts) != 1 || r.messages.posts[0].text != "Keep going." || !strings.Contains(line, "outcome=trimmed") || !strings.Contains(line, "silent=false") {
		t.Fatalf("posts = %+v, turn line = %s, want the trimmed kind on the turn", r.messages.posts, line)
	}
}

func TestCore_DeliveryGateOrder(t *testing.T) {
	r := newRig(t)
	r.messages.add(channel, "vesper", "old question", r.clock.Add(-time.Minute))
	r.messages.add(channel, "GangolfBot", "We have this already!", r.clock.Add(-time.Minute+time.Second))
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Reply: "Six messages of this. We have this already!"}, {Reply: "A fresh answer."}}
	answerTurn(r, "new question")
	if len(r.runner.calls) != 2 || len(r.messages.posts) != 1 || r.messages.posts[0].text != "A fresh answer." {
		t.Fatalf("calls = %d, posts = %+v, want the trimmed repeat re-asked and the retry posted", len(r.runner.calls), r.messages.posts)
	}
	logs := r.logs.String()
	if !strings.Contains(logs, "outcome=repeat-reask") || !strings.Contains(logs, "reason=repeat") || strings.Contains(logs, "repeat-withheld") || strings.Contains(logs, "violations=1") {
		t.Fatalf("logs = %s, want a re-ask for the repeat without a violation", logs)
	}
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

func TestChatFactGate_DoesNotSeeTheMuteNotice(t *testing.T) {
	r := newRig(t)
	r.messages.add(channel, "vesper", "old question", r.clock.Add(-time.Minute))
	r.messages.add(channel, "GangolfBot", "same answer", r.clock.Add(-time.Minute+time.Second))
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Reply: "same answer"}, {Reply: "Same answer!"}}
	answerTurn(r, "first question")
	r.runner.result = processor.Result{Reply: `You were told "currently muted" for it. Fine answer.`}
	answerTurn(r, "second question")

	third := r.runner.calls[2]
	if len(third.chat.Current) != 2 || third.chat.Current[1].Speaker != "Notice" || !strings.Contains(third.chat.Current[1].Text, "currently muted") {
		t.Fatalf("third call chat = %+v, want the notice among the current entries", third.chat)
	}
	last := r.messages.posts[len(r.messages.posts)-1].text
	if last != `You were told "currently muted" for it. Fine answer.` || strings.Contains(r.logs.String(), "outcome=trimmed") || strings.Contains(r.logs.String(), "outcome=withheld") {
		t.Fatalf("last post = %q, logs = %s, want the draft delivered untouched", last, r.logs.String())
	}
}

func TestCore_EchoOfAViewerLineIsReaskedOnce(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.runner.results = []processor.Result{{Reply: "What do you think about the new game!"}, {Reply: "Fresh take."}}
	answerTurn(r, "what do you think about the new game")
	if len(r.runner.calls) != 2 || len(r.messages.posts) != 1 || r.messages.posts[0].text != "Fresh take." {
		t.Fatalf("calls = %d, posts = %+v, want one re-ask and the fresh draft posted", len(r.runner.calls), r.messages.posts)
	}
	logs := r.logs.String()
	if !strings.Contains(logs, "outcome=chat-fact-reask") || !strings.Contains(logs, "classes=[quote]") {
		t.Fatalf("logs = %s, want the quote class on the re-ask", logs)
	}
}

func TestChatFactGate_ShortEchoOfAGreeting_IsPostedOnce(t *testing.T) {
	r := newRig(t)
	r.bootstrap(t)
	r.runner.result = processor.Result{Reply: "Hi!"}
	answerTurn(r, "hi")
	if len(r.runner.calls) != 1 || len(r.runner.calls[0].chat.Current) != 1 || r.runner.calls[0].chat.Current[0].Text != "hi" {
		t.Fatalf("calls = %+v, want one call that answers the greeting", r.runner.calls)
	}
	if len(r.messages.posts) != 1 || r.messages.posts[0].text != "Hi!" {
		t.Fatalf("posts = %+v, want the greeting answered in kind", r.messages.posts)
	}
}
