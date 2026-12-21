package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestExecute_RealCoreProcessTurn_RecordsPrivateSink(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		reply bool
		model string
	}{{"default reply", true, ""}, {"override reply", true, "qwen3.8:27b"}, {"override typed failure", false, "qwen3.8:27b"}} {
		t.Run(scenario.name, func(t *testing.T) {
			reply := scenario.reply
			wantModel := scenario.model
			t.Setenv("PROCESSOR_MODEL", scenario.model)
			if scenario.model == "" {
				if err := os.Unsetenv("PROCESSOR_MODEL"); err != nil {
					t.Fatal(err)
				}
				wantModel = processor.DefaultModel
			}
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.URL.Path != "/process-runs" {
					t.Error("unexpected path")
				}
				var req struct {
					Model     string `json:"model"`
					Arguments struct {
						Message       []window.Said `json:"message"`
						History       []window.Said `json:"history"`
						PreviousReply []string      `json:"previous_reply"`
					} `json:"arguments"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if req.Model != wantModel || len(req.Arguments.Message) != 1 || req.Arguments.Message[0] != (window.Said{Speaker: "Ada", Text: "correction: current fact"}) || len(req.Arguments.History) != 1 {
					t.Errorf("actual core input=%+v", req)
				}
				if !slices.Equal(req.Arguments.PreviousReply, []string{"old reply"}) {
					t.Error("actual private adapter lost assistant provenance")
				}
				if !reply {
					w.WriteHeader(422)
					io.WriteString(w, `{"status":"failed","error":{"code":"invalid_transition","message":"private feedback"}}`)
					return
				}
				io.WriteString(w, `{"process":{"id":81,"name":"private","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":{"reply":"Gangolf: corrected answer","silent":false},"trace":[{"key":"check_draft","outcome":"ACCEPT","private":"CAPTURE_ONLY"}]}`)
			}))
			defer server.Close()
			input, _ := json.Marshal(request{BaseURL: server.URL, ProcessID: 81, LiveProcessIDs: []int64{7001, 7002}, PersonaID: 92, TimeoutSeconds: 10, History: []line{{Speaker: "Mara", Text: "old fact"}, {Speaker: "GangolfBot", Text: "old reply", Own: true}}, Messages: []line{{Speaker: "Ada", Text: "correction: current fact"}}})
			var out strings.Builder
			if err := execute(strings.NewReader(string(input)), &out); err != nil {
				t.Fatal(err)
			}
			var result struct {
				Completed        bool              `json:"completed"`
				Calls            []call            `json:"calls"`
				Posts            []post            `json:"posts"`
				Logs             string            `json:"logs"`
				ProcessResponses []processExchange `json:"processResponses"`
			}
			if err := json.Unmarshal([]byte(out.String()), &result); err != nil {
				t.Fatal(err)
			}
			wantCalls := 1
			if !reply {
				wantCalls = 2
			}
			if !result.Completed || calls != wantCalls || len(result.Calls) != wantCalls {
				t.Fatalf("result=%+v calls=%d", result, calls)
			}
			if len(result.ProcessResponses) != wantCalls || !json.Valid(result.ProcessResponses[0].Request) || len(result.ProcessResponses[0].Response) == 0 || result.ProcessResponses[0].RequestSHA256 == "" || result.ProcessResponses[0].ResponseSHA256 == "" {
				t.Fatal("same actual HTTP exchange was not captured")
			}
			if reply && (!bytes.Contains(result.ProcessResponses[0].Response, []byte("CAPTURE_ONLY")) || strings.Contains(result.Logs, "CAPTURE_ONLY") || strings.Contains(fmt.Sprint(result.Posts), "CAPTURE_ONLY")) {
				t.Fatal("actual trace missing or leaked to log/delivery")
			}
			if reply {
				if len(result.Posts) != 1 || result.Posts[0].Text != "corrected answer" || result.Posts[0].Service != "private" {
					t.Fatal("private delivery sink lost")
				}
			} else if len(result.Posts) != 1 || result.Posts[0].Text != processor.ConversationalFallback || result.Calls[0].ErrorCode != "invalid_transition" || result.Calls[1].ErrorCode != "invalid_transition" || !strings.Contains(result.Logs, "neutral-degraded") || strings.Contains(result.Logs, "private feedback") {
				t.Fatal("failed generation did not degrade safely")
			}
		})
	}
}

func TestExecute_InvalidModel_RejectsBeforeNetwork(t *testing.T) {
	t.Setenv("PROCESSOR_MODEL", " private-model ")
	var output strings.Builder
	err := execute(strings.NewReader(`{"baseURL":"http://127.0.0.1:1","processId":81,"personaId":92,"timeoutSeconds":1,"messages":[{"speaker":"Ada","text":"hello"}]}`), &output)
	if err == nil || !strings.Contains(err.Error(), "PROCESSOR_MODEL") || strings.Contains(err.Error(), "private-model") || output.Len() != 0 {
		t.Fatal("invalid model did not fail before execution")
	}
}

func TestExecute_InvalidOrUnboundedInput_RejectsBeforeNetwork(t *testing.T) {
	for _, raw := range []string{`{}`, `{"baseURL":"http://user:secret@localhost","processId":81,"personaId":92,"timeoutSeconds":1,"messages":[{"speaker":"Ada","text":"x"}]}`, `{"baseURL":"http://localhost","processId":81,"personaId":92,"timeoutSeconds":181,"messages":[{"speaker":"Ada","text":"x"}]}`, `{} {}`} {
		var out strings.Builder
		if err := execute(strings.NewReader(raw), &out); err == nil || out.Len() != 0 {
			t.Fatal("invalid input accepted")
		}
	}
}

type responseTransport func(*http.Request) (*http.Response, error)

func (f responseTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRoundTrip_CapturedBody_ReplaysExactBytesWithoutAnotherRequest(t *testing.T) {
	raw := " {\n\t\"process\":{\"id\":81},\"trace\":[{\"key\":\"actual_step\"}] } \n"
	calls := 0
	capture := &captureTransport{base: responseTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"actual":"request"}` {
			t.Fatal("actual adapter request altered")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw)), Header: http.Header{}}, nil
	})}
	req, _ := http.NewRequest("POST", "http://private.invalid/process-runs", strings.NewReader(`{"actual":"request"}`))
	response, err := capture.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(raw))
	if string(body) != raw || calls != 1 || len(capture.exchanges) != 1 || string(capture.exchanges[0].Response) != raw || capture.exchanges[0].ResponseSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatal("capture changed bytes, lost trace, or replayed network request")
	}
}

