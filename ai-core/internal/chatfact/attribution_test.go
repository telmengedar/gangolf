package chatfact_test

import (
	"slices"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/chatfact"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func withReply(chat processor.Chat, reply string) processor.Chat {
	chat.PreviousReply = []string{reply}
	return chat
}

func TestChatFactGate_TextUnitCounts(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Ada", "hello there")})
	for name, draft := range map[string]string{
		"paragraphs before word salad":      "Six paragraphs of word salad. Fine.",
		"thoughts after an -ing chat verb":  "You are typing five separate thoughts. Fine.",
		"essays":                            "Four essays in one evening. Fine.",
		"named cost of points":              "Three points about the game. Fine.",
		"twice bound to an -ing chat verb":  "You keep typing it twice. Fine.",
		"times bound to an -ing chat verb":  "You keep posting it six times. Fine.",
		"versions as a count noun":          "Seven versions of one excuse. Fine.",
		"digit before a text unit noun":     "That is 12 sentences by now. Fine.",
		"words with a filler in between":    "Nine whole angry words and nothing new. Fine.",
		"arguments directly after a number": "Ten arguments, none new. Fine.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			verdict := chatfact.Check(draft, chat)
			if !slices.Equal(verdict.Classes, []string{chatfact.Frequency}) || verdict.Text != "Fine." {
				t.Fatalf("text unit count not removed: %+v", verdict)
			}
		})
	}
}

func TestChatFactGate_SingleTextUnitIsNotACount(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Ada", "hello there")})
	for _, draft := range []string{"One question, fair enough.", "That was a good point, Ada.", "Your word against mine."} {
		if verdict := chatfact.Check(draft, chat); verdict.Text != draft || len(verdict.Classes) != 0 {
			t.Fatalf("%q was touched: %+v", draft, verdict)
		}
	}
}

func TestChatFactGate_UnquotedAttributionResolvesYou(t *testing.T) {
	t.Parallel()
	transcript := []window.Said{said("Bea", "maybe ten for sure")}
	draft := "You're the one who typed maybe ten for sure. Bold."
	other := chatfact.Check(draft, chatOf([]window.Said{said("Ada", "gangolf what now")}, transcript...))
	if len(other.Classes) != 1 || other.Classes[0] != chatfact.Quote || other.Text != "Bold." {
		t.Fatalf("sentence aimed at the wrong speaker was not removed: %+v", other)
	}
	owner := chatfact.Check(draft, chatOf([]window.Said{said("Bea", "gangolf what now")}, transcript...))
	if len(owner.Classes) != 0 || owner.Text != draft {
		t.Fatalf("sentence aimed at the owner was touched: %+v", owner)
	}
	vocative := chatfact.Check("Bea, you typed maybe ten for sure. Bold.", chatOf([]window.Said{said("Ada", "gangolf what now")}, transcript...))
	if len(vocative.Classes) != 0 {
		t.Fatalf("vocative did not make the owner the addressee: %+v", vocative)
	}
	mention := chatfact.Check("@Ada you typed maybe ten for sure. Bold.", chatOf([]window.Said{said("Bea", "gangolf what now")}, said("Ada", "hello all"), transcript[0]))
	if len(mention.Classes) != 1 {
		t.Fatalf("mention of another speaker did not move the addressee: %+v", mention)
	}
}

func TestChatFactGate_NamedSubjectResolvesToThatSpeaker(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Ada", "gangolf what now")}, said("Bea", "maybe ten for sure"), said("Cara", "lol"))
	if verdict := chatfact.Check("Bea typed maybe ten for sure. Bold.", chat); len(verdict.Classes) != 0 {
		t.Fatalf("correct name was touched: %+v", verdict)
	}
	if verdict := chatfact.Check("Cara typed maybe ten for sure. Bold.", chat); len(verdict.Classes) != 1 || verdict.Text != "Bold." {
		t.Fatalf("wrong name was not removed: %+v", verdict)
	}
	own := withReply(chat, "good luck with that")
	if verdict := chatfact.Check("I told you good luck with that. Bold.", own); len(verdict.Classes) != 0 {
		t.Fatalf("first person over his own reply was touched: %+v", verdict)
	}
	if verdict := chatfact.Check("Bea told you good luck with that. Bold.", own); len(verdict.Classes) != 1 {
		t.Fatalf("his own words pinned on another speaker were not removed: %+v", verdict)
	}
}

