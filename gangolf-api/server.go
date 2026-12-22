package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

type server struct {
	player  *overlayPlayer
	matcher *videoMatcher
	events  *eventHub
	media   *mediaStore
	twitch  *twitchRuntime
	graph   *graph
	pepper  string
	now     func() time.Time
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func failure(w http.ResponseWriter, status int, code string) {
	respond(w, status, map[string]string{"code": code, "text": strings.ReplaceAll(code, "_", " ")})
}

func storageFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errCorrupt):
		failure(w, 500, "corrupt_storage")
	case errors.Is(err, errOutcomeUnknown):
		failure(w, 503, "write_outcome_unknown")
	default:
		failure(w, 503, "storage_unavailable")
	}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if strings.HasPrefix(r.URL.Path, "/overlays/") {
		s.overlayHTTP(w, r)
		return
	}
	var credentialsValid bool
	r, credentialsValid = prepareCredential(r)
	if !credentialsValid {
		failure(w, 401, "unauthorized")
		return
	}
	if r.URL.Path == "/api/v3/events/fence" {
		s.eventFence(w, r)
		return
	}
	if r.URL.Path == "/api/v3/events" {
		s.streamEvents(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if r.URL.Path == "/api/v3/users" || strings.HasPrefix(r.URL.Path, "/api/v3/users/") || r.URL.Path == "/api/v3/tokens" || strings.HasPrefix(r.URL.Path, "/api/v3/tokens/") || r.URL.Path == "/api/v3/channels" || strings.HasPrefix(r.URL.Path, "/api/v3/channels/") {
		s.appHTTP(ctx, w, r)
		return
	}
	if r.URL.Path == "/api/v3/video-events" {
		s.videoEvent(ctx, w, r)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/i1/health" {
		respond(w, 200, map[string]string{"status": "live"})
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/i1/readiness" {
		if step := s.unreadyStep(ctx); step != "" {
			respond(w, 503, map[string]string{"status": "unready", "step": step})
			return
		}
		respond(w, 200, map[string]string{"status": "ready"})
		return
	}
	if r.URL.Path == "/api/i1/twitch/channels" {
		s.twitchChannels(ctx, w, r)
		return
	}
	if r.URL.Path == "/api/v3/clips" || strings.HasPrefix(r.URL.Path, "/api/v3/clips/") || r.URL.Path == "/api/v3/triggers" || strings.HasPrefix(r.URL.Path, "/api/v3/triggers/") {
		s.mediaHTTP(ctx, w, r)
		return
	}
	if r.URL.Path != "/api/v2/messages" {
		if r.URL.Path == "/api/v3/messages" || strings.HasPrefix(r.URL.Path, "/api/v3/messages/") {
			s.v3(ctx, w, r)
			return
		}
		failure(w, 404, "not_found")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		failure(w, 405, "method_not_allowed")
		return
	}
	token, queryKey := credential(r)
	if token == "" {
		failure(w, 401, "unauthorized")
		return
	}
	{
		if err := lockResources(ctx); err != nil {
			storageFailure(w, err)
			return
		}
		defer resourceLock.Unlock()
	}
	cfg, err := s.graph.loadConfig(ctx)
	if err != nil {
		storageFailure(w, err)
		return
	}
	p, status := s.authorize(ctx, r, cfg, token, queryKey)
	if status != 0 {
		switch status {
		case 503:
			failure(w, status, "auth_unavailable")
		case 403:
			failure(w, status, "forbidden")
		default:
			failure(w, status, "unauthorized")
		}
		return
	}
	if r.Method == http.MethodPost {
		s.post(ctx, w, r, s.policy(p, cfg))
		return
	}
	s.get(ctx, w, r, s.policy(p, cfg))
}

func (s *server) unreadyStep(ctx context.Context) string {
	if _, err := s.graph.loadConfig(ctx); err != nil {
		return "configuration"
	}
	if _, err := s.graph.list(ctx); err != nil {
		return "messages"
	}
	if s.media == nil {
		return ""
	}
	if owner, err := s.media.graph.serviceIdentity(ctx); err != nil || owner != 4 {
		return "media_login"
	}
	s.media.mu.Lock()
	defer s.media.mu.Unlock()
	if _, err := s.media.load(ctx); err != nil {
		return "media_catalogue"
	}
	return ""
}

func (s *server) post(ctx context.Context, w http.ResponseWriter, r *http.Request, policy messagePolicy) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			failure(w, 413, "body_too_large")
		} else {
			failure(w, 400, "invalid_body")
		}
		return
	}
	var messages []message
	if strictJSON(body, &messages) != nil || len(messages) == 0 || len(messages) > 100 {
		failure(w, 400, "invalid_batch")
		return
	}
	for _, m := range messages {
		allowed, err := policy.allowed(ctx, m.Service, m.Channel, "", true)
		if err != nil {
			storageFailure(w, err)
			return
		}
		if !allowed {
			failure(w, 403, "forbidden")
			return
		}
		if nonNull(m.PostTo) {
			failure(w, 422, "delivery_not_supported")
			return
		}
		if strings.EqualFold(m.Service, "Twitch") && !policy.principal.admin() {
			failure(w, 403, "forbidden")
			return
		}
		if !m.valid() {
			failure(w, 400, "invalid_message")
			return
		}
	}
	now := s.now().UTC()
	for i := range messages {
		messages[i].Time = now
		messages[i].PostTo = nil
	}
	id, err := s.graph.append(ctx, messages)
	if err != nil {
		if errors.Is(err, errOutcomeUnknown) {
			s.eventHub().reset()
		}
		storageFailure(w, err)
		return
	}
	for i, m := range messages {
		s.createdLegacy(id, i, m)
	}
	respond(w, 201, map[string]any{"batchId": id, "result": messages})
}

