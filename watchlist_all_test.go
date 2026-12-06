package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"
)

// A small stateful Silo that serves the collection routes the mirror uses.
type allFixture struct {
	srv         *httptest.Server
	rt          *runtimeServer
	members     map[string][]string             // collection id -> ordered media ids
	actions     map[string]map[string]time.Time // collection id -> media id -> added at
	cols        map[string]map[string]any       // collection id -> stored fields
	writes      []string
	listCalls   int
	failAdd     map[string]int
	nextID      int
	libraryList map[string][]string
}

func newAllFixture(t *testing.T) *allFixture {
	t.Helper()
	f := &allFixture{members: map[string][]string{}, actions: map[string]map[string]time.Time{}, cols: map[string]map[string]any{}, failAdd: map[string]int{}, nextID: 900}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		parts := strings.Split(strings.TrimPrefix(p, "/api/v2/admin/collections"), "/")
		switch {
		case p == "/api/v2/admin/collections" && r.Method == http.MethodGet:
			f.listCalls++
			items := []any{}
			for id, c := range f.cols {
				c["id"] = id
				items = append(items, c)
			}
			write(map[string]any{"items": items})
		case p == "/api/v2/admin/collections" && r.Method == http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.nextID++
			id := fmt.Sprint(f.nextID)
			body["id"] = id
			f.cols[id] = body
			f.members[id] = nil
			f.writes = append(f.writes, "create")
			w.WriteHeader(201)
			write(body)
		case len(parts) == 2 && r.Method == http.MethodGet: // /{id}
			id := parts[1]
			c := f.cols[id]
			if c == nil {
				http.NotFound(w, r)
				return
			}
			out := map[string]any{}
			for k, v := range c {
				out[k] = v
			}
			out["id"] = id
			j := map[string]any{"version": 1, "baseline": map[string]bool{}, "pending": map[string]any{}, "last_actions": map[string]any{}}
			for m, at := range f.actions[id] {
				j["last_actions"].(map[string]any)[m] = map[string]any{"changed_at": at.Format(time.RFC3339), "desired": true}
			}
			raw, _ := json.Marshal(j)
			out["source_config"] = map[string]json.RawMessage{watchlistJournalKey: raw}
			w.Header().Set("ETag", fmt.Sprintf(`"%d"`, len(f.members[id])))
			write(out)
		case len(parts) == 2 && r.Method == http.MethodPatch:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			for k, v := range body {
				f.cols[parts[1]][k] = v
			}
			f.writes = append(f.writes, "patch")
			w.WriteHeader(200)
			write(f.cols[parts[1]])
		case len(parts) == 3 && parts[2] == "items" && r.Method == http.MethodGet:
			items := []any{}
			for i, m := range f.members[parts[1]] {
				items = append(items, map[string]any{"media_item_id": m, "position": i})
			}
			write(map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		case len(parts) == 4 && parts[2] == "items" && parts[3] == "order" && r.Method == http.MethodGet:
			w.Header().Set("ETag", `"order"`)
			write(map[string]any{"ordered_ids": f.members[parts[1]], "has_more": false})
		case len(parts) == 4 && parts[2] == "items" && parts[3] == "order" && r.Method == http.MethodPut:
			var body struct {
				IDs []string `json:"ordered_ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.members[parts[1]] = body.IDs
			f.writes = append(f.writes, "order")
			write(map[string]any{})
		case len(parts) == 4 && parts[2] == "items" && r.Method == http.MethodPut:
			if code := f.failAdd[parts[3]]; code != 0 {
				w.WriteHeader(code)
				write(map[string]any{})
				return
			}
			f.members[parts[1]] = append(f.members[parts[1]], parts[3])
			f.writes = append(f.writes, "add:"+parts[3])
			w.WriteHeader(204)
		case len(parts) == 4 && parts[2] == "items" && r.Method == http.MethodDelete:
			var kept []string
			for _, m := range f.members[parts[1]] {
				if m != parts[3] {
					kept = append(kept, m)
				}
			}
			f.members[parts[1]] = kept
			f.writes = append(f.writes, "remove:"+parts[3])
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", r.Method, p)
			http.Error(w, "unexpected", 500)
		}
	}))
	t.Cleanup(f.srv.Close)
	f.rt = &runtimeServer{siloBase: f.srv.URL, siloKey: "test-key"}
	return f
}

// Registers a per-library Watchlist collection with items newest first.
func (f *allFixture) library(id, lib string, ordered []string, added map[string]time.Time) {
	f.cols[id] = map[string]any{"title": "Watchlist", "slug": "javbeacon-stash-preset-1-library-" + lib, "library_id": lib, "library_ids": []string{lib}, "description": "Managed by JAVBeacon metadata plugin."}
	f.members[id] = ordered
	f.actions[id] = added
	f.rt.wlRows = append(f.rt.wlRows, watchlistCollection{ID: id, Title: "Watchlist", LibraryID: lib})
}

func (f *allFixture) all(t *testing.T) (string, []string) {
	t.Helper()
	for id, c := range f.cols {
		if c["title"] == watchlistAllTitle {
			return id, f.members[id]
		}
	}
	return "", nil
}

func at(day int) time.Time { return time.Date(2026, 12, day, 12, 0, 0, 0, time.UTC) }

func TestWatchlistAllMirrorsUnionNewestFirst(t *testing.T) {
	f := newAllFixture(t)
	f.library("101", "16", []string{"jav-new", "shared", "jav-old"}, map[string]time.Time{"jav-new": at(5), "shared": at(3), "jav-old": at(1)})
	f.library("102", "18", []string{"hent-mid", "shared"}, map[string]time.Time{"hent-mid": at(4), "shared": at(6)})
	if err := f.rt.mirrorWatchlistAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	id, got := f.all(t)
	if id == "" {
		t.Fatal("collection was not created")
	}
	want := []string{"shared", "jav-new", "hent-mid", "jav-old"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", got, want)
	}
	c := f.cols[id]
	libs := fmt.Sprint(c["library_ids"])
	if c["slug"] != watchlistAllSlug || !strings.HasPrefix(fmt.Sprint(c["description"]), "Managed by JAVBeacon metadata plugin.") || libs != "[16 18]" {
		t.Fatalf("collection = %v", c)
	}
}

func TestWatchlistAllFollowsAddsAndRemovals(t *testing.T) {
	f := newAllFixture(t)
	f.library("101", "16", []string{"a", "b"}, map[string]time.Time{"a": at(2), "b": at(1)})
	f.library("102", "18", []string{"c"}, map[string]time.Time{"c": at(3)})
	if err := f.rt.mirrorWatchlistAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.members["101"] = []string{"d", "a"}
	f.actions["101"] = map[string]time.Time{"d": at(9), "a": at(2)}
	f.writes = nil
	f.rt.wlAllChecked = time.Time{}
	if err := f.rt.mirrorWatchlistAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, got := f.all(t)
	if strings.Join(got, ",") != "d,c,a" {
		t.Fatalf("after change = %v, want d,c,a", got)
	}
}

func TestWatchlistAllIsQuietWhenNothingChanged(t *testing.T) {
	f := newAllFixture(t)
	f.library("101", "16", []string{"a"}, map[string]time.Time{"a": at(2)})
	if err := f.rt.mirrorWatchlistAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.writes, f.listCalls = nil, 0
	for i := 0; i < 3; i++ {
		if err := f.rt.mirrorWatchlistAll(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.writes) != 0 || f.listCalls != 0 {
		t.Fatalf("idle cycles wrote %v and listed collections %d times", f.writes, f.listCalls)
	}
}

func TestWatchlistAllAdoptsExistingCollection(t *testing.T) {
	f := newAllFixture(t)
	f.library("101", "16", []string{"a"}, map[string]time.Time{"a": at(2)})
	f.cols["500"] = map[string]any{"title": watchlistAllTitle, "slug": watchlistAllSlug, "library_id": "16", "library_ids": []string{"16"}, "description": "Managed by JAVBeacon metadata plugin. Mirror."}
	f.members["500"] = []string{"stale"}
	if err := f.rt.mirrorWatchlistAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, w := range f.writes {
		if w == "create" {
			t.Fatal("created a duplicate instead of adopting the existing collection")
		}
	}
	if got := f.members["500"]; strings.Join(got, ",") != "a" {
		t.Fatalf("members = %v, want only a (stale removed)", got)
	}
}

func TestWatchlistAllSkipsUnavailableItemsAndContinues(t *testing.T) {
	f := newAllFixture(t)
	f.library("101", "16", []string{"gone", "ok"}, map[string]time.Time{"gone": at(5), "ok": at(1)})
	f.failAdd["gone"] = 404
	if err := f.rt.mirrorWatchlistAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, got := f.all(t)
	if strings.Join(got, ",") != "ok" {
		t.Fatalf("members = %v, want ok only", got)
	}
}

func TestWatchlistAllNoSelectedCollectionsDoesNothing(t *testing.T) {
	f := newAllFixture(t)
	if err := f.rt.mirrorWatchlistAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.writes) != 0 || f.listCalls != 0 {
		t.Fatalf("no Watchlist selected, but wrote %v / listed %d", f.writes, f.listCalls)
	}
}

func TestWatchlistAllNeverTouchesSourceCollections(t *testing.T) {
	f := newAllFixture(t)
	f.library("101", "16", []string{"a", "b"}, map[string]time.Time{"a": at(2), "b": at(1)})
	if err := f.rt.mirrorWatchlistAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.members["101"]; len(got) != 2 || !sort.StringsAreSorted([]string{"a", "b"}) {
		t.Fatalf("source collection changed: %v", got)
	}
}
