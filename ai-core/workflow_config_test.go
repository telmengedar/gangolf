package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
)

func TestLoadConfig_WorkflowPair_SelectsProcessWithoutMemoryWriter(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/process-runs" {
			t.Errorf("path=%s", r.URL.Path)
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["processId"] != float64(81) {
			t.Error("process binding lost")
		}
		args, _ := body["arguments"].(map[string]any)
		if len(args) != 2 || args["transcript"] != "Ada: actual trigger" || args["addressees"] != "Ada" {
			t.Errorf("arguments=%v", args)
		}
		io.WriteString(w, `{"process":{"id":81,"name":"workflow","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":{"reply":"selected reply","silent":false}}`)
	}))
	defer server.Close()
	cfg, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123", "PROCESSOR_URL": server.URL, "PROCESSOR_PROCESS_ID": "81"}))
	if err != nil {
		t.Fatal(err)
	}
	runner, reviewer := processors(cfg)
	if _, ok := runner.(*processor.ProcessClient); !ok || reviewer != nil {
		t.Fatal("workflow not selected or memory reviewer instantiated")
	}
	result, err := runner.Run(context.Background(), "Ada: actual trigger", nil, processor.Chat{Transcript: "Ada: actual trigger", Addressees: "Ada"})
	if err != nil || result.Reply != "selected reply" || calls != 1 {
		t.Fatalf("result=%+v err=%v calls=%d", result, err, calls)
	}
}

func TestLoadConfig_InvalidWorkflowProcessID_RejectsStartup(t *testing.T) {
	for _, process := range []string{"0", "-1", "bad", "1.2", "01", "+81"} {
		values := map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123", "PROCESSOR_MEMORY_CONFIG": "7", "PROCESSOR_PROCESS_ID": process}
		if _, err := loadConfig(env(values)); err == nil {
			t.Fatalf("process id %q accepted", process)
		}
	}
}

func TestProcessors_AbsentWorkflowPair_PreservesLegacyReviewer(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123", "PROCESSOR_MEMORY_CONFIG": "7"}))
	if err != nil {
		t.Fatal(err)
	}
	runner, reviewer := processors(cfg)
	if _, ok := runner.(*processor.Client); !ok || reviewer == nil {
		t.Fatal("legacy runner/reviewer changed")
	}
}

func TestProcessors_ThoughtSelector_WiresCompanionWithoutLegacyReviewer(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123", "PROCESSOR_PROCESS_ID": "81", "PROCESSOR_THOUGHT_PROCESS_ID": "82"}))
	if err != nil {
		t.Fatal(err)
	}
	runner, reviewer := processors(cfg)
	if _, ok := runner.(*processor.ProcessClient); !ok {
		t.Fatal("chat workflow changed")
	}
	if _, ok := reviewer.(*processor.ThoughtClient); !ok || cfg.thoughtProcessID != 82 {
		t.Fatal("explicit companion binding not consumed")
	}
}

func TestLoadConfig_InvalidThoughtSelector_RejectsBeforeStartup(t *testing.T) {
	for _, value := range []string{"0", "-1", "01", "+82", "not-id"} {
		_, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123", "PROCESSOR_PROCESS_ID": "81", "PROCESSOR_THOUGHT_PROCESS_ID": value}))
		if err == nil {
			t.Fatalf("invalid thought selector accepted=%s", value)
		}
	}
	_, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123", "PROCESSOR_THOUGHT_PROCESS_ID": "82", "PROCESSOR_MEMORY_CONFIG": "7"}))
	if err == nil {
		t.Fatal("legacy mode silently accepted thought selector")
	}
}
