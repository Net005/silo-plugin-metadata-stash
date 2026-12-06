package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Silo's matcher can reject the one correct Stash candidate for a file (score
// below the floor, often because the release filename carries a studio and
// date prefix) and leave the file queued without an item. This recognizes only
// that single-source rejection; scores at or above the floor belong to the
// sidecar repair.
func orphanStuckExactFailure(row *orphanQueueRow) bool {
	d := row.Detail.Decision
	if row.State != "pending" || row.ParkedAt != nil || row.Kind != "candidate_rejected" || d.Outcome != "candidate_rejected" || d.Count == nil || *d.Count != 1 || len(d.Candidates) != 1 || d.Threshold != 55 {
		return false
	}
	c := d.Candidates[0]
	if c.Score >= d.Threshold || c.IDs["stash"] == "" || len(c.Sources) != 1 || c.Sources[0] != "stash" {
		return false
	}
	for key := range c.IDs {
		if key != "stash" && key != "javbeacon" {
			return false
		}
	}
	return true
}

type stuckItemList struct {
	Items []struct {
		ID      string   `json:"content_id"`
		Title   string   `json:"title"`
		Year    int      `json:"year"`
		Type    string   `json:"type"`
		Library []string `json:"library_ids"`
	} `json:"items"`
	Page *orphanPage `json:"page"`
}

// Applies the verified Stash identity to the file-less item for the same
// release, so Silo's matcher can link the queued file. Nothing is written to
// disk; an ambiguous or unverifiable case is left to the user.
func (s *scheduledTaskServer) repairStuckExactMatches(ctx context.Context, base, key string, stash *stashClient, queues map[string][]orphanQueueRow, markers map[string]orphanMarker, save func() error) (applied, retried int, err error) {
	for libID, rows := range queues {
		retriedLibrary := false
		for i := range rows {
			row := &rows[i]
			if applied >= 5 || !orphanStuckExactFailure(row) {
				continue
			}
			sum := sha256.Sum256([]byte("stuck\x00" + libID + "\x00" + row.ID + "\x00" + row.Path))
			markerKey := fmt.Sprintf("%x", sum)
			marker := markers[markerKey]
			if marker.Attempts >= 3 || marker.Next.After(time.Now()) {
				continue
			}
			candidate := strings.TrimPrefix(row.Detail.Decision.Candidates[0].IDs["stash"], "stash:")
			var lookup struct {
				Scenes struct {
					Count *int    `json:"count"`
					Items []scene `json:"scenes"`
				} `json:"findScenes"`
			}
			if err = stash.graphql(ctx, `query($path:StringCriterionInput!){findScenes(scene_filter:{path:$path},filter:{per_page:200}){count scenes{id files{path}}}}`, map[string]any{"path": map[string]any{"value": row.Path, "modifier": "EQUALS"}}, &lookup); err != nil {
				return applied, retried, err
			}
			if lookup.Scenes.Count == nil || *lookup.Scenes.Count != len(lookup.Scenes.Items) || len(lookup.Scenes.Items) != 1 || lookup.Scenes.Items[0].ID != candidate || !orphanExactPath(&lookup.Scenes.Items[0], row.Path) {
				continue
			}
			var fresh struct {
				Scene *scene `json:"findScene"`
			}
			if err = stash.graphql(ctx, `query($id:ID!){findScene(id:$id){id title code date files{path}}}`, map[string]any{"id": candidate}, &fresh); err != nil {
				return applied, retried, err
			}
			sc := fresh.Scene
			if sc == nil || sc.ID != candidate || !orphanExactPath(sc, row.Path) || strings.TrimSpace(sc.Title) == "" {
				continue
			}
			date, perr := time.Parse("2006-01-02", sc.Date)
			if perr != nil {
				continue
			}
			var list stuckItemList
			if err = siloRequest(ctx, base, key, http.MethodGet, "/api/v2/admin/metadata/items?type=movie&limit=200&library_id="+url.QueryEscape(libID)+"&q="+url.QueryEscape(sc.Title), nil, &list); err != nil {
				return applied, retried, err
			}
			if list.Page == nil || list.Page.More == nil || *list.Page.More {
				continue
			}
			itemID, matches := "", 0
			for _, it := range list.Items {
				if strings.EqualFold(strings.TrimSpace(it.Title), strings.TrimSpace(sc.Title)) && it.Year == date.Year() {
					itemID = it.ID
					matches++
				}
			}
			if matches != 1 || itemID == "" {
				continue
			}
			var files struct {
				Items []any       `json:"items"`
				Page  *orphanPage `json:"page"`
			}
			if err = siloRequest(ctx, base, key, http.MethodGet, "/api/v2/admin/items/"+url.PathEscape(itemID)+"/files", nil, &files); err != nil {
				return applied, retried, err
			}
			if files.Items == nil || len(files.Items) != 0 || files.Page == nil || files.Page.More == nil || *files.Page.More {
				continue
			}
			marker.Attempts++
			marker.Next = time.Now().Add(6 * time.Hour)
			markers[markerKey] = marker
			if err = save(); err != nil {
				return applied, retried, err
			}
			var response struct {
				Updated bool `json:"updated"`
			}
			if err = siloRequest(ctx, base, key, http.MethodPost, "/api/v2/admin/items/"+url.PathEscape(itemID)+"/match/apply", map[string]any{"library_id": libID, "provider_ids": map[string]string{"stash": "stash:" + candidate}}, &response); err != nil || !response.Updated {
				continue
			}
			applied++
			if !retriedLibrary {
				var queued struct {
					Status string `json:"status"`
				}
				if e := siloRequest(ctx, base, key, http.MethodPost, "/api/v2/libraries/"+url.PathEscape(libID)+"/metadata-match-queue/retry", map[string]any{}, &queued); e == nil && queued.Status == "queued" {
					retriedLibrary = true
					retried++
				}
			}
		}
	}
	return applied, retried, nil
}
