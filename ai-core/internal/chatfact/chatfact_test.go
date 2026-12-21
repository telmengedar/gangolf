package chatfact_test

import (
	"slices"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/chatfact"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func said(speaker, text string) window.Said { return window.Said{Speaker: speaker, Text: text} }

func own(text string) window.Said { return window.Said{Speaker: "Gangolf", Text: text, Own: true} }

func chatOf(current []window.Said, transcript ...window.Said) processor.Chat {
	return processor.Chat{Current: current, Transcript: transcript}
}

func TestChatFactGate_TrimsFrequencyClaim(t *testing.T) {
	t.Parallel()
	for name, draft := range map[string]string{
		"digit count before a message noun":  "Noel posted 5 messages about it. Try a better joke.",
		"number word before a count noun":    "That is six rounds of the same joke. Try a better joke.",
		"count noun reached across fillers":  "Four whole angry messages and nothing new. Try a better joke.",
		"copies noun":                        "Four copies of one complaint. Try a better joke.",
		"accusation noun":                    "The same three accusations again. Try a better joke.",
		"adverb bound to a chat verb":        "You typed that twice. Try a better joke.",
		"times bound to a chat verb":         "You said it six times. Try a better joke.",
		"count with in a row":                "Three in a row, really. Try a better joke.",
		"claim after a label and whitespace": "Gangolf: Noel wrote eight lines.   Try a better joke.",
		"claim in the closing sentence":      "Try a better joke. You posted nine messages.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			verdict := chatfact.Check(draft, chatOf([]window.Said{said("Noel", "no")}))
			if !slices.Equal(verdict.Classes, []string{chatfact.Frequency}) || verdict.Withheld {
				t.Fatalf("frequency claim not flagged: %+v", verdict)
			}
			if verdict.Text == draft || verdict.Text == "" {
				t.Fatalf("claim sentence was not removed: %q", verdict.Text)
			}
			for _, claim := range []string{"messages", "rounds", "copies", "accusations", "twice", "times", "row", "lines"} {
				if containsWord(verdict.Text, claim) {
					t.Fatalf("remainder still carries the claim %q: %q", claim, verdict.Text)
				}
			}
		})
	}
}

func TestChatFactGate_TrimsExactRemainder(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Noel", "no")})
	for draft, want := range map[string]string{
		"Six messages of this. Keep going. Nice try.": "Keep going. Nice try.",
		"Keep going. Six messages of this. Nice try.": "Keep going. Nice try.",
		"Keep going. Nice try. Six messages of this.": "Keep going. Nice try.",
	} {
		verdict := chatfact.Check(draft, chat)
		if verdict.Text != want || verdict.Withheld {
			t.Fatalf("remainder of %q = %q, want %q", draft, verdict.Text, want)
		}
	}
}

func TestChatFactGate_TrimsPositionClaim(t *testing.T) {
	t.Parallel()
	for name, draft := range map[string]string{
		"noun followed by a number word": "You forgot a bracket in message four. Try again.",
		"noun followed by a digit":       "Look at message 3 again. Try again.",
		"noun number digit":              "Look at line number 2 again. Try again.",
		"ordinal before the noun":        "The fourth message was the worst. Try again.",
		"digit ordinal":                  "Your 2nd message was fine. Try again.",
		"relative position":              "You said it six messages ago. Try again.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			verdict := chatfact.Check(draft, chatOf([]window.Said{said("Noel", "no")}))
			if !slices.Equal(verdict.Classes, []string{chatfact.Position}) || verdict.Text != "Try again." {
				t.Fatalf("position claim not removed: %+v", verdict)
			}
		})
	}
}

func TestChatFactGate_FlagsEachProductionShape(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Noel", "you never fix anything"), said("Noel", "still nothing")},
		said("Mara", "maybe ten"), said("Noel", "nah"))
	for name, scenario := range map[string]struct {
		draft string
		class string
	}{
		"count of messages insisting":    {"Three messages insisting I never fix anything. Ridiculous.", chatfact.Frequency},
		"same accusations over messages": {"The same three accusations in five messages. Ridiculous.", chatfact.Frequency},
		"count of messages":              {"Six messages and still no point. Ridiculous.", chatfact.Frequency},
		"count of rounds":                {"Six rounds of this already. Ridiculous.", chatfact.Frequency},
		"bracket in a numbered message":  {"You forgot to close a bracket in message four. Ridiculous.", chatfact.Position},
		"quotes pinned on the speaker":   {`You say "nah" and "maybe ten" in one breath. Ridiculous.`, chatfact.Quote},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			verdict := chatfact.Check(scenario.draft, chat)
			if !slices.Equal(verdict.Classes, []string{scenario.class}) || verdict.Text != "Ridiculous." {
				t.Fatalf("production shape not removed: %+v", verdict)
			}
		})
	}
}

