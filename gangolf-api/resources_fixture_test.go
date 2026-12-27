package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type resourceFixture struct {
	mu             sync.Mutex
	legacy         *graphFixture
	nodes          map[int64]node
	containers     map[int64]node
	edges          []relation
	containerEdges []relation
	next           int64
	writes         int
	fail           string
	failed         bool
	corrupt        func(*node)
	identity       map[string]any
	pageSize       int
	listedPages    int
	queries        []url.Values
}

func newResourceFixture(t *testing.T) (*resourceFixture, *server) {
	t.Helper()
	legacy, s := newFixture(t)
	key := legacy.cfg.APIKeys["key"]
	key.Permissions = []string{"admin"}
	legacy.cfg.APIKeys["key"] = key
	f := &resourceFixture{legacy: legacy, nodes: make(map[int64]node), containers: map[int64]node{
		10: {ID: 10, Name: "Gangolf", Type: "project", Owner: 20, Access: json.RawMessage(`"None"`)},
		11: {ID: 11, Name: "Messages", Root: 10, Owner: 20, Access: json.RawMessage(`"None"`)},
		13: {ID: 13, Name: "Users", Root: 10, Owner: 20, Access: json.RawMessage(`"None"`)},
		15: {ID: 15, Name: "Configuration", SkipEmbedding: new(true), Root: 10, Owner: 20, Access: json.RawMessage(`"None"`)},
		14: {ID: 14, Name: "Channels", Root: 10, Owner: 20, Access: json.RawMessage(`"None"`)},
	}, containerEdges: []relation{
		{Source: 10, Target: 11, Type: "None"}, {Source: 10, Target: 13, Type: "None"}, {Source: 10, Target: 14, Type: "None"}, {Source: 10, Target: 15, Type: "None"},
	}, next: 100, identity: map[string]any{"id": 20, "enabled": true, "permissions": []string{"write"}}, pageSize: 500}
	host := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(host.Close)
	s.graph.base, _ = url.Parse(host.URL + "/api")
	return f, s
}

func (f *resourceFixture) inject(w http.ResponseWriter, point string) bool {
	if f.fail != point {
		return false
	}
	f.failed = true
	w.WriteHeader(503)
	return true
}

func (f *resourceFixture) projection(n node) node {
	n.Links = make([]relation, 0)
	for _, e := range append(append([]relation{{Source: 12, Target: 15, Type: "None"}}, f.containerEdges...), f.edges...) {
		if e.Source == n.ID || e.Target == n.ID {
			n.Links = append(n.Links, e)
		}
	}
	if f.corrupt != nil {
		f.corrupt(&n)
	}
	return n
}

