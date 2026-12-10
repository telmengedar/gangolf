package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestHistoryScaleDiagnostic(t *testing.T) {
	if os.Getenv("GANGOLF_HISTORY_SCALE_TEST") != "1" {
		t.Skip("explicit local history scale check")
	}
	var f *resourceFixture
	var s *server
	var id int64
	if os.Getenv("GANGOLF_HISTORY_SCALE_SCHEMA") == "1" {
		f, s = newResourceFixture(t)
		id = mustResourceID(createResource(t, s, v3Message).ID)
	} else {
		f, s, _ = outboundFixture(t)
		cfg, err := s.graph.loadConfig(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		incoming := twitchEvent{BroadcasterUserID: "101", BroadcasterUserLogin: "room", ChatterUserID: "700", ChatterUserLogin: "speaker", ChatterUserName: "Speaker", MessageID: "scale-0", publishedAt: s.now()}
		incoming.Message.Text = "incoming"
		id, err = s.ingestTwitch(context.Background(), cfg.twitch[0], incoming)
		if err != nil {
			t.Fatal(err)
		}
	}
	f.mu.Lock()
	base := f.nodes[id]
	var links []relation
	for _, e := range f.edges {
		if e.Source == base.ID {
			links = append(links, e)
		}
	}
	for i := int64(1); i < 3308; i++ {
		n := base
		n.ID = base.ID + i
		var content messageContent
		json.Unmarshal([]byte(*base.Content), &content)
		if content.Source != nil {
			content.Source.MessageID = "scale-" + strconv.FormatInt(i, 10)
			n.Name = twitchMessageName(content.Channel, content.Source.MessageID)
		}
		data, _ := json.Marshal(content)
		n.Content = new(string(data))
		f.nodes[n.ID] = n
		for _, e := range links {
			e.Source = n.ID
			f.edges = append(f.edges, e)
		}
	}
	f.mu.Unlock()
	var observed *graphReadMemo
	original := s.graph.http
	s.graph.http = &http.Client{Transport: videoTestTransport{base: original.Transport, before: func(r *http.Request) error {
		if memo, _ := r.Context().Value(graphReadMemoKey).(*graphReadMemo); memo != nil {
			observed = memo
		}
		return nil
	}}}
	start := time.Now()
	w := (<-historyRequest(s, context.Background(), "key.secret", "?count=500")).Code
	t.Logf("status=%d elapsed=%v", w, time.Since(start))
	if observed != nil && observed.references != nil {
		t.Logf("validated_operations=%d retained_variable_budget=%d query_results=%d entities=%d profiles=%d", observed.references.entries, observed.references.bytes, len(observed.references.nodes), len(observed.references.entities), len(observed.references.profiles))
	}
	if w != 200 {
		t.Fatal("scaled history unavailable")
	}
}
