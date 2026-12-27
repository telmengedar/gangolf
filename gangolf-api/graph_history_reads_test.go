package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func addStoredMessageLinks(f *resourceFixture, user int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id := int64(10000); id < 12000; id++ {
		f.edges = append(f.edges,
			relation{Source: id, Target: 31, Type: "Unidirectional", Context: "in-channel"},
			relation{Source: id, Target: user, Type: "Unidirectional", Context: "authored-by"})
		for _, group := range []int64{11, 13, 14} {
			f.edges = append(f.edges, relation{Source: id, Target: group, Type: "None"})
		}
	}
}

func TestFrameAuthorizationReadsDoNotGrowWithStoredMessages(t *testing.T) {
	f, s, _, _ := inboundFixture(t)
	r := httptest.NewRequest("GET", "/api/v3/events?types=message.created", nil)
	r.Header.Set("Authorization", "Bearer key.secret")
	filter := eventFilter{types: map[string]bool{"message.created": true}}
	source := &eventEnvelope{Type: "message.created", Service: "Twitch", Channel: "101", ChannelID: new("31")}
	meter := meterGraphReads(s)
	authorize := func() (int, int) {
		meter.take()
		if _, allowed, status, code := s.freshEventAuthorization(context.Background(), r, false, filter, source); !allowed || status != 0 {
			t.Fatalf("frame refused: status=%d code=%s", status, code)
		}
		return meter.take()
	}
	reads, size := authorize()
	addStoredMessageLinks(f, 50)
	grownReads, grownSize := authorize()
	if reads == 0 || grownReads != reads || grownSize != size {
		t.Fatalf("reads=%d bytes=%d with stored messages reads=%d bytes=%d", reads, size, grownReads, grownSize)
	}
}

func TestIngestReadsDoNotGrowWithTheAuthorsMessages(t *testing.T) {
	f, s, p, event := inboundFixture(t)
	first, err := s.ingestTwitch(context.Background(), p, event)
	if err != nil {
		t.Fatal(err)
	}
	m, err := decodeMessage(f.nodes[first])
	if err != nil {
		t.Fatal(err)
	}
	meter := meterGraphReads(s)
	ingest := func(id string) (int, int) {
		meter.take()
		event.MessageID = id
		if _, err := s.ingestTwitch(context.Background(), p, event); err != nil {
			t.Fatal(err)
		}
		return meter.take()
	}
	reads, size := ingest("chat-2")
	addStoredMessageLinks(f, mustResourceID(m.UserID))
	grownReads, grownSize := ingest("chat-3")
	if reads == 0 || grownReads != reads || grownSize != size {
		t.Fatalf("reads=%d bytes=%d with stored messages reads=%d bytes=%d", reads, size, grownReads, grownSize)
	}
}

func TestChannelOrUserOutsideItsGroupIsRejected(t *testing.T) {
	for _, kind := range []string{"user", "channel"} {
		t.Run(kind, func(t *testing.T) {
			f, s, v, group := identityQueryFixture(t, kind)
			n := seedQueryIdentity(f, kind, v, true, true)
			if read, err := s.graph.readEntity(context.Background(), n.ID, kind, 20); err != nil || read.ID != n.ID {
				t.Fatalf("member rejected: %v", err)
			}
			f.edges[0].Target = 15
			if _, err := s.graph.readEntity(context.Background(), n.ID, kind, 20); err != errCorrupt {
				t.Fatalf("read outside the group: %v", err)
			}
			for _, name := range []string{"", n.Name} {
				rows, err := s.graph.queryResourceNodes(context.Background(), kind, name, 20, group)
				if err != nil || len(rows) != 0 {
					t.Fatalf("query outside the group rows=%d err=%v", len(rows), err)
				}
			}
		})
	}
	for _, group := range []int64{11, 13, 14} {
		for _, change := range []string{"missing", "kind", "context"} {
			t.Run(fmt.Sprintf("group-%d-%s", group, change), func(t *testing.T) {
				f, s := newResourceFixture(t)
				if _, err := s.graph.loadConfig(context.Background()); err != nil {
					t.Fatal(err)
				}
				for i, e := range f.containerEdges {
					if e.Target != group {
						continue
					}
					switch change {
					case "missing":
						f.containerEdges[i].Source = 99
					case "kind":
						f.containerEdges[i].Type = "Unidirectional"
					case "context":
						f.containerEdges[i].Context = "membership"
					}
				}
				if cfg, err := s.graph.loadConfig(context.Background()); err != errCorrupt || cfg != nil {
					t.Fatalf("group not linked to the project accepted: %v", err)
				}
			})
		}
	}
}