func (f *resourceFixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer storage-only-test-token" {
		w.WriteHeader(401)
		return
	}
	if r.URL.Path == "/api/users/me" {
		if !f.inject(w, "identity") {
			respond(w, 200, f.identity)
		}
		return
	}
	if r.Method == "POST" && r.URL.Path == "/api/nodes/12/content" {
		if f.inject(w, "auth-write") {
			return
		}
		var cfg authConfig
		if json.NewDecoder(r.Body).Decode(&cfg) != nil {
			w.WriteHeader(400)
			return
		}
		f.legacy.mu.Lock()
		f.legacy.cfg = cfg
		f.legacy.mu.Unlock()
		f.writes++
		if f.fail == "auth-readback" {
			f.legacy.corruptConfig = true
		}
		if f.inject(w, "auth-written") {
			return
		}
		w.WriteHeader(200)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/api/nodes/12" {
		n := node{ID: 12, Type: "config", Root: 10, Owner: 20, Access: json.RawMessage(`"None"`)}
		if f.corrupt != nil {
			f.corrupt(&n)
		}
		respond(w, 200, n)
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/api/nodes/10" || r.URL.Path == "/api/nodes/11" || r.URL.Path == "/api/nodes/13" || r.URL.Path == "/api/nodes/14") {
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/nodes/"), 10, 64)
		n, ok := f.containers[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		respond(w, 200, f.projection(n))
		return
	}
	if r.URL.Path == "/api/nodes" && r.Method == "POST" {
		var n struct {
			Name          string `json:"name"`
			Type          string `json:"type"`
			Root          int64  `json:"rootNodeId"`
			Access        *int   `json:"access"`
			SkipEmbedding bool   `json:"skipEmbedding"`
		}
		if json.NewDecoder(r.Body).Decode(&n) != nil || (n.Root != 10 && f.nodes[n.Root].Type != "gangolf-user") || n.Access == nil || *n.Access != 0 || !n.SkipEmbedding {
			w.WriteHeader(400)
			return
		}

		f.writes++
		if f.inject(w, "create:"+n.Type) {
			return
		}
		id := f.next
		f.next++
		created := node{ID: id, Name: n.Name, Type: n.Type, Root: n.Root, Owner: 20, Access: json.RawMessage(`"None"`), SkipEmbedding: new(true)}
		f.nodes[id] = created
		if f.inject(w, "created:"+n.Type) {
			return
		}
		respond(w, 200, f.projection(created))
		return
	}
	if r.URL.Path == "/api/nodes" && r.Method == "GET" {
		if f.inject(w, "list") {
			return
		}
		q := r.URL.Query()
		if kind := q.Get("type"); kind == "user" || kind == "channel" || kind == "message" {
			group := map[string]string{"user": "13", "channel": "14", "message": "11"}[kind]
			integrity := false
			if (kind == "user" || kind == "channel" || kind == "message") && len(q["name"]) == 1 && len(q["linkedto"]) == 0 {
				prefix := "gangolf-" + kind + ":"
				if kind == "message" {
					prefix = "gangolf-twitch-message:"
					if strings.HasPrefix(q.Get("name"), "gangolf-twitch-outbound:") {
						prefix = "gangolf-twitch-outbound:"
					}
				}
				data, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(q.Get("name"), prefix))
				var tuple []string
				integrity = strings.HasPrefix(q.Get("name"), prefix) && err == nil && json.Unmarshal(data, &tuple) == nil && (len(tuple) == 2 && prefix != "gangolf-twitch-outbound:" || len(tuple) == 3 && prefix == "gangolf-twitch-outbound:")
			}
			if (kind != "channel" && (len(q["rootNodeId"]) != 1 || q.Get("rootNodeId") != "10")) || (kind == "channel" && q.Get("rootNodeId") != "" && q.Get("rootNodeId") != "10") || len(q["type"]) != 1 || (!integrity && (len(q["linkedto"]) != 1 || q.Get("linkedto") != group)) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.queries = append(f.queries, q)
		}
		fields := strings.Split(q.Get("fields"), ",")
		if q.Get("type") != batchType && q.Get("fields") != "id,linkDetails" && !slices.Contains(fields, "ownerId") {
			w.WriteHeader(400)
			return
		}
		root, _ := strconv.ParseInt(q.Get("rootNodeId"), 10, 64)
		rows := make([]node, 0)
		nameValues := q["name"]
		if len(nameValues) == 1 {
			nameValues = strings.Split(nameValues[0], ",")
		}
		all := make([]node, 0, len(f.nodes)+len(f.containers)+1)
		f.legacy.mu.Lock()
		payload, _ := json.Marshal(f.legacy.cfg)
		if f.legacy.corruptConfig {
			payload = []byte(`{}`)
		}
		f.legacy.mu.Unlock()
		content := string(payload)
		all = append(all, node{ID: 12, Name: "Gangolf API auth — test-main", SkipEmbedding: new(true), Type: authConfigType, Root: 10, Owner: 20, Access: json.RawMessage(`"None"`), Content: &content, ContentType: "application/json"})
		for _, n := range f.nodes {
			all = append(all, n)
		}
		for _, n := range f.containers {
			all = append(all, n)
		}
		for _, n := range all {
			nameMatches := len(nameValues) == 0
			for _, name := range nameValues {
				if n.Name == name {
					nameMatches = true
					break
				}
			}
			if q.Get("rootNodeId") != "" && n.Root != root || q.Get("type") != "" && n.Type != q.Get("type") || q.Get("id") != "" && strconv.FormatInt(n.ID, 10) != q.Get("id") || !nameMatches {
				continue
			}
			if q.Get("linkedto") != "" {
				group, _ := strconv.ParseInt(q.Get("linkedto"), 10, 64)
				linked := false
				for _, e := range append(append([]relation{{Source: 12, Target: 15, Type: "None"}}, f.containerEdges...), f.edges...) {
					if e.Source == n.ID && e.Target == group || e.Target == n.ID && e.Source == group {
						linked = true
					}
				}
				if !linked {
					continue
				}
			}
			row := f.projection(n)
			if !slices.Contains(fields, "linkDetails") {
				row.Links = nil
			}
			rows = append(rows, row)
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
		offset, _ := strconv.Atoi(q.Get("continue"))
		count, _ := strconv.Atoi(q.Get("count"))
		count = min(count, f.pageSize)
		offset = min(offset, len(rows))
		end := offset + min(count, len(rows)-offset)
		var next *int
		if end < len(rows) {
			next = &end
		}
		f.listedPages++
		respond(w, 200, graphPage{Result: rows[offset:end], Total: len(rows), Continue: next})
		return
	}
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) == 5 && r.Method == "POST" {
		id, _ := strconv.ParseInt(parts[3], 10, 64)
		n, ok := f.nodes[id]
		if ok {
			f.writes++
			switch parts[4] {
			case "links":
				context := r.URL.Query().Get("context")
				if f.inject(w, "link:"+context) {
					return
				}
				var target int64
				if json.NewDecoder(r.Body).Decode(&target) != nil {
					w.WriteHeader(400)
					return
				}
				if f.fail != "ignored:"+context {
					for _, e := range f.edges {
						if e.Source == id && e.Target == target || e.Source == target && e.Target == id {
							w.WriteHeader(200)
							return
						}
					}
					f.edges = append(f.edges, relation{Source: id, Target: target, Type: r.URL.Query().Get("linkType"), Context: context})
				} else {
					f.failed = true
				}
				if f.inject(w, "linked:"+context) {
					return
				}
				w.WriteHeader(200)
				return
			case "content":
				if f.inject(w, "content:"+n.Type) {
					return
				}
				body, _ := io.ReadAll(r.Body)
				content := string(body)
				n.Content = &content
				n.ContentType = "application/json"
				f.nodes[id] = n
				if f.inject(w, "committed:"+n.Type) {
					return
				}
				w.WriteHeader(200)
				return
			}
		}
	}
	f.legacy.serve(w, r)
}

