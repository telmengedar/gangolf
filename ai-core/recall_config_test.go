package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

func recallEnv(extra map[string]string) func(string) (string, bool) {
	values := map[string]string{"GANGOLF_API_KEY": "k.s", "GANGOLF_TWITCH_BOT_USER_ID": "99",
		"GANGOLF_CHANNELS": "Twitch/1,Twitch/2", "PROCESSOR_PROCESS_ID": "81",
		"PROCESSOR_THOUGHT_PROCESS_ID": "Twitch/1=71"}
	for name, value := range extra {
		values[name] = value
	}
	return env(values)
}

func TestConfig_RecallNeedsBothProcesses(t *testing.T) {
	for name, extra := range map[string]map[string]string{
		"recall only": {"PROCESSOR_RECALL_PROCESS_ID": "Twitch/1=91"},
		"chat only":   {"PROCESSOR_MEMORY_CHAT_PROCESS_ID": "82"},
	} {
		if _, err := loadConfig(recallEnv(extra)); err == nil || !strings.Contains(err.Error(), "set together") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	cfg, err := loadConfig(recallEnv(nil))
	if err != nil {
		t.Fatal(err)
	}
	if readers, runner := sheets(cfg); readers != nil || runner != nil {
		t.Fatal("neither setting must leave today's wiring")
	}
}

func TestConfig_RecallWithoutThoughtProcess_IsAccepted(t *testing.T) {
	cfg, err := loadConfig(recallEnv(map[string]string{"PROCESSOR_THOUGHT_PROCESS_ID": "", "PROCESSOR_RECALL_PROCESS_ID": "Twitch/2=91", "PROCESSOR_MEMORY_CHAT_PROCESS_ID": "82"}))
	if err != nil {
		t.Fatal(err)
	}
	if readers, runner := sheets(cfg); len(readers) != 1 || readers[window.Key{Service: "Twitch", Channel: "2"}] == nil || runner == nil {
		t.Fatalf("readers = %v, runner = %v", readers, runner)
	}
}

func TestConfig_RecallWithoutWorkflowMode_IsRefused(t *testing.T) {
	_, err := loadConfig(recallEnv(map[string]string{"PROCESSOR_PROCESS_ID": "", "PROCESSOR_THOUGHT_PROCESS_ID": "", "PROCESSOR_MEMORY_CONFIG": "5", "PROCESSOR_RECALL_PROCESS_ID": "Twitch/1=91", "PROCESSOR_MEMORY_CHAT_PROCESS_ID": "82"}))
	if err == nil || !strings.Contains(err.Error(), "PROCESSOR_RECALL_PROCESS_ID requires workflow mode") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfig_RecallProcessNamesItsChannel(t *testing.T) {
	for name, test := range map[string]struct{ recall, chat, want string }{
		"bare number":            {"91", "82", "must look like"},
		"unknown channel":        {"Twitch/3=91", "82", "not in GANGOLF_CHANNELS"},
		"twice":                  {"Twitch/1=91,Twitch/1=92", "82", "listed twice"},
		"not an id":              {"Twitch/1=091", "82", "canonical positive process id"},
		"chat id not an id":      {"Twitch/1=91", "082", "canonical positive process id"},
		"recall id overflows":    {"Twitch/1=99999999999999999999", "82", "canonical positive process id"},
		"chat id overflows":      {"Twitch/1=91", "99999999999999999999", "canonical positive process id"},
		"shared between channel": {"Twitch/1=91,Twitch/2=91", "82", "process of another channel"},
	} {
		extra := map[string]string{"PROCESSOR_RECALL_PROCESS_ID": test.recall, "PROCESSOR_MEMORY_CHAT_PROCESS_ID": test.chat}
		if _, err := loadConfig(recallEnv(extra)); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: err = %v, want %q", name, err, test.want)
		}
	}
}

func TestLogStartup_ChannelWithRecall_IsNamed(t *testing.T) {
	cfg, err := loadConfig(recallEnv(map[string]string{"PROCESSOR_RECALL_PROCESS_ID": "Twitch/1=91", "PROCESSOR_MEMORY_CHAT_PROCESS_ID": "82"}))
	if err != nil {
		t.Fatal(err)
	}
	var logs strings.Builder

	logStartup(slog.New(slog.NewTextHandler(&logs, nil)), cfg)

	out := logs.String()
	if strings.Count(out, "recall on") != 1 || !strings.Contains(out, `msg="recall on" service=Twitch channel=1 recallProcessID=91`) || !strings.Contains(out, "recallChannels=1 memoryChatProcessID=82") {
		t.Fatalf("log=%s", out)
	}
}

func TestRun_RecallSettings_ReachSheetMemoryChatAndOrdinaryChat(t *testing.T) {
	events := make(chan string, 16)
	var fences atomic.Int64
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/v3/events"):
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: stream.ready\ndata: {\"schemaVersion\":1,\"replay\":false,\"resyncRequired\":true,\"streamId\":\"0123456789abcdef0123456789abcdef\"}\n\n")
			w.(http.Flusher).Flush()
			for {
				select {
				case frame := <-events:
					io.WriteString(w, frame)
					w.(http.Flusher).Flush()
				case <-r.Context().Done():
					return
				}
			}
		case strings.HasSuffix(r.URL.Path, "/events/fence"):
			var fence map[string]string
			json.Unmarshal(body, &fence)
			frame, _ := json.Marshal(map[string]any{"schemaVersion": 1, "requestId": fence["requestId"]})
			events <- "event: stream.fence\ndata: " + string(frame) + "\n\n"
			json.NewEncoder(w).Encode(fence)
			if fences.Add(1) == 1 {
				message, _ := json.Marshal(map[string]any{"schemaVersion": 1, "id": "epoch:1", "type": "message.created", "data": map[string]any{"resourceVersion": 3, "message": map[string]any{"id": "1", "source": map[string]string{"kind": "twitch"}, "service": "Twitch", "channel": "1", "user": map[string]string{"service": "Twitch", "serviceId": "11", "name": "viewer"}, "time": time.Now().UTC().Format(time.RFC3339Nano), "chunks": []map[string]any{{"type": 0, "data": "anyone there"}}}}})
				events <- "event: message.created\ndata: " + string(message) + "\n\n"
			}
		case r.Method == http.MethodPost:
			writeSent(w, r, body)
		default:
			io.WriteString(w, `{"result":[],"total":0,"continue":null}`)
		}
	}))
	defer apiServer.Close()
	replies := make(chan int64, 16)
	processorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ProcessID int64 `json:"processId"`
		}
		json.NewDecoder(r.Body).Decode(&request)
		if request.ProcessID == 71 {
			return
		}
		replies <- request.ProcessID
		output := `{"reply":"hello","silent":false}`
		switch request.ProcessID {
		case 91:
			output = `{"sheet":{"content":"lookup-sheet\t1\tTwitch\t1\nperson\t11\tviewer\nhabit\th-1\toften waves\nend\t2\n"}}`
		case 82:
			w.WriteHeader(http.StatusUnprocessableEntity)
			io.WriteString(w, `{"status":"failed","error":{"code":"no_answer"}}`)
			return
		}
		io.WriteString(w, `{"process":{"id":`+strconv.FormatInt(request.ProcessID, 10)+`,"name":"p","hash":"`+strings.Repeat("a", 64)+`"},"status":"completed","output":`+output+`}`)
	}))
	defer processorServer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	lookup := recallEnv(map[string]string{"GANGOLF_API_URL": apiServer.URL, "PROCESSOR_URL": processorServer.URL, "PROCESSOR_RECALL_PROCESS_ID": "Twitch/1=91", "PROCESSOR_MEMORY_CHAT_PROCESS_ID": "82"})
	go func() { finished <- run(ctx, lookup, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	defer func() {
		cancel()
		<-finished
	}()

	got := []int64{}
	for len(got) < 3 {
		select {
		case id := <-replies:
			got = append(got, id)
		case <-time.After(10 * time.Second):
			t.Fatalf("process runs = %v, want sheet, memory chat, ordinary chat", got)
		}
	}
	if !reflect.DeepEqual(got, []int64{91, 82, 81}) {
		t.Fatalf("process runs = %v, want [91 82 81]", got)
	}
}
