package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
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
	runner, reviewers := processors(cfg)
	if _, ok := runner.(*processor.ProcessClient); !ok || len(reviewers) != 0 {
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
	cfg, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123,Twitch/456", "PROCESSOR_MEMORY_CONFIG": "7"}))
	if err != nil {
		t.Fatal(err)
	}
	runner, reviewers := processors(cfg)
	if _, ok := runner.(*processor.Client); !ok || len(reviewers) != 2 || reviewers[window.Key{Service: "Twitch", Channel: "123"}] == nil || reviewers[window.Key{Service: "Twitch", Channel: "456"}] == nil {
		t.Fatal("legacy runner/reviewer changed")
	}
}

func TestProcessors_ThoughtSelector_WiresCompanionWithoutLegacyReviewer(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123", "PROCESSOR_PROCESS_ID": "81", "PROCESSOR_THOUGHT_PROCESS_ID": "Twitch/123=82"}))
	if err != nil {
		t.Fatal(err)
	}
	runner, reviewers := processors(cfg)
	if _, ok := runner.(*processor.ProcessClient); !ok {
		t.Fatal("chat workflow changed")
	}
	key := window.Key{Service: "Twitch", Channel: "123"}
	if _, ok := reviewers[key].(*processor.ThoughtClient); !ok || cfg.thoughtProcesses[key] != 82 {
		t.Fatal("explicit companion binding not consumed")
	}
}

func TestConfig_ThoughtProcessNamesItsChannel(t *testing.T) {
	load := func(thought, mode string) (config, error) {
		values := map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123,Twitch/456", "PROCESSOR_MEMORY_CONFIG": "7", "PROCESSOR_THOUGHT_PROCESS_ID": thought, "PROCESSOR_PROCESS_ID": mode}
		return loadConfig(env(values))
	}
	cfg, err := load("Twitch/123=82, Twitch/456=83", "81")
	if err != nil || !reflect.DeepEqual(cfg.thoughtProcesses, map[window.Key]int64{{Service: "Twitch", Channel: "123"}: 82, {Service: "Twitch", Channel: "456"}: 83}) {
		t.Fatalf("processes=%v err=%v", cfg.thoughtProcesses, err)
	}
	for value, problem := range map[string]string{
		"82":                             "must look like",
		"Twitch/123":                     "must look like",
		"Twitch/999=82":                  "not in GANGOLF_CHANNELS",
		"Twitch/123=82,Twitch/123=83":    "listed twice",
		"Twitch/123=82,Twitch/456=82":    "process of another channel",
		"Twitch/123=0":                   "canonical positive",
		"Twitch/123=-1":                  "canonical positive",
		"Twitch/123=01":                  "canonical positive",
		"Twitch/123=+82":                 "canonical positive",
		"Twitch/123=not-id":              "canonical positive",
		"Twitch/123=9223372036854775808": "canonical positive",
		"Twitch/123=":                    "canonical positive",
	} {
		if _, err := load(value, "81"); err == nil || !strings.Contains(err.Error(), problem) {
			t.Fatalf("thought setting %q: err=%v", value, err)
		}
	}
	if _, err := load("Twitch/123=82", ""); err == nil || !strings.Contains(err.Error(), "requires workflow mode") {
		t.Fatalf("legacy mode: err=%v", err)
	}
}

func TestConfig_ThoughtChannelRefusesForwardedLines(t *testing.T) {
	load := func(routes string) error {
		_, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123,Twitch/456", "PROCESSOR_PROCESS_ID": "81", "PROCESSOR_THOUGHT_PROCESS_ID": "Twitch/123=82", "GANGOLF_ROUTES": routes}))
		return err
	}
	routes := "Twitch/456=Twitch/123|Twitch/456"
	if err := load(routes); err == nil || !strings.Contains(err.Error(), "receives lines from another channel") {
		t.Fatalf("routes %q: err=%v", routes, err)
	}
	for _, routes := range []string{"Twitch/456=Twitch/123", "Twitch/456=*"} {
		if err := load(routes); err != nil {
			t.Fatalf("source routed away completely refused, routes %q: %v", routes, err)
		}
	}
	if err := load("Twitch/123=Twitch/123|Twitch/456"); err != nil {
		t.Fatalf("lines leaving the thought channel refused: %v", err)
	}
}

func TestConfig_LocalLineRouteStartsBesideThoughtProcess(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/85767945,localhost/host", "PROCESSOR_PROCESS_ID": "81", "PROCESSOR_THOUGHT_PROCESS_ID": "Twitch/85767945=82", "GANGOLF_ROUTES": "localhost/host=Twitch/85767945"}))
	if err != nil {
		t.Fatal(err)
	}
	stream := window.Key{Service: "Twitch", Channel: "85767945"}
	if !reflect.DeepEqual(cfg.routes[hostKey], []window.Key{stream}) || cfg.thoughtProcesses[stream] != 82 {
		t.Fatalf("routes=%v processes=%v", cfg.routes, cfg.thoughtProcesses)
	}
}

func TestConfig_ThoughtChannelAcceptsASourceRoutedAwayToTwoChannels(t *testing.T) {
	_, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123,Twitch/456,localhost/host", "PROCESSOR_PROCESS_ID": "81", "PROCESSOR_THOUGHT_PROCESS_ID": "Twitch/123=82", "GANGOLF_ROUTES": "localhost/host=Twitch/123|Twitch/456"}))
	if err != nil {
		t.Fatal(err)
	}
}

func TestReview_UsesOwnChannelProcess(t *testing.T) {
	var asked []int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ProcessID int64 `json:"processId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		asked = append(asked, body.ProcessID)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	cfg, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123,Twitch/456,Twitch/789", "PROCESSOR_URL": server.URL, "PROCESSOR_PROCESS_ID": "81", "PROCESSOR_THOUGHT_PROCESS_ID": "Twitch/123=82,Twitch/456=83"}))
	if err != nil {
		t.Fatal(err)
	}
	_, reviewers := processors(cfg)
	if len(reviewers) != 2 {
		t.Fatalf("reviewers=%d", len(reviewers))
	}
	for _, channel := range []string{"456", "123"} {
		reviewers[window.Key{Service: "Twitch", Channel: channel}].Review(context.Background(), []window.Utterance{{Speaker: "Ada", Text: "line"}}, nil)
	}
	if !reflect.DeepEqual(asked, []int64{83, 82}) {
		t.Fatalf("processes asked=%v", asked)
	}
}
