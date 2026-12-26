// Package lookup finds what a channel's lookup sheet knows about the lines on show.
package lookup

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

const sheetVersion = "1"

// Sheet is one channel's knowledge in short form.
type Sheet struct {
	people  []*person
	channel []fact
}

// SheetError says why and where a sheet was refused, without quoting it.
type SheetError struct {
	Line   int
	Reason string
}

func (e *SheetError) Error() string {
	return fmt.Sprintf("lookup sheet line %d: %s", e.Line, e.Reason)
}

type person struct {
	names      []string
	habits     []fact
	statements []fact
}

type fact struct {
	key      string
	sentence string
	words    []string
}

type recordForm struct {
	least, most int
	after       []string
}

var recordForms = map[string]recordForm{
	"lookup-sheet": {4, 4, []string{""}},
	"person":       {3, math.MaxInt, []string{"lookup-sheet", "person", "habit", "statement"}},
	"habit":        {3, 3, []string{"person", "habit"}},
	"statement":    {4, 6, []string{"person", "habit", "statement"}},
	"channel":      {4, 6, []string{"lookup-sheet", "person", "habit", "statement", "channel"}},
	"end":          {2, 2, []string{"lookup-sheet", "person", "habit", "statement", "channel"}},
}

// Parse reads the sheet of one channel and refuses it as a whole when any record breaks the format.
func Parse(content string, channel window.Key) (*Sheet, error) {
	sheet := &Sheet{}
	names, keys := map[string]bool{}, map[string]bool{}
	previous := ""
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	for i, line := range lines {
		refuse := func(reason string) (*Sheet, error) {
			return nil, &SheetError{Line: i + 1, Reason: reason}
		}
		fields := strings.Split(line, "\t")
		kind := fields[0]
		form, known := recordForms[kind]
		switch {
		case !known:
			return refuse("unknown record kind")
		case len(fields) < form.least || len(fields) > form.most:
			return refuse("wrong number of fields")
		case slices.ContainsFunc(fields, func(field string) bool { return strings.TrimSpace(field) == "" }):
			return refuse("empty field")
		case !slices.Contains(form.after, previous):
			return refuse("record in the wrong place")
		}
		previous = kind
		switch kind {
		case "lookup-sheet":
			if fields[1] != sheetVersion {
				return refuse("another version")
			}
			if fields[2] != channel.Service || fields[3] != channel.Channel {
				return refuse("another channel")
			}
		case "person":
			for _, name := range fields[2:] {
				if names[fold(name)] {
					return refuse("name used twice")
				}
				names[fold(name)] = true
			}
			sheet.people = append(sheet.people, &person{names: fields[2:]})
		case "end":
			if fields[1] != strconv.Itoa(i-1) {
				return refuse("wrong record count")
			}
		default:
			if keys[fields[1]] {
				return refuse("key used twice")
			}
			keys[fields[1]] = true
			sheet.add(kind, fact{key: fields[1], sentence: fields[2], words: fields[3:]})
		}
	}
	if previous != "end" {
		return nil, &SheetError{Line: len(lines), Reason: "no end line"}
	}
	return sheet, nil
}

func (s *Sheet) add(kind string, entry fact) {
	if kind == "channel" {
		s.channel = append(s.channel, entry)
		return
	}
	owner := s.people[len(s.people)-1]
	if kind == "habit" {
		owner.habits = append(owner.habits, entry)
	} else {
		owner.statements = append(owner.statements, entry)
	}
}
