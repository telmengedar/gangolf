package chatfact

import (
	"strconv"
	"strings"
	"unicode"
)

var cardinals = wordSet("two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety", "hundred", "thousand", "dozen")

var ordinals = wordSet("first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth", "ninth", "tenth", "eleventh", "twelfth", "thirteenth", "fourteenth", "fifteenth", "sixteenth", "seventeenth", "eighteenth", "nineteenth", "twentieth")

var positionNouns = wordSet("message", "messages", "msg", "msgs", "line", "lines", "post", "posts", "comment", "comments")

var chatNouns = wordSet("round", "rounds", "copy", "copies", "repeat", "repeats", "complaint", "complaints", "accusation", "accusations", "insult", "insults", "claim", "claims", "rant", "rants", "spam", "message", "messages", "msg", "msgs", "line", "lines", "post", "posts", "comment", "comments", "reply", "replies")

var chatVerbs = wordSet("said", "say", "says", "saying", "typed", "type", "types", "wrote", "write", "writes", "written", "posted", "asked", "ask", "asks", "sent", "send", "repeated", "spammed", "complained", "mentioned", "claimed", "told", "called", "spelled", "spell", "misspelled", "misspell", "whined", "begged", "insisted", "accused", "raised", "pasted")

func wordSet(words ...string) map[string]bool {
	set := make(map[string]bool, len(words))
	for _, word := range words {
		set[word] = true
	}
	return set
}

func tokens(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !isWordRune(r) && r != '_' })
}

func isNumber(token string, floor int) bool {
	if allDigits(token) {
		value, err := strconv.Atoi(token)
		return err != nil || value >= floor
	}
	return cardinals[token] || floor < 2 && token == "one"
}

func allDigits(token string) bool {
	return token != "" && strings.IndexFunc(token, func(r rune) bool { return !unicode.IsDigit(r) }) < 0
}

func isOrdinal(token string) bool {
	if ordinals[token] {
		return true
	}
	for _, suffix := range []string{"st", "nd", "rd", "th"} {
		if strings.HasSuffix(token, suffix) && allDigits(strings.TrimSuffix(token, suffix)) {
			return true
		}
	}
	return false
}

func near(words []string, from, span int, in map[string]bool) bool {
	for j := from; j < len(words) && j < from+span; j++ {
		if in[words[j]] {
			return true
		}
	}
	return false
}

func positional(words []string) bool {
	for i, word := range words {
		if positionNouns[word] {
			next := i + 1
			if next < len(words) && (words[next] == "number" || words[next] == "no") {
				next++
			}
			if next < len(words) && (isNumber(words[next], 1) || isOrdinal(words[next])) {
				return true
			}
			if next < len(words) && words[next] == "ago" {
				return true
			}
		}
		if isOrdinal(word) && near(words, i+1, 2, positionNouns) {
			return true
		}
	}
	return false
}

func frequent(words []string) bool {
	counted, active, repeated := false, false, false
	for i, word := range words {
		if isNumber(word, 2) {
			counted = true
			if near(words, i+1, 3, chatNouns) {
				return true
			}
		}
		active = active || chatNouns[word] || chatVerbs[word]
		repeated = repeated || word == "twice" || word == "thrice" || (word == "times" || word == "time") && i > 0 && isNumber(words[i-1], 2)
	}
	return repeated && active || counted && strings.Contains(" "+strings.Join(words, " ")+" ", " in a row ")
}
