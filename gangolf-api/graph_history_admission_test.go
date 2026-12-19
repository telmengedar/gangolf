package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func historyMemoContext(s *server) (context.Context, *graphReadMemo) {
	memo := &graphReadMemo{graph: s.graph, responses: make(map[string][]byte)}
	return context.WithValue(context.Background(), graphReadMemoKey, memo), memo
}

func bulkListingKey(s *server) string {
	group, _ := s.graph.groupID("message")
	return s.graph.referenceKey("query", "message", "", 20, group, 0)
}

func entityKey(s *server, kind string, id int64) string {
	group, _ := s.graph.groupID(kind)
	return s.graph.referenceKey("entity", kind, "", 20, group, id)
}

func fillHistoryNearBudget(t *testing.T, f *resourceFixture, s *server, base messageResource, clones int) {
	t.Helper()
	baseID := mustResourceID(base.ID)
	f.mu.Lock()
	template := f.nodes[baseID]
	var edges []relation
	for _, e := range f.edges {
		if e.Source == baseID || e.Target == baseID {
			edges = append(edges, e)
		}
	}
	var content messageContent
	if json.Unmarshal([]byte(*template.Content), &content) != nil {
		t.Fatal("invalid fixture content")
	}
	content.Chunks[0].Data = strings.Repeat("a", 90<<10)
	data, _ := json.Marshal(content)
	for i := range clones {
		n := template
		n.ID = 10000 + int64(i)
		n.Content = new(string(data))
		f.nodes[n.ID] = n
		for _, e := range edges {
			if e.Source == baseID {
				e.Source = n.ID
			} else {
				e.Target = n.ID
			}
			f.edges = append(f.edges, e)
		}
	}
	f.mu.Unlock()
	rows, err := s.graph.resourceNodes(context.Background(), "message", "", 20)
	if err != nil || len(rows) != clones+1 {
		t.Fatalf("fixture listing rows=%d err=%v", len(rows), err)
	}
	size := 24 + len(bulkListingKey(s))
	for _, n := range rows {
		size += referenceNodeBytes(n)
	}
	pad := graphReadMemoBytes - 100 - size
	if pad <= 0 {
		t.Fatalf("fixture listing %d bytes already exceeds the memo budget", size)
	}
	content.Chunks[0].Data += strings.Repeat("a", pad)
	data, _ = json.Marshal(content)
	f.mu.Lock()
	last := f.nodes[10000+int64(clones-1)]
	last.Content = new(string(data))
	f.nodes[last.ID] = last
	f.mu.Unlock()
}

func TestMessagesV3_ListingFillingMemoBudget_KeepsIdentityEntitiesResident(t *testing.T) {
	f, s := newResourceFixture(t)
	first := createResource(t, s, v3Message)
	fillHistoryNearBudget(t, f, s, first, 80)
	ctx, memo := historyMemoContext(s)
	rows, err := s.graph.messagesV3(ctx, 20)
	if err != nil || len(rows) != 81 {
		t.Fatalf("history rows=%d err=%v", len(rows), err)
	}
	if memo.references.bytes > graphReadMemoBytes-1000 {
		t.Fatalf("memo budget exhausted before entities: %d bytes", memo.references.bytes)
	}
	for kind, id := range map[string]string{"user": first.UserID, "channel": first.ChannelID} {
		if _, ok := memo.references.entities[entityKey(s, kind, mustResourceID(id))]; !ok {
			t.Fatalf("%s entity was not kept resident", kind)
		}
	}
}

func TestMessagesV3_FullHistoryRead_DoesNotAdmitBulkListing(t *testing.T) {
	_, s := newResourceFixture(t)
	createResource(t, s, v3Message)
	createResource(t, s, v3Message)
	ctx, memo := historyMemoContext(s)
	rows, err := s.graph.messagesV3(ctx, 20)
	if err != nil || len(rows) != 2 || len(memo.references.entities) == 0 {
		t.Fatalf("history rows=%d entities=%d err=%v", len(rows), len(memo.references.entities), err)
	}
	if _, ok := memo.references.nodes[bulkListingKey(s)]; ok {
		t.Fatal("bulk message listing was admitted")
	}
}
