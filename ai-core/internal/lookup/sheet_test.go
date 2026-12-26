package lookup_test

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/lookup"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

const header = "lookup-sheet\t1\tTwitch\t100200300"

func exampleChannel() window.Key { return window.Key{Service: "Twitch", Channel: "100200300"} }

func example(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/sheet-example.tsv")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func parse(t *testing.T, content string) *lookup.Sheet {
	t.Helper()
	sheet, err := lookup.Parse(content, exampleChannel())
	if err != nil {
		t.Fatal(err)
	}
	return sheet
}

func texts(entries []lookup.Entry) []string {
	found := []string{}
	for _, entry := range entries {
		found = append(found, entry.Text)
	}
	return found
}

func TestSheet_ReadsExample(t *testing.T) {
	sheet := parse(t, example(t))
	entries, people := sheet.Find([]processor.ChatLine{{Speaker: "RedFox", Text: "FNORP on my vellophone", Pending: true}})
	want := []lookup.Entry{
		{Key: "c-879002", Text: "FNORP turns the lights green, says RedFox"},
		{Key: "s-880450", Text: "RedFox: says she is learning the vellophone"},
	}
	if people != 1 || !reflect.DeepEqual(entries, want) {
		t.Fatalf("entries = %q for %d people, want %q", entries, people, want)
	}
}

func TestSheet_OtherChannelRefused(t *testing.T) {
	for _, channel := range []window.Key{{Service: "Twitch", Channel: "100200301"}, {Service: "twitch", Channel: "100200300"}} {
		_, err := lookup.Parse(example(t), channel)
		var refused *lookup.SheetError
		if !errors.As(err, &refused) || refused.Line != 1 || refused.Reason != "another channel" {
			t.Errorf("channel %v: err = %v", channel, err)
		}
	}
}

func TestSheet_WithoutEntries_IsValid(t *testing.T) {
	entries, people := parse(t, header+"\nend\t0\n").Find([]processor.ChatLine{{Speaker: "RedFox", Text: "FNORP", Pending: true}})
	if len(entries) != 0 || people != 0 {
		t.Fatalf("entries = %q, people = %d", entries, people)
	}
}

func TestSheet_BrokenFormat_RefusedWithLineAndReasonButNoText(t *testing.T) {
	const ada, likes = "person\t1\tAda", "statement\ts-1\tlikes secretcarp\tsecretcarp"
	for name, test := range map[string]struct {
		lines  []string
		line   int
		reason string
	}{
		"empty content":              {[]string{""}, 1, "unknown record kind"},
		"other version":              {[]string{"lookup-sheet\t2\tTwitch\t100200300", "end\t0"}, 1, "another version"},
		"header with a field more":   {[]string{header + "\tsecretcarp", "end\t0"}, 1, "wrong number of fields"},
		"no header":                  {[]string{ada, "end\t0"}, 1, "record in the wrong place"},
		"second header":              {[]string{header, header, "end\t1"}, 2, "record in the wrong place"},
		"unknown kind":               {[]string{header, "secretcarp\t1", "end\t1"}, 2, "unknown record kind"},
		"empty line":                 {[]string{header, "", "end\t1"}, 2, "unknown record kind"},
		"person without a name":      {[]string{header, "person\t1", "end\t1"}, 2, "wrong number of fields"},
		"habit with a word":          {[]string{header, ada, "habit\th-1\tsecretcarp\tcarp", "end\t2"}, 3, "wrong number of fields"},
		"statement without a word":   {[]string{header, ada, "statement\ts-1\tsecretcarp", "end\t2"}, 3, "wrong number of fields"},
		"statement with four words":  {[]string{header, ada, likes + "\ta\tb\tc", "end\t2"}, 3, "wrong number of fields"},
		"channel entry without word": {[]string{header, "channel\tc-1\tsecretcarp", "end\t1"}, 2, "wrong number of fields"},
		"empty field":                {[]string{header, "person\t1\t", "end\t1"}, 2, "empty field"},
		"blank look-up word":         {[]string{header, "channel\tc-1\tsecretcarp\t ", "end\t1"}, 2, "empty field"},
		"habit without a person":     {[]string{header, "habit\th-1\tsecretcarp", "end\t1"}, 2, "record in the wrong place"},
		"habit after a statement":    {[]string{header, ada, likes, "habit\th-1\tsecretcarp", "end\t3"}, 4, "record in the wrong place"},
		"person after the channel":   {[]string{header, "channel\tc-1\tsecretcarp\tcarp", ada, "end\t2"}, 3, "record in the wrong place"},
		"line after the end":         {[]string{header, "end\t0", ada}, 3, "record in the wrong place"},
		"key used twice":             {[]string{header, ada, likes, "channel\ts-1\tsecretcarp\tcarp", "end\t3"}, 4, "key used twice"},
		"name used twice":            {[]string{header, ada, "person\t2\tBea\tADA", "end\t2"}, 3, "name used twice"},
		"no end line":                {[]string{header, ada}, 2, "no end line"},
		"wrong count":                {[]string{header, ada, "end\t2"}, 3, "wrong record count"},
	} {
		_, err := lookup.Parse(strings.Join(test.lines, "\n")+"\n", exampleChannel())
		var refused *lookup.SheetError
		if !errors.As(err, &refused) || refused.Line != test.line || refused.Reason != test.reason {
			t.Errorf("%s: err = %v, want line %d: %s", name, err, test.line, test.reason)
			continue
		}
		if strings.Contains(err.Error(), "secretcarp") {
			t.Errorf("%s: error quotes the sheet: %v", name, err)
		}
	}
}
