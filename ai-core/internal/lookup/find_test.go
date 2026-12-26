package lookup_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/lookup"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
)

func sheetOf(t *testing.T, records ...string) *lookup.Sheet {
	t.Helper()
	lines := append([]string{header}, records...)
	return parse(t, strings.Join(append(lines, fmt.Sprintf("end\t%d", len(records))), "\n")+"\n")
}

func pending(speaker, text string) processor.ChatLine {
	return processor.ChatLine{Speaker: speaker, Text: text, Pending: true}
}

func assertFound(t *testing.T, sheet *lookup.Sheet, lines []processor.ChatLine, want ...string) {
	t.Helper()
	entries, _ := sheet.Find(lines)
	if got := texts(entries); !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Errorf("entries = %q, want %q", got, want)
	}
}

func TestLookup_FindsWriterAndNamedPerson(t *testing.T) {
	sheet := sheetOf(t, "person\t1\tAda\tOldAda", "habit\th-1\twrites zorpHi more often than is usual here", "person\t2\tBea", "habit\th-2\twrites carp more often than is usual here")
	for name, test := range map[string]struct {
		line processor.ChatLine
		want []string
	}{
		"writer":                    {pending("ada", "hello"), []string{"Ada: writes zorpHi more often than is usual here"}},
		"writer under former name":  {pending("OldAda", "hello"), []string{"OldAda: writes zorpHi more often than is usual here"}},
		"named by someone else":     {pending("Cem", "what does @ADA, want?"), []string{"Ada: writes zorpHi more often than is usual here"}},
		"earlier writer":            {processor.ChatLine{Speaker: "Ada", Text: "hello"}, []string{"Ada: writes zorpHi more often than is usual here"}},
		"named in Gangolf's line":   {processor.ChatLine{Text: "Bea again", Own: true}, []string{"Bea: writes carp more often than is usual here"}},
		"name inside a longer word": {pending("Cem", "Beatrice and Ada_ and Adas"), nil},
		"nobody known":              {pending("Cem", "hello"), nil},
		"writer before named":       {pending("Bea", "Ada?"), []string{"Bea: writes carp more often than is usual here", "Ada: writes zorpHi more often than is usual here"}},
	} {
		t.Run(name, func(t *testing.T) { assertFound(t, sheet, []processor.ChatLine{test.line}, test.want...) })
	}
}

func TestLookup_SpeakerOfAnOwnLine_IsNoWriter(t *testing.T) {
	sheet := sheetOf(t, "person\t1\tAda", "habit\th-1\twrites zorpHi more often than is usual here")
	assertFound(t, sheet, []processor.ChatLine{{Speaker: "Ada", Text: "hello", Own: true}})
}

func TestLookup_MoreThanFourPeople_AnsweredFirstThenNamedThenNewest(t *testing.T) {
	var records []string
	for i, name := range []string{"Oldest", "Older", "Newer", "Named", "Second", "First"} {
		records = append(records, fmt.Sprintf("person\t%d\t%s", i+1, name), fmt.Sprintf("habit\th-%d\twrites", i+1))
	}
	lines := []processor.ChatLine{{Speaker: "Oldest", Text: "a"}, {Speaker: "Older", Text: "b"}, {Speaker: "Newer", Text: "c"},
		pending("First", "what is with Named"), pending("Second", "d")}
	entries, people := sheetOf(t, records...).Find(lines)
	want := []string{"First: writes", "Second: writes", "Named: writes", "Newer: writes"}
	if got := texts(entries); people != 4 || !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %q for %d people, want %q", got, people, want)
	}
}

func TestLookup_PersonOnShowSeveralTimes_CountsOnce(t *testing.T) {
	var records []string
	for i, name := range []string{"Ada\tOldAda", "Bea", "Cem", "Dora"} {
		records = append(records, fmt.Sprintf("person\t%d\t%s", i+1, name), fmt.Sprintf("habit\th-%d\twrites", i+1))
	}
	others := []processor.ChatLine{{Speaker: "Dora", Text: "a"}, {Speaker: "Cem", Text: "b"}, {Speaker: "Bea", Text: "c"}}
	for name, lines := range map[string][]processor.ChatLine{
		"writes several lines to answer":      {pending("Ada", "one"), pending("Ada", "two"), pending("ada", "three")},
		"wrote earlier lines too":             {{Speaker: "Ada", Text: "one"}, {Speaker: "Ada", Text: "two"}, pending("Ada", "three")},
		"named by herself and by others":      {{Speaker: "Eve", Text: "Ada and Ada"}, {Text: "Ada", Own: true}, pending("Ada", "Ada here"), pending("Eve", "Ada?")},
		"appears under a former name as well": {{Speaker: "OldAda", Text: "one"}, pending("Ada", "OldAda was me")},
	} {
		t.Run(name, func(t *testing.T) {
			entries, people := sheetOf(t, records...).Find(append(others[:3:3], lines...))
			want := []string{"Ada: writes", "Bea: writes", "Cem: writes", "Dora: writes"}
			if got := texts(entries); people != 4 || !reflect.DeepEqual(got, want) {
				t.Fatalf("entries = %q for %d people, want %q", got, people, want)
			}
		})
	}
}

func TestLookup_OneEarlierLine_WriterComesBeforeNamed(t *testing.T) {
	sheet := sheetOf(t, "person\t1\tAda", "habit\th-1\twrites", "person\t2\tBea", "habit\th-2\twrites")
	assertFound(t, sheet, []processor.ChatLine{{Speaker: "Bea", Text: "Ada is late"}, pending("Eve", "hello")}, "Bea: writes", "Ada: writes")
}

