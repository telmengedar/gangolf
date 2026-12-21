package chatfact

import (
	"slices"
	"strings"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

const (
	subjectReach = 6
	spanReach    = 12
	minEchoWords = 4
)

type subject struct {
	names []string
	self  bool
}

func (s subject) owns(owner window.Said) bool {
	return s.self && owner.Own || slices.ContainsFunc(s.names, func(name string) bool { return strings.EqualFold(name, owner.Speaker) })
}

type frame struct {
	subject  subject
	contents []string
}

type spoken struct {
	text       string
	start, end int
	quoted     bool
}

type roster struct {
	speakers  []string
	addressee []string
}

func isNameRune(r rune) bool { return isWordRune(r) || r == '_' }

func newRoster(draft string, chat processor.Chat) roster {
	r := roster{speakers: speakersOf(slices.Concat(chat.Current, chat.Transcript))}
	outside := masked(draft)
	for _, name := range r.speakers {
		if vocative(outside, name) {
			r.addressee = append(r.addressee, name)
		}
	}
	if len(r.addressee) == 0 {
		r.addressee = speakersOf(chat.Current)
	}
	return r
}

func speakersOf(lines []window.Said) []string {
	var names []string
	for _, line := range lines {
		if line.Speaker != "" && !slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(name, line.Speaker) }) {
			names = append(names, line.Speaker)
		}
	}
	return names
}

func vocative(text, name string) bool {
	runes := []rune(strings.ToLower(text))
	want := []rune(strings.ToLower(name))
	for i := 0; i+len(want) <= len(runes); i++ {
		after := i + len(want)
		if !slices.Equal(runes[i:after], want) || i > 0 && isNameRune(runes[i-1]) || after < len(runes) && isNameRune(runes[after]) {
			continue
		}
		if i > 0 && runes[i-1] == '@' || after < len(runes) && strings.ContainsRune(",:!?", runes[after]) {
			return true
		}
	}
	return false
}

func (r roster) resolve(word string) (subject, bool) {
	switch word {
	case "i", "me":
		return subject{self: true}, true
	case "you":
		return subject{names: r.addressee}, true
	case "he", "she", "they":
		return subject{names: slices.DeleteFunc(slices.Clone(r.speakers), func(name string) bool {
			return slices.ContainsFunc(r.addressee, func(addressed string) bool { return strings.EqualFold(addressed, name) })
		})}, true
	}
	for _, name := range r.speakers {
		if strings.EqualFold(name, word) {
			return subject{names: []string{name}}, true
		}
	}
	return subject{}, false
}

func wordsOf(runes []rune, qs []quote) []spoken {
	var words []spoken
	for i := 0; i < len(runes); {
		if !isNameRune(runes[i]) {
			i++
			continue
		}
		start := i
		for i < len(runes) && isNameRune(runes[i]) {
			i++
		}
		words = append(words, spoken{
			text:   strings.ToLower(string(runes[start:i])),
			start:  start,
			end:    i,
			quoted: slices.ContainsFunc(qs, func(q quote) bool { return start >= q.start && start <= q.end }),
		})
	}
	return words
}

func framesOf(sentence, draft string, chat processor.Chat, lines []window.Said) []frame {
	runes := []rune(sentence)
	qs := quotes(runes)
	words := wordsOf(runes, qs)
	who := newRoster(draft, chat)
	var verbs []int
	var frames []frame
	for i, w := range words {
		if w.quoted || !chatVerbs[w.text] {
			continue
		}
		if s, ok := subjectBefore(words, i, who); ok {
			verbs = append(verbs, i)
			frames = append(frames, frame{subject: s})
		}
	}
	for k, verb := range verbs {
		limit := len(words)
		if k+1 < len(verbs) {
			limit = verbs[k+1]
		}
		if span := spanAfter(runes, words, verb, limit, who, lines); span != "" {
			frames[k].contents = append(frames[k].contents, span)
		}
	}
	if len(frames) == 0 {
		return nil
	}
	for _, q := range qs {
		fragment := normalize(q.inner)
		if len([]rune(fragment)) < minQuoteRunes {
			continue
		}
		before := 0
		for before < len(words) && words[before].start < q.start {
			before++
		}
		owner := 0
		for k, verb := range verbs {
			if verb < before {
				owner = k
			}
		}
		frames[owner].contents = append(frames[owner].contents, fragment)
	}
	return frames
}

func subjectBefore(words []spoken, verb int, who roster) (subject, bool) {
	for j := verb - 1; j >= 0 && j >= verb-subjectReach && !words[j].quoted; j-- {
		if s, ok := who.resolve(words[j].text); ok {
			return s, true
		}
	}
	return subject{}, false
}

func spanAfter(runes []rune, words []spoken, verb, limit int, who roster, lines []window.Said) string {
	end := verb + 1
	for end < limit && end < verb+1+spanReach && !words[end].quoted {
		end++
	}
	from := verb + 1
	for from < end && leadsIn(words[from].text, who) {
		from++
	}
	if from == end {
		return ""
	}
	return longestOwned(runes, words[from:end], lines)
}

func longestOwned(runes []rune, words []spoken, lines []window.Said) string {
	for n := len(words); n > 0; n-- {
		fragment := normalize(string(runes[words[0].start:words[n-1].end]))
		if len([]rune(fragment)) < minQuoteRunes {
			return ""
		}
		if len(ownersOf(lines, fragment)) > 0 && (n >= minEchoWords || wholeLine(lines, fragment)) {
			return fragment
		}
	}
	return ""
}

func wholeLine(lines []window.Said, fragment string) bool {
	return slices.ContainsFunc(lines, func(line window.Said) bool { return normalize(line.Text) == fragment })
}

func leadsIn(word string, who roster) bool {
	if slices.Contains([]string{"that", "you", "me", "him", "her", "them", "us"}, word) {
		return true
	}
	return slices.ContainsFunc(who.speakers, func(name string) bool { return strings.EqualFold(name, word) })
}

func echoes(sentence string, lines []window.Said) bool {
	said := plain(masked(sentence))
	if said == "" {
		return false
	}
	for _, line := range lines {
		text := plain(line.Text)
		if line.Own || text == "" {
			continue
		}
		if strings.Count(text, " ") >= minEchoWords-1 && strings.Contains(" "+said+" ", " "+text+" ") {
			return true
		}
	}
	return false
}

func plain(text string) string { return strings.Join(tokens(text), " ") }
