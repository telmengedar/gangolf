package core

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func TestTurn_ProcessFailureLogsSafeStageWithFallback(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/process-runs" {
			t.Error("unexpected fallback")
		}
		w.WriteHeader(422)
		io.WriteString(w, `{"process":{"id":81,"name":"PRIVATE-NAME","hash":"`+strings.Repeat("a", 64)+`"},"status":"failed","error":{"code":"invalid_transition","message":"PRIVATE-ERROR"},"output":{"reply":"PRIVATE-DRAFT","silent":false},"trace":[{"ordinal":1,"stepId":94,"key":"PRIVATE-KEY","kind":"judgement","outcome":"failed","error":{"code":"invalid_transition","message":"PRIVATE-FEEDBACK"},"provider":{"endpoint":"PRIVATE-ENDPOINT"},"edge":{"context":"PRIVATE-EDGE"}}]}`)
	}))
	defer server.Close()
	sink := &processSink{}
	var logs strings.Builder
	now := time.Now()
	key := window.Key{Service: "Twitch", Channel: "101"}
	c := New(Config{}, sink, processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client()), slog.New(slog.NewJSONHandler(&logs, nil)), func() time.Time { return now })
	c.windows.Ingest([]window.Line{{ID: "1", Key: key, Speaker: "PRIVATE-SPEAKER", Text: "Gangolf, PRIVATE-INPUT", Time: now}}, now)
	if !c.turn(context.Background(), key) || calls != 2 {
		t.Fatal("failed primary and secondary were not exercised exactly twice")
	}
	if len(sink.posts) != 1 || sink.posts[0] != SafeFallback {
		t.Fatal("failed workflow did not post exact fallback")
	}
	var row map[string]any
	if err := json.Unmarshal([]byte(strings.Split(strings.TrimSpace(logs.String()), "\n")[0]), &row); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]any{"msg": "run failed", "errorCode": "invalid_transition", "httpStatus": float64(422), "processID": float64(81), "returnedProcessID": float64(81), "processHash": strings.Repeat("a", 64), "tracePresent": true, "traceCount": float64(1), "failedStepID": float64(94), "failedOrdinal": float64(1), "failedKind": "judgement"} {
		if row[name] != want {
			t.Errorf("field %s=%v want %v", name, row[name], want)
		}
	}
	if strings.Contains(logs.String(), "PRIVATE-") {
		t.Fatal("private response or input reached logs")
	}
}

func TestTurn_RepeatFailureLogsSameSafeStage(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			io.WriteString(w, `{"process":{"id":81,"name":"fixture","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":{"reply":"previous answer","silent":false}}`)
			return
		}
		w.WriteHeader(422)
		io.WriteString(w, `{"process":{"id":81},"status":"failed","error":{"code":"invalid_transition","message":"PRIVATE-ERROR"},"trace":[{"ordinal":1,"stepId":97,"kind":"judgement","outcome":"failed","error":{"code":"invalid_transition"}}]}`)
	}))
	defer server.Close()
	sink := &processSink{}
	var logs strings.Builder
	now := time.Now()
	key := window.Key{Service: "Twitch", Channel: "101"}
	c := New(Config{}, sink, processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client()), slog.New(slog.NewJSONHandler(&logs, nil)), func() time.Time { return now })
	c.windows.Ingest([]window.Line{{ID: "1", Key: key, Speaker: "Mara", Text: "Gangolf, earlier", Time: now.Add(-time.Minute)}, {ID: "2", Key: key, Own: true, Text: "previous answer", Time: now.Add(-50 * time.Second)}}, now)
	c.windows.MarkAllAnswered()
	c.windows.Ingest([]window.Line{{ID: "3", Key: key, Speaker: "Mara", Text: "Gangolf, answer again", Time: now}}, now)
	if !c.turn(context.Background(), key) || calls != 2 {
		t.Fatal("repeat failure was not exercised exactly twice")
	}
	if len(sink.posts) != 1 || sink.posts[0] != SafeFallback {
		t.Fatal("failed repeat did not post exact fallback")
	}
	found := false
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if row["msg"] == "direct recovery failed" {
			found = true
			if row["failedStepID"] != float64(97) || row["processID"] != float64(81) || row["errorCode"] != "invalid_transition" {
				t.Fatal("repeat failure metadata lost")
			}
		}
	}
	if !found || strings.Contains(logs.String(), "PRIVATE-") {
		t.Fatal("repeat metadata absent or private data leaked")
	}
}

func TestTurn_InvalidFailureMetadataRemainsUnknownWithFallback(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(422)
		io.WriteString(w, `{"process":{"id":"PRIVATE-ID","hash":"PRIVATE-HASH"},"status":"failed","error":{"code":"invalid_transition","message":"PRIVATE-ERROR"},"trace":"PRIVATE-TRACE"}`)
	}))
	defer server.Close()
	sink := &processSink{}
	var logs strings.Builder
	now := time.Now()
	key := window.Key{Service: "Twitch", Channel: "101"}
	c := New(Config{}, sink, processor.NewProcess(server.URL, 81, 92, processor.DefaultModel, server.Client()), slog.New(slog.NewJSONHandler(&logs, nil)), func() time.Time { return now })
	c.windows.Ingest([]window.Line{{ID: "1", Key: key, Speaker: "PRIVATE-SPEAKER", Text: "Gangolf, PRIVATE-INPUT", Time: now}}, now)
	if !c.turn(context.Background(), key) || calls != 2 {
		t.Fatal("invalid diagnostic scenario not exercised")
	}
	if len(sink.posts) != 1 || sink.posts[0] != SafeFallback {
		t.Fatal("failed response did not post exact fallback")
	}
	var row map[string]any
	if err := json.Unmarshal([]byte(strings.Split(strings.TrimSpace(logs.String()), "\n")[0]), &row); err != nil {
		t.Fatal(err)
	}
	if row["errorCode"] != "invalid_transition" || row["httpStatus"] != float64(422) || row["processID"] != float64(81) || row["tracePresent"] != true {
		t.Fatal("original failure context lost")
	}
	for _, field := range []string{"failedStepID", "failedOrdinal", "failedKind", "returnedProcessID", "processHash", "traceCount"} {
		if _, ok := row[field]; ok {
			t.Errorf("malformed field retained: %s", field)
		}
	}
	if strings.Contains(logs.String(), "PRIVATE-") {
		t.Fatal("malformed diagnostic leaked")
	}
}
