package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestV3HistoryReferenceReuse(t *testing.T) {
	f, s := newResourceFixture(t)
	first := createResource(t, s, v3Message)
	createResource(t, s, v3Message)
	f.mu.Lock()
	for i, j := 0, len(f.edges)-1; i < j; i, j = i+1, j-1 {
		f.edges[i], f.edges[j] = f.edges[j], f.edges[i]
	}
	f.mu.Unlock()
	memo := &graphReadMemo{graph: s.graph, responses: make(map[string][]byte)}
	ctx := context.WithValue(context.Background(), graphReadMemoKey, memo)
	rows, err := s.graph.messagesV3(ctx, 20)
	if err != nil || len(rows) != 2 {
		t.Fatalf("shared reference episode rows=%d err=%v", len(rows), err)
	}
	firstNode, err := s.graph.readEntity(ctx, mustResourceID(first.UserID), "user", 20)
	if err != nil {
		t.Fatal(err)
	}
	secondNode, err := s.graph.readEntity(ctx, mustResourceID(first.UserID), "user", 20)
	if err != nil || firstNode.Content != secondNode.Content {
		t.Fatal("successful entity dependency was decoded again")
	}
	a, err := s.graph.resourceNodes(ctx, "message", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.graph.resourceNodes(ctx, "message", "", 20)
	if err != nil || len(a) != 2 || &a[0] != &b[0] {
		t.Fatal("complete validated query was decoded again")
	}
	before := append([]relation(nil), firstNode.Links...)
	canonicalIdentityProjection(firstNode)
	if !reflect.DeepEqual(before, firstNode.Links) {
		t.Fatal("canonical comparison changed frozen dependency edges")
	}
	f.mu.Lock()
	queries := len(f.queries)
	f.mu.Unlock()
	t.Logf("messages=%d admitted_operations=%d graph_resource_queries=%d", len(rows), memo.references.entries, queries)
}

func TestV3HistoryReferenceProfileReuse(t *testing.T) {
	_, s, _ := outboundFixture(t)
	cfg, err := s.graph.loadConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	memo := &graphReadMemo{graph: s.graph, responses: make(map[string][]byte)}
	ctx := context.WithValue(context.Background(), graphReadMemoKey, memo)
	a, err := s.graph.validatedTwitchProfile(ctx, cfg.twitch[0].id, 20)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.graph.validatedTwitchProfile(ctx, cfg.twitch[0].id, 20)
	if err != nil || a.Enabled == nil || a.Enabled != b.Enabled {
		t.Fatal("validated profile dependency was decoded again")
	}
	if len(memo.references.profiles) != 1 {
		t.Fatal("profile operation was not admitted once")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.graph.validatedTwitchProfile(canceled, cfg.twitch[0].id, 20); !errors.Is(err, context.Canceled) {
		t.Fatal("profile hit ignored cancellation")
	}
}

func TestV3HistoryReferenceMemoIsolation(t *testing.T) {
	t.Run("keys and scope", func(t *testing.T) {
		_, s := newResourceFixture(t)
		first := createResource(t, s, v3Message)
		memo := &graphReadMemo{graph: s.graph, responses: make(map[string][]byte)}
		ctx := context.WithValue(context.Background(), graphReadMemoKey, memo)
		keys := make(map[string]bool)
		for i, key := range []string{
			s.graph.referenceKey("query", "user", "", 20, 13, 100),
			s.graph.referenceKey("entity", "user", "", 20, 13, 100),
			s.graph.referenceKey("query", "channel", "", 20, 13, 100),
			s.graph.referenceKey("query", "user", "named", 20, 13, 100),
			s.graph.referenceKey("query", "user", "", 21, 13, 100),
			s.graph.referenceKey("query", "user", "", 20, 0, 100),
			s.graph.referenceKey("query", "user", "", 20, 13, 101),
		} {
			if keys[key] {
				t.Fatalf("operation distinction lost at %d", i)
			}
			keys[key] = true
		}
		a, err := s.graph.readEntity(ctx, mustResourceID(first.UserID), "user", 20)
		if err != nil {
			t.Fatal(err)
		}
		fresh := &graphReadMemo{graph: s.graph, responses: make(map[string][]byte)}
		b, err := s.graph.readEntity(context.WithValue(context.Background(), graphReadMemoKey, fresh), mustResourceID(first.UserID), "user", 20)
		if err != nil || a.Content == b.Content {
			t.Fatal("validated dependency leaked into another attempt")
		}
		other := &graph{root: s.graph.root}
		if other.referenceMemo(ctx) != nil || s.graph.referenceMemo(context.Background()) != nil {
			t.Fatal("memo escaped its graph or scan context")
		}
	})
	t.Run("bounds and oversized fallback", func(t *testing.T) {
		m := &graphReferenceMemo{}
		for i := 0; i < graphReadMemoEntries; i++ {
			if !m.admit(strconv.Itoa(i), 1) {
				t.Fatal("entry budget rejected valid admission")
			}
		}
		if m.admit("extra", 1) || m.entries != graphReadMemoEntries {
			t.Fatal("entry budget exceeded")
		}
		m = &graphReferenceMemo{}
		if m.admit("large", graphReadMemoBytes) || m.bytes != 0 || m.entries != 0 {
			t.Fatal("oversized dependency retained")
		}
		if !m.admit("fit", graphReadMemoBytes-3) || m.admit("extra", 1) || m.bytes != graphReadMemoBytes {
			t.Fatal("variable data budget exceeded")
		}
		_, s := newResourceFixture(t)
		first := createResource(t, s, v3Message)
		memo := &graphReadMemo{graph: s.graph, responses: make(map[string][]byte), references: m}
		ctx := context.WithValue(context.Background(), graphReadMemoKey, memo)
		for range 2 {
			if _, err := s.graph.readEntity(ctx, mustResourceID(first.UserID), "user", 20); err != nil {
				t.Fatal("full memo blocked successful uncached dependency")
			}
		}
		if len(m.entities) != 0 {
			t.Fatal("budget fallback admitted entity")
		}
	})
	t.Run("errors are not admitted", func(t *testing.T) {
		f, s := newResourceFixture(t)
		first := createResource(t, s, v3Message)
		memo := &graphReadMemo{graph: s.graph, responses: make(map[string][]byte)}
		ctx := context.WithValue(context.Background(), graphReadMemoKey, memo)
		f.fail = "list"
		if _, err := s.graph.readEntity(ctx, mustResourceID(first.UserID), "user", 20); err == nil || memo.references.entries != 0 {
			t.Fatal("failed entity read admitted")
		}
		f.fail = ""
		if _, err := s.graph.readEntity(ctx, mustResourceID(first.UserID), "user", 20); err != nil || memo.references.entries != 1 {
			t.Fatal("successful retry was blocked by failed dependency")
		}
	})
}

func TestV3HistoryReferenceCancellation(t *testing.T) {
	_, s := newResourceFixture(t)
	first := createResource(t, s, v3Message)
	memo := &graphReadMemo{graph: s.graph, responses: make(map[string][]byte)}
	ctx := context.WithValue(context.Background(), graphReadMemoKey, memo)
	if _, err := s.graph.messagesV3(ctx, 20); err != nil {
		t.Fatal(err)
	}
	if _, err := s.graph.request(ctx, http.MethodGet, "/users/me", nil, nil); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.graph.readEntity(canceled, mustResourceID(first.UserID), "user", 20); !errors.Is(err, context.Canceled) {
		t.Fatal("validated hit ignored cancellation")
	}
	if _, err := s.graph.resourceNodes(canceled, "message", "", 20); !errors.Is(err, context.Canceled) {
		t.Fatal("query hit ignored cancellation")
	}
	if _, err := s.graph.request(canceled, http.MethodGet, "/users/me", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("raw hit ignored cancellation")
	}
	if _, err := s.graph.messagesV3(canceled, 20); !errors.Is(err, context.Canceled) {
		t.Fatal("history ignored cancellation")
	}
	t.Run("between records", func(t *testing.T) {
		f, s := newResourceFixture(t)
		for range 3 {
			createResource(t, s, v3Message)
		}
		f.mu.Lock()
		for id, n := range f.nodes {
			if n.Type == "message" {
				n.Content = nil
				f.nodes[id] = n
			}
		}
		f.mu.Unlock()
		memo := &graphReadMemo{graph: s.graph, responses: make(map[string][]byte)}
		ctx := context.WithValue(context.Background(), graphReadMemoKey, memo)
		rows, err := s.graph.resourceNodes(ctx, "message", "", 20)
		if err != nil || len(rows) != 3 {
			t.Fatal("incomplete resource episode was not primed")
		}
		parent, cancel := context.WithCancel(ctx)
		defer cancel()
		counted := &historyCancelContext{Context: parent, cancel: cancel}
		_, err = s.graph.messagesV3(counted, 20)
		if counted.checks != 3 || !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation between records checks=%d err=%v", counted.checks, err)
		}
	})
}

func TestV3HistoryReferenceIntegrity(t *testing.T) {
	f, s := newResourceFixture(t)
	createResource(t, s, v3Message)
	second := createResource(t, s, v3Message)
	f.mu.Lock()
	n := f.nodes[mustResourceID(second.ID)]
	var content messageContent
	if json.Unmarshal([]byte(*n.Content), &content) != nil {
		t.Fatal("invalid fixture content")
	}
	content.User.ServiceID = "different"
	data, _ := json.Marshal(content)
	n.Content = new(string(data))
	f.nodes[n.ID] = n
	f.mu.Unlock()
	w := request(t, s, "GET", "/api/v3/messages?from=2099-01-01T00:00:00Z&count=1", "key.secret", "")
	if w.Code != 500 || !strings.Contains(w.Body.String(), "corrupt_storage") {
		t.Fatal("later off-window message bypassed cached identity comparison")
	}
}
