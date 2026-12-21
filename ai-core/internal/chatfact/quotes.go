package chatfact

import (
	"strings"
	"unicode"
)

type quote struct {
	start, end int
	inner      string
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func quotes(runes []rune) []quote {
	var found []quote
	for i := 0; i < len(runes); i++ {
		closing, ok := closerFor(runes, i)
		if !ok {
			continue
		}
		if end := findCloser(runes, i+1, runes[i], closing); end > 0 {
			found = append(found, quote{start: i, end: end, inner: string(runes[i+1 : end])})
			i = end
		}
	}
	return found
}

func closerFor(runes []rune, i int) (rune, bool) {
	switch runes[i] {
	case '"':
		return '"', true
	case '“':
		return '”', true
	case '‘':
		return '’', true
	case '\'':
		opens := (i == 0 || !isWordRune(runes[i-1])) && i+1 < len(runes) && isWordRune(runes[i+1])
		return '\'', opens
	}
	return 0, false
}

func findCloser(runes []rune, from int, open, closing rune) int {
	for j := from; j < len(runes); j++ {
		if runes[j] != closing {
			continue
		}
		if closing == '"' || closing == '”' {
			return j
		}
		if !unicode.IsSpace(runes[j-1]) && (j+1 == len(runes) || !isWordRune(runes[j+1])) {
			return j
		}
	}
	return -1
}

func masked(text string) string {
	runes := []rune(text)
	for _, q := range quotes(runes) {
		for i := q.start; i <= q.end; i++ {
			runes[i] = ' '
		}
	}
	return string(runes)
}

func normalize(text string) string {
	folded := strings.Join(strings.Fields(strings.ToLower(text)), " ")
	return strings.Trim(folded, " .,!?;:…")
}