func TestExecute_CapturedMalformedOrOversizedResponse_DegradesAfterOneRecovery(t *testing.T) {
	for _, tc := range []struct{ name, body, captureError string }{
		{"malformed", `{"status":`, ""},
		{"duplicate", `{"process":{"id":81,"name":"private","hash":"` + strings.Repeat("a", 64) + `"},"status":"completed","output":{"reply":"unsafe","reply":"safe","silent":false}}`, ""},
		{"limit", strings.Repeat("x", captureLimit+1), "response_limit"},
		{"truncated", `{"process":{"id":81,"name":"private","hash":"` + strings.Repeat("a", 64) + `"},"status":"completed","output":{"reply":"unsafe truncated","silent":false}}`, "response_read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				io.Copy(io.Discard, r.Body)
				if tc.name == "truncated" {
					w.Header().Set("Content-Length", fmt.Sprint(len(tc.body)+10))
				}
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			input, _ := json.Marshal(request{BaseURL: server.URL, ProcessID: 81, LiveProcessIDs: []int64{7001, 7002}, PersonaID: 92, TimeoutSeconds: 10, Messages: []line{{Speaker: "Ada", Text: "answer this"}}})
			var out strings.Builder
			if err := execute(bytes.NewReader(input), &out); err != nil {
				t.Fatal(err)
			}
			var result struct {
				Completed        bool              `json:"completed"`
				Calls            []call            `json:"calls"`
				Posts            []post            `json:"posts"`
				ProcessResponses []processExchange `json:"processResponses"`
			}
			if err := json.Unmarshal([]byte(out.String()), &result); err != nil {
				t.Fatal(err)
			}
			if calls != 2 || !result.Completed || len(result.Calls) != 2 || result.Calls[0].ErrorCode == "" || result.Calls[1].ErrorCode == "" || len(result.Posts) != 1 || result.Posts[0].Text != processor.ConversationalFallback || len(result.ProcessResponses) != 2 {
				t.Fatal("malformed response did not consume exactly one bounded recovery")
			}
			for _, record := range result.ProcessResponses {
				if record.CaptureError != tc.captureError {
					t.Fatal("capture bound/error evidence missing")
				}
				if tc.name == "limit" || tc.name == "truncated" {
					if len(record.Response) != 0 || len(record.MalformedResponse) != 0 {
						t.Fatal("over-limit body retained")
					}
				} else if tc.name == "malformed" {
					if string(record.MalformedResponse) != tc.body {
						t.Fatal("malformed response bytes lost")
					}
				} else if string(record.Response) != tc.body {
					t.Fatal("duplicate body normalized before strict decoder")
				}
			}
		})
	}
}

