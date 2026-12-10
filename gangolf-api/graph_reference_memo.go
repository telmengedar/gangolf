package main

import (
	"context"
	"net/url"
	"strconv"
)

type graphReferenceMemo struct {
	nodes    map[string][]node
	entities map[string]node
	profiles map[string]twitchProfile
	entries  int
	bytes    int
}

func (g *graph) referenceMemo(ctx context.Context) *graphReferenceMemo {
	memo, _ := ctx.Value(graphReadMemoKey).(*graphReadMemo)
	if memo == nil || memo.graph != g {
		return nil
	}
	if memo.references == nil {
		memo.references = &graphReferenceMemo{nodes: make(map[string][]node), entities: make(map[string]node), profiles: make(map[string]twitchProfile)}
	}
	return memo.references
}

func (g *graph) referenceKey(operation, kind, name string, owner, group, id int64) string {
	return url.Values{"operation": {operation}, "root": {strconv.FormatInt(g.root, 10)}, "owner": {strconv.FormatInt(owner, 10)}, "kind": {kind}, "name": {name}, "group": {strconv.FormatInt(group, 10)}, "id": {strconv.FormatInt(id, 10)}}.Encode()
}

func referenceNodeBytes(n node) int {
	size := 256 + len(n.Name) + len(n.Type) + len(n.Access) + len(n.ContentType)
	if n.Content != nil {
		size += len(*n.Content) + 16
	}
	for _, e := range n.Links {
		size += 128 + len(e.Type) + len(e.Context)
	}
	return size
}

func (m *graphReferenceMemo) admit(key string, size int) bool {
	if m.entries >= graphReadMemoEntries || len(key)+size > graphReadMemoBytes-m.bytes {
		return false
	}
	m.entries++
	m.bytes += len(key) + size
	return true
}

func (g *graph) validatedTwitchProfile(ctx context.Context, id, owner int64) (twitchProfile, error) {
	if err := ctx.Err(); err != nil {
		return twitchProfile{}, err
	}
	group := g.configurationGroup()
	key := g.referenceKey("profile", twitchConfigType, "", owner, group, id)
	memo := g.referenceMemo(ctx)
	if memo != nil {
		if p, ok := memo.profiles[key]; ok {
			return p, nil
		}
	}
	rows, err := g.queryResourceItem(ctx, twitchConfigType, "", owner, group, id)
	if err != nil {
		return twitchProfile{}, err
	}
	if len(rows) != 1 {
		return twitchProfile{}, errCorrupt
	}
	p, err := g.validateTwitchProfile(ctx, rows[0], owner)
	if err != nil {
		return p, err
	}
	if err := ctx.Err(); err != nil {
		return twitchProfile{}, err
	}
	size := 256 + len(p.AuthConfigID) + len(p.TenantUserID) + len(p.ChannelID) + len(p.BroadcasterUserID) + len(p.Transport) + len(p.ChannelLogin) + len(p.BotUserID) + len(p.ClientID) + len(p.CredentialRef) + len(p.name)
	if memo != nil && memo.admit(key, size) {
		memo.profiles[key] = p
	}
	return p, nil
}
