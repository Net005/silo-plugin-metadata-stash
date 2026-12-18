package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// A failing JAVBeacon artwork lookup (restart, timeout) must not leave the raw
// landscape Stash screenshot as the stored poster: fall back to the portrait
// scene-cover route so the next refresh or image fetch yields a real cover.
func TestPosterFallsBackToPortraitRouteWhenArtworkLookupFails(t *testing.T) {
	stash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"findScene":{"id":"42","title":"Scene","paths":{"screenshot":"/scene/42/screenshot"}}}}`))
	}))
	defer stash.Close()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "starting", http.StatusServiceUnavailable)
	}))
	defer backend.Close()
	runtime := &runtimeServer{client: &stashClient{base: stash.URL, key: "k"}, artwork: &artworkClient{base: backend.URL, key: "a"}}
	server := &metadataServer{runtime: runtime}
	meta, err := server.GetMetadata(t.Context(), &pluginv1.GetMetadataRequest{ProviderId: "stash:42", ItemType: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	want := "/api/v1/integrations/silo/stash/scenes/42/cover?variant=poster"
	if got := meta.GetItem().GetPosterPath(); got != "stash://backend"+want && got != want {
		t.Fatalf("poster=%q, want portrait route %q", got, want)
	}
	// Search by id goes through the Stash lookup path used by refreshes.
	res, err := server.Search(t.Context(), &pluginv1.SearchMetadataRequest{ItemType: "movie", Query: "Scene", ProviderIds: providerIDs("42")})
	if err != nil || len(res.GetResults()) != 1 {
		t.Fatalf("search err=%v results=%v", err, res)
	}
	if got := res.GetResults()[0].GetImageUrl(); got == coverPath("42") {
		t.Fatalf("search poster fell back to the raw screenshot: %q", got)
	}
}

func TestPosterStillUsesScreenshotWithoutJAVBeacon(t *testing.T) {
	stash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"findScene":{"id":"42","title":"Scene","paths":{"screenshot":"/scene/42/screenshot"}}}}`))
	}))
	defer stash.Close()
	server := &metadataServer{runtime: &runtimeServer{client: &stashClient{base: stash.URL, key: "k"}}}
	meta, err := server.GetMetadata(t.Context(), &pluginv1.GetMetadataRequest{ProviderId: "stash:42", ItemType: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	if got := meta.GetItem().GetPosterPath(); got != coverPath("42") {
		t.Fatalf("poster=%q, want screenshot without JAVBeacon", got)
	}
}
