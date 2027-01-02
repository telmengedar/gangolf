package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fenceTestID = "0123456789abcdef0123456789abcdef"

func fenceRequest(t *testing.T, s *server, token, streamID, requestID string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"streamId": streamID, "requestId": requestID})
	return appRequest(t, s, "POST", "/api/v3/events/fence", token, string(body))
}
func TestEventFenceCannotOvertakeConfirmedProducer(t *testing.T) {
	_, s, p, event := inboundFixture(t)
	stream := openEventTestStream(t, eventTestHost(t, s), "key.secret", "types=message.created,message.updated&service=Twitch")
	defer s.eventHub().shutdown()
	entered, release := make(chan struct{}), make(chan struct{})
	var blocked atomic.Bool
	original := s.graph.http
	s.graph.http = &http.Client{Transport: videoTestTransport{base: original.Transport, after: func(r *http.Request) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/content") && blocked.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
	}}}
	done := make(chan error, 1)
	go func() { _, err := s.ingestTwitch(context.Background(), p, event); done <- err }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("producer did not reach committed publication gap")
	}
	fenced := make(chan *httptest.ResponseRecorder, 1)
	go func() { fenced <- fenceRequest(t, s, "key.secret", stream.id, fenceTestID) }()
	select {
	case <-fenced:
		t.Fatal("fence overtook producer holding commit lock")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	status(t, <-fenced, 200)
	frame := nextEventTestFrame(t, stream, time.Second)
	if !strings.HasPrefix(frame, "event: message.created\n") {
		t.Fatal("first frame was not producer event")
	}
	frame = nextEventTestFrame(t, stream, time.Second)
	if !strings.HasPrefix(frame, "event: stream.fence\n") || !strings.Contains(frame, fenceTestID) {
		t.Fatal("ordered fence frame missing")
	}
}
func TestEventFenceTargetsExactCredentialAndBoundedActiveSubscription(t *testing.T) {
	f, s := newResourceFixture(t)
	r := httptest.NewRequest("GET", "/api/v3/events", nil)
	r.Header.Set("Authorization", "Bearer key.secret")
	p, _, code, _ := s.eventAuthorization(context.Background(), r)
	if code != 0 {
		t.Fatal("positive authorization failed")
	}
	h := s.eventHub()
	sub, code := h.subscribe("", eventFilter{types: map[string]bool{"message.created": true, "message.updated": true}, service: "Twitch"}, nil)
	if code != 0 || !h.bind(sub, p.UserID) {
		t.Fatal("positive subscription failed")
	}
	defer h.shutdown()
	h.identify(sub, p, "key.secret")
	other := addTestKey(f, s, "other", "7", "admin")
	status(t, fenceRequest(t, s, other, sub.id, fenceTestID), 404)
	status(t, fenceRequest(t, s, "", sub.id, fenceTestID), 401)
	status(t, fenceRequest(t, s, "key.secret", strings.Repeat("0", 32), fenceTestID), 404)
	status(t, fenceRequest(t, s, "key.secret", sub.id, fenceTestID), 200)
	status(t, fenceRequest(t, s, "key.secret", sub.id, strings.Repeat("1", 32)), 409)
	queued := <-sub.queue
	if queued.fence != fenceTestID || !h.consume(sub, queued) {
		t.Fatal("fence not included in FIFO capacity")
	}
	status(t, fenceRequest(t, s, "key.secret", sub.id, strings.Repeat("1", 32)), 200)
	h.remove(sub)
	status(t, fenceRequest(t, s, "key.secret", sub.id, fenceTestID), 404)
	for _, body := range []string{`{}`, `{"streamId":"` + sub.id + `","requestId":"` + fenceTestID + `","extra":true}`, strings.Repeat("x", 1025)} {
		status(t, appRequest(t, s, "POST", "/api/v3/events/fence", "key.secret", body), 400)
	}
	status(t, appRequest(t, s, "GET", "/api/v3/events/fence", "key.secret", ""), 405)
}
func TestEventFenceAcceptsAnyServiceFilterWithBothMessageKindsAndNoChannel(t *testing.T) {
	both := map[string]bool{"message.created": true, "message.updated": true}
	for name, tc := range map[string]struct {
		filter eventFilter
		want   int
	}{
		"no service":      {eventFilter{types: both}, 200},
		"twitch":          {eventFilter{types: both, service: "Twitch"}, 200},
		"other service":   {eventFilter{types: both, service: "localhost"}, 200},
		"channel":         {eventFilter{types: both, service: "localhost", channel: "host"}, 404},
		"missing created": {eventFilter{types: map[string]bool{"message.updated": true}}, 404},
		"missing updated": {eventFilter{types: map[string]bool{"message.created": true}}, 404},
	} {
		t.Run(name, func(t *testing.T) {
			f, s := newResourceFixture(t)
			r := httptest.NewRequest("GET", "/api/v3/events", nil)
			r.Header.Set("Authorization", "Bearer key.secret")
			p, _, code, _ := s.eventAuthorization(context.Background(), r)
			if code != 0 {
				t.Fatal("positive authorization failed")
			}
			h := s.eventHub()
			sub, code := h.subscribe("", tc.filter, nil)
			if code != 0 || !h.bind(sub, p.UserID) {
				t.Fatal("positive subscription failed")
			}
			defer h.shutdown()
			h.identify(sub, p, "key.secret")
			other := addTestKey(f, s, "other", "7", "admin")
			status(t, fenceRequest(t, s, other, sub.id, fenceTestID), 404)
			status(t, fenceRequest(t, s, "key.secret", sub.id, fenceTestID), tc.want)
		})
	}
}
func TestEventFenceRefusesChangedRightsOnAnUnfilteredSubscription(t *testing.T) {
	f, s := newResourceFixture(t)
	r := httptest.NewRequest("GET", "/api/v3/events", nil)
	r.Header.Set("Authorization", "Bearer key.secret")
	p, _, code, _ := s.eventAuthorization(context.Background(), r)
	if code != 0 {
		t.Fatal("positive authorization failed")
	}
	h := s.eventHub()
	sub, code := h.subscribe("", eventFilter{types: map[string]bool{"message.created": true, "message.updated": true}}, nil)
	if code != 0 || !h.bind(sub, p.UserID) {
		t.Fatal("positive subscription failed")
	}
	defer h.shutdown()
	h.identify(sub, p, "key.secret")
	f.legacy.mu.Lock()
	key := f.legacy.cfg.APIKeys["key"]
	key.Permissions = []string{"host"}
	f.legacy.cfg.APIKeys["key"] = key
	f.legacy.mu.Unlock()
	status(t, fenceRequest(t, s, "key.secret", sub.id, fenceTestID), 404)
	if len(sub.queue) != 0 {
		t.Fatal("denied fence entered stream")
	}
}
func TestMessagePatchPublishesOnlyConfirmedFullUpdatedResource(t *testing.T) {
	f, s, p, event := inboundFixture(t)
	event.Message.Text = "  "
	id, err := s.ingestTwitch(context.Background(), p, event)
	if err != nil {
		t.Fatal(err)
	}
	stream := openEventTestStream(t, eventTestHost(t, s), "key.secret", "types=message.updated&service=Twitch")
	defer s.eventHub().shutdown()
	status(t, patchResource(t, s, strconv.FormatInt(id, 10), `[{"op":"replace","path":"/chunks","value":[{"type":0,"data":"first readable"}]}]`), 200)
	envelope, payload := eventTestEnvelope(t, nextEventTestFrame(t, stream, time.Second))
	if envelope.Type != "message.updated" || string(payload["resourceVersion"]) != "3" || !strings.Contains(string(payload["message"]), "first readable") {
		t.Fatal("confirmed full updated projection missing")
	}
	f.mu.Lock()
	f.fail = "content:message"
	f.mu.Unlock()
	status(t, patchResource(t, s, strconv.FormatInt(id, 10), `[{"op":"replace","path":"/tts","value":true}]`), 503)
	select {
	case _, ok := <-stream.frames:
		if ok {
			t.Fatal("uncertain patch emitted data")
		}
	case <-time.After(time.Second):
		t.Fatal("uncertain patch did not invalidate stream")
	}
}

