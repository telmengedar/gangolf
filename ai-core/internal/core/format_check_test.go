package core_test

import (
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/core"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
)

func answerWith(t *testing.T, speakers []string, results ...processor.Result) *rig {
	t.Helper()
	r := newRig(t)
	r.bootstrap(t)
	r.runner.results = results
	r.advance(time.Second)
	for _, speaker := range speakers {
		r.messages.add(channel, speaker, "hello everyone", r.clock)
	}
	r.tick()
	r.settle()
	return r
}

func TestSanitize_StripsOwnYouLabel(t *testing.T) {
	for reply, want := range map[string]string{
		"Gangolf (you): hello there":    "hello there",
		"gangolf (YOU):hello there":     "hello there",
		"GangolfBot (you): hello there": "hello there",
		"Gangolf (you) hello there":     "Gangolf (you) hello there",
	} {
		if posts := postedFor(t, reply); len(posts) != 1 || posts[0].text != want {
			t.Errorf("reply %q: posts = %+v, want %q", reply, posts, want)
		}
	}
}

func TestUnsafeReply_Placeholder(t *testing.T) {
	for name, scenario := range map[string]struct {
		reply  string
		unsafe bool
	}{
		"short all caps":                 {"SOME MESSAGE", true},
		"single capital letter":          {"F", true},
		"three words in capitals":        {"WHAT A MESS!", true},
		"four words in capitals":         {"THAT IS JUST WRONG", false},
		"short with lower case":          {"lol ok", false},
		"capitalised sentence":           {"Nice try, but no.", false},
		"digits only":                    {"42", false},
		"short capitals plus lower case": {"OK then", false},
	} {
		r := answerWith(t, []string{"vesper"}, processor.Result{Reply: scenario.reply}, processor.Result{Reply: scenario.reply})
		if len(r.runner.calls) == 0 || len(r.messages.posts) != 1 {
			t.Fatalf("%s: scenario did not produce a turn: calls=%d posts=%+v", name, len(r.runner.calls), r.messages.posts)
		}
		wantCalls, wantPost := 1, scenario.reply
		if scenario.unsafe {
			wantCalls, wantPost = 2, core.SafeFallback
		}
		if len(r.runner.calls) != wantCalls || r.messages.posts[0].text != wantPost {
			t.Errorf("%s: calls = %d, post = %q, want %d calls and %q", name, len(r.runner.calls), r.messages.posts[0].text, wantCalls, wantPost)
		}
	}
}

func TestUnsafeReply_ForeignSpeakerLabel(t *testing.T) {
	for name, scenario := range map[string]struct {
		reply  string
		unsafe bool
	}{
		"roster name and colon":             {"Kestrel: you also can't spell", true},
		"roster name in other case":         {"kestrel: you also can't spell", true},
		"roster name with comma":            {"Kestrel, nice try", false},
		"name that is not in the roster":    {"Nobody: you also can't spell", false},
		"roster name later in the sentence": {"nice try Kestrel: you also can't spell", false},
	} {
		r := answerWith(t, []string{"Kestrel", "vesper"}, processor.Result{Reply: scenario.reply}, processor.Result{Reply: scenario.reply})
		if len(r.runner.calls) == 0 || len(r.messages.posts) != 1 {
			t.Fatalf("%s: scenario did not produce a turn: calls=%d posts=%+v", name, len(r.runner.calls), r.messages.posts)
		}
		wantCalls, wantPost := 1, scenario.reply
		if scenario.unsafe {
			wantCalls, wantPost = 2, core.SafeFallback
		}
		if len(r.runner.calls) != wantCalls || r.messages.posts[0].text != wantPost {
			t.Errorf("%s: calls = %d, post = %q, want %d calls and %q", name, len(r.runner.calls), r.messages.posts[0].text, wantCalls, wantPost)
		}
	}
}

func TestCore_PlaceholderDraftIsReasked(t *testing.T) {
	r := answerWith(t, []string{"vesper"}, processor.Result{Reply: "SOME MESSAGE"}, processor.Result{Reply: "fine, here is a real answer"})
	if len(r.runner.calls) != 2 || len(r.messages.posts) != 1 || r.messages.posts[0].text != "fine, here is a real answer" {
		t.Fatalf("calls = %d, posts = %+v, want the placeholder re-asked once and the usable retry posted", len(r.runner.calls), r.messages.posts)
	}
}
