package chatfact

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/telmengedar/gangolf/ai-core/internal/address"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

const (
	// Frequency marks a sentence that says how often chat activity happened.
	Frequency = "frequency"
	// Position marks a sentence that places a chat line by its position.
	Position = "position"
	// Quote marks a sentence that quotes a line without naming or being its speaker.
	Quote = "quote"

	minQuoteRunes = 3
)

// Verdict is the delivered text of a draft and the claim classes the gate found in it.
type Verdict struct {
	Text     string
	Classes  []string
	Withheld bool
}

// Check removes every sentence of the draft that states a chat fact the visible lines cannot support.
func Check(draft string, chat processor.Chat) Verdict {
	var kept strings.Builder
	var classes []string
	for _, sentence := range sentences(draft) {
		class := claim(sentence, draft, chat)
		if class == "" {
			kept.WriteString(sentence)
			continue
		}
		if !slices.Contains(classes, class) {
			classes = append(classes, class)
		}
	}
	if len(classes) == 0 {
		return Verdict{Text: draft}
	}
	remainder := strings.TrimSpace(kept.String())
	if strings.IndexFunc(remainder, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
		return Verdict{Classes: classes, Withheld: true}
	}
	return Verdict{Text: remainder, Classes: classes}
}

func claim(sentence, draft string, chat processor.Chat) string {
	words := tokens(masked(sentence))
	switch {
	case positional(words):
		return Position
	case frequent(words):
		return Frequency
	case misattributed(sentence, draft, chat):
		return Quote
	}
	return ""
}

func misattributed(sentence, draft string, chat processor.Chat) bool {
	lines := visible(chat)
	frames := framesOf(sentence, draft, chat, lines)
	if len(frames) == 0 {
		return quotedWithoutSubject(sentence, draft, chat, lines) || echoes(sentence, lines)
	}
	for _, f := range frames {
		for _, fragment := range f.contents {
			owners := ownersOf(lines, fragment)
			if len(owners) > 0 && !slices.ContainsFunc(owners, f.subject.owns) {
				return true
			}
		}
	}
	return false
}

func visible(chat processor.Chat) []window.Said {
	lines := slices.Concat(chat.Current, chat.Transcript)
	for _, reply := range chat.PreviousReply {
		lines = append(lines, window.Said{Text: reply, Own: true})
	}
	return lines
}

func ownersOf(lines []window.Said, fragment string) []window.Said {
	var owners []window.Said
	for _, line := range lines {
		if mentions(line.Text, fragment) {
			owners = append(owners, line)
		}
	}
	return owners
}

func quotedWithoutSubject(sentence, draft string, chat processor.Chat, lines []window.Said) bool {
	for _, q := range quotes([]rune(sentence)) {
		fragment := normalize(q.inner)
		if len([]rune(fragment)) < minQuoteRunes {
			continue
		}
		if owners := ownersOf(lines, fragment); len(owners) > 0 && !supported(owners, draft, chat.Current) {
			return true
		}
	}
	return false
}

func mentions(line, fragment string) bool {
	text := normalize(line)
	for from := 0; from < len(text); {
		at := strings.Index(text[from:], fragment)
		if at < 0 {
			return false
		}
		start := from + at
		end := start + len(fragment)
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		if !isWordRune(before) && !isWordRune(after) {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		from = start + size
	}
	return false
}

func supported(owners []window.Said, draft string, current []window.Said) bool {
	outside := masked(draft)
	for _, owner := range owners {
		if owner.Own || address.Names(outside, owner.Speaker) {
			return true
		}
	}
	return len(current) > 0 && !slices.ContainsFunc(current, func(line window.Said) bool {
		return !strings.EqualFold(line.Speaker, current[0].Speaker)
	}) && slices.ContainsFunc(owners, func(owner window.Said) bool {
		return strings.EqualFold(owner.Speaker, current[0].Speaker)
	})
}
