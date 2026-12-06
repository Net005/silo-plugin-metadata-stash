package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	provider "github.com/Net005/silo-plugin-metadata-stash/internal/legacyprovider"
	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const watchlistJournalKey = "stash_watchlist_outbox"

var errUnverifiedStashWatchlist = errors.New("item files do not identify one Stash scene; split unrelated files first")

var errOutsideStashWatchlist = fmt.Errorf("item is outside the selected Stash Watchlist libraries")

var errWatchlistItemUnavailable = errors.New("Watchlist item is currently unavailable in the collection libraries")

type watchlistHTTPError struct {
	method string
	status int
}

func (e *watchlistHTTPError) Error() string {
	return fmt.Sprintf("Silo Watchlist %s HTTP %d", e.method, e.status)
}

type watchlistIntent struct {
	Desired bool      `json:"desired"`
	SceneID string    `json:"scene_id,omitempty"`
	Changed time.Time `json:"changed_at"`
}
type watchlistActionVersion struct {
	Changed time.Time `json:"changed_at"`
	Desired bool      `json:"desired"`
}
type watchlistJournal struct {
	Incoming          map[string]watchlistIntent        `json:"incoming_stash_actions,omitempty"`
	OrderPolicy       int                               `json:"order_policy,omitempty"`
	NativeHeadAddedAt time.Time                         `json:"native_head_added_at,omitempty"`
	NativeBaseline    map[string]bool                   `json:"native_baseline,omitempty"`
	NativeSeeded      bool                              `json:"native_seeded,omitempty"`
	LastActions       map[string]watchlistActionVersion `json:"last_actions,omitempty"`
	Inactive          map[string]watchlistIntent        `json:"inactive_library_actions,omitempty"`
	Version           int                               `json:"version"`
	Baseline          map[string]bool                   `json:"baseline"`
	Pending           map[string]watchlistIntent        `json:"pending"`
}
type watchlistCollection struct {
	ID           string                     `json:"id"`
	Title        string                     `json:"title"`
	Slug         string                     `json:"slug"`
	LibraryID    string                     `json:"library_id"`
	Description  string                     `json:"description"`
	SourceConfig map[string]json.RawMessage `json:"source_config"`
}

// Parked and pending retries must not overwrite a newer local or Stash action.
func (j watchlistJournal) superseded(media string, intent watchlistIntent) bool {
	return j.LastActions[media].Changed.After(intent.Changed) ||
		j.Incoming[media].Changed.After(intent.Changed)
}

