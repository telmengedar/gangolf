package lookup

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
)

const (
	maxPeople     = 4
	maxHabits     = 2
	maxStatements = 3
	maxChannel    = 5
	maxBytes      = 1200
)

// Entry is one line of knowledge and the key it is logged under.
type Entry struct {
	Key  string
	Text string
}

type shownPerson struct {
	*person
	name string
}

// Find returns the entries that fit the shown lines, most important first, and how many known people are on show.
func (s *Sheet) Find(lines []processor.ChatLine) ([]Entry, int) {
	texts := make([]string, len(lines))
	for i, line := range lines {
		texts[i] = fold(line.Text)
	}
	var channel, matching, habits, fill []Entry
	for _, entry := range s.channel {
		if len(channel) < maxChannel && entry.onShow(texts) {
			channel = append(channel, Entry{entry.key, entry.sentence})
		}
	}
	people := s.peopleOnShow(lines, texts)
	for _, who := range people {
		about := func(entry fact) Entry { return Entry{entry.key, who.name + ": " + entry.sentence} }
		for _, entry := range who.habits[:min(maxHabits, len(who.habits))] {
			habits = append(habits, about(entry))
		}
		var fitting, others []Entry
		for _, entry := range who.statements {
			if entry.onShow(texts) {
				fitting = append(fitting, about(entry))
			} else {
				others = append(others, about(entry))
			}
		}
		fitting = fitting[:min(maxStatements, len(fitting))]
		matching = append(matching, fitting...)
		fill = append(fill, others[:min(maxStatements-len(fitting), len(others))]...)
	}
	return withinLimit(slices.Concat(channel, matching, habits, fill)), len(people)
}

func withinLimit(ranked []Entry) []Entry {
	size := -1
	for i, entry := range ranked {
		size += 1 + len(entry.Text)
		if size > maxBytes {
			return ranked[:i]
		}
	}
	return ranked
}

func (s *Sheet) peopleOnShow(lines []processor.ChatLine, texts []string) []shownPerson {
	var found []shownPerson
	collect := func(matches func(name string) bool) {
		for _, known := range s.people {
			index := slices.IndexFunc(known.names, matches)
			seen := slices.ContainsFunc(found, func(who shownPerson) bool { return who.person == known })
			if index >= 0 && !seen && len(found) < maxPeople {
				found = append(found, shownPerson{known, known.names[index]})
			}
		}
	}
	writer := func(line processor.ChatLine) {
		if !line.Own {
			collect(func(name string) bool { return fold(name) == fold(line.Speaker) })
		}
	}
	named := func(text string) {
		collect(func(name string) bool { return appears(fold(name), text) })
	}
	for _, line := range lines {
		if line.Pending {
			writer(line)
		}
	}
	for i, line := range lines {
		if line.Pending {
			named(texts[i])
		}
	}
	for i, line := range slices.Backward(lines) {
		if !line.Pending {
			writer(line)
			named(texts[i])
		}
	}
	return found
}

func (f fact) onShow(texts []string) bool {
	return slices.ContainsFunc(f.words, func(word string) bool {
		return slices.ContainsFunc(texts, func(text string) bool { return appears(fold(word), text) })
	})
}

func fold(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

func appears(term, text string) bool {
	for start := 0; ; {
		at := strings.Index(text[start:], term)
		if at < 0 {
			return false
		}
		at += start
		before, _ := utf8.DecodeLastRuneInString(text[:at])
		after, _ := utf8.DecodeRuneInString(text[at+len(term):])
		if !isWordRune(before) && !isWordRune(after) {
			return true
		}
		start = at + 1
	}
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}
