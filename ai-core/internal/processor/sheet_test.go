package processor

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func readSheet(t *testing.T, output string) (content, request string, err error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		request = string(body)
		io.WriteString(w, `{"process":{"id":91,"name":"sheet","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":`+output+`}`)
	}))
	t.Cleanup(server.Close)
	content, err = NewSheetProcess(server.URL, 91, "m", server.Client()).Read(context.Background(), window.Key{Service: "Twitch", Channel: "7"})
	return content, request, err
}

func TestRead_Content_IsReturnedUnchangedForItsChannel(t *testing.T) {
	content, request, err := readSheet(t, `{"sheet":{"content":"a\tb \u003c\n"}}`)
	if err != nil || content != "a\tb <\n" {
		t.Fatalf("content = %q, err = %v", content, err)
	}
	if request != `{"arguments":{"channel":"Twitch/7"},"model":"m","processId":91}` {
		t.Fatalf("request = %s", request)
	}
}

func TestRead_FailedRead_ReturnsItsCode(t *testing.T) {
	_, _, err := readSheet(t, `{"sheet":{"error":"read_failed"}}`)
	var failure *ProcessError
	if !errors.As(err, &failure) || failure.Code != "read_failed" || failure.ProcessID != 91 {
		t.Fatalf("err = %v", err)
	}
}

func TestRead_UnexpectedOutput_IsRejected(t *testing.T) {
	for _, output := range []string{`{}`, `{"sheet":[]}`, `{"sheet":{}}`, `{"sheet":{"content":null}}`, `{"sheet":{"content":7}}`, `{"sheet":{"content":"a"},"extra":1}`, `{"sheet":{"content":"a","extra":1}}`, `{"sheet":{"content":"a","error":"read_failed"}}`, `{"sheet":{"error":"other"}}`} {
		content, _, err := readSheet(t, output)
		var failure *ProcessError
		if !errors.As(err, &failure) || failure.Code != "invalid_output" {
			t.Errorf("output %s: content = %q, err = %v", output, content, err)
		}
	}
}
