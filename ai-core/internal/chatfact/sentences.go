package chatfact

import "unicode"

const terminators = ".!?…"

func sentences(text string) []string {
	runes := []rune(text)
	inside := map[int]bool{}
	for _, q := range quotes(runes) {
		for i := q.start; i <= q.end; i++ {
			inside[i] = true
		}
		if q.end-1 > q.start && isTerminator(runes[q.end-1]) {
			delete(inside, q.end-1)
		}
	}
	var parts []string
	start := 0
	for i := 0; i < len(runes); i++ {
		if inside[i] || !isTerminator(runes[i]) {
			continue
		}
		end := i + 1
		for end < len(runes) && (isTerminator(runes[end]) || isCloser(runes[end])) {
			end++
		}
		if end < len(runes) && !unicode.IsSpace(runes[end]) {
			i = end - 1
			continue
		}
		for end < len(runes) && unicode.IsSpace(runes[end]) {
			end++
		}
		parts = append(parts, string(runes[start:end]))
		start, i = end, end-1
	}
	if start < len(runes) {
		parts = append(parts, string(runes[start:]))
	}
	return parts
}

func isTerminator(r rune) bool {
	for _, t := range terminators {
		if r == t {
			return true
		}
	}
	return false
}

func isCloser(r rune) bool {
	switch r {
	case '"', '”', '’', '\'', ')':
		return true
	}
	return false
}
