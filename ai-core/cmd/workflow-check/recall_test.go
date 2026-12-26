package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func sheetProcessor(t *testing.T, sheet string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ProcessID int64 `json:"processId"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		output := `{"reply":"an answer","silent":false}`
		if body.ProcessID == 91 {
			output = `{"sheet":` + sheet + `}`
		}
		io.WriteString(w, `{"process":{"id":`+strconv.FormatInt(body.ProcessID, 10)+`,"name":"p","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":`+output+`}`)
	}))
	t.Cleanup(server.Close)
	return server
}

func sheetRequest(base string) request {
	return request{BaseURL: base, Channel: "Twitch/7", ProcessID: 81, RecallID: 91, MemoryID: 82, LiveProcessIDs: []int64{7001}, TimeoutSeconds: 10, Turns: [][]line{{{Speaker: "Ada", Text: "one"}}}}
}

func TestExecute_SheetOfItsChannel_RecordsTheEntriesShown(t *testing.T) {
	t.Parallel()
	server := sheetProcessor(t, `{"content":"lookup-sheet\t1\tTwitch\t7\nperson\t1\tAda\nstatement\ts-1\tlikes carp\tcarp\nend\t2\n"}`)
	req := sheetRequest(server.URL)
	req.Turns = [][]line{{{Speaker: "Ada", Text: "any carp today"}}}
	out, err := executeRequest(t, req)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Calls []call `json:"calls"`
		Posts []post `json:"posts"`
		Logs  string `json:"logs"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Calls) != 1 || !reflect.DeepEqual(result.Calls[0].Chat.Memories, []string{"Ada: likes carp"}) || result.Calls[0].Delivered != "an answer" {
		t.Fatalf("calls = %+v", result.Calls)
	}
	if len(result.Posts) != 1 || result.Posts[0].Service != "Twitch" || result.Posts[0].Channel != "7" || !strings.Contains(result.Logs, "outcome=used") {
		t.Fatalf("posts = %+v, logs = %s", result.Posts, result.Logs)
	}
}

func TestExecute_FailedSheetRead_RecordsItsCode(t *testing.T) {
	t.Parallel()
	out, err := executeRequest(t, sheetRequest(sheetProcessor(t, `{"error":"read_failed"}`).URL))
	if err != nil || !strings.Contains(out, "errorCode=read_failed") {
		t.Fatalf("err = %v, output = %s", err, out)
	}
}

func TestExecute_ChannelMissingOrMalformed_RejectsBeforeNetwork(t *testing.T) {
	t.Parallel()
	for name, channel := range map[string]string{"missing": "", "no channel": "Twitch/", "no service": "/7", "no separator": "Twitch"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessor(t, nil)
			req := sheetRequest(fake.server.URL)
			req.Channel = channel
			assertRefusedBeforeNetwork(t, fake, req)
		})
	}
}

func TestExecute_LiveOrHalfRecallBinding_RejectsBeforeNetwork(t *testing.T) {
	t.Parallel()
	for name, ids := range map[string][2]int64{
		"recall only": {91, 0}, "memory only": {0, 82}, "negative": {-1, -1},
		"live recall": {7001, 82}, "live memory": {91, 7001}, "lineage memory": {91, 158923},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeProcessor(t, nil)
			req := guardRequest(fake, 81, []int64{7001})
			req.Channel, req.RecallID, req.MemoryID = "Twitch/7", ids[0], ids[1]
			assertRefusedBeforeNetwork(t, fake, req)
		})
	}
}
