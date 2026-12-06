package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	watchlistAllTitle       = "Stash - Watchlist All"
	watchlistAllSlug        = "javbeacon-stash-watchlist-all"
	watchlistAllDescription = "Managed by JAVBeacon metadata plugin. Every Stash Watchlist item from all libraries, newest first. Edits here are overwritten; change the library Watchlists instead."
	// A full comparison runs at least this often even when no source changed,
	// in case a collection change does not move its ETag.
	watchlistAllRecheck = time.Minute
	// Bounds the writes of one cycle, so a first fill of a large Watchlist
	// spreads over a few cycles instead of one long call.
	watchlistAllMutations = 150
)

type watchlistAllEntry struct {
	id  string
	at  time.Time
	pos int
	lib int
}

// Members of one collection in their stored order.
func (s *runtimeServer) watchlistOrderedMembers(ctx context.Context, id string) ([]string, error) {
	type member struct {
		ID  string `json:"media_item_id"`
		Pos int    `json:"position"`
	}
	var all []member
	cursor := ""
	for n := 0; n < 100; n++ {
		path := "/api/v2/admin/collections/" + url.PathEscape(id) + "/items?limit=200"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var data struct {
			Items []member `json:"items"`
			Page  struct {
				More bool   `json:"has_more"`
				Next string `json:"next_cursor"`
			} `json:"page"`
		}
		if _, e := s.siloWatchlistRequest(ctx, http.MethodGet, path, nil, &data, ""); e != nil {
			return nil, e
		}
		all = append(all, data.Items...)
		if !data.Page.More {
			sort.SliceStable(all, func(i, j int) bool { return all[i].Pos < all[j].Pos })
			out := make([]string, 0, len(all))
			for _, m := range all {
				out = append(out, m.ID)
			}
			return out, nil
		}
		if data.Page.Next == "" || data.Page.Next == cursor {
			return nil, fmt.Errorf("Watchlist pagination stalled")
		}
		cursor = data.Page.Next
	}
	return nil, fmt.Errorf("Watchlist pagination limit")
}

func watchlistLibraryLess(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]bool{}
	for _, x := range a {
		seen[x] = true
	}
	for _, x := range b {
		if !seen[x] {
			return false
		}
	}
	return true
}

func (s *runtimeServer) ensureWatchlistAll(ctx context.Context, libs []string) (string, error) {
	if s.wlAllID == "" {
		var list struct {
			Items []watchlistCollection `json:"items"`
		}
		if _, e := s.siloWatchlistRequest(ctx, http.MethodGet, "/api/v2/admin/collections", nil, &list, ""); e != nil {
			return "", e
		}
		for _, c := range list.Items {
			if c.Slug == watchlistAllSlug && c.Title == watchlistAllTitle && strings.HasPrefix(c.Description, "Managed by JAVBeacon metadata plugin.") {
				if s.wlAllID != "" {
					return "", fmt.Errorf("ambiguous all-libraries Watchlist collection")
				}
				s.wlAllID = c.ID
			}
		}
		if s.wlAllID == "" {
			var created struct {
				ID string `json:"id"`
			}
			body := map[string]any{"title": watchlistAllTitle, "slug": watchlistAllSlug, "collection_type": "manual", "library_id": libs[0], "library_ids": libs, "visibility": "visible", "description": watchlistAllDescription}
			if _, e := s.siloWatchlistRequest(ctx, http.MethodPost, "/api/v2/admin/collections", body, &created, ""); e != nil {
				return "", e
			}
			if created.ID == "" {
				return "", fmt.Errorf("created all-libraries Watchlist has no id")
			}
			s.wlAllID = created.ID
		}
	}
	var cur struct {
		LibraryIDs []string `json:"library_ids"`
	}
	tag, e := s.siloWatchlistRequest(ctx, http.MethodGet, "/api/v2/admin/collections/"+url.PathEscape(s.wlAllID), nil, &cur, "")
	if e != nil {
		var he *watchlistHTTPError
		if errors.As(e, &he) && he.status == http.StatusNotFound {
			s.wlAllID = "" // deleted by hand; recreate on the next cycle
		}
		return "", e
	}
	if !sameStringSet(cur.LibraryIDs, libs) {
		if _, e = s.siloWatchlistRequest(ctx, http.MethodPatch, "/api/v2/admin/collections/"+url.PathEscape(s.wlAllID), map[string]any{"library_ids": libs}, nil, tag); e != nil {
			return "", e
		}
	}
	return s.wlAllID, nil
}

