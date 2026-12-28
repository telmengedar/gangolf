package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestConfigurationLoadSendsEachQueryOnce(t *testing.T) {
	f, s := newResourceFixture(t)
	provisionTwitch(t, f, 30, "7", "101")
	provisionTwitch(t, f, 40, "7", "102")
	meter := meterGraphReads(s)
	cfg, err := s.graph.loadConfig(context.Background())
	if err != nil || len(cfg.twitch) != 2 || meter.reads == 0 {
		t.Fatalf("error=%v reads=%d", err, meter.reads)
	}
	for query, count := range meter.requests {
		if count != 1 {
			t.Errorf("sent %d times: %s", count, query)
		}
	}
}

func TestConfigurationLoadNeverReusesAnEarlierLoad(t *testing.T) {
	for _, caller := range []string{"plain", "with-memo"} {
		t.Run(caller, func(t *testing.T) {
			f, s := newResourceFixture(t)
			memo := &graphReadMemo{graph: s.graph, responses: make(map[string][]byte)}
			ctx := context.Background()
			if caller == "with-memo" {
				ctx = context.WithValue(ctx, graphReadMemoKey, memo)
			}
			cfg, err := s.graph.loadConfig(ctx)
			if err != nil || !cfg.APIKeys["key"].Enabled {
				t.Fatalf("first load: %v", err)
			}
			f.legacy.mu.Lock()
			key := f.legacy.cfg.APIKeys["key"]
			key.Enabled = false
			f.legacy.cfg.APIKeys["key"] = key
			f.legacy.mu.Unlock()
			cfg, err = s.graph.loadConfig(ctx)
			if err != nil || cfg.APIKeys["key"].Enabled {
				t.Fatalf("second load kept the revoked key: %v", err)
			}
			if len(memo.responses) != 0 || memo.references != nil {
				t.Fatal("load wrote into the caller's memo")
			}
		})
	}
}

func TestRevokedKeyReceivesNoFurtherFrame(t *testing.T) {
	for _, change := range []string{"key", "user", "channel"} {
		t.Run(change, func(t *testing.T) {
			_, f, s, _, channel := automaticVideoFixture(t)
			token := issueAppTestToken(t, s, "7", `{"scope":"channel-read","channelIds":["`+channel+`"]}`)
			stream := openEventTestStream(t, eventTestHost(t, s), token, "types=message.created")
			defer s.eventHub().shutdown()
			s.publishEvent("message.created", "Local", "owned", &channel, map[string]string{"control": "before"})
			if _, payload := eventTestEnvelope(t, nextEventTestFrame(t, stream, time.Second)); string(payload["control"]) != `"before"` {
				t.Fatal("line before the change not delivered")
			}
			f.mu.Lock()
			f.legacy.mu.Lock()
			switch change {
			case "key":
				id, _, _ := strings.Cut(token, ".")
				key, ok := f.legacy.cfg.APIKeys[id]
				if !ok {
					t.Error("issued key not stored")
				}
				key.Enabled = false
				f.legacy.cfg.APIKeys[id] = key
			case "user":
				user := f.legacy.cfg.Users["7"]
				user.Enabled = false
				f.legacy.cfg.Users["7"] = user
			case "channel":
				n := f.nodes[mustResourceID(channel)]
				n.Content = new(strings.Replace(*n.Content, `"enabled":true`, `"enabled":false`, 1))
				f.nodes[n.ID] = n
			}
			f.legacy.mu.Unlock()
			f.mu.Unlock()
			s.publishEvent("message.created", "Local", "owned", &channel, map[string]string{"control": "after"})
			select {
			case _, ok := <-stream.frames:
				if ok {
					t.Fatal("frame delivered after the change")
				}
			case <-time.After(time.Second):
				t.Fatal("stream did not end")
			}
		})
	}
}
