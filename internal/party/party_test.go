package party

import (
	"bytes"
	"encoding/json"
	mathrand "math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/baardove/my-echo-server/internal/config"
	"github.com/baardove/my-echo-server/internal/db"
)

func newTestPartyEngine(t *testing.T, tracks []db.TrackRecord, stats []db.SharedTrackStats, analysis []db.TrackAnalysis) (*Engine, *db.Store, *config.Config) {
	t.Helper()
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "party.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if err := store.UpsertLibrary("lib1", "Music", dir, 4); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}
	if len(tracks) > 0 {
		if _, err := store.CommitScanDelta("lib1", tracks, nil, len(tracks), 1000, 10); err != nil {
			t.Fatalf("CommitScanDelta: %v", err)
		}
	}
	if len(stats) > 0 {
		if err := store.MergeTrackStats(stats); err != nil {
			t.Fatalf("MergeTrackStats: %v", err)
		}
	}
	for _, an := range analysis {
		if err := store.UpsertTrackAnalysis(an); err != nil {
			t.Fatalf("UpsertTrackAnalysis: %v", err)
		}
	}

	cfg := &config.Config{
		ConfigDir:      dir,
		ServerName:     "Test Party Echo",
		PairingPIN:     "654321",
		PartyHTTPPort:  53333,
		PartyHTTPSPort: 53334,
		Libraries: []config.LibraryConfig{
			{ID: "lib1", Name: "Music", Path: dir, ShardCount: 4},
		},
	}
	eng := NewEngine(cfg, store, nil)
	eng.rng = mathrand.New(mathrand.NewSource(42))
	return eng, store, cfg
}

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