// One-way mirror: the union of the per-library Stash Watchlist collections,
// newest first. Source collections are only read.
func (s *runtimeServer) mirrorWatchlistAll(ctx context.Context) error {
	s.watchlistMu.Lock()
	defer s.watchlistMu.Unlock()
	rows := append([]watchlistCollection(nil), s.wlRows...)
	if len(rows) == 0 {
		return nil
	}
	sort.SliceStable(rows, func(i, j int) bool { return watchlistLibraryLess(rows[i].LibraryID, rows[j].LibraryID) })
	var sig strings.Builder
	journals := make([]watchlistJournal, len(rows))
	libs := make([]string, 0, len(rows))
	for i, r := range rows {
		_, j, tag, e := s.watchlistState(ctx, r.ID)
		if e != nil {
			return e
		}
		journals[i] = j
		libs = append(libs, r.LibraryID)
		sig.WriteString(r.ID + "=" + tag + ";")
	}
	if s.wlAllID != "" && sig.String() == s.wlAllSig && time.Since(s.wlAllChecked) < watchlistAllRecheck {
		return nil
	}
	best := map[string]watchlistAllEntry{}
	for i, r := range rows {
		ids, e := s.watchlistOrderedMembers(ctx, r.ID)
		if e != nil {
			return e
		}
		for pos, id := range ids {
			var added time.Time
			if a, ok := journals[i].LastActions[id]; ok && a.Desired {
				added = a.Changed
			}
			cand := watchlistAllEntry{id: id, at: added, pos: pos, lib: i}
			if old, ok := best[id]; !ok || cand.at.After(old.at) || (cand.at.Equal(old.at) && cand.pos < old.pos) {
				best[id] = cand
			}
		}
	}
	desired := make([]watchlistAllEntry, 0, len(best))
	for _, e := range best {
		desired = append(desired, e)
	}
	sort.Slice(desired, func(i, j int) bool {
		a, b := desired[i], desired[j]
		if !a.at.Equal(b.at) {
			return a.at.After(b.at)
		}
		if a.pos != b.pos {
			return a.pos < b.pos
		}
		if a.lib != b.lib {
			return a.lib < b.lib
		}
		return a.id < b.id
	})
	id, e := s.ensureWatchlistAll(ctx, libs)
	if e != nil {
		return e
	}
	path := "/api/v2/admin/collections/" + url.PathEscape(id)
	current, e := s.watchlistOrderedMembers(ctx, id)
	if e != nil {
		return e
	}
	want := map[string]bool{}
	for _, d := range desired {
		want[d.id] = true
	}
	have := map[string]bool{}
	writes := 0
	for _, m := range current {
		if want[m] {
			have[m] = true
			continue
		}
		if _, e = s.siloWatchlistRequest(ctx, http.MethodDelete, path+"/items/"+url.PathEscape(m), nil, nil, ""); e != nil {
			var he *watchlistHTTPError
			if !errors.As(e, &he) || he.status != http.StatusNotFound {
				return e
			}
		}
		writes++
	}
	for _, d := range desired {
		if have[d.id] {
			continue
		}
		if writes >= watchlistAllMutations {
			return nil // continue on the next cycle; the signature stays unrecorded
		}
		_, e = s.siloWatchlistRequest(ctx, http.MethodPut, path+"/items/"+url.PathEscape(d.id), map[string]int{"position": len(have)}, nil, "")
		if e != nil {
			var he *watchlistHTTPError
			if errors.As(e, &he) && (he.status == http.StatusNotFound || he.status == http.StatusConflict || he.status == http.StatusUnprocessableEntity) {
				continue // item is unavailable in these libraries right now
			}
			return e
		}
		have[d.id] = true
		writes++
	}
	target := make([]string, 0, len(have))
	for _, d := range desired {
		if have[d.id] {
			target = append(target, d.id)
		}
	}
	var order struct {
		IDs     []string `json:"ordered_ids"`
		HasMore bool     `json:"has_more"`
	}
	tag, e := s.siloWatchlistRequest(ctx, http.MethodGet, path+"/items/order", nil, &order, "")
	if e != nil {
		return e
	}
	ordered := order.IDs
	if order.HasMore {
		if ordered, e = s.watchlistOrderedMembers(ctx, id); e != nil {
			return e
		}
	}
	if strings.Join(ordered, "\x00") != strings.Join(target, "\x00") {
		if tag == "" {
			return fmt.Errorf("Watchlist item order ETag missing")
		}
		if _, e = s.siloWatchlistRequest(ctx, http.MethodPut, path+"/items/order", map[string]any{"ordered_ids": target}, nil, tag); e != nil {
			return e
		}
	}
	s.wlAllSig, s.wlAllChecked = sig.String(), time.Now()
	return nil
}
