package processor_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
)

func diagnosticFailure() map[string]any {
	return map[string]any{
		"process": map[string]any{"id": 81, "name": "PRIVATE-NAME", "hash": strings.Repeat("a", 64)},
		"status":  "failed",
		"error":   map[string]any{"code": "invalid_transition", "message": "PRIVATE-ERROR"},
		"output":  map[string]any{"reply": "PRIVATE-DRAFT", "silent": false},
		"trace":   []any{map[string]any{"ordinal": 1, "stepId": 94, "kind": "judgement", "outcome": "failed", "error": map[string]any{"code": "invalid_transition", "message": "PRIVATE-FEEDBACK"}, "hash": strings.Repeat("c", 64), "inputHash": strings.Repeat("d", 64), "context": []any{map[string]any{"key": "PRIVATE-CONTEXT", "hash": strings.Repeat("e", 64), "included": true}}, "offered": []int64{}, "elapsedMs": 5, "key": "PRIVATE-KEY", "provider": map[string]any{"endpoint": "PRIVATE-ENDPOINT"}, "edge": map[string]any{"context": "PRIVATE-EDGE"}}},
	}
}

func TestRun_FailureMetadataRejectsUntrustedStageWithoutChangingFailure(t *testing.T) {
	cases := []struct {
		name                             string
		change                           func(map[string]any)
		status                           int
		tracePresent, countKnown, failed bool
		count                            int
	}{
		{"actual failed judgement", func(map[string]any) {}, 422, true, true, true, 1},
		{"failed action", func(b map[string]any) { b["trace"].([]any)[0].(map[string]any)["kind"] = "action" }, 422, true, true, true, 1},
		{"failed return", func(b map[string]any) { b["trace"].([]any)[0].(map[string]any)["kind"] = "return" }, 422, true, true, true, 1},
		{"missing trace", func(b map[string]any) { delete(b, "trace") }, 422, false, false, false, 0},
		{"preload empty", func(b map[string]any) {
			b["trace"] = []any{}
			b["process"] = map[string]any{"id": 0, "name": "", "hash": ""}
		}, 422, true, true, false, 0},
		{"null trace", func(b map[string]any) { b["trace"] = nil }, 422, true, false, false, 0},
		{"wrong trace type", func(b map[string]any) { b["trace"] = "PRIVATE-TRACE" }, 422, true, false, false, 0},
		{"last permitted visit", func(b map[string]any) {
			row := b["trace"].([]any)[0].(map[string]any)
			row["ordinal"] = 32
			rows := make([]any, 32)
			for i := range rows {
				rows[i] = map[string]any{"ordinal": i + 1, "stepId": 90, "kind": "judgement", "outcome": "completed"}
			}
			rows[31] = row
			b["trace"] = rows
		}, 422, true, true, true, 32},
		{"too many visits", func(b map[string]any) {
			row := b["trace"].([]any)[0]
			rows := make([]any, 33)
			for i := range rows {
				rows[i] = row
			}
			b["trace"] = rows
		}, 422, true, false, false, 0},
		{"cancel completed last row", func(b map[string]any) { b["trace"].([]any)[0].(map[string]any)["outcome"] = "completed" }, 422, true, true, false, 1},
		{"no row error", func(b map[string]any) { delete(b["trace"].([]any)[0].(map[string]any), "error") }, 422, true, true, false, 1},
		{"different row error", func(b map[string]any) {
			b["trace"].([]any)[0].(map[string]any)["error"] = map[string]any{"code": "model_unavailable"}
		}, 422, true, true, false, 1},
		{"unknown kind", func(b map[string]any) { b["trace"].([]any)[0].(map[string]any)["kind"] = "PRIVATE-KIND" }, 422, true, true, false, 1},
		{"null row", func(b map[string]any) { b["trace"] = []any{nil} }, 422, true, true, false, 1},
		{"duplicate row field", func(b map[string]any) {
			b["trace"] = []any{json.RawMessage(`{"ordinal":1,"stepId":94,"stepId":95,"kind":"judgement","outcome":"failed","error":{"code":"invalid_transition"}}`)}
		}, 422, true, true, false, 1},
		{"fractional step", func(b map[string]any) { b["trace"].([]any)[0].(map[string]any)["stepId"] = json.RawMessage(`94.0`) }, 422, true, true, false, 1},
		{"string step", func(b map[string]any) { b["trace"].([]any)[0].(map[string]any)["stepId"] = "94" }, 422, true, true, false, 1},
		{"zero step", func(b map[string]any) { b["trace"].([]any)[0].(map[string]any)["stepId"] = 0 }, 422, true, true, false, 1},
		{"overflow step", func(b map[string]any) {
			b["trace"].([]any)[0].(map[string]any)["stepId"] = json.RawMessage(`9223372036854775808`)
		}, 422, true, true, false, 1},
		{"zero ordinal", func(b map[string]any) { b["trace"].([]any)[0].(map[string]any)["ordinal"] = 0 }, 422, true, true, false, 1},
		{"ordinal beyond visits", func(b map[string]any) { b["trace"].([]any)[0].(map[string]any)["ordinal"] = 2 }, 422, true, true, false, 1},
		{"ordinal beyond bound", func(b map[string]any) { b["trace"].([]any)[0].(map[string]any)["ordinal"] = 33 }, 422, true, true, false, 1},
		{"null ordinal", func(b map[string]any) { b["trace"].([]any)[0].(map[string]any)["ordinal"] = nil }, 422, true, true, false, 1},
		{"wrong process", func(b map[string]any) { b["process"].(map[string]any)["id"] = 82 }, 422, true, true, false, 1},
		{"fractional process", func(b map[string]any) { b["process"].(map[string]any)["id"] = json.RawMessage(`81.0`) }, 422, true, true, false, 1},
		{"missing process", func(b map[string]any) { delete(b, "process") }, 422, true, true, false, 1},
		{"malformed process", func(b map[string]any) { b["process"] = "PRIVATE-PROCESS" }, 422, true, true, false, 1},
		{"wrong HTTP status", func(map[string]any) {}, 502, true, true, false, 1},
		{"wrong response status", func(b map[string]any) { b["status"] = "completed" }, 422, true, true, false, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := diagnosticFailure()
			tc.change(body)
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(tc.status); w.Write(encoded) }))
			defer server.Close()
			result, err := processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client()).Run(context.Background(), "PRIVATE-INPUT", nil, processor.Chat{})
			var failure *processor.ProcessError
			if !errors.As(err, &failure) || calls != 1 || result != (processor.Result{}) || failure.Status != tc.status || failure.Code != "invalid_transition" {
				t.Fatalf("scenario/failure changed: calls=%d result=%+v error=%v", calls, result, err)
			}
			if failure.ProcessID != 81 || failure.Diagnostics == nil {
				t.Fatal("configured process diagnostics missing")
			}
			d := failure.Diagnostics
			if d.TracePresent != tc.tracePresent || (d.TraceCount != nil) != tc.countKnown || (d.TraceCount != nil && *d.TraceCount != tc.count) || (d.FailedStepID > 0) != tc.failed {
				t.Fatalf("unsafe or missing diagnostic: %+v", d)
			}
			if tc.failed && (d.FailedStepID != 94 || d.FailedOrdinal != tc.count) {
				t.Fatalf("wrong failed visit: %+v", d)
			}
			safe, _ := json.Marshal(failure)
			if strings.Contains(string(safe), "PRIVATE-") || strings.Contains(failure.Error(), "PRIVATE-") {
				t.Fatal("private fields retained by failure")
			}
		})
	}
}