func TestEventFenceRevocationStorageFailureAndOverflowFailClosed(t *testing.T) {
	for _, mode := range []string{"expiry", "revocation", "storage", "foreign filter", "overflow"} {
		t.Run(mode, func(t *testing.T) {
			f, s := newResourceFixture(t)
			r := httptest.NewRequest("GET", "/api/v3/events", nil)
			r.Header.Set("Authorization", "Bearer key.secret")
			p, _, code, _ := s.eventAuthorization(context.Background(), r)
			if code != 0 {
				t.Fatal("positive authorization failed")
			}
			h := s.eventHub()
			sub, code := h.subscribe("", eventFilter{types: map[string]bool{"message.created": true, "message.updated": true}, service: "Twitch"}, nil)
			if code != 0 || !h.bind(sub, p.UserID) {
				t.Fatal("positive subscription failed")
			}
			defer h.shutdown()
			h.identify(sub, p, "key.secret")
			want := 401
			switch mode {
			case "expiry":
				f.legacy.mu.Lock()
				key := f.legacy.cfg.APIKeys["key"]
				past := s.now().Add(-time.Second)
				key.ExpiresAt = &past
				f.legacy.cfg.APIKeys["key"] = key
				f.legacy.mu.Unlock()
			case "revocation":
				f.legacy.mu.Lock()
				key := f.legacy.cfg.APIKeys["key"]
				key.Enabled = false
				f.legacy.cfg.APIKeys["key"] = key
				f.legacy.mu.Unlock()
			case "storage":
				f.mu.Lock()
				f.fail = "list"
				f.mu.Unlock()
				want = 503
			case "foreign filter":
				sub.filter.channel = "other"
				want = 404
			case "overflow":
				for range eventQueue {
					s.publishEvent("message.created", "Twitch", "101", nil, map[string]string{"test": "queued"})
				}
				if len(sub.queue) != eventQueue {
					t.Fatal("positive queue saturation missing")
				}
				want = 409
			}
			status(t, fenceRequest(t, s, "key.secret", sub.id, fenceTestID), want)
			if mode == "overflow" && h.active(sub) {
				t.Fatal("overflow left a healthy fence target")
			}
			if mode != "overflow" && len(sub.queue) != 0 {
				t.Fatal("denied fence entered stream")
			}
		})
	}
}