func TestStrayLinkOnChannelUserOrGroupChangesNoAccessResult(t *testing.T) {
	for _, target := range []string{"channel", "user", "Users", "Channels", "Messages"} {
		t.Run(target, func(t *testing.T) {
			f, s := newResourceFixture(t)
			alice, bob := createAppTestUser(t, s, "Alice"), createAppTestUser(t, s, "Bob")
			a, b := issueAppTestToken(t, s, alice, `{}`), issueAppTestToken(t, s, bob, `{}`)
			aliceChannel, bobChannel := createAppTestChannel(t, s, a, "alice"), createAppTestChannel(t, s, b, "bob")
			read := issueAppTestToken(t, s, alice, `{"scope":"channel-read","channelIds":["`+aliceChannel+`"]}`)
			post := func(token, channel string, want int) messageResource {
				t.Helper()
				w := appRequest(t, s, "POST", "/api/v3/messages", token, eventLocalMessage(channel, "text"))
				status(t, w, want)
				var m messageResource
				json.Unmarshal(w.Body.Bytes(), &m)
				return m
			}
			aliceMessage, bobMessage := post(a, "alice", 201), post(b, "bob", 201)
			check := func() {
				t.Helper()
				for _, probe := range []struct {
					token      string
					alice, bob int
				}{{"key.secret", 200, 200}, {a, 200, 404}, {read, 200, 404}, {b, 404, 200}} {
					status(t, appRequest(t, s, "GET", "/api/v3/messages/"+aliceMessage.ID, probe.token, ""), probe.alice)
					status(t, appRequest(t, s, "GET", "/api/v3/messages/"+bobMessage.ID, probe.token, ""), probe.bob)
				}
				post(a, "alice", 201)
				post(b, "alice", 403)
				post(read, "alice", 403)
			}
			check()
			id := map[string]int64{"channel": mustResourceID(aliceChannel), "user": mustResourceID(aliceMessage.UserID), "Users": 13, "Channels": 14, "Messages": 11}[target]
			f.mu.Lock()
			f.edges = append(f.edges,
				relation{Source: mustResourceID(bobChannel), Target: id, Type: "None"},
				relation{Source: mustResourceID(bobMessage.UserID), Target: id, Type: "Bidirectional", Context: "owner"},
				relation{Source: 999, Target: id, Type: "Unidirectional", Context: "configured-for"},
				relation{Source: 999, Target: id, Type: "None"},
				relation{Source: 999, Target: id, Type: "None"})
			f.mu.Unlock()
			check()
		})
	}
}

func TestUnfinishedIdentityWithLinksIsNotAdopted(t *testing.T) {
	for _, kind := range []string{"user", "channel"} {
		for _, state := range []string{"unlinked", "linked", "absent", "other-node", "unavailable"} {
			t.Run(kind+"/"+state, func(t *testing.T) {
				f, s, v, _ := identityQueryFixture(t, kind)
				n := seedQueryIdentity(f, kind, v, false, false)
				if state == "linked" {
					f.edges = append(f.edges, relation{Source: 999, Target: n.ID, Type: "Unidirectional", Context: "authored-by"})
				}
				linkReads := 0
				observeIdentityWire(s, nil, func(r *http.Request, response *http.Response) {
					q := r.URL.Query()
					if r.Method != http.MethodGet || q.Get("id") != strconv.FormatInt(n.ID, 10) || !strings.Contains(q.Get("fields"), "linkDetails") {
						return
					}
					linkReads++
					if state == "unavailable" {
						response.StatusCode = 503
						return
					}
					rewriteIdentityPage(t, response, func(page map[string]json.RawMessage) {
						var rows []map[string]json.RawMessage
						if err := json.Unmarshal(page["result"], &rows); err != nil || len(rows) != 1 {
							t.Fatalf("rows=%v err=%v", rows, err)
						}
						switch state {
						case "absent":
							delete(rows[0], "linkDetails")
						case "other-node":
							rows[0]["id"] = json.RawMessage("91")
						}
						page["result"], _ = json.Marshal(rows)
					})
				})
				id, err := s.graph.resolveIdentity(context.Background(), kind, v, 20)
				if linkReads != 1 {
					t.Fatalf("link reads=%d", linkReads)
				}
				if state == "unlinked" {
					if err != nil || id != n.ID {
						t.Fatalf("unlinked candidate not adopted: id=%d err=%v", id, err)
					}
					return
				}
				if err == nil || id != 0 || f.writes != 0 {
					t.Fatalf("candidate adopted: id=%d err=%v writes=%d", id, err, f.writes)
				}
			})
		}
	}
}
