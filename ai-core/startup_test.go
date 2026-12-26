package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSetAndDefaultedVariablesAreNamedInOrder(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{
		"GANGOLF_TWITCH_BOT_USER_ID": "99",
		"GANGOLF_API_KEY":            "k.s",
		"PROCESSOR_MEMORY_CONFIG":    "88",
		"GANGOLF_CHANNELS":           "twitch/stream",
		"PROCESSOR_SUBJECT":          "42",
		"PROCESSOR_CONFIG":           "7",
	}))

	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.set, ",") != "GANGOLF_API_KEY,GANGOLF_CHANNELS,GANGOLF_TWITCH_BOT_USER_ID,PROCESSOR_SUBJECT,PROCESSOR_CONFIG,PROCESSOR_MEMORY_CONFIG" {
		t.Fatalf("set = %v", cfg.set)
	}
	if strings.Join(cfg.defaulted, ",") != "GANGOLF_API_URL,GANGOLF_BOT_NAME,PROCESSOR_URL,PROCESSOR_MODEL,GANGOLF_ROUTES,GANGOLF_MIN_WORDS,PROCESSOR_THOUGHT_PROCESS_ID,PROCESSOR_RECALL_PROCESS_ID,PROCESSOR_MEMORY_CHAT_PROCESS_ID,PROCESSOR_PROCESS_ID" {
		t.Fatalf("defaulted = %v", cfg.defaulted)
	}
}

func TestStartupLogNamesVariablesAndNeverPrintsValues(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{
		"GANGOLF_API_URL":            "https://user:hunter2@example.invalid/api",
		"GANGOLF_TWITCH_BOT_USER_ID": "99",
		"GANGOLF_API_KEY":            "keyid.topsecretvalue",
		"PROCESSOR_MEMORY_CONFIG":    "818181",
		"GANGOLF_CHANNELS":           "twitch/privatechannel",
		"GANGOLF_BOT_NAME":           "Distinctivebot",
		"PROCESSOR_URL":              "http://internal-host.invalid:8080",
		"PROCESSOR_SUBJECT":          "424242",
		"PROCESSOR_CONFIG":           "737373",
	}))
	if err != nil {
		t.Fatal(err)
	}
	var logs strings.Builder

	logStartup(slog.New(slog.NewTextHandler(&logs, nil)), cfg)

	out := logs.String()
	if strings.Contains(out, "thought review") {
		t.Fatalf("legacy mode reported a thought review: %s", out)
	}
	for _, value := range []string{"hunter2", "topsecretvalue", "privatechannel", "Distinctivebot", "internal-host", "424242", "737373", "818181", "example.invalid"} {
		if strings.Contains(out, value) {
			t.Fatalf("startup log printed a configured value %q: %s", value, out)
		}
	}
	for _, name := range []string{"GANGOLF_API_KEY", "GANGOLF_API_URL", "PROCESSOR_SUBJECT", "PROCESSOR_CONFIG", "PROCESSOR_MEMORY_CONFIG"} {
		if !strings.Contains(out, name) {
			t.Fatalf("startup log = %s, want the variable name %s", out, name)
		}
	}
	if !strings.Contains(out, "channels=1") {
		t.Fatalf("startup log = %s, want the channel count", out)
	}
	if !strings.Contains(out, "routed=0") {
		t.Fatalf("startup log = %s, want no routed sources by default", out)
	}
}

func TestStartupLogCountsRoutedSourcesWithoutNamingThem(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{
		"GANGOLF_TWITCH_BOT_USER_ID": "99",
		"GANGOLF_API_KEY":            "k.s",
		"PROCESSOR_MEMORY_CONFIG":    "88",
		"GANGOLF_CHANNELS":           "twitch/privatechannel,localhost/hiddenhost,localhost/secondhidden",
		"GANGOLF_ROUTES":             "localhost/hiddenhost=*,localhost/secondhidden=twitch/privatechannel",
	}))
	if err != nil {
		t.Fatal(err)
	}
	var logs strings.Builder

	logStartup(slog.New(slog.NewTextHandler(&logs, nil)), cfg)

	out := logs.String()
	if !strings.Contains(out, "routed=2") || !strings.Contains(out, "GANGOLF_ROUTES") {
		t.Fatalf("startup log = %s, want the routed count and the variable name", out)
	}
	for _, value := range []string{"hiddenhost", "secondhidden", "privatechannel"} {
		if strings.Contains(out, value) {
			t.Fatalf("startup log printed a configured channel %q: %s", value, out)
		}
	}
}

func TestRoutesVariableIsNamedAsSetWhenGiven(t *testing.T) {
	cfg, err := routesOf("localhost/host,twitch/stream", "localhost/host=*")

	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(cfg.set, ","), "GANGOLF_ROUTES") || strings.Contains(strings.Join(cfg.defaulted, ","), "GANGOLF_ROUTES") {
		t.Fatalf("set = %v, defaulted = %v", cfg.set, cfg.defaulted)
	}
}