func TestChatFactGate_QuotedAttributionResolvesSubject(t *testing.T) {
	t.Parallel()
	transcript := []window.Said{said("Bea", "maybe ten for sure")}
	draft := `Bea is funny. You said "maybe ten for sure" earlier. Bold.`
	wrong := chatfact.Check(draft, chatOf([]window.Said{said("Ada", "gangolf what now")}, transcript...))
	if len(wrong.Classes) != 1 || wrong.Text != "Bea is funny. Bold." {
		t.Fatalf("owner named elsewhere still supported a quote aimed at someone else: %+v", wrong)
	}
	right := chatfact.Check(draft, chatOf([]window.Said{said("Bea", "gangolf what now")}, transcript...))
	if len(right.Classes) != 0 || right.Text != draft {
		t.Fatalf("quote aimed at the owner was touched: %+v", right)
	}
	two := chatfact.Check(`Bea said "maybe ten for sure" and you said "gangolf what now". Bold.`, chatOf([]window.Said{said("Ada", "gangolf what now")}, transcript...))
	if len(two.Classes) != 0 {
		t.Fatalf("each quote did not bind to its own verb: %+v", two)
	}
}

func TestChatFactGate_ThirdPersonResolvesToNonAddressee(t *testing.T) {
	t.Parallel()
	transcript := []window.Said{said("Bea", "maybe ten for sure")}
	passes := chatfact.Check("He typed maybe ten for sure. Bold.", chatOf([]window.Said{said("Ada", "gangolf what now")}, transcript...))
	if len(passes.Classes) != 0 {
		t.Fatalf("pronoun for a non-addressee owner was touched: %+v", passes)
	}
	removed := chatfact.Check("She typed maybe ten for sure. Bold.", chatOf([]window.Said{said("Bea", "gangolf what now")}, transcript...))
	if len(removed.Classes) != 1 || removed.Text != "Bold." {
		t.Fatalf("pronoun whose only owner is the addressee was not removed: %+v", removed)
	}
	plural := chatfact.Check("They typed maybe ten for sure. Bold.", chatOf([]window.Said{said("Ada", "gangolf what now")}, transcript...))
	if len(plural.Classes) != 0 {
		t.Fatalf("they did not resolve to a visible non-addressee speaker: %+v", plural)
	}
}

func TestChatFactGate_ParaphraseOutOfScope(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{{Speaker: "Ada", Text: "gangolf what now"}}, said("Bea", "your spelling is off"), said("Cara", "lol"))
	for _, draft := range []string{"Cara said you can't spell. Bold.", "Cara claims ownership of this. Bold.", "You told Bea something unkind. Bold."} {
		if verdict := chatfact.Check(draft, chat); verdict.Text != draft || len(verdict.Classes) != 0 {
			t.Fatalf("paraphrase without a verbatim span was touched: %q -> %+v", draft, verdict)
		}
	}
}

func TestChatFactGate_EchoOfOtherSpeaker(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Ada", "you are all wrong about this")}, said("Bea", "nah"), said("Bea", "that joke did not land"), said("Bea", "same old story again"))
	for name, draft := range map[string]string{
		"a long line verbatim":                "You are all wrong about this.",
		"a long line in a sentence":           "Well, you are all wrong about this, truly.",
		"a transcript line verbatim":          "That joke did not land!",
		"case and spacing differ":             "THAT joke  did NOT land",
		"a four word line in a sentence":      "Honestly, same old story again, truly.",
		"a four word line as the whole reply": "Same old story again.",
		"an echo beside kept content":         "Fine then. That joke did not land.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			verdict := chatfact.Check(draft, chat)
			if len(verdict.Classes) != 1 || verdict.Classes[0] != chatfact.Quote {
				t.Fatalf("echo not flagged: %+v", verdict)
			}
			if draft == "Fine then. That joke did not land." {
				if verdict.Text != "Fine then." {
					t.Fatalf("echo sentence not removed alone: %+v", verdict)
				}
			} else if !verdict.Withheld {
				t.Fatalf("echo-only reply was delivered: %+v", verdict)
			}
		})
	}
}