const v3Message = `{"service":"twitch","channel":"room-42","user":{"service":"twitch","serviceId":"speaker-7","name":"Distinct Speaker"},"chunks":[{"type":0,"data":"hello","color":"blue"}],"tts":false}`

func createResource(t *testing.T, s *server, body string) messageResource {
	t.Helper()
	w := request(t, s, "POST", "/api/v3/messages", "key.secret", body)
	status(t, w, 201)
	var m messageResource
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil || m.ID == "" || w.Header().Get("Location") != "/api/v3/messages/"+m.ID {
		t.Fatalf("bad resource: %s", w.Body.String())
	}
	return m
}

func patchResource(t *testing.T, s *server, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("PATCH", "/api/v3/messages/"+id, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer key.secret")
	r.Header.Set("Content-Type", "application/json-patch+json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func replyBody(parent string) string {
	return strings.TrimSuffix(v3Message, "}") + `,"replyTo":"` + parent + `"}`
}

type readMeter struct {
	requests map[string]int
	reads    int
	bytes    int
}

func meterGraphReads(s *server) *readMeter {
	meter := &readMeter{requests: make(map[string]int)}
	next := s.graph.http.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	s.graph.http.Transport = groupTypeTransport(func(r *http.Request) (*http.Response, error) {
		response, err := next.RoundTrip(r)
		if err != nil || r.Method != http.MethodGet {
			return response, err
		}
		data, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			return nil, err
		}
		meter.requests[r.URL.String()]++
		meter.reads++
		meter.bytes += len(data)
		response.Body = io.NopCloser(bytes.NewReader(data))
		return response, nil
	})
	return meter
}

func (m *readMeter) take() (int, int) {
	reads, size := m.reads, m.bytes
	m.requests, m.reads, m.bytes = make(map[string]int), 0, 0
	return reads, size
}
