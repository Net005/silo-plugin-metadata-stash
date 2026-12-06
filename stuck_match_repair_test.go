package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/go-hclog"
)

type stuckFixture struct {
	task         *scheduledTaskServer
	video        string
	applied      []map[string]any
	retries      int
	itemFiles    []any
	items        []any
	score        int
	candidateID  string
	sceneID      string
	extraSources []string
	writes       []string
}

func newStuckFixture(t *testing.T) *stuckFixture {
	t.Helper()
	f := &stuckFixture{score: 17, candidateID: "stash:42", sceneID: "42"}
	root := t.TempDir()
	f.video = filepath.Join(root, "Studio - 2026-11-20 - Example Title [WEBDL-480p].mp4")
	if err := os.WriteFile(f.video, []byte("synthetic video bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.items = []any{map[string]any{"content_id": "local-ghost", "title": "Example Title", "year": 2026, "type": "movie", "library_ids": []string{"7"}}}
	f.itemFiles = []any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		done := map[string]any{"has_more": false}
		var body any
		switch {
		case r.URL.Path == "/api/v2/libraries":
			body = map[string]any{"items": []any{map[string]any{"id": "7", "type": "movies", "enabled": true, "paths": []string{root}}}}
		case r.URL.Path == "/api/v2/libraries/7/providers":
			body = map[string]any{"levels": []any{map[string]any{"content_level": "movie", "entries": []any{map[string]any{"enabled": true, "capability_id": "stash", "provider_slug": "stash"}}}}}
		case r.URL.Path == "/api/v2/admin/unmatched":
			body = map[string]any{"items": []any{map[string]any{"id": "11", "media_folder_id": "7", "file_path": f.video, "file_size": 21}}, "page": done}
		case r.URL.Path == "/api/v2/libraries/7/metadata-match-queue":
			sources := append([]string{"stash"}, f.extraSources...)
			body = map[string]any{"library_id": "7", "movies": []any{map[string]any{"media_file_id": "11", "library_id": "7", "file_path": f.video, "state": "pending", "failure_kind": "candidate_rejected", "failure_detail": map[string]any{"decision": map[string]any{"outcome": "candidate_rejected", "rejection": "below_floor", "candidate_count": 1, "threshold": 55, "top_candidates": []any{map[string]any{"title": "Example Title", "year": 2026, "provider_ids": map[string]string{"stash": f.candidateID}, "sources": sources, "score": f.score, "reasons": []string{"provider_sources"}}}}}}}, "series": []any{}, "raw_files": []any{}, "page": done}
		case r.URL.Path == "/graphql":
			var req struct {
				Query string `json:"query"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if strings.Contains(req.Query, "findScenes") {
				body = map[string]any{"data": map[string]any{"findScenes": map[string]any{"count": 1, "scenes": []any{map[string]any{"id": f.sceneID, "files": []any{map[string]any{"path": f.video}}}}}}}
			} else {
				body = map[string]any{"data": map[string]any{"findScene": map[string]any{"id": f.sceneID, "title": "Example Title", "date": "2026-11-20", "files": []any{map[string]any{"path": f.video}}}}}
			}
		case r.URL.Path == "/api/v2/admin/metadata/items":
			if r.Method != http.MethodGet {
				t.Error("item lookup must be a GET")
			}
			body = map[string]any{"items": f.items, "page": done}
		case r.URL.Path == "/api/v2/admin/items/local-ghost/files":
			body = map[string]any{"items": f.itemFiles, "page": done}
		case r.URL.Path == "/api/v2/admin/items/local-ghost/match/apply":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.applied = append(f.applied, req)
			f.writes = append(f.writes, r.URL.Path)
			body = map[string]any{"content_id": "local-ghost", "updated": true}
		case r.URL.Path == "/api/v2/libraries/7/metadata-match-queue/retry":
			f.retries++
			f.writes = append(f.writes, r.URL.Path)
			body = map[string]any{"status": "queued", "library_id": "7"}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", 500)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	f.task = &scheduledTaskServer{runtime: &runtimeServer{siloBase: srv.URL, siloKey: "test-key", client: &stashClient{base: srv.URL, key: "test-key"}, orphanRepairEnabled: true}, log: hclog.NewNullLogger(), orphanStore: &orphanMemoryStore{}}
	return f
}

// A file whose sidecar came from another tool can be rejected below the score
// floor even though the single candidate is the exact Stash scene. With the
// exact path verified and a file-less item for that release, apply the match
// and retry the queue, without writing any file.
func TestStuckExactMatchIsAppliedAndRetried(t *testing.T) {
	f := newStuckFixture(t)
	if _, err := f.task.repairUnassociatedFiles(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.applied) != 1 || f.retries != 1 {
		t.Fatalf("applied=%v retries=%d, want one apply and one queue retry", f.applied, f.retries)
	}
	ids, _ := f.applied[0]["provider_ids"].(map[string]any)
	if ids["stash"] != "stash:42" || f.applied[0]["library_id"] != "7" || len(f.applied[0]) != 2 {
		t.Fatalf("unsafe apply body: %v", f.applied[0])
	}
	if _, err := os.Stat(strings.TrimSuffix(f.video, ".mp4") + ".nfo"); err == nil {
		t.Fatal("must not write a sidecar")
	}
}

func TestStuckExactMatchIsBoundedAndCooledDown(t *testing.T) {
	f := newStuckFixture(t)
	for i := 0; i < 3; i++ {
		if _, err := f.task.repairUnassociatedFiles(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.applied) != 1 {
		t.Fatalf("applied %d times inside the cooldown, want 1", len(f.applied))
	}
}

func TestStuckExactMatchRefusesUnverifiedCases(t *testing.T) {
	cases := map[string]func(*stuckFixture){
		"candidate is another scene":  func(f *stuckFixture) { f.candidateID = "stash:99" },
		"extra provider source":       func(f *stuckFixture) { f.extraSources = []string{"tmdb"} },
		"above floor is another path": func(f *stuckFixture) { f.score = 60 },
		"item already has files":      func(f *stuckFixture) { f.itemFiles = []any{map[string]any{"id": "1"}} },
		"no matching item":            func(f *stuckFixture) { f.items = []any{} },
		"ambiguous items": func(f *stuckFixture) {
			f.items = append(f.items, map[string]any{"content_id": "local-other", "title": "Example Title", "year": 2026, "type": "movie", "library_ids": []string{"7"}})
		},
		"wrong year": func(f *stuckFixture) {
			f.items = []any{map[string]any{"content_id": "local-ghost", "title": "Example Title", "year": 2019, "type": "movie", "library_ids": []string{"7"}}}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newStuckFixture(t)
			mutate(f)
			if _, err := f.task.repairUnassociatedFiles(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(f.writes) != 0 {
				t.Fatalf("unverified case wrote: %v", f.writes)
			}
		})
	}
}

func TestStuckExactMatchDisabledDoesNothing(t *testing.T) {
	f := newStuckFixture(t)
	f.task.runtime.orphanRepairEnabled = false
	if _, err := f.task.repairUnassociatedFiles(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.writes) != 0 {
		t.Fatalf("disabled repair wrote: %v", f.writes)
	}
}