func TestChatFactGate_QuoteOwnership(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Noel", "fine, whatever")}, said("Mara", "maybe ten"), own("good luck with that"))
	cases := []struct {
		name  string
		draft string
		want  string
	}{
		{"quote of another speaker without naming them", `You said "maybe ten" earlier. Bold.`, "Bold."},
		{"quote naming its speaker", `Mara said "maybe ten" earlier. Bold.`, `Mara said "maybe ten" earlier. Bold.`},
		{"quote naming its speaker with a mention", `@mara said "maybe ten" earlier. Bold.`, `@mara said "maybe ten" earlier. Bold.`},
		{"quote of the only current speaker", `You said "fine, whatever" just now. Bold.`, `You said "fine, whatever" just now. Bold.`},
		{"quote of his own earlier reply", `I said "good luck with that" earlier. Bold.`, `I said "good luck with that" earlier. Bold.`},
		{"curly quotes", "You said “maybe ten” earlier. Bold.", "Bold."},
		{"single quotes", "You said 'maybe ten' earlier. Bold.", "Bold."},
		{"quote that no visible line contains", `You said "banana split" earlier. Bold.`, `You said "banana split" earlier. Bold.`},
		{"apostrophes are not quotes", "Don't say it's fine, Noel. Bold.", "Don't say it's fine, Noel. Bold."},
	}
	for _, scenario := range cases {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			if verdict := chatfact.Check(scenario.draft, chat); verdict.Text != scenario.want {
				t.Fatalf("got %q, want %q", verdict.Text, scenario.want)
			}
		})
	}
}

func TestChatFactGate_QuoteOverMultiSpeakerMessage(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Mara", "maybe ten"), said("Noel", "nah")})
	unnamed := chatfact.Check(`You said "maybe ten" there. Bold.`, chat)
	if len(chat.Current) != 2 || !slices.Equal(unnamed.Classes, []string{chatfact.Quote}) || unnamed.Text != "Bold." {
		t.Fatalf("quote over two speakers without a name was not removed: %+v", unnamed)
	}
	named := chatfact.Check(`Mara said "maybe ten" there. Bold.`, chat)
	if len(named.Classes) != 0 || named.Text != `Mara said "maybe ten" there. Bold.` {
		t.Fatalf("quote naming its owner was touched: %+v", named)
	}
	wrongName := chatfact.Check(`Noel said "maybe ten" there. Bold.`, chat)
	if !slices.Equal(wrongName.Classes, []string{chatfact.Quote}) {
		t.Fatalf("quote naming a different speaker passed: %+v", wrongName)
	}
}

func TestChatFactGate_QuotedCountIsNotAClaim(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Noel", `he wrote "two messages" and "twice"`)})
	draft := `Noel wrote "two messages" and "twice" there. Funny.`
	if verdict := chatfact.Check(draft, chat); verdict.Text != draft || len(verdict.Classes) != 0 {
		t.Fatalf("quoted count was read as a claim: %+v", verdict)
	}
}

func TestChatFactGate_WithholdsWhenNothingUsableRemains(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Noel", "no")})
	for _, draft := range []string{"Six messages in a row.", "Six messages? Message four!", "You typed it twice."} {
		verdict := chatfact.Check(draft, chat)
		if !verdict.Withheld || verdict.Text != "" || len(verdict.Classes) == 0 {
			t.Fatalf("%q was not withheld: %+v", draft, verdict)
		}
	}
}

func TestChatFactGate_CleanDraftUntouched(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Noel", "one"), said("Noel", "what is your take")}, said("Mara", "I like three things"))
	for _, draft := range []string{
		"That was three times faster than your last attempt, but still wrong.  ",
		"Version 3.5 is out. Ask Mara about it!",
		"One message was plenty; you made your point once.",
		"The first thing you learn is to listen... then speak?",
		"Your last message was the best one.",
		"  odd   spacing, no claims here ",
		"",
	} {
		verdict := chatfact.Check(draft, chat)
		if verdict.Text != draft || len(verdict.Classes) != 0 || verdict.Withheld {
			t.Fatalf("clean draft %q changed: %+v", draft, verdict)
		}
	}
}

func containsWord(text, word string) bool {
	for _, field := range splitWords(text) {
		if field == word {
			return true
		}
	}
	return false
}

func splitWords(text string) []string {
	var words []string
	current := ""
	for _, r := range text {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			current += string(r | 0x20)
			continue
		}
		if current != "" {
			words = append(words, current)
		}
		current = ""
	}
	if current != "" {
		words = append(words, current)
	}
	return words
}