func TestChatFactGate_EchoRuleLeavesOrdinaryRepliesAlone(t *testing.T) {
	t.Parallel()
	chat := withReply(chatOf([]window.Said{said("Ada", "you are all wrong about this")}, said("Bea", "nah"), said("Bea", "hi"), said("Bea", "not a chance")), "I disagree completely")
	for name, draft := range map[string]string{
		"a short line inside a longer sentence": "Nah, not really.",
		"part of a long line":                   "You are all wrong, says who.",
		"a quoted line":                         `"you are all wrong about this" is the whole argument. Bold.`,
		"a line inside an attribution frame":    "Ada typed you are all wrong about this. Bold.",
		"his own earlier reply":                 "I disagree completely.",
		"a one word line as the whole reply":    "Nah.",
		"a greeting answered in kind":           "Hi!",
		"a three word line as the whole reply":  "Not a chance.",
		"a three word line inside a sentence":   "Honestly, not a chance, truly.",
		"a three word line beside kept content": "Fine then. Not a chance.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if verdict := chatfact.Check(draft, chat); verdict.Text != draft || len(verdict.Classes) != 0 {
				t.Fatalf("ordinary reply touched: %+v", verdict)
			}
		})
	}
}

func TestChatFactGate_EachIngChatVerbBindsACount(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Ada", "hello there")})
	for _, verb := range []string{"saying", "typing", "writing", "posting", "asking", "repeating", "spamming", "claiming", "sending", "complaining", "mentioning", "telling", "calling", "spelling", "misspelling", "whining", "begging", "insisting", "accusing", "raising", "pasting"} {
		t.Run(verb, func(t *testing.T) {
			t.Parallel()
			verdict := chatfact.Check("You keep "+verb+" it twice. Fine.", chat)
			if !slices.Equal(verdict.Classes, []string{chatfact.Frequency}) || verdict.Text != "Fine." {
				t.Fatalf("-ing form did not bind the count: %+v", verdict)
			}
		})
	}
}

func TestChatFactGate_UnquotedSpanNeedsAWholeLineOrFourWords(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Ada", "gangolf what is the plan for you")}, said("Bea", "nah"), said("Bea", "maybe ten"), said("Bea", "well good luck with that mate"), said("Bea", "so be it"), said("Cara", "lol"))
	for name, scenario := range map[string]struct{ draft, want string }{
		"a one word whole line of another speaker":       {"You typed nah. Bold.", "Bold."},
		"a two word whole line of another speaker":       {"You typed maybe ten. Bold.", "Bold."},
		"four words of a longer line":                    {"You typed good luck with that. Bold.", "Bold."},
		"four words after a skipped lead-in":             {"You told him good luck with that. Bold.", "Bold."},
		"the whole longer line":                          {"You typed well good luck with that mate. Bold.", "Bold."},
		"three words of a longer line":                   {"You typed good luck with. Bold.", "You typed good luck with. Bold."},
		"two words of a longer line":                     {"You typed maybe. Bold.", "You typed maybe. Bold."},
		"a function word the lead-in repeats":            {"I told you so. Bold.", "I told you so. Bold."},
		"a lead-in word that is a line of the addressee": {"I told you that already. Bold.", "I told you that already. Bold."},
		"a function word inside the question":            {"You asked what the plan is. Bold.", "You asked what the plan is. Bold."},
		"a three letter whole line of another speaker":   {"You said lol. Bold.", "Bold."},
		"a function word of a longer line":               {"You asked for the plan. Bold.", "You asked for the plan. Bold."},
		"words that are not the start of the line":       {"You typed like, good luck with that. Bold.", "You typed like, good luck with that. Bold."},
		"the verb reaches a long span":                   {"You typed, you know, well good luck with that mate. Bold.", "You typed, you know, well good luck with that mate. Bold."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if verdict := chatfact.Check(scenario.draft, chat); verdict.Text != scenario.want {
				t.Fatalf("got %q, want %q", verdict.Text, scenario.want)
			}
		})
	}
}

func TestChatFactGate_VerbsInsideAQuoteAreNotFrames(t *testing.T) {
	t.Parallel()
	chat := chatOf([]window.Said{said("Ada", "gangolf what now")}, said("Bea", "maybe ten for sure"), said("Cara", "lol"))
	draft := `Bea said Cara "typed" and later "maybe ten for sure" appeared. Bold.`
	if verdict := chatfact.Check(draft, chat); verdict.Text != draft || len(verdict.Classes) != 0 {
		t.Fatalf("a verb inside a quote became a frame: %+v", verdict)
	}
}