type fenceBlockingWriter struct {
	header  http.Header
	entered chan struct{}
	release chan struct{}
}

func (w *fenceBlockingWriter) Header() http.Header { return w.header }
func (w *fenceBlockingWriter) WriteHeader(int)     {}
func (w *fenceBlockingWriter) Write(p []byte) (int, error) {
	close(w.entered)
	<-w.release
	return len(p), nil
}
func TestEventFenceHTTPResponseDoesNotHoldProducerLocks(t *testing.T) {
	_, s := newResourceFixture(t)
	r := httptest.NewRequest("GET", "/api/v3/events", nil)
	r.Header.Set("Authorization", "Bearer key.secret")
	p, _, _, _ := s.eventAuthorization(context.Background(), r)
	h := s.eventHub()
	sub, _ := h.subscribe("", eventFilter{types: map[string]bool{"message.created": true, "message.updated": true}, service: "Twitch"}, nil)
	h.bind(sub, p.UserID)
	h.identify(sub, p, "key.secret")
	defer h.shutdown()
	w := &fenceBlockingWriter{header: make(http.Header), entered: make(chan struct{}), release: make(chan struct{})}
	body, _ := json.Marshal(map[string]string{"streamId": sub.id, "requestId": fenceTestID})
	request := httptest.NewRequest("POST", "/api/v3/events/fence", strings.NewReader(string(body)))
	request.Header.Set("Authorization", "Bearer key.secret")
	done := make(chan struct{})
	go func() { s.ServeHTTP(w, request); close(done) }()
	select {
	case <-w.entered:
	case <-time.After(time.Second):
		t.Fatal("response write was not entered")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := lockResources(ctx)
	if err == nil {
		resourceLock.Unlock()
	}
	canPublish := make(chan struct{})
	go func() { s.publishEvent("message.created", "Twitch", "101", nil, "safe"); close(canPublish) }()
	published := false
	select {
	case <-canPublish:
		published = true
	case <-time.After(100 * time.Millisecond):
	}
	close(w.release)
	<-done
	if err != nil || !published {
		t.Fatal("held HTTP response retained producer/resource lock")
	}
}

func TestQueuedFenceCannotCrossEffectivePrincipalChange(t *testing.T) {
	for _, kind := range []string{"bound fence", "fresh message"} {
		t.Run(kind, func(t *testing.T) {
			f, s, _, _ := inboundFixture(t)
			ready, release := make(chan struct{}), make(chan struct{})
			released := false
			host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				s.ServeHTTP(&eventReadyGate{ResponseWriter: w, ready: ready, release: release}, r)
			}))
			ctx, cancel := context.WithCancel(context.Background())
			var response *http.Response
			t.Cleanup(func() {
				if !released {
					close(release)
				}
				cancel()
				if response != nil {
					response.Body.Close()
				}
				host.Close()
			})
			result := make(chan *http.Response, 1)
			go func() {
				r, _ := http.NewRequestWithContext(ctx, "GET", host.URL+"/api/v3/events?types=message.created,message.updated&service=Twitch", nil)
				r.Header.Set("Authorization", "Bearer key.secret")
				client := &http.Client{Timeout: 2 * time.Second}
				got, err := client.Do(r)
				if err != nil {
					result <- nil
					return
				}
				result <- got
			}()
			select {
			case <-ready:
			case <-time.After(time.Second):
				t.Fatal("ready gate not reached")
			}
			h := s.eventHub()
			h.mu.Lock()
			var sub *eventSubscription
			for candidate := range h.subs {
				sub = candidate
			}
			h.mu.Unlock()
			if sub == nil {
				t.Fatal("positive active stream missing")
			}
			original := sub.principal
			if kind == "bound fence" {
				status(t, fenceRequest(t, s, "key.secret", sub.id, fenceTestID), 200)
			} else {
				s.publishEvent("message.created", "Twitch", "101", new("31"), map[string]string{"control": "still-authorized"})
			}
			f.legacy.mu.Lock()
			key := f.legacy.cfg.APIKeys["key"]
			key.Permissions = []string{"host"}
			f.legacy.cfg.APIKeys["key"] = key
			f.legacy.mu.Unlock()
			r := httptest.NewRequest("GET", "/api/v3/events", nil)
			r.Header.Set("Authorization", "Bearer key.secret")
			current, _, code, _ := s.eventAuthorization(context.Background(), r)
			if code != 0 || current.UserID != original.UserID || reflect.DeepEqual(current, original) {
				t.Fatal("fixture did not narrow an otherwise-authorized principal")
			}
			close(release)
			released = true
			select {
			case response = <-result:
			case <-time.After(time.Second):
				t.Fatal("response missing")
			}
			if response == nil || response.StatusCode != 200 {
				t.Fatal("positive stream missing")
			}
			scanner := bufio.NewScanner(response.Body)
			message := false
			for scanner.Scan() {
				if strings.HasPrefix(scanner.Text(), "event: stream.fence") {
					t.Fatal("queued fence written after effective principal changed from original stream grant")
				}
				if strings.HasPrefix(scanner.Text(), "event: message.created") {
					message = true
					cancel()
					break
				}
			}
			if kind == "bound fence" {
				if err := scanner.Err(); err != nil {
					t.Fatal("changed-principal stream did not end cleanly")
				}
				if message {
					t.Fatal("fence fixture received unrelated data")
				}
			} else if !message {
				t.Fatal("normal message lost freshly-authorized delivery after principal changed")
			}
		})
	}
}
