package db

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestPlaylistUUIDCanonicalizationAndDeduplication(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "echo.sqlite")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	lowerID := "550e8400-e29b-41d4-a716-446655440000"
	upperID := "550E8400-E29B-41D4-A716-446655440000"
	t1 := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	t2 := t1.Add(10 * time.Second)

	// Simulate legacy duplicate rows inserted directly into SQLite (Go lowercase + Mac uppercase).
	pLower := SharedPlaylist{
		ID:        lowerID,
		Name:      "Funky",
		TrackIDs:  []string{"tr1", "tr2"},
		CreatedAt: t1,
		UpdatedAt: t1,
	}
	pUpper := SharedPlaylist{
		ID:        upperID,
		Name:      "Funky (Updated)",
		TrackIDs:  []string{"tr1", "tr2", "tr3"},
		CreatedAt: t1,
		UpdatedAt: t2,
	}
	rawLower, _ := json.Marshal(pLower)
	rawUpper, _ := json.Marshal(pUpper)

	if _, err := store.sql.Exec(`INSERT INTO playlists (id, updated_at, deleted, json) VALUES (?, ?, 0, ?)`, lowerID, t1.Unix(), string(rawLower)); err != nil {
		t.Fatalf("insert lower: %v", err)
	}
	if _, err := store.sql.Exec(`INSERT INTO playlists (id, updated_at, deleted, json) VALUES (?, ?, 0, ?)`, upperID, t2.Unix(), string(rawUpper)); err != nil {
		t.Fatalf("insert upper: %v", err)
	}

	// Also insert a tombstone tie pair where deleted row should beat live row at equal timestamp.
	delMixed := "11111111-2222-3333-4444-55555555555a"
	delUpper2 := "11111111-2222-3333-4444-55555555555A"
	pLive := SharedPlaylist{ID: delMixed, Name: "DeletedPl", TrackIDs: []string{"tr1"}, CreatedAt: t1, UpdatedAt: t1}
	pDead := SharedPlaylist{ID: delUpper2, Name: "", Deleted: true, CreatedAt: t1, UpdatedAt: t1}
	rawLive, _ := json.Marshal(pLive)
	rawDead, _ := json.Marshal(pDead)
	if _, err := store.sql.Exec(`INSERT INTO playlists (id, updated_at, deleted, json) VALUES (?, ?, 0, ?)`, delMixed, t1.Unix(), string(rawLive)); err != nil {
		t.Fatalf("insert live: %v", err)
	}
	if _, err := store.sql.Exec(`INSERT INTO playlists (id, updated_at, deleted, json) VALUES (?, ?, 1, ?)`, delUpper2, t1.Unix(), string(rawDead)); err != nil {
		t.Fatalf("insert dead: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Re-open to run startup migration deduplication.
	store, err = Open(dbPath)
	if err != nil {
		t.Fatalf("re-Open: %v", err)
	}
	defer store.Close()

	live, err := store.ListPlaylists(false)
	if err != nil {
		t.Fatalf("ListPlaylists(false): %v", err)
	}
	if len(live) != 1 {
		t.Fatalf("expected 1 live playlist after deduplication, got %d: %+v", len(live), live)
	}
	if live[0].ID != upperID {
		t.Fatalf("expected canonical uppercase ID %q, got %q", upperID, live[0].ID)
	}
	if live[0].Name != "Funky (Updated)" {
		t.Fatalf("expected newer playlist to win, got %q", live[0].Name)
	}

	all, err := store.ListPlaylists(true)
	if err != nil {
		t.Fatalf("ListPlaylists(true): %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("expected 2 total playlists (1 live + 1 tombstone), got %d", len(all))
	}

	// GetPlaylist should match regardless of UUID casing.
	got, err := store.GetPlaylist(lowerID)
	if err != nil || got == nil || got.ID != upperID {
		t.Fatalf("GetPlaylist(lowerID) = (%+v, %v), want ID=%q", got, err, upperID)
	}

	// Merging lowercase and uppercase updates should never create duplicates.
	t3 := t2.Add(30 * time.Second)
	if err := store.MergePlaylists([]SharedPlaylist{
		{ID: lowerID, Name: "Funky v3", TrackIDs: []string{"tr1"}, CreatedAt: t1, UpdatedAt: t3},
	}); err != nil {
		t.Fatalf("MergePlaylists(lower): %v", err)
	}
	if err := store.MergePlaylists([]SharedPlaylist{
		{ID: upperID, Name: "Funky v3", TrackIDs: []string{"tr1"}, CreatedAt: t1, UpdatedAt: t3},
	}); err != nil {
		t.Fatalf("MergePlaylists(upper): %v", err)
	}
	// Merging a live copy with equal timestamp as the tombstone must NOT resurrect it.
	if err := store.MergePlaylists([]SharedPlaylist{
		{ID: delMixed, Name: "Zombie", TrackIDs: []string{"tr1"}, CreatedAt: t1, UpdatedAt: t1},
	}); err != nil {
		t.Fatalf("MergePlaylists(zombie): %v", err)
	}

	live, err = store.ListPlaylists(false)
	if err != nil {
		t.Fatalf("ListPlaylists(false) after merge: %v", err)
	}
	if len(live) != 1 || live[0].Name != "Funky v3" || live[0].ID != upperID {
		t.Fatalf("unexpected playlists after merge: %+v", live)
	}

	// Non-UUID IDs should remain intact.
	if err := store.SavePlaylist(SharedPlaylist{ID: "pl-custom-1", Name: "Custom", CreatedAt: t1, UpdatedAt: t1}); err != nil {
		t.Fatalf("SavePlaylist(custom): %v", err)
	}
	custom, err := store.GetPlaylist("pl-custom-1")
	if err != nil || custom == nil || custom.ID != "pl-custom-1" {
		t.Fatalf("GetPlaylist(custom) = (%+v, %v)", custom, err)
	}
}

func TestPointLookupsCatalogVersionAndConcurrentWALReads(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "wal_test.sqlite")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	if err := store.UpsertLibrary("lib1", "Music", "/music", 4); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}

	v0 := store.CatalogVersion()
	if v0 == 0 {
		t.Fatalf("expected non-zero initial CatalogVersion")
	}

	// Missing point lookups should return (nil, nil)
	if st, err := store.GetTrackStats("missing"); err != nil || st != nil {
		t.Fatalf("GetTrackStats(missing) = (%+v, %v), want (nil, nil)", st, err)
	}
	if ae, err := store.GetAlbumEditorial("missing"); err != nil || ae != nil {
		t.Fatalf("GetAlbumEditorial(missing) = (%+v, %v), want (nil, nil)", ae, err)
	}
	if are, err := store.GetArtistEditorial("missing"); err != nil || are != nil {
		t.Fatalf("GetArtistEditorial(missing) = (%+v, %v), want (nil, nil)", are, err)
	}

	now := time.Now().UTC()
	if _, err := store.CommitScanDelta("lib1", []TrackRecord{{
		TrackKey:     "tk-1",
		LibraryID:    "lib1",
		RelativePath: "Dua Lipa/Levitating.flac",
		Title:        "Levitating",
		Artist:       "Dua Lipa",
		Album:        "Future Nostalgia",
		Format:       "flac",
		ModifiedAt:   now,
	}}, nil, 1, 1000, 10); err != nil {
		t.Fatalf("CommitScanDelta: %v", err)
	}
	v1 := store.CatalogVersion()
	if v1 <= v0 {
		t.Fatalf("CatalogVersion did not bump after CommitScanDelta: v0=%d v1=%d", v0, v1)
	}

	if _, err := store.SetTrackRating("tk-1", 5); err != nil {
		t.Fatalf("SetTrackRating: %v", err)
	}
	v2 := store.CatalogVersion()
	if v2 <= v1 {
		t.Fatalf("CatalogVersion did not bump after SetTrackRating: v1=%d v2=%d", v1, v2)
	}

	st, err := store.GetTrackStats("tk-1")
	if err != nil || st == nil || st.UserRating == nil || *st.UserRating != 5 {
		t.Fatalf("GetTrackStats(tk-1) = (%+v, %v), want rating 5", st, err)
	}

	lbl := "Warner"
	if err := store.MergeAlbumEditorial([]AlbumEditorial{{
		AlbumKey:  "future nostalgia",
		Label:     &lbl,
		Genres:    []string{"Pop"},
		FetchedAt: now,
	}}); err != nil {
		t.Fatalf("MergeAlbumEditorial: %v", err)
	}
	v3 := store.CatalogVersion()
	if v3 <= v2 {
		t.Fatalf("CatalogVersion did not bump after MergeAlbumEditorial: v2=%d v3=%d", v2, v3)
	}
	ae, err := store.GetAlbumEditorial("  FUTURE NOSTALGIA ")
	if err != nil || ae == nil || ae.Label == nil || *ae.Label != "Warner" {
		t.Fatalf("GetAlbumEditorial = (%+v, %v), want label Warner", ae, err)
	}

	nat := "British"
	if err := store.MergeArtistEditorial([]ArtistEditorial{{
		ArtistKey:         "dua lipa",
		ArtistNationality: &nat,
		FetchedAt:         now,
	}}); err != nil {
		t.Fatalf("MergeArtistEditorial: %v", err)
	}
	v4 := store.CatalogVersion()
	if v4 <= v3 {
		t.Fatalf("CatalogVersion did not bump after MergeArtistEditorial: v3=%d v4=%d", v3, v4)
	}
	are, err := store.GetArtistEditorial("DUA LIPA")
	if err != nil || are == nil || are.ArtistNationality == nil || *are.ArtistNationality != "British" {
		t.Fatalf("GetArtistEditorial = (%+v, %v), want British", are, err)
	}

	// Concurrent WAL reads while writing
	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if _, err := store.LoadAllTracks(); err != nil {
					errCh <- err
					return
				}
				if _, err := store.GetTrackStats("tk-1"); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			if err := store.UpsertTrackAnalysis(TrackAnalysis{
				TrackKey:   fmt.Sprintf("tk-an-%d", i),
				BPM:        120 + float64(i),
				AnalyzedAt: now,
			}); err != nil {
				errCh <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent WAL read/write error: %v", err)
	}
}