func TestPartySearchRelevanceAndPopularity(t *testing.T) {
	now := time.Now().UTC()
	tracks := []db.TrackRecord{
		{
			TrackKey:     "morten-brother",
			LibraryID:    "lib1",
			RelativePath: "Morten/Brother.flac",
			Title:        "Brother",
			Artist:       "Morten Harket",
			Album:        "Brother",
			Year:         intPtr(2014),
			Tags:         []string{"a-ha", "norwegian"},
			Duration:     271,
			Format:       "flac",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "aha-crying",
			LibraryID:    "lib1",
			RelativePath: "Aha/Crying.mp3",
			Title:        "Crying In the Rain",
			Artist:       "a-ha",
			Album:        "1990s Throwback",
			Year:         intPtr(1990),
			Duration:     262,
			Format:       "mp3",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "aha-hunting",
			LibraryID:    "lib1",
			RelativePath: "Aha/Hunting.mp3",
			Title:        "Hunting High and Low",
			Artist:       "A-Ha",
			Album:        "80s HITS",
			Year:         intPtr(1985),
			Duration:     224,
			Format:       "mp3",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "aha-takeonme",
			LibraryID:    "lib1",
			RelativePath: "Aha/TakeOnMe.mp3",
			Title:        "Take On Me",
			Artist:       "A-Ha",
			Album:        "80s HITS",
			Year:         intPtr(1985),
			Duration:     228,
			Format:       "mp3",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "aha-takeonme-live",
			LibraryID:    "lib1",
			RelativePath: "Aha/TakeOnMeLive.mp3",
			Title:        "Take On Me (Live Acoustic Unplugged)",
			Artist:       "A-Ha",
			Album:        "MTV Unplugged",
			Year:         intPtr(2017),
			Duration:     245,
			Format:       "mp3",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "aha-sun",
			LibraryID:    "lib1",
			RelativePath: "Aha/Sun.mp3",
			Title:        "The Sun Always Shines on T.V.",
			Artist:       "A-Ha",
			Album:        "80s HITS",
			Year:         intPtr(1985),
			Duration:     302,
			Format:       "mp3",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "royksopp-eple",
			LibraryID:    "lib1",
			RelativePath: "Royksopp/Eple.flac",
			Title:        "Eple",
			Artist:       "Röyksopp",
			Album:        "Melody A.M.",
			Year:         intPtr(2001),
			Duration:     216,
			Format:       "flac",
			ModifiedAt:   now,
		},
	}

	stats := []db.SharedTrackStats{
		{TrackID: "morten-brother", OnlinePopularity: intPtr(25), UpdatedAt: now},
		{TrackID: "aha-crying", OnlinePopularity: intPtr(42), UpdatedAt: now},
		{TrackID: "aha-hunting", OnlinePopularity: intPtr(68), UpdatedAt: now},
		{TrackID: "aha-takeonme", OnlinePopularity: intPtr(98), UserRating: intPtr(5), UserPlayCount: 25, UpdatedAt: now},
		{TrackID: "aha-takeonme-live", OnlinePopularity: intPtr(30), UpdatedAt: now},
		{TrackID: "aha-sun", OnlinePopularity: intPtr(82), UpdatedAt: now},
	}

	eng, _, _ := newTestPartyEngine(t, tracks, stats, nil)
	handler := eng.Handler()

	search := func(q string) SearchResponse {
		req := httptest.NewRequest(http.MethodGet, "/api/party/tracks?q="+url.QueryEscape(q), nil)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("search %q status=%d body=%s", q, rr.Code, rr.Body.String())
		}
		var resp SearchResponse
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal %q: %v", q, err)
		}
		return resp
	}

	// 1. "a-ha take on me" -> Take On Me first, Live second, Brother excluded
	resp := search("a-ha take on me")
	if len(resp.Tracks) < 2 {
		t.Fatalf("expected >= 2 matches for 'a-ha take on me', got %d", len(resp.Tracks))
	}
	if resp.Tracks[0].ID != "aha-takeonme" {
		t.Fatalf("expected Take On Me #1 for 'a-ha take on me', got %q (%s)", resp.Tracks[0].ID, resp.Tracks[0].Title)
	}
	for _, tr := range resp.Tracks {
		if tr.ID == "morten-brother" {
			t.Fatalf("unrelated track Brother should not match 'a-ha take on me'")
		}
	}

	// 2. "a-ha" -> real A-Ha tracks ordered by popularity ahead of tag-only Brother
	respArtist := search("a-ha")
	if len(respArtist.Tracks) != 6 {
		t.Fatalf("expected 6 tracks for 'a-ha', got %d", len(respArtist.Tracks))
	}
	if respArtist.Tracks[0].ID != "aha-takeonme" {
		t.Fatalf("expected most popular A-Ha hit Take On Me first, got %q", respArtist.Tracks[0].ID)
	}
	if respArtist.Tracks[1].ID != "aha-sun" {
		t.Fatalf("expected 2nd most popular A-Ha hit The Sun Always Shines on T.V., got %q", respArtist.Tracks[1].ID)
	}
	if respArtist.Tracks[len(respArtist.Tracks)-1].ID != "morten-brother" {
		t.Fatalf("expected tag-only hit Brother last, got %q", respArtist.Tracks[len(respArtist.Tracks)-1].ID)
	}

	// 3. Punctuation & diacritic folding: "aha take on me" & "royksopp"
	respFold := search("aha take on me")
	if len(respFold.Tracks) == 0 || respFold.Tracks[0].ID != "aha-takeonme" {
		t.Fatalf("expected 'aha take on me' to match Take On Me #1, got %+v", respFold.Tracks)
	}
	respDiacritic := search("royksopp")
	if len(respDiacritic.Tracks) != 1 || respDiacritic.Tracks[0].ID != "royksopp-eple" {
		t.Fatalf("expected 'royksopp' to match Röyksopp, got %+v", respDiacritic.Tracks)
	}

	// 4. Exclude & field clauses
	respExcl := search("take on me -live")
	if len(respExcl.Tracks) != 1 || respExcl.Tracks[0].ID != "aha-takeonme" {
		t.Fatalf("expected 'take on me -live' to return only studio version, got %+v", respExcl.Tracks)
	}
}

