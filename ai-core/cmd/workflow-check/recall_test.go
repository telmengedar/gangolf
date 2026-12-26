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

func TestExecute_Recall_RecordsQueryThoughtsAndMemories(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ProcessID int64 `json:"processId"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		output := `{"reply":"an answer","silent":false}`
		if body.ProcessID == 91 {
			output = `{"thoughts":{"hits":[{"ID":7,"Content":"Ada likes carp"}]}}`
		}
		io.WriteString(w, `{"process":{"id":`+strconv.FormatInt(body.ProcessID, 10)+`,"name":"p","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":`+output+`}`)
	}))
	defer server.Close()
	out, err := executeRequest(t, request{BaseURL: server.URL, ProcessID: 81, RecallID: 91, MemoryID: 82, LiveProcessIDs: []int64{7001}, TimeoutSeconds: 10, Turns: [][]line{{{Speaker: "Ada", Text: "one"}}}})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Calls   []call         `json:"calls"`
		Recalls []recallRecord `json:"recalls"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Recalls) != 1 || result.Recalls[0].Query != "Ada: one" || result.Recalls[0].Turn != 1 || len(result.Recalls[0].Thoughts) != 1 || result.Recalls[0].Thoughts[0].ID != 7 {
		t.Fatalf("recalls = %+v", result.Recalls)
	}
	if len(result.Calls) != 1 || !reflect.DeepEqual(result.Calls[0].Chat.Memories, []string{"Ada likes carp"}) || result.Calls[0].Delivered != "an answer" {
		t.Fatalf("calls = %+v", result.Calls)
	}
}

func TestExecute_FailedRecall_RecordsItsCode(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ProcessID int64 `json:"processId"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		output := `{"reply":"an answer","silent":false}`
		if body.ProcessID == 91 {
			output = `{"thoughts":{"error":"search_failed"}}`
		}
		io.WriteString(w, `{"process":{"id":`+strconv.FormatInt(body.ProcessID, 10)+`,"name":"p","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":`+output+`}`)
	}))
	defer server.Close()
	out, err := executeRequest(t, request{BaseURL: server.URL, ProcessID: 81, RecallID: 91, MemoryID: 82, LiveProcessIDs: []int64{7001}, TimeoutSeconds: 10, Turns: [][]line{{{Speaker: "Ada", Text: "one"}}}})
	if err != nil || !strings.Contains(out, `"errorCode":"search_failed"`) {
		t.Fatalf("err = %v, output = %s", err, out)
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
			req.RecallID, req.MemoryID = ids[0], ids[1]
			assertRefusedBeforeNetwork(t, fake, req)
		})
	}
}