type recordedRequest struct {
	method string
	path   string
	auth   string
	body   []byte
}

type recorder struct {
	mu       sync.Mutex
	requests []recordedRequest
}

func (r *recorder) record(req *http.Request) recordedRequest {
	body, _ := io.ReadAll(req.Body)
	entry := recordedRequest{method: req.Method, path: req.URL.Path, auth: req.Header.Get("Authorization"), body: body}
	r.mu.Lock()
	r.requests = append(r.requests, entry)
	r.mu.Unlock()
	return entry
}

func (r *recorder) all() []recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]recordedRequest(nil), r.requests...)
}

func TestEveryConfiguredValueReachesTheWire(t *testing.T) {
	const (
		apiSegment = "/wiretap-api"
		apiKey     = "wirekey.distinctive-secret"
		botName    = "Wiretap"
	)
	var api, runs recorder
	posted := make(chan struct{}, 1)
	events := make(chan string, 16)
	var fences atomic.Int64
	makeMessage := func(id, text string) string {
		body, _ := json.Marshal(map[string]any{"schemaVersion": 1, "id": "epoch:" + id, "type": "message.created", "data": map[string]any{"resourceVersion": 3, "message": map[string]any{"id": id, "source": map[string]string{"kind": "twitch"}, "service": "Twitch", "channel": "456", "user": map[string]string{"service": "Twitch", "serviceId": "11", "name": "viewer"}, "time": time.Now().UTC().Format(time.RFC3339Nano), "chunks": []map[string]any{{"type": 0, "data": text}}}}})
		return "event: message.created\ndata: " + string(body) + "\n\n"
	}
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entry := api.record(r)
		if strings.HasSuffix(r.URL.Path, "/v3/events") {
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
		}
		if strings.HasSuffix(r.URL.Path, "/events/fence") {
			var fence map[string]string
			json.Unmarshal(entry.body, &fence)
			frame, _ := json.Marshal(map[string]any{"schemaVersion": 1, "requestId": fence["requestId"]})
			events <- "event: stream.fence\ndata: " + string(frame) + "\n\n"
			json.NewEncoder(w).Encode(fence)
			if fences.Add(1) == 1 {
				events <- makeMessage("1", "anyone there")
				time.AfterFunc(3*time.Second, func() { events <- makeMessage("2", "is anyone out there at all") })
			}
			return
		}
		if entry.method == http.MethodPost {
			writeSent(w, r, entry.body)
			select {
			case posted <- struct{}{}:
			default:
			}
			return
		}
		io.WriteString(w, `{"result":[],"total":0,"continue":null}`)
	}))
	defer apiServer.Close()
	processorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery == "verbose=true" {
			io.WriteString(w, `{"noteDecision":{"state":"abstained"},"modelCalls":1}`)
			return
		}
		runs.record(r)
		io.WriteString(w, `{"reply":"`+botName+`: hello","produced":true}`)
	}))
	defer processorServer.Close()
	values := map[string]string{
		"GANGOLF_API_URL":            apiServer.URL + apiSegment,
		"GANGOLF_TWITCH_BOT_USER_ID": "99",
		"GANGOLF_API_KEY":            apiKey,
		"PROCESSOR_MEMORY_CONFIG":    "88",
		"GANGOLF_BOT_NAME":           botName,
		"GANGOLF_CHANNELS":           "Twitch/123,Twitch/456",
		"GANGOLF_ROUTES":             "Twitch/456=Twitch/123",
		"GANGOLF_MIN_WORDS":          "Twitch/456=3",
		"PROCESSOR_URL":              processorServer.URL,
		"PROCESSOR_SUBJECT":          "42",
		"PROCESSOR_CONFIG":           "7",
	}
	logs := &lockedBuilder{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		finished <- run(ctx, env(values), slog.New(slog.NewTextHandler(logs, nil)))
	}()

	select {
	case <-posted:
	case <-time.After(20 * time.Second):
		cancel()
		t.Fatalf("no reply was posted within the deadline\nprocessor requests: %d\nmessage requests: %+v\nlogs: %s", len(runs.all()), api.all(), logs.String())
	}
	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("run returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return after the context ended")
	}

	runRequests := runs.all()
	if len(runRequests) == 0 {
		t.Fatal("the processor at PROCESSOR_URL received no request")
	}
	for _, request := range runRequests {
		if request.method != http.MethodPost || request.path != "/runs" {
			t.Fatalf("processor request = %s %s, want POST /runs", request.method, request.path)
		}
		var body struct {
			Subject int64 `json:"subject"`
			Config  int64 `json:"config"`
		}
		if err := json.Unmarshal(request.body, &body); err != nil {
			t.Fatal(err)
		}
		if body.Subject != 42 {
			t.Fatalf("run subject = %d, want 42", body.Subject)
		}
		if body.Config != 7 {
			t.Fatalf("run config = %d, want 7", body.Config)
		}
	}
	var first struct {
		Input   string `json:"input"`
		History []struct {
			Input string `json:"input"`
		} `json:"history"`
	}
	if err := json.Unmarshal(runRequests[0].body, &first); err != nil {
		t.Fatal(err)
	}
	if first.Input != "viewer: is anyone out there at all" {
		t.Fatalf("first run input = %q, want only the line long enough to start a run", first.Input)
	}
	if len(first.History) != 1 || first.History[0].Input != "viewer: anyone there" {
		t.Fatalf("first run history = %+v, want the short line kept as context", first.History)
	}
	var posts []recordedRequest
	for _, request := range api.all() {
		if !strings.HasPrefix(request.path, apiSegment+"/v3/") {
			t.Fatalf("message request path = %s, want prefix %s/v3/messages", request.path, apiSegment)
		}
		if request.auth != "Bearer "+apiKey {
			t.Fatalf("message request Authorization = %q, want the configured key", request.auth)
		}
		if request.method == http.MethodPost && request.path == apiSegment+"/v3/messages" {
			posts = append(posts, request)
		}
	}
	if len(posts) == 0 {
		t.Fatal("no reply reached the message API")
	}
	var sent struct {
		Service string `json:"service"`
		Channel string `json:"channel"`
		User    struct {
			Name string `json:"name"`
		} `json:"user"`
		Chunks []struct {
			Data string `json:"data"`
		} `json:"chunks"`
	}
	if err := json.Unmarshal(posts[0].body, &sent); err != nil || len(sent.Chunks) != 1 {
		t.Fatalf("posted body = %s (%v)", posts[0].body, err)
	}
	if sent.User.Name != "GangolfBot" {
		t.Fatalf("posted user name = %q, want %q", sent.User.Name, botName)
	}
	if sent.Chunks[0].Data != "hello" {
		t.Fatalf("posted text = %q, want %q: the configured bot name is not stripped as a label", sent.Chunks[0].Data, "hello")
	}
	if sent.Service != "Twitch" || sent.Channel != "123" {
		t.Fatalf("posted to %s/%s, want Twitch/123", sent.Service, sent.Channel)
	}
}