type filter struct {
	from, to         time.Time
	service, channel string
	count, offset    int
	descending       bool
}

func parseFilter(q url.Values) (filter, error) {
	f := filter{count: 100, service: q.Get("service"), channel: q.Get("channel")}
	for k, v := range q {
		if len(v) != 1 {
			return f, errCorrupt
		}
		switch k {
		case "from", "to", "service", "channel", "count", "continue", "sort", "descending", "apiKey":
		default:
			return f, errCorrupt
		}
	}
	if q.Has("sort") && q.Get("sort") != "time" {
		return f, errCorrupt
	}
	var err error
	if q.Has("count") {
		f.count, err = strconv.Atoi(q.Get("count"))
		if err != nil || f.count < 1 || f.count > 500 {
			return f, errCorrupt
		}
	}
	if q.Has("continue") {
		f.offset, err = strconv.Atoi(q.Get("continue"))
		if err != nil || f.offset < 0 {
			return f, errCorrupt
		}
	}
	if q.Has("descending") {
		f.descending, err = strconv.ParseBool(q.Get("descending"))
		if err != nil {
			return f, errCorrupt
		}
	}
	if q.Has("from") {
		f.from, err = time.Parse(time.RFC3339Nano, q.Get("from"))
		if err != nil {
			return f, errCorrupt
		}
	}
	if q.Has("to") {
		f.to, err = time.Parse(time.RFC3339Nano, q.Get("to"))
		if err != nil {
			return f, errCorrupt
		}
	}
	if !f.from.IsZero() && !f.to.IsZero() && !f.from.Before(f.to) {
		return f, errCorrupt
	}
	return f, nil
}

func (s *server) get(ctx context.Context, w http.ResponseWriter, r *http.Request, policy messagePolicy) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		failure(w, 400, "invalid_filter")
		return
	}
	f, err := parseFilter(q)
	if err != nil {
		failure(w, 400, "invalid_filter")
		return
	}
	all, err := s.graph.list(ctx)
	if err != nil {
		storageFailure(w, err)
		return
	}
	matches := make([]storedMessage, 0)
	for _, m := range all {
		allowed, err := policy.allowed(ctx, m.Service, m.Channel, "", false)
		if err != nil {
			storageFailure(w, err)
			return
		}
		if !allowed {
			continue
		}
		if !f.from.IsZero() && m.Time.Before(f.from) || !f.to.IsZero() && !m.Time.Before(f.to) || f.service != "" && m.Service != f.service || f.channel != "" && m.Channel != f.channel {
			continue
		}
		matches = append(matches, m)
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if f.descending {
			a, b = b, a
		}
		if !a.Time.Equal(b.Time) {
			return a.Time.Before(b.Time)
		}
		if a.batchID != b.batchID {
			return a.batchID < b.batchID
		}
		return a.index < b.index
	})
	start := min(f.offset, len(matches))
	end := start + min(f.count, len(matches)-start)
	result := make([]message, 0, end-start)
	for _, m := range matches[start:end] {
		result = append(result, m.message)
	}
	var next *int
	if end < len(matches) {
		next = &end
	}
	respond(w, 200, map[string]any{"result": result, "total": len(matches), "continue": next})
}
