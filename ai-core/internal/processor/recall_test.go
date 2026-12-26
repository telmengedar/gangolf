package processor

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func recallOutput(t *testing.T, output string) ([]Thought, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"process":{"id":91,"name":"recall","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":`+output+`}`)
	}))
	t.Cleanup(server.Close)
	return NewRecallProcess(server.URL, 91, DefaultModel, server.Client()).Recall(context.Background(), "Ada: fish")
}

func TestRecall_CandidateRows_ReturnsIdAndTextInRankOrder(t *testing.T) {
	got, err := recallOutput(t, `{"thoughts":{"hits":[{"ID":8,"Type":"thought","Content":"b","Similarity":0.9,"Sources":null},{"ID":7,"Content":"a"}]}}`)
	if err != nil || !reflect.DeepEqual(got, []Thought{{ID: 8, Content: "b"}, {ID: 7, Content: "a"}}) {
		t.Fatalf("thoughts = %v, err = %v", got, err)
	}
}

func TestRecall_FailedSearch_ReturnsItsCode(t *testing.T) {
	_, err := recallOutput(t, `{"thoughts":{"error":"search_failed"}}`)
	var failure *ProcessError
	if !errors.As(err, &failure) || failure.Code != "search_failed" || failure.ProcessID != 91 {
		t.Fatalf("err = %v", err)
	}
}

func TestRecall_UnexpectedOutput_IsRejected(t *testing.T) {
	for _, output := range []string{`{}`, `{"thoughts":[]}`, `{"thoughts":{}}`, `{"thoughts":{"hits":null}}`, `{"thoughts":{"hits":"x"}}`, `{"thoughts":{"hits":[{"Content":"a"}]}}`, `{"thoughts":{"hits":[]},"extra":1}`, `{"thoughts":{"hits":[],"extra":1}}`, `{"thoughts":{"hits":[],"error":"search_failed"}}`, `{"thoughts":{"error":"other"}}`} {
		if got, err := recallOutput(t, output); err == nil {
			t.Errorf("output %s accepted as %v", output, got)
		}
	}
}