func TestRunReturnsAConfigurationErrorWithoutStartingAnything(t *testing.T) {
	logs := &lockedBuilder{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		finished <- run(ctx, env(map[string]string{"GANGOLF_CHANNELS": "twitch/stream"}), slog.New(slog.NewTextHandler(logs, nil)))
	}()

	select {
	case err := <-finished:
		if err == nil || !strings.Contains(err.Error(), "GANGOLF_API_KEY") {
			t.Fatalf("run returned %v, want the missing key error", err)
		}
	case <-time.After(3 * time.Second):
		cancel()
		<-finished
		t.Fatalf("run kept running after an invalid configuration\nlogs: %s", logs.String())
	}
	if logs.String() != "" {
		t.Fatalf("run logged %q before the configuration was valid", logs.String())
	}
}

type lockedBuilder struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuilder) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuilder) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func writeSent(w http.ResponseWriter, r *http.Request, body []byte) {
	var resource map[string]any
	if err := json.Unmarshal(body, &resource); err != nil {
		w.WriteHeader(400)
		return
	}
	resource["id"] = "77"
	resource["delivery"] = map[string]string{"state": "sent", "messageId": "twitch-77", "requestKey": r.Header.Get("Idempotency-Key")}
	w.WriteHeader(201)
	json.NewEncoder(w).Encode(resource)
}

func TestLogStartup_ChannelWithoutThoughtProcess_IsNamedOnce(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{"GANGOLF_API_KEY": "test.key", "GANGOLF_TWITCH_BOT_USER_ID": "99", "GANGOLF_CHANNELS": "Twitch/123,Twitch/456", "PROCESSOR_PROCESS_ID": "81", "PROCESSOR_THOUGHT_PROCESS_ID": "Twitch/123=82"}))
	if err != nil {
		t.Fatal(err)
	}
	var logs strings.Builder

	logStartup(slog.New(slog.NewTextHandler(&logs, nil)), cfg)

	out := logs.String()
	if strings.Count(out, `msg="thought review off" service=Twitch channel=456`) != 1 || strings.Count(out, "thought review off") != 1 || !strings.Contains(out, `msg="thought review on" service=Twitch channel=123 thoughtProcessID=82`) {
		t.Fatalf("log=%s", out)
	}
}