func TestExecute_CancelledResponse_CapturesFailureWithoutPost(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer server.Close()
	input, _ := json.Marshal(request{BaseURL: server.URL, ProcessID: 81, LiveProcessIDs: []int64{7001, 7002}, PersonaID: 92, TimeoutSeconds: 3, Messages: []line{{Speaker: "Ada", Text: "answer this"}}})
	var out strings.Builder
	if err := execute(bytes.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Completed        bool              `json:"completed"`
		Calls            []call            `json:"calls"`
		Posts            []post            `json:"posts"`
		ProcessResponses []processExchange `json:"processResponses"`
	}
	json.Unmarshal([]byte(out.String()), &result)
	if calls.Load() != 1 || result.Completed || len(result.Calls) != 1 || result.Calls[0].ErrorCode != "transport" || len(result.Posts) != 0 || len(result.ProcessResponses) != 1 || result.ProcessResponses[0].CaptureError != "transport" {
		t.Fatal("cancellation lost, retried or posted")
	}
}

func TestRoundTrip_CancelledTransport_PreservesAdapterCause(t *testing.T) {
	calls := 0
	capture := &captureTransport{base: responseTransport(func(r *http.Request) (*http.Response, error) { calls++; return nil, context.Canceled })}
	result, err := processor.NewProcess("http://private.invalid", 81, 92, processor.DefaultModel, &http.Client{Transport: capture}).Run(context.Background(), "Ada: query", nil, processor.Chat{})
	if calls != 1 || !errors.Is(err, context.Canceled) || result != (processor.Result{}) || len(capture.exchanges) != 1 || capture.exchanges[0].CaptureError != "transport" {
		t.Fatal("transport cancellation changed")
	}
}

func TestRoundTrip_NonUTF8Response_PreservesRawBytesPrivately(t *testing.T) {
	raw := []byte{'"', 255, '"'}
	capture := &captureTransport{base: responseTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw)), Header: http.Header{}}, nil
	})}
	req, _ := http.NewRequest("POST", "http://private.invalid/process-runs", strings.NewReader(`{}`))
	response, err := capture.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	replay, _ := io.ReadAll(response.Body)
	if !bytes.Equal(replay, raw) || len(capture.exchanges) != 1 || !bytes.Equal(capture.exchanges[0].MalformedResponse, raw) || len(capture.exchanges[0].Response) != 0 {
		t.Fatal("non-UTF8 response normalized or exposed as JSON")
	}
	encoded, err := json.Marshal(capture.exchanges)
	if err != nil || !json.Valid(encoded) {
		t.Fatal("private raw-byte capture is not serializable")
	}
}