func TestLookup_TwoWordsOfOneEntryOnShow_EntryAppearsOnce(t *testing.T) {
	sheet := sheetOf(t, "person\t1\tAda", "statement\ts-1\tkeeps carp\tcarp\tpond", "channel\tc-1\tthe pond is deep\tcarp\tpond")
	assertFound(t, sheet, []processor.ChatLine{pending("Ada", "carp in the pond"), pending("Ada", "carp again")}, "the pond is deep", "Ada: keeps carp")
}

func TestLookup_ChannelEntryNeedsItsWord(t *testing.T) {
	sheet := sheetOf(t, "channel\tc-1\tFNORP turns the lights green\tFNORP", "channel\tc-2\tthe hill is a boss\tThe  Hill\tüben", "channel\tc-3\ta wave\t:)")
	for name, test := range map[string]struct {
		text string
		want []string
	}{
		"no word":                  {"hello", nil},
		"other case":               {"fnorp!", []string{"FNORP turns the lights green"}},
		"inside a longer word":     {"fnorps xfnorp fnorp_ fnorp2 üfnorp", nil},
		"found after a false hit":  {"fnorps fnorp", []string{"FNORP turns the lights green"}},
		"phrase over a line break": {"on THE\nhill", []string{"the hill is a boss"}},
		"phrase not together":      {"the big hill", nil},
		"second word":              {"ÜBEN", []string{"the hill is a boss"}},
		"sign":                     {"well :)", []string{"a wave"}},
	} {
		t.Run(name, func(t *testing.T) {
			assertFound(t, sheet, []processor.ChatLine{pending("Cem", test.text)}, test.want...)
		})
	}
	assertFound(t, sheet, []processor.ChatLine{{Text: "FNORP", Own: true}, pending("Cem", "hello")}, "FNORP turns the lights green")
}

func TestLookup_StatementNeedsItsWord(t *testing.T) {
	sheet := sheetOf(t, "person\t1\tAda", "statement\ts-1\tkeeps carp\tcarp")
	entries, people := sheet.Find([]processor.ChatLine{pending("Ada", "hello")})
	if people != 1 || len(entries) != 0 {
		t.Fatalf("entries = %q for %d people, want none for 1", texts(entries), people)
	}
	assertFound(t, sheet, []processor.ChatLine{pending("Ada", "a CARP!")}, "Ada: keeps carp")
}

func TestLookup_PersonHasMore_AtMostTwoHabitsAndThreeMatchingStatements(t *testing.T) {
	sheet := sheetOf(t, "person\t1\tAda", "habit\th-1\tH1", "habit\th-2\tH2", "habit\th-3\tH3",
		"statement\ts-1\tS1\tone", "statement\ts-2\tS2\ttwo", "statement\ts-3\tS3\tthree", "statement\ts-4\tS4\tfour", "statement\ts-5\tS5\tfive")
	for text, want := range map[string][]string{
		"hello":              {"Ada: H1", "Ada: H2"},
		"four":               {"Ada: S4", "Ada: H1", "Ada: H2"},
		"five four":          {"Ada: S4", "Ada: S5", "Ada: H1", "Ada: H2"},
		"five four two":      {"Ada: S2", "Ada: S4", "Ada: S5", "Ada: H1", "Ada: H2"},
		"five four two one ": {"Ada: S1", "Ada: S2", "Ada: S4", "Ada: H1", "Ada: H2"},
	} {
		t.Run(text, func(t *testing.T) { assertFound(t, sheet, []processor.ChatLine{pending("Ada", text)}, want...) })
	}
}

func TestLookup_SixChannelEntriesMatch_FirstFiveUsed(t *testing.T) {
	var records []string
	for i := range 6 {
		records = append(records, fmt.Sprintf("channel\tc-%d\tC%d\tcarp", i, i))
	}
	assertFound(t, sheetOf(t, records...), []processor.ChatLine{pending("Cem", "carp")}, "C0", "C1", "C2", "C3", "C4")
}

func TestLookup_OverTheLimit_HabitGoesFirst(t *testing.T) {
	sentence := func(name string, size int) string { return name + strings.Repeat("x", size-len(name)) }
	build := func(habit int) *lookup.Sheet {
		return sheetOf(t, "person\t1\tAda", "habit\th-1\t"+sentence("habit", habit),
			"statement\ts-2\t"+sentence("match", 295)+"\tcarp",
			"channel\tc-1\t"+sentence("channel", 299)+"\tcarp")
	}
	line := []processor.ChatLine{pending("Ada", "carp")}
	for name, test := range map[string]struct {
		habit int
		keys  []string
		size  int
	}{
		"exactly the limit": {594, []string{"c-1", "s-2", "h-1"}, 1200},
		"one byte over":     {595, []string{"c-1", "s-2"}, 600},
	} {
		t.Run(name, func(t *testing.T) {
			entries, _ := build(test.habit).Find(line)
			keys := []string{}
			for _, entry := range entries {
				keys = append(keys, entry.Key)
			}
			if size := len(strings.Join(texts(entries), "\n")); !reflect.DeepEqual(keys, test.keys) || size != test.size {
				t.Fatalf("keys = %v with %d bytes, want %v with %d", keys, size, test.keys, test.size)
			}
		})
	}
}

func TestLookup_EntryOverTheLimit_IsNotReplacedByALessImportantOne(t *testing.T) {
	long := strings.Repeat("x", 700)
	sheet := sheetOf(t, "person\t1\tAda", "habit\th-1\tshort", "statement\ts-1\t"+long+"\tcarp", "channel\tc-1\t"+long+"\tcarp")
	assertFound(t, sheet, []processor.ChatLine{pending("Ada", "carp")}, long)
}