func (s *runtimeServer) siloWatchlistRequest(ctx context.Context, method, path string, payload, target any, etag string) (string, error) {
	s.mu.RLock()
	base, key, profile := s.siloBase, s.siloKey, s.recommendationConfig.Profile
	s.mu.RUnlock()
	if base == "" || key == "" {
		return "", fmt.Errorf("Silo connection not configured")
	}
	var body io.Reader
	if payload != nil {
		raw, e := json.Marshal(payload)
		if e != nil {
			return "", e
		}
		body = bytes.NewReader(raw)
	}
	req, e := http.NewRequestWithContext(ctx, method, base+path, body)
	if e != nil {
		return "", e
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("X-Profile-Id", profile)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if etag != "" {
		req.Header.Set("If-Match", etag)
	}
	resp, e := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if e != nil {
		return "", e
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &watchlistHTTPError{method: method, status: resp.StatusCode}
	}
	if target != nil {
		e = json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(target)
	}
	return resp.Header.Get("ETag"), e
}
func (s *runtimeServer) selectedWatchlistCollections(ctx context.Context) ([]watchlistCollection, error) {
	s.mu.RLock()
	selection, prefix, legacy := s.stashFilters, s.stashPrefix, s.legacy
	s.mu.RUnlock()
	if selection == "" || legacy == nil {
		return nil, nil
	}
	filters, e := legacy.Provider().StashSavedFilters(ctx, selection)
	if e != nil {
		return nil, e
	}
	name, id := "", ""
	for _, f := range filters {
		if strings.EqualFold(f.Name, "Watchlist") {
			if id != "" {
				return nil, fmt.Errorf("ambiguous selected Watchlist")
			}
			name, id = prefix+f.Name, f.ID
		}
	}
	if id == "" {
		return nil, nil
	}
	var response struct {
		Items []watchlistCollection `json:"items"`
	}
	_, e = s.siloWatchlistRequest(ctx, "GET", "/api/v2/admin/collections", nil, &response, "")
	if e != nil {
		return nil, e
	}
	out := []watchlistCollection{}
	libs := map[string]bool{}
	for _, r := range response.Items {
		if r.Title == name && r.Slug == "javbeacon-stash-preset-"+url.PathEscape(id)+"-library-"+strings.ToLower(r.LibraryID) && strings.HasPrefix(r.Description, "Managed by JAVBeacon metadata plugin.") {
			if libs[r.LibraryID] {
				return nil, fmt.Errorf("ambiguous Watchlist library")
			}
			libs[r.LibraryID] = true
			out = append(out, r)
		}
	}
	return out, nil
}
func (s *runtimeServer) watchlistMembers(ctx context.Context, id string) (map[string]bool, error) {
	out := map[string]bool{}
	cursor := ""
	for n := 0; n < 100; n++ {
		path := "/api/v2/admin/collections/" + url.PathEscape(id) + "/items?limit=200"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var data struct {
			Items []struct {
				ID string `json:"media_item_id"`
			} `json:"items"`
			Page struct {
				More bool   `json:"has_more"`
				Next string `json:"next_cursor"`
			} `json:"page"`
		}
		if _, e := s.siloWatchlistRequest(ctx, "GET", path, nil, &data, ""); e != nil {
			return nil, e
		}
		for _, x := range data.Items {
			out[x.ID] = true
		}
		if !data.Page.More {
			return out, nil
		}
		if data.Page.Next == "" || data.Page.Next == cursor {
			return nil, fmt.Errorf("Watchlist pagination stalled")
		}
		cursor = data.Page.Next
	}
	return nil, fmt.Errorf("Watchlist pagination limit")
}
func (s *runtimeServer) watchlistState(ctx context.Context, id string) (watchlistCollection, watchlistJournal, string, error) {
	var r watchlistCollection
	tag, e := s.siloWatchlistRequest(ctx, "GET", "/api/v2/admin/collections/"+url.PathEscape(id), nil, &r, "")
	j := watchlistJournal{Baseline: map[string]bool{}, Pending: map[string]watchlistIntent{}}
	if e == nil {
		if raw := r.SourceConfig[watchlistJournalKey]; len(raw) > 0 {
			e = json.Unmarshal(raw, &j)
			if e == nil && j.Version != 1 {
				e = fmt.Errorf("unknown Watchlist journal version")
			}
		}
	}
	if j.LastActions == nil {
		j.LastActions = map[string]watchlistActionVersion{}
	}
	if j.Baseline == nil {
		j.Baseline = map[string]bool{}
	}
	if j.Pending == nil {
		j.Pending = map[string]watchlistIntent{}
	}
	if j.Inactive == nil {
		j.Inactive = map[string]watchlistIntent{}
	}
	return r, j, tag, e
}
func (s *runtimeServer) saveWatchlistState(ctx context.Context, r watchlistCollection, j watchlistJournal, tag string) error {
	if tag == "" {
		return fmt.Errorf("Watchlist ETag missing")
	}
	if r.SourceConfig == nil {
		r.SourceConfig = map[string]json.RawMessage{}
	}
	r.SourceConfig[watchlistJournalKey], _ = json.Marshal(j)
	_, e := s.siloWatchlistRequest(ctx, "PATCH", "/api/v2/admin/collections/"+url.PathEscape(r.ID), map[string]any{"source_config": r.SourceConfig}, nil, tag)
	return e
}
func (s *runtimeServer) applyLocalWatchlist(ctx context.Context, id, media string, desired bool, nativeOrders ...[]string) error {
	members, e := s.watchlistMembers(ctx, id)
	if e != nil {
		return e
	}
	path := "/api/v2/admin/collections/" + url.PathEscape(id)
	if !desired {
		if !members[media] {
			return nil
		}
		_, e = s.siloWatchlistRequest(ctx, "DELETE", path+"/items/"+url.PathEscape(media), nil, nil, "")
		return e
	}
	if !members[media] {
		if _, e = s.siloWatchlistRequest(ctx, "PUT", path+"/items/"+url.PathEscape(media), map[string]int{"position": len(members)}, nil, ""); e != nil {
			var response *watchlistHTTPError
			if errors.As(e, &response) && response.status == http.StatusNotFound {
				// The files endpoint includes missing files. Collection admission
				// excludes them, so a previously verified item may be unavailable.
				return fmt.Errorf("%w: %w", errWatchlistItemUnavailable, e)
			}
			return e
		}
	}
	var order struct {
		IDs     []string `json:"ordered_ids"`
		HasMore bool     `json:"has_more"`
	}
	tag, e := s.siloWatchlistRequest(ctx, "GET", path+"/items/order", nil, &order, "")
	if e != nil {
		return e
	}
	if order.HasMore {
		order.IDs = nil
		cursor := ""
		complete := false
		for page := 0; page < 100; page++ {
			requestPath := path + "/items?limit=200"
			if cursor != "" {
				requestPath += "&cursor=" + url.QueryEscape(cursor)
			}
			var data struct {
				Items []struct {
					ID string `json:"media_item_id"`
				} `json:"items"`
				Page struct {
					More bool   `json:"has_more"`
					Next string `json:"next_cursor"`
				} `json:"page"`
			}
			if _, e = s.siloWatchlistRequest(ctx, "GET", requestPath, nil, &data, ""); e != nil {
				return e
			}
			for _, item := range data.Items {
				order.IDs = append(order.IDs, item.ID)
			}
			if !data.Page.More {
				complete = true
				break
			}
			if data.Page.Next == "" || data.Page.Next == cursor {
				return fmt.Errorf("Watchlist order pagination stalled")
			}
			cursor = data.Page.Next
		}
		if !complete {
			return fmt.Errorf("Watchlist order pagination limit")
		}
	}
	ids := []string{media}
	for _, id := range order.IDs {
		if id != media {
			ids = append(ids, id)
		}
	}
	if len(nativeOrders) > 0 {
		present := map[string]bool{media: true}
		for _, id := range order.IDs {
			present[id] = true
		}
		sorted := []string{}
		seen := map[string]bool{}
		for _, id := range nativeOrders[0] {
			if present[id] && !seen[id] {
				sorted = append(sorted, id)
				seen[id] = true
			}
		}
		for _, id := range ids {
			if !seen[id] {
				sorted = append(sorted, id)
				seen[id] = true
			}
		}
		ids = sorted
	}
	if len(ids) == len(order.IDs) {
		equal := true
		for i := range ids {
			if ids[i] != order.IDs[i] {
				equal = false
				break
			}
		}
		if equal {
			return nil
		}
	}
	if tag == "" {
		return fmt.Errorf("Watchlist item order ETag missing")
	}
	_, e = s.siloWatchlistRequest(ctx, "PUT", path+"/items/order", map[string]any{"ordered_ids": ids}, nil, tag)
	return e
}

func (c *stashClient) watchlistTag(ctx context.Context) (string, error) {
	var data struct {
		Configuration struct {
			Plugins map[string]map[string]any `json:"plugins"`
		} `json:"configuration"`
	}
	if e := c.graphql(ctx, `query{configuration{plugins(include:["stash-silo-companion"])}}`, nil, &data); e != nil {
		return "", e
	}
	v := data.Configuration.Plugins["stash-silo-companion"]["watchlist_tag_id"]
	id := strings.TrimSpace(fmt.Sprint(v))
	if v == nil || id == "" {
		return "", fmt.Errorf("configure the Stash Silo companion Watchlist tag ID")
	}
	return id, nil
}
func (c *stashClient) setWatchlistTag(ctx context.Context, id, tag string, desired bool) error {
	var data struct {
		Scene *scene `json:"findScene"`
	}
	if e := c.graphql(ctx, `query($id:ID!){findScene(id:$id){id tags{id name}}}`, map[string]any{"id": id}, &data); e != nil {
		return e
	}
	if data.Scene == nil {
		return fmt.Errorf("Stash Watchlist scene missing")
	}
	has := false
	for _, t := range data.Scene.Tags {
		if t.ID == tag {
			has = true
		}
	}
	if has == desired {
		return nil
	}
	mode := "REMOVE"
	if desired {
		mode = "ADD"
	}
	var out any
	return c.graphql(ctx, `mutation($input:BulkSceneUpdateInput!){bulkSceneUpdate(input:$input){id}}`, map[string]any{"input": map[string]any{"ids": []string{id}, "tag_ids": map[string]any{"ids": []string{tag}, "mode": mode}}}, &out)
}
func (s *runtimeServer) resolveWatchlistScene(ctx context.Context, media, libraryID string) (string, error) {
	s.mu.RLock()
	base, key := s.siloBase, s.siloKey
	s.mu.RUnlock()
	client := provider.NewSiloClient(base, key)
	paths, e := client.ItemFilePathsForLibrary(ctx, media, libraryID)
	if e != nil {
		return "", e
	}
	if len(paths) == 0 {
		return "", errUnverifiedStashWatchlist
	}
	// A shared ID can include a normal movie with the same title. Every file
	// must belong to one scene before a global native Watchlist action is exported.
	paths, e = client.ItemFilePaths(ctx, media)
	if e != nil {
		return "", e
	}
	id, e := s.stash().sceneIDForExactPaths(ctx, paths)
	if e == nil && id == "" {
		e = errUnverifiedStashWatchlist
	}
	return id, e
}

// Captures local edits durably before attempting Stash. An error blocks inbound
// reconciliation so an unavailable remote cannot erase the local user's choice.
func (s *runtimeServer) backfillWatchlist(ctx context.Context) (int, error) {
	s.watchlistMu.Lock()
	defer s.watchlistMu.Unlock()
	return s.backfillWatchlistLocked(ctx)
}
func (s *runtimeServer) nativeWatchlistMembers(ctx context.Context) (map[string]bool, []string, error) {
	out := map[string]bool{}
	cursor := ""
	ordered := []string{}
	for page := 0; page < 100; page++ {
		path := "/api/v2/watchlist?limit=200"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var data struct {
			Items []struct {
				ID   string `json:"content_id"`
				Type string `json:"type"`
			} `json:"items"`
			Page struct {
				More bool   `json:"has_more"`
				Next string `json:"next_cursor"`
			} `json:"page"`
		}
		if _, err := s.siloWatchlistRequest(ctx, "GET", path, nil, &data, ""); err != nil {
			return nil, nil, err
		}
		for _, item := range data.Items {
			if item.Type == "movie" && item.ID != "" {
				if !out[item.ID] {
					ordered = append(ordered, item.ID)
				}
				out[item.ID] = true
			}
		}
		if !data.Page.More {
			return out, ordered, nil
		}
		if data.Page.Next == "" || data.Page.Next == cursor {
			return nil, nil, fmt.Errorf("native Watchlist pagination stalled")
		}
		cursor = data.Page.Next
	}
	return nil, nil, fmt.Errorf("native Watchlist pagination limit")
}

func (s *runtimeServer) backfillWatchlistLocked(ctx context.Context) (int, error) {
	rows, e := s.selectedWatchlistCollections(ctx)
	if e != nil {
		return 0, e
	}
	s.wlRows = rows
	native, nativeOrder, e := s.nativeWatchlistMembers(ctx)
	if e != nil {
		return 0, e
	}
	head := ""
	if len(nativeOrder) > 0 {
		head = nativeOrder[0]
	}
	var headEntry struct {
		AddedAt time.Time `json:"added_at"`
	}
	if head != "" {
		if _, e = s.siloWatchlistRequest(ctx, "GET", "/api/v2/watchlist/"+url.PathEscape(head), nil, &headEntry, ""); e != nil {
			return 0, e
		}
	}
	s.mu.RLock()
	base, key := s.siloBase, s.siloKey
	s.mu.RUnlock()
	fileClient := provider.NewSiloClient(base, key)
	done := 0
	nativeAdded := map[string]time.Time{head: headEntry.AddedAt}
	tagID := ""
	for _, row := range rows {
		if err := s.drainInboundWatchlist(ctx, row.ID); err != nil {
			return done, err
		}
		r, j, tag, e := s.watchlistState(ctx, row.ID)
		if e != nil {
			return done, e
		}
		members, e := s.watchlistMembers(ctx, row.ID)
		if e != nil {
			return done, e
		}
		if j.Version == 0 {
			j.Version = 1
			j.NativeBaseline = native
			j.NativeSeeded = true
			j.NativeHeadAddedAt = headEntry.AddedAt
			j.Baseline = members
			if e = s.saveWatchlistState(ctx, r, j, tag); e != nil {
				return done, e
			}
			continue
		}
		changed := false
		if !j.NativeSeeded {
			j.NativeBaseline = native
			j.NativeSeeded = true
			changed = true
		} else {
			deltas := map[string]bool{}
			for media := range native {
				if !j.NativeBaseline[media] {
					deltas[media] = true
				}
			}
			for media := range j.NativeBaseline {
				if !native[media] {
					deltas[media] = false
				}
			}
			// Recover a newer add after a previously exported removal, even when
			// another item has since become the newest native entry.
			for media, last := range j.LastActions {
				if last.Desired || last.Changed.IsZero() || !native[media] {
					continue
				}
				added, ok := nativeAdded[media]
				if !ok {
					var entry struct {
						AddedAt time.Time `json:"added_at"`
					}
					if _, e = s.siloWatchlistRequest(ctx, "GET", "/api/v2/watchlist/"+url.PathEscape(media), nil, &entry, ""); e != nil {
						return done, e
					}
					added = entry.AddedAt
					nativeAdded[media] = added
				}
				if added.After(last.Changed) {
					deltas[media] = true
				}
			}
			// A remove/add between polls retains membership but has a new added_at.
			if head != "" && !headEntry.AddedAt.IsZero() {
				last := j.LastActions[head]
				if (!j.NativeHeadAddedAt.IsZero() && headEntry.AddedAt.After(j.NativeHeadAddedAt)) || (!last.Desired && !last.Changed.IsZero() && headEntry.AddedAt.After(last.Changed)) {
					deltas[head] = true
				}
			}
			for media, desired := range deltas {
				scene, identityErr := s.resolveWatchlistScene(ctx, media, row.LibraryID)
				if errors.Is(identityErr, errUnverifiedStashWatchlist) {
					continue
				}
				if identityErr != nil {
					return done, identityErr
				}
				var files struct {
					Items []struct {
						Library string `json:"library_id"`
					} `json:"items"`
				}
				if _, e = s.siloWatchlistRequest(ctx, "GET", "/api/v2/admin/items/"+url.PathEscape(media)+"/files?limit=200", nil, &files, ""); e != nil {
					return done, e
				}
				for _, file := range files.Items {
					if file.Library == row.LibraryID {
						changedAt := time.Now()
						if desired {
							added, ok := nativeAdded[media]
							if !ok {
								var entry struct {
									AddedAt time.Time `json:"added_at"`
								}
								if _, e = s.siloWatchlistRequest(ctx, "GET", "/api/v2/watchlist/"+url.PathEscape(media), nil, &entry, ""); e != nil {
									return done, e
								}
								added = entry.AddedAt
								nativeAdded[media] = added
							}
							if !added.IsZero() {
								changedAt = added
							}
						}
						intent := watchlistIntent{Desired: desired, SceneID: scene, Changed: changedAt}
						j.Pending[media] = intent
						j.LastActions[media] = watchlistActionVersion{intent.Changed, desired}
						if desired {
							j.Baseline[media] = true
						} else {
							delete(j.Baseline, media)
						}
						break
					}
				}
			}
			if len(deltas) > 0 {
				j.NativeBaseline = native
				changed = true
			}
		}
		if headEntry.AddedAt.After(j.NativeHeadAddedAt) {
			j.NativeHeadAddedAt = headEntry.AddedAt
			changed = true
		}
		for id := range members {
			if !j.Baseline[id] && j.Pending[id].Changed.IsZero() {
				j.Pending[id] = watchlistIntent{Desired: true, Changed: time.Now()}
				j.LastActions[id] = watchlistActionVersion{j.Pending[id].Changed, true}
				changed = true
			}
		}
		for id := range j.Baseline {
			if !members[id] && j.Pending[id].Changed.IsZero() {
				j.Pending[id] = watchlistIntent{Desired: false, Changed: time.Now()}
				j.LastActions[id] = watchlistActionVersion{j.Pending[id].Changed, false}
				changed = true
			}
		}
		if changed {
			j.Baseline = members
			if e = s.saveWatchlistState(ctx, r, j, tag); e != nil {
				return done, e
			}
		}
		// File scans can move a shared item out of a library while an intent is
		// queued. Retain it durably without blocking every other library. Resume
		// it if a file returns, unless a newer local action superseded it.
		for media, intent := range j.Inactive {
			if j.superseded(media, intent) || j.Pending[media].Changed.After(intent.Changed) {
				delete(j.Inactive, media)
				if e = s.saveWatchlistState(ctx, r, j, tag); e != nil {
					return done, e
				}
				r, j, tag, e = s.watchlistState(ctx, row.ID)
				if e != nil {
					return done, e
				}
				continue
			}
			paths, err := fileClient.ItemFilePathsForLibrary(ctx, media, row.LibraryID)
			if err != nil {
				return done, err
			}
			if len(paths) == 0 {
				continue
			}
			if current, ok := j.Pending[media]; !ok || current.Changed.Before(intent.Changed) {
				j.Pending[media] = intent
			}
			delete(j.Inactive, media)
			if e = s.saveWatchlistState(ctx, r, j, tag); e != nil {
				return done, e
			}
			r, j, tag, e = s.watchlistState(ctx, row.ID)
			if e != nil {
				return done, e
			}
		}
		for media, intent := range j.Pending {
			if j.superseded(media, intent) {
				delete(j.Pending, media)
				if e = s.saveWatchlistState(ctx, r, j, tag); e != nil {
					return done, e
				}
				r, j, tag, e = s.watchlistState(ctx, row.ID)
				if e != nil {
					return done, e
				}
				continue
			}
			paths, err := fileClient.ItemFilePathsForLibrary(ctx, media, row.LibraryID)
			if err != nil {
				return done, err
			}
			if len(paths) == 0 {
				j.Inactive[media] = intent
				delete(j.Pending, media)
				if e = s.saveWatchlistState(ctx, r, j, tag); e != nil {
					return done, e
				}
				r, j, tag, e = s.watchlistState(ctx, row.ID)
				if e != nil {
					return done, e
				}
				continue
			}
			intent.SceneID, e = s.resolveWatchlistScene(ctx, media, row.LibraryID)
			if errors.Is(e, errUnverifiedStashWatchlist) {
				j.Inactive[media] = intent
				delete(j.Pending, media)
				if e = s.saveWatchlistState(ctx, r, j, tag); e != nil {
					return done, e
				}
				r, j, tag, e = s.watchlistState(ctx, row.ID)
				if e != nil {
					return done, e
				}
				continue
			}
			if e != nil {
				return done, e
			}
			delete(j.Inactive, media)
			if e = s.applyLocalWatchlist(ctx, row.ID, media, intent.Desired, nativeOrder); e != nil {
				if errors.Is(e, errWatchlistItemUnavailable) {
					j.Inactive[media] = intent
					delete(j.Pending, media)
					if e = s.saveWatchlistState(ctx, r, j, tag); e != nil {
						return done, e
					}
					r, j, tag, e = s.watchlistState(ctx, row.ID)
					if e != nil {
						return done, e
					}
					continue
				}
				return done, e
			}
			if tagID == "" {
				tagID, e = s.stash().watchlistTag(ctx)
				if e != nil {
					return done, e
				}
			}
			if e = s.stash().setWatchlistTag(ctx, intent.SceneID, tagID, intent.Desired); e != nil {
				return done, e
			}
			if s.legacy != nil {
				s.legacy.Provider().InvalidateStashSavedFilters()
			}
			// Re-read the CAS validator after membership/companion hook writes.
			r, j, tag, e = s.watchlistState(ctx, row.ID)
			if e != nil {
				return done, e
			}
			delete(j.Pending, media)
			// Acknowledge only this intent, preserving concurrent local edits.
			if intent.Desired {
				j.Baseline[media] = true
			} else {
				delete(j.Baseline, media)
			}
			if e = s.saveWatchlistState(ctx, r, j, tag); e != nil {
				return done, e
			}
			done++
		}
		if j.OrderPolicy < 1 {
			for _, media := range nativeOrder {
				if members[media] {
					if e = s.applyLocalWatchlist(ctx, row.ID, media, true, nativeOrder); e != nil {
						return done, e
					}
					break
				}
			}
			r, j, tag, e = s.watchlistState(ctx, row.ID)
			if e != nil {
				return done, e
			}
			j.OrderPolicy = 1
			if e = s.saveWatchlistState(ctx, r, j, tag); e != nil {
				return done, e
			}
		}
	}
	return done, nil
}
func (s *runtimeServer) applyWatchlistEvent(ctx context.Context, event *pluginv1.WatchSyncEvent) error {
	s.watchlistMu.Lock()
	defer s.watchlistMu.Unlock()
	media := event.GetMedia().GetMediaItemId()
	if media == "" {
		return fmt.Errorf("Watchlist event has no Silo item")
	}
	rows, e := s.selectedWatchlistCollections(ctx)
	if e != nil {
		return e
	}
	if len(rows) == 0 {
		return fmt.Errorf("select the Stash Watchlist saved filter first")
	}
	var files struct {
		Items []struct {
			Library string `json:"library_id"`
		} `json:"items"`
	}
	_, e = s.siloWatchlistRequest(ctx, "GET", "/api/v2/admin/items/"+url.PathEscape(media)+"/files?limit=200", nil, &files, "")
	if e != nil {
		return e
	}
	libs := map[string]bool{}
	for _, f := range files.Items {
		libs[f.Library] = true
	}
	matched := 0
	desired := event.GetOperation() == pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_ADD_TO_WATCHLIST
	for _, row := range rows {
		if !libs[row.LibraryID] {
			continue
		}
		scene, identityErr := s.resolveWatchlistScene(ctx, media, row.LibraryID)
		if errors.Is(identityErr, errUnverifiedStashWatchlist) {
			continue
		}
		if identityErr != nil {
			return identityErr
		}
		r, j, tag, e := s.watchlistState(ctx, row.ID)
		if e != nil {
			return e
		}
		if j.Version == 0 {
			j.Version = 1
			j.Baseline, e = s.watchlistMembers(ctx, row.ID)
			if e != nil {
				return e
			}
		}
		intent := watchlistIntent{Desired: desired, SceneID: scene, Changed: eventTime(event)}
		if old, ok := j.LastActions[media]; ok && (old.Changed.After(intent.Changed) || (old.Changed.Equal(intent.Changed) && old.Desired == desired && len(j.Pending) == 0)) {
			matched++
			continue
		}
		j.LastActions[media] = watchlistActionVersion{intent.Changed, desired}
		if old, ok := j.Pending[media]; ok && old.Changed.After(intent.Changed) {
			continue
		}
		j.Pending[media] = intent
		j.Baseline[media] = desired
		if !desired {
			delete(j.Baseline, media)
		}
		if e = s.saveWatchlistState(ctx, r, j, tag); e != nil {
			return e
		}
		_, nativeOrder, orderErr := s.nativeWatchlistMembers(ctx)
		if orderErr != nil {
			return orderErr
		}
		if e = s.applyLocalWatchlist(ctx, row.ID, media, desired, nativeOrder); e != nil {
			return e
		}
		matched++
	}
	if matched == 0 {
		return errOutsideStashWatchlist
	}
	_, e = s.backfillWatchlistLocked(ctx)
	return e
}

// The mirror is independent of Watchlist export health: its failures never
// stop native changes from reaching Stash.
func (s *runtimeServer) mirrorWatchlistAllCycle() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	e := s.mirrorWatchlistAll(ctx)
	msg := ""
	if e != nil {
		msg = e.Error()
	}
	if msg == s.wlAllErr {
		return nil // already reported
	}
	s.wlAllErr = msg
	return e
}

func (s *runtimeServer) pollWatchlistExports() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		_, e := s.backfillWatchlist(ctx)
		cancel()
		if me := s.mirrorWatchlistAllCycle(); me != nil && s.task != nil {
			s.task.log.Warn("All-libraries Watchlist mirror retry pending", "error", me)
		}
		escalate := s.wlHealth.record(e, time.Now())
		if e != nil && s.task != nil {
			if escalate {
				s.task.log.Error("Watchlist export is stuck; native Watchlist changes are not reaching Stash", "error", e)
			} else {
				s.task.log.Warn("Watchlist export retry pending", "error", e)
			}
		}
		<-ticker.C
	}
}