func TestPartyAutoExtendMatchesPlayedVibeAndRespectsSettings(t *testing.T) {
	now := time.Now().UTC()
	tracks := []db.TrackRecord{
		{
			TrackKey:     "seed-1",
			LibraryID:    "lib1",
			RelativePath: "80s/TakeOnMe.flac",
			Title:        "Take On Me",
			Artist:       "a-ha",
			Album:        "Hunting High and Low",
			Year:         intPtr(1985),
			Genre:        strPtr("Synth-Pop"),
			Tags:         []string{"80s", "synthpop", "new wave"},
			Duration:     225,
			Format:       "flac",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "match-pop",
			LibraryID:    "lib1",
			RelativePath: "80s/SmalltownBoy.flac",
			Title:        "Smalltown Boy",
			Artist:       "Bronski Beat",
			Album:        "The Age of Consent",
			Year:         intPtr(1984),
			Genre:        strPtr("Synth-Pop"),
			Tags:         []string{"80s", "synthpop", "new wave"},
			Duration:     240,
			Format:       "flac",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "mismatch-metal",
			LibraryID:    "lib1",
			RelativePath: "Metal/RainingBlood.flac",
			Title:        "Raining Blood",
			Artist:       "Slayer",
			Album:        "Reign in Blood",
			Year:         intPtr(1986),
			Genre:        strPtr("Thrash Metal"),
			Tags:         []string{"metal", "thrash"},
			Duration:     254,
			Format:       "flac",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "same-artist-aha",
			LibraryID:    "lib1",
			RelativePath: "80s/CryWolf.flac",
			Title:        "Cry Wolf",
			Artist:       "a-ha",
			Album:        "Scoundrel Days",
			Year:         intPtr(1986),
			Genre:        strPtr("Synth-Pop"),
			Tags:         []string{"80s", "synthpop"},
			Duration:     245,
			Format:       "flac",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "extra-rock",
			LibraryID:    "lib1",
			RelativePath: "Rock/DeepCut.flac",
			Title:        "Deep Cut",
			Artist:       "Indie Band",
			Album:        "B-Sides",
			Year:         intPtr(2009),
			Genre:        strPtr("Indie Rock"),
			Duration:     210,
			Format:       "flac",
			ModifiedAt:   now,
		},
	}

	stats := []db.SharedTrackStats{
		{TrackID: "seed-1", OnlinePopularity: intPtr(95), UpdatedAt: now},
		{TrackID: "match-pop", OnlinePopularity: intPtr(90), UserRating: intPtr(5), UpdatedAt: now},
		{TrackID: "mismatch-metal", OnlinePopularity: intPtr(70), UpdatedAt: now},
		{TrackID: "same-artist-aha", OnlinePopularity: intPtr(60), UpdatedAt: now},
		{TrackID: "extra-rock", OnlinePopularity: intPtr(10), UpdatedAt: now},
	}
	analysis := []db.TrackAnalysis{
		{TrackKey: "seed-1", BPM: 169, Energy: 0.85, Genre: "Synth-Pop"},
		{TrackKey: "match-pop", BPM: 135, Energy: 0.82, Genre: "Synth-Pop"},
		{TrackKey: "mismatch-metal", BPM: 210, Energy: 0.99, Genre: "Thrash Metal"},
	}

	eng, store, cfg := newTestPartyEngine(t, tracks, stats, analysis)
	handler := eng.Handler()

	// Add seed-1 via /api/party/add
	addBody, _ := json.Marshal(map[string]any{
		"trackId":   "seed-1",
		"guestName": "Host",
		"guestId":   "web-host",
	})
	rrAdd := httptest.NewRecorder()
	handler.ServeHTTP(rrAdd, httptest.NewRequest(http.MethodPost, "/api/party/add", bytes.NewReader(addBody)))
	if rrAdd.Code != http.StatusOK {
		t.Fatalf("add seed-1 failed: %d %s", rrAdd.Code, rrAdd.Body.String())
	}

	// Renderer ends seed-1 -> should auto-extend with match-pop (not same artist a-ha, not Slayer)
	endBody, _ := json.Marshal(map[string]any{
		"rendererId": "test-renderer",
		"trackId":    "seed-1",
	})
	reqEnd := httptest.NewRequest(http.MethodPost, "/api/party/renderer/ended", bytes.NewReader(endBody))
	reqEnd.Header.Set("X-Echo-Token", cfg.PairingPIN)
	rrEnd := httptest.NewRecorder()
	handler.ServeHTTP(rrEnd, reqEnd)
	if rrEnd.Code != http.StatusOK {
		t.Fatalf("renderer ended failed: %d %s", rrEnd.Code, rrEnd.Body.String())
	}
	var st PlaylistState
	if err := json.Unmarshal(rrEnd.Body.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	if !st.IsPlaying || st.CurrentTrackID == nil || *st.CurrentTrackID != "match-pop" {
		t.Fatalf("expected auto-extend to advance to match-pop, got current=%v playing=%v tracks=%+v", st.CurrentTrackID, st.IsPlaying, st.Tracks)
	}
	if !st.Tracks[1].IsAutoExtended {
		t.Fatalf("expected auto-extended track to have IsAutoExtended=true")
	}
	if st.UpNextCount < 1 {
		t.Fatalf("expected proactive 1-ahead auto-extend queue entry, got upNextCount=%d", st.UpNextCount)
	}

	// Human request should insert ahead of trailing unplayed auto-extended track
	humanTrackID := "extra-rock"
	if st.Tracks[2].Track.ID == humanTrackID {
		humanTrackID = "mismatch-metal"
	}
	addHuman, _ := json.Marshal(map[string]any{
		"trackId":   humanTrackID,
		"guestName": "Alice",
		"guestId":   "guest-alice",
	})
	rrHuman := httptest.NewRecorder()
	handler.ServeHTTP(rrHuman, httptest.NewRequest(http.MethodPost, "/api/party/add", bytes.NewReader(addHuman)))
	if rrHuman.Code != http.StatusOK {
		t.Fatalf("human add failed: %d %s", rrHuman.Code, rrHuman.Body.String())
	}
	var addResp struct {
		Position int           `json:"position"`
		State    PlaylistState `json:"state"`
	}
	_ = json.Unmarshal(rrHuman.Body.Bytes(), &addResp)
	if addResp.Position != 2 || addResp.State.Tracks[2].Track.ID != humanTrackID || addResp.State.Tracks[2].IsAutoExtended {
		t.Fatalf("expected human request inserted at pos 2 ahead of trailing auto-extend, got pos=%d tracks=%+v", addResp.Position, addResp.State.Tracks)
	}
	if len(addResp.State.Tracks) < 4 || !addResp.State.Tracks[3].IsAutoExtended {
		t.Fatalf("expected trailing auto-extended track shifted to pos 3, got tracks=%+v", addResp.State.Tracks)
	}

	// Clear played retains recentPlayedIDs for future auto-extend matching
	ok, _, stAfterClear := eng.HandleHostCommand(map[string]any{"action": "clearPlayed"})
	if !ok || len(stAfterClear.Tracks) < 2 {
		t.Fatalf("clearPlayed failed: ok=%v len=%d", ok, len(stAfterClear.Tracks))
	}
	if len(eng.recentPlayedIDs) == 0 {
		t.Fatalf("expected clearPlayed to retain played track IDs in recentPlayedIDs")
	}

	// Turning autoExtendEnabled OFF stops playback when queue ends and persists across reload
	ok, _, _ = eng.HandleHostCommand(map[string]any{
		"action":            "updateSettings",
		"autoExtendEnabled": false,
	})
	if !ok {
		t.Fatalf("updateSettings failed")
	}

	eng2 := NewEngine(cfg, store, nil)
	env2 := eng2.Envelope()
	if env2.State == nil || env2.State.AutoExtendEnabled {
		t.Fatalf("expected AutoExtendEnabled=false to persist across engine reload")
	}

	// Drain remaining queue with autoExtendEnabled=false -> stops cleanly
	for i := 0; i < 5; i++ {
		_, _, curSt := eng2.HandleHostCommand(map[string]any{"action": "next"})
		if !curSt.IsPlaying {
			break
		}
	}
	if envFinal := eng2.Envelope(); envFinal.State.IsPlaying {
		t.Fatalf("expected playback to stop at end of queue when autoExtendEnabled=false")
	}
}

func TestPartySearchTypoFallback(t *testing.T) {
	now := time.Now().UTC()
	tracks := []db.TrackRecord{
		{
			TrackKey:     "dua-levitating",
			LibraryID:    "lib1",
			RelativePath: "Dua Lipa/Levitating.flac",
			Title:        "Levitating",
			Artist:       "Dua Lipa",
			Album:        "Future Nostalgia",
			Duration:     203,
			Format:       "flac",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "dua-dontstart",
			LibraryID:    "lib1",
			RelativePath: "Dua Lipa/DontStartNow.flac",
			Title:        "Don't Start Now (Live)",
			Artist:       "Dua Lipa",
			Album:        "Future Nostalgia",
			Duration:     183,
			Format:       "flac",
			ModifiedAt:   now,
		},
	}
	eng, _, _ := newTestPartyEngine(t, tracks, nil, nil)
	handler := eng.Handler()

	req := httptest.NewRequest(http.MethodGet, "/api/party/tracks?q="+url.QueryEscape("dua lippa -live"), nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp SearchResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Tracks) != 1 || resp.Tracks[0].ID != "dua-levitating" {
		t.Fatalf("expected fuzzy match [dua-levitating] for 'dua lippa -live', got %+v", resp.Tracks)
	}
}