func TestRun_FailureMetadataKeepsOnlyValidatedIdentity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		id, hash any
		wantID   int64
		wantHash string
	}{
		{"valid", 81, strings.Repeat("a", 64), 81, strings.Repeat("a", 64)},
		{"positive mismatch", 82, strings.Repeat("b", 64), 82, strings.Repeat("b", 64)},
		{"null", nil, nil, 0, ""},
		{"wrong types", "81", 81, 0, ""},
		{"negative", -1, strings.Repeat("z", 64), 0, ""},
		{"short hash", 81, "PRIVATE-HASH", 81, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := diagnosticFailure()
			identity := body["process"].(map[string]any)
			identity["id"] = tc.id
			identity["hash"] = tc.hash
			encoded, _ := json.Marshal(body)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(422); w.Write(encoded) }))
			defer server.Close()
			_, err := processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client()).Run(context.Background(), "query", nil, processor.Chat{})
			var failure *processor.ProcessError
			if !errors.As(err, &failure) || failure.Code != "invalid_transition" {
				t.Fatal("typed failure lost")
			}
			if d := failure.Diagnostics; d == nil || d.ReturnedProcessID != tc.wantID || d.ProcessHash != tc.wantHash {
				t.Fatalf("identity diagnostic=%+v", d)
			}
		})
	}
}

func TestRun_OnlyLastConsistentTransitionFailureIdentifiesStage(t *testing.T) {
	body := diagnosticFailure()
	failed := body["trace"].([]any)[0].(map[string]any)
	failed["ordinal"] = 2
	body["trace"] = []any{map[string]any{"ordinal": 1, "stepId": 90, "kind": "judgement", "outcome": "completed"}, failed}
	for _, code := range []string{"invalid_transition", "visit_limit", "model_unavailable"} {
		t.Run(code, func(t *testing.T) {
			body["error"].(map[string]any)["code"] = code
			failed["error"].(map[string]any)["code"] = code
			encoded, _ := json.Marshal(body)
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(422)
				io.Copy(w, strings.NewReader(string(encoded)))
			}))
			defer server.Close()
			_, err := processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client()).Run(context.Background(), "query", nil, processor.Chat{})
			var failure *processor.ProcessError
			if !errors.As(err, &failure) || failure.Code != code || calls != 1 {
				t.Fatal("failure or single request changed")
			}
			d := failure.Diagnostics
			if d == nil || d.TraceCount == nil || *d.TraceCount != 2 || (d.FailedStepID == 94) != (code == "invalid_transition") {
				t.Fatalf("diagnostic=%+v", d)
			}
			if code == "invalid_transition" && d.FailedOrdinal != 2 {
				t.Fatal("wrong last visit")
			}
		})
	}
}
