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
		"smallest word count":                "Two messages of this. Try a better joke.",
		"smallest digit count":               "That is 2 messages already. Try a better joke.",
		"times with a verb on no list":       "Noel keeps pointing out six times first. Try a better joke.",
		"times at the end of the sentence":   "That is three times now. Try a better joke.",
		"digit times":                        "That is 4 times today. Try a better joke.",
		"times then the beside a chat verb":  "You asked three times the same question. Try a better joke.",
		"times then more beside a chat verb": "You said it three times more. Try a better joke.",
		"times then as beside a chat verb":   "Noel wrote that five times as if it helps. Try a better joke.",
		"times then a beside a chat verb":    "You've posted it four times a minute. Try a better joke.",
		"times then the beside a verb":       "You repeated it three times the whole stream. Try a better joke.",
		"times then the beside a noun only":  "That is four times the same complaint. Try a better joke.",
		"chat verb after the count":          "Three times the same thing, you said. Try a better joke.",
		"ordinal time":                       "You said that for the fifth time. Try a better joke.",
		"digit ordinal time":                 "That is the 3rd time today. Try a better joke.",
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
			for _, claim := range []string{"messages", "rounds", "copies", "accusations", "twice", "times", "time", "row", "lines"} {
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
		"noun followed by one":           "Look at message one again. Try again.",
		"noun followed by a digit one":   "Look at message 1 again. Try again.",
		"ordinal before the noun":        "The fourth message was the worst. Try again.",
		"digit ordinal":                  "Your 2nd message was fine. Try again.",
		"relative position":              "You said it six messages ago. Try again.",
		"noun no number word":            "You forgot a bracket in message no four. Try again.",
		"noun no digit":                  "You forgot a bracket in message no 4. Try again.",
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

func TestChatFactGate_OrdinalsFromSecondUp(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Noel", "no")})
	for draft, class := range map[string]string{
		"Noel keeps pointing out six times first. Fine.": chatfact.Frequency,
		"You said that for the fifth time. Fine.":        chatfact.Frequency,
		"That was your fourth message. Fine.":            chatfact.Position,
		"See message no. 4 for that. Fine.":              chatfact.Position,
		"Look at the second post. Fine.":                 chatfact.Position,
		"Your second line was weaker. Fine.":             chatfact.Position,
	} {
		if verdict := chatfact.Check(draft, chat); !slices.Equal(verdict.Classes, []string{class}) || verdict.Text != "Fine." {
			t.Fatalf("%q = %+v, want %s removed", draft, verdict, class)
		}
	}
	for _, draft := range []string{
		"It is three times faster. Fine.",
		"It was twice as loud. Fine.",
		"That was a good first post. Fine.",
		"For the first time you made sense. Fine.",
		"Your 1st message was fine. Fine.",
		"Messages no one reads are still messages. Fine.",
		"The second line of defence holds. Fine.",
		"The second line of defense holds. Fine.",
	} {
		if verdict := chatfact.Check(draft, chat); verdict.Text != draft || len(verdict.Classes) != 0 {
			t.Fatalf("%q was changed: %+v", draft, verdict)
		}
	}
}

func TestChatFactGate_NoBeforeADigitAbbreviatesOnlyAsAWord(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Noel", "no")})
	verdict := chatfact.Check("Nice piano. 4 messages of this. Fine.", chat)
	if verdict.Text != "Nice piano. Fine." || !slices.Equal(verdict.Classes, []string{chatfact.Frequency}) {
		t.Fatalf("a word ending in no merged two sentences: %+v", verdict)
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
	if len(chat.Current) != 2 || len(unnamed.Classes) != 0 || unnamed.Text != `You said "maybe ten" there. Bold.` {
		t.Fatalf("quote of one of two addressed speakers was touched: %+v", unnamed)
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

func TestChatFactGate_QuoteMatching(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Dana", "whatever"), said("Noel", "noel was here today")},
		said("Mara", "yes"), said("Mara", "no"), said("Mara", "Maybe  TEN is my guess"), own("it was often wrong"), said("Mara", "give ten"))
	for name, scenario := range map[string]struct{ draft, want string }{
		"a quote of the minimum length is checked":           {`You said "yes" earlier. Bold.`, "Bold."},
		"a quote below the minimum length is not checked":    {`You said "no" earlier. Bold.`, `You said "no" earlier. Bold.`},
		"a fragment inside a longer line is matched":         {`You said "maybe ten" earlier. Bold.`, "Bold."},
		"a frame subject that is not the owner is checked":   {`Dana said "noel was here today" earlier. Bold.`, "Bold."},
		"an owner named inside the quote is not named":       {`The line "noel was here today" is a classic. Bold.`, "Bold."},
		"an owner named outside the quote is named":          {`Noel is here, the line "noel was here today" is a classic. Bold.`, `Noel is here, the line "noel was here today" is a classic. Bold.`},
		"his own line containing the fragment inside a word": {`You said "ten" earlier. Bold.`, "Bold."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if verdict := chatfact.Check(scenario.draft, chat); verdict.Text != scenario.want {
				t.Fatalf("got %q, want %q", verdict.Text, scenario.want)
			}
		})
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
	for _, draft := range []string{"Six messages in a row.", "Six messages? Message four!", "You typed it twice.", "Six messages in a row. ...", "Six messages in a row. ?!"} {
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
		"That is three times a day, which is plenty.",
		"Five times four is twenty.",
		"It runs twice as fast and three times the size.",
		"It was my first time here.",
		"You said it one time. Fine.",
		"You wrote that 1 time. Fine.",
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
