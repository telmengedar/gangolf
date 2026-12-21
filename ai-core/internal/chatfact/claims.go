package chatfact

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var cardinals = wordSet("two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety", "hundred", "thousand", "dozen")

var ordinals = wordSet("second", "third", "fourth", "fifth", "sixth", "seventh", "eighth", "ninth", "tenth", "eleventh", "twelfth", "thirteenth", "fourteenth", "fifteenth", "sixteenth", "seventeenth", "eighteenth", "nineteenth", "twentieth")

var positionNouns = wordSet("message", "messages", "msg", "msgs", "line", "lines", "post", "posts", "comment", "comments")

var chatNouns = wordSet("round", "rounds", "copy", "copies", "repeat", "repeats", "complaint", "complaints", "accusation", "accusations", "insult", "insults", "claim", "claims", "rant", "rants", "spam", "message", "messages", "msg", "msgs", "line", "lines", "post", "posts", "comment", "comments", "reply", "replies")

var countedNouns = wordSet("paragraph", "paragraphs", "sentence", "sentences", "word", "words", "thought", "thoughts", "essay", "essays", "question", "questions", "point", "points", "take", "takes", "attempt", "attempts", "tries", "version", "versions", "excuse", "excuses", "argument", "arguments")

var chatVerbs = wordSet("said", "say", "says", "saying", "typed", "type", "types", "wrote", "write", "writes", "written", "posted", "asked", "ask", "asks", "sent", "send", "repeated", "spammed", "complained", "mentioned", "claimed", "told", "called", "spelled", "spell", "misspelled", "misspell", "whined", "begged", "insisted", "accused", "raised", "pasted", "typing", "writing", "posting", "asking", "repeating", "spamming", "claiming", "sending", "complaining", "mentioning", "telling", "calling", "spelling", "misspelling", "whining", "begging", "insisting", "accusing", "raising", "pasting")

var multiplierFollowers = wordSet("as", "the", "a", "an", "per", "more", "less", "than", "faster", "slower", "bigger", "larger", "smaller", "better", "worse", "higher", "lower", "longer", "shorter", "stronger", "harder", "easier", "louder", "cheaper", "heavier", "older", "younger")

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
	if token == "1st" {
		return false
	}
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

func lineOfDefence(words []string, from int) bool {
	for j := from; j+2 < len(words) && j < from+2; j++ {
		if words[j] == "line" {
			return words[j+1] == "of" && (words[j+2] == "defense" || words[j+2] == "defence")
		}
	}
	return false
}

func positional(words []string) bool {
	for i, word := range words {
		if positionNouns[word] {
			next := i + 1
			if next < len(words) && (words[next] == "number" || words[next] == "no" && next+1 < len(words) && (allDigits(words[next+1]) || cardinals[words[next+1]])) {
				next++
			}
			if next < len(words) && (isNumber(words[next], 1) || isOrdinal(words[next])) {
				return true
			}
			if next < len(words) && words[next] == "ago" {
				return true
			}
		}
		if isOrdinal(word) && near(words, i+1, 2, positionNouns) && !lineOfDefence(words, i+1) {
			return true
		}
	}
	return false
}

func frequent(words []string) bool {
	active := slices.ContainsFunc(words, func(word string) bool { return chatNouns[word] || chatVerbs[word] })
	counted, repeated := false, false
	for i, word := range words {
		if isNumber(word, 2) {
			counted = true
			if near(words, i+1, 3, chatNouns) || near(words, i+1, 3, countedNouns) {
				return true
			}
		}
		if timesRepeated(words, i, active) {
			return true
		}
		repeated = repeated || word == "twice" || word == "thrice"
	}
	return repeated && active || counted && strings.Contains(" "+strings.Join(words, " ")+" ", " in a row ")
}

func timesRepeated(words []string, i int, active bool) bool {
	if i == 0 || words[i] != "time" && words[i] != "times" {
		return false
	}
	if isNumber(words[i-1], 2) {
		return active || i+1 == len(words) || !multiplies(words[i+1])
	}
	return words[i] == "time" && isOrdinal(words[i-1])
}

func multiplies(next string) bool {
	return multiplierFollowers[next] || isNumber(next, 1)
}
