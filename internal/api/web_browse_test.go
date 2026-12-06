package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/baardove/my-echo-server/internal/db"
)

func TestArtistFieldMatchesKey(t *testing.T) {
	cases := []struct {
		raw  string
		key  string
		want bool
	}{
		{"Calvin Harris", "calvin harris", true},
		{"Calvin Harris & Dua Lipa", "calvin harris", true},
		{"Calvin Harris & Dua Lipa", "dua lipa", true},
		{"Calvin Harris feat. Rihanna", "rihanna", true},
		{"Rihanna (ft. Calvin Harris)", "calvin harris", true},
		{"Calvin Harris", "alvin", false},
		{"Various Artists", "calvin harris", false},
		{"", "calvin harris", false},
	}
	for _, tc := range cases {
		if got := artistFieldMatchesKey(tc.raw, tc.key); got != tc.want {
			t.Errorf("artistFieldMatchesKey(%q, %q) = %v, want %v", tc.raw, tc.key, got, tc.want)
		}
	}
}

func TestEnrichTrackDTOIncludesStatsAndPopularity(t *testing.T) {
	rating := 4
	pop := 84
	onlinePlays := 1250000
	listeners := 420000
	src := "lastfm"
	tr := db.TrackRecord{
		TrackKey: "trk-1",
		LegacyID: "leg-1",
		Title:    "Jump",
		Artist:   "Van Halen",
		Album:    "1984",
		Format:   "flac",
	}
	dto := toWebTrack(tr)
	statsMap := map[string]db.SharedTrackStats{
		"leg-1": {
			TrackID:          "leg-1",
			UserPlayCount:    17,
			UserRating:       &rating,
			OnlinePopularity: &pop,
			OnlinePlayCount:  &onlinePlays,
			OnlineListeners:  &listeners,
			OnlineSource:     &src,
		},
	}
	enrichTrackDTO(&dto, tr, statsMap, nil, nil)

	if dto.UserRating != 4 {
		t.Fatalf("UserRating = %d, want 4", dto.UserRating)
	}
	if dto.UserPlayCount != 17 {
		t.Fatalf("UserPlayCount = %d, want 17", dto.UserPlayCount)
	}
	if dto.OnlinePopularity != 84 {
		t.Fatalf("OnlinePopularity = %d, want 84", dto.OnlinePopularity)
	}
	if dto.OnlinePlayCount == nil || *dto.OnlinePlayCount != onlinePlays {
		t.Fatalf("OnlinePlayCount = %v, want %d", dto.OnlinePlayCount, onlinePlays)
	}
	if dto.OnlineListeners == nil || *dto.OnlineListeners != listeners {
		t.Fatalf("OnlineListeners = %v, want %d", dto.OnlineListeners, listeners)
	}
	if dto.OnlineSource == nil || *dto.OnlineSource != src {
		t.Fatalf("OnlineSource = %v, want %q", dto.OnlineSource, src)
	}
}

func TestHandleWebPlaylistReorder(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	now := time.Now().UTC()
	pl := db.SharedPlaylist{
		ID:       "pl-1",
		Name:     "Mixtape",
		TrackIDs: []string{"t1", "missing:m1", "t2", "t3"},
		MissingTracks: []db.MissingTrack{
			{ID: "missing:m1", Title: "Missing Song", Artist: "Mystery"},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.SavePlaylist(pl); err != nil {
		t.Fatalf("SavePlaylist: %v", err)
	}

	srv := &Server{store: store}
	sendReorder := func(from, to int) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{
			"id":        "pl-1",
			"action":    "reorder",
			"fromIndex": from,
			"toIndex":   to,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v2/web/playlists/update", bytes.NewReader(body))
		rr := httptest.NewRecorder()
		srv.handleWebPlaylistUpdate(rr, req)
		return rr
	}

	// Move t1 (0) -> index 2 => [missing:m1, t2, t1, t3]
	if rr := sendReorder(0, 2); rr.Code != http.StatusOK {
		t.Fatalf("reorder forward status = %d, body = %s", rr.Code, rr.Body.String())
	}
	got, err := store.GetPlaylist("pl-1")
	if err != nil || got == nil {
		t.Fatalf("GetPlaylist: %v", err)
	}
	want1 := []string{"missing:m1", "t2", "t1", "t3"}
	for i := range want1 {
		if got.TrackIDs[i] != want1[i] {
			t.Fatalf("after forward reorder got %v, want %v", got.TrackIDs, want1)
		}
	}

	// Move t3 (3) -> index 0 => [t3, missing:m1, t2, t1]
	if rr := sendReorder(3, 0); rr.Code != http.StatusOK {
		t.Fatalf("reorder backward status = %d, body = %s", rr.Code, rr.Body.String())
	}
	got, _ = store.GetPlaylist("pl-1")
	want2 := []string{"t3", "missing:m1", "t2", "t1"}
	for i := range want2 {
		if got.TrackIDs[i] != want2[i] {
			t.Fatalf("after backward reorder got %v, want %v", got.TrackIDs, want2)
		}
	}

	// Out-of-bounds index should return 400
	if rr := sendReorder(-1, 2); rr.Code != http.StatusBadRequest {
		t.Fatalf("out-of-bounds reorder status = %d, want 400", rr.Code)
	}
	if rr := sendReorder(0, 99); rr.Code != http.StatusBadRequest {
		t.Fatalf("out-of-bounds toIndex status = %d, want 400", rr.Code)
	}
}

func TestParseDurationFilter(t *testing.T) {
	cases := []struct {
		raw  string
		want float64
	}{
		{"", 0},
		{"180", 180},
		{"3:30", 210},
		{"0:45", 45},
		{"1:05:00", 3900},
		{"2m30s", 150},
		{"4m", 240},
		{"90s", 90},
		{"bad", 0},
	}
	for _, tc := range cases {
		if got := parseDurationFilter(tc.raw); got != tc.want {
			t.Errorf("parseDurationFilter(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestWebTracksAdvancedFiltersAndFacets(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()
	if err := store.UpsertLibrary("lib1", "Music", "/music", 4); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}

	now := time.Now().UTC()
	bd24 := 24
	sr96 := 96000
	br320 := 320
	natNO := "Norwegian"
	y2015 := 2015
	y2005 := 2005
	y2022 := 2022
	tracks := []db.TrackRecord{
		{
			TrackKey:          "t-alan",
			LibraryID:         "lib1",
			RelativePath:      "Alan Walker/Faded.flac",
			Title:             "Faded",
			Artist:            "Alan Walker",
			AlbumArtist:       "Alan Walker",
			Album:             "Different World",
			Year:              &y2015,
			Duration:          212,
			Format:            "flac",
			BitDepth:          &bd24,
			SampleRate:        &sr96,
			ArtistNationality: &natNO,
			Audience:          []string{"International"},
			ModifiedAt:        now,
		},
		{
			TrackKey:     "t-vamp",
			LibraryID:    "lib1",
			RelativePath: "Vamp/Månemannen.mp3",
			Title:        "Månemannen",
			Artist:       "Vamp",
			AlbumArtist:  "Vamp",
			Album:        "Månemannen",
			Year:         &y2005,
			Duration:     175,
			Format:       "mp3",
			Bitrate:      &br320,
			ModifiedAt:   now,
		},
		{
			TrackKey:     "t-long",
			LibraryID:    "lib1",
			RelativePath: "Mystery/Long Jam.m4a",
			Title:        "Long Jam",
			Artist:       "Mystery Band",
			AlbumArtist:  "Mystery Band",
			Album:        "Deep Cuts",
			Year:         &y2022,
			Duration:     410,
			Format:       "alac",
			ModifiedAt:   now,
		},
	}
	if _, err := store.CommitScanDelta("lib1", tracks, nil, len(tracks), 1000, 10); err != nil {
		t.Fatalf("CommitScanDelta: %v", err)
	}
	if _, err := store.SetTrackRating("t-alan", 5); err != nil {
		t.Fatalf("SetTrackRating t-alan: %v", err)
	}
	if _, err := store.SetTrackRating("t-vamp", 2); err != nil {
		t.Fatalf("SetTrackRating t-vamp: %v", err)
	}
	// Vamp nationality/audience comes via ArtistEditorial cascade!
	if err := store.MergeArtistEditorial([]db.ArtistEditorial{
		{
			ArtistKey:         "vamp",
			ArtistNationality: &natNO,
			Audience:          []string{"Norwegian"},
			FetchedAt:         now,
		},
	}); err != nil {
		t.Fatalf("MergeArtistEditorial: %v", err)
	}

	srv := &Server{store: store}
	queryTrackIDs := func(qs string) []string {
		req := httptest.NewRequest(http.MethodGet, "/api/v2/web/tracks?"+qs, nil)
		rr := httptest.NewRecorder()
		srv.handleWebTracks(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("tracks %q status=%d body=%s", qs, rr.Code, rr.Body.String())
		}
		var resp struct {
			Tracks []webTrackDTO `json:"tracks"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal tracks %q: %v", qs, err)
		}
		ids := make([]string, 0, len(resp.Tracks))
		for _, tr := range resp.Tracks {
			ids = append(ids, tr.ID)
		}
		return ids
	}

	// Nationality & editorial cascade
	if got := queryTrackIDs("nationality=Norwegian"); len(got) != 2 {
		t.Fatalf("nationality=Norwegian got %v, want 2 tracks (t-alan, t-vamp)", got)
	}
	if got := queryTrackIDs("nationality=__none__"); len(got) != 1 || got[0] != "t-long" {
		t.Fatalf("nationality=__none__ got %v, want [t-long]", got)
	}

	// Audience
	if got := queryTrackIDs("audience=International"); len(got) != 1 || got[0] != "t-alan" {
		t.Fatalf("audience=International got %v, want [t-alan]", got)
	}
	if got := queryTrackIDs("audience=Norwegian"); len(got) != 1 || got[0] != "t-vamp" {
		t.Fatalf("audience=Norwegian got %v, want [t-vamp]", got)
	}

	// Exact rating & unrated
	if got := queryTrackIDs("unratedOnly=1"); len(got) != 1 || got[0] != "t-long" {
		t.Fatalf("unratedOnly=1 got %v, want [t-long]", got)
	}
	if got := queryTrackIDs("exactRating=2"); len(got) != 1 || got[0] != "t-vamp" {
		t.Fatalf("exactRating=2 got %v, want [t-vamp]", got)
	}

	// Format tiers & codecs
	if got := queryTrackIDs("format=hires"); len(got) != 1 || got[0] != "t-alan" {
		t.Fatalf("format=hires got %v, want [t-alan]", got)
	}
	if got := queryTrackIDs("format=lossless"); len(got) != 2 {
		t.Fatalf("format=lossless got %v, want 2 tracks (flac, alac)", got)
	}
	if got := queryTrackIDs("format=lossy"); len(got) != 1 || got[0] != "t-vamp" {
		t.Fatalf("format=lossy got %v, want [t-vamp]", got)
	}
	if got := queryTrackIDs("format=alac"); len(got) != 1 || got[0] != "t-long" {
		t.Fatalf("format=alac got %v, want [t-long]", got)
	}

	// Length (from / to)
	if got := queryTrackIDs("durationMin=3:00&durationMax=4:00"); len(got) != 1 || got[0] != "t-alan" {
		t.Fatalf("durationMin=3:00&durationMax=4:00 got %v, want [t-alan]", got)
	}
	if got := queryTrackIDs("durationMin=6:00"); len(got) != 1 || got[0] != "t-long" {
		t.Fatalf("durationMin=6:00 got %v, want [t-long]", got)
	}

	// Facets include nationalities, audiences, formats
	rr := httptest.NewRecorder()
	srv.handleWebFacets(rr, httptest.NewRequest(http.MethodGet, "/api/v2/web/facets", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("facets status=%d", rr.Code)
	}
	var facets struct {
		Nationalities []string `json:"nationalities"`
		Audiences     []string `json:"audiences"`
		Formats       []string `json:"formats"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &facets); err != nil {
		t.Fatalf("unmarshal facets: %v", err)
	}
	if len(facets.Nationalities) != 1 || facets.Nationalities[0] != "Norwegian" {
		t.Fatalf("facets.Nationalities = %v, want [Norwegian]", facets.Nationalities)
	}
	if len(facets.Audiences) != 2 {
		t.Fatalf("facets.Audiences = %v, want 2 entries (International, Norwegian)", facets.Audiences)
	}
	if len(facets.Formats) != 3 {
		t.Fatalf("facets.Formats = %v, want 3 entries (ALAC, FLAC, MP3)", facets.Formats)
	}

	// Artists & Albums respect nationality filter
	rrArt := httptest.NewRecorder()
	srv.handleWebArtists(rrArt, httptest.NewRequest(http.MethodGet, "/api/v2/web/artists?audience=Norwegian", nil))
	var artResp struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(rrArt.Body.Bytes(), &artResp)
	if artResp.Total != 1 {
		t.Fatalf("artists audience=Norwegian total=%d, want 1", artResp.Total)
	}

	rrAlb := httptest.NewRecorder()
	srv.handleWebAlbums(rrAlb, httptest.NewRequest(http.MethodGet, "/api/v2/web/albums?format=hires", nil))
	var albResp struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(rrAlb.Body.Bytes(), &albResp)
	if albResp.Total != 1 {
		t.Fatalf("albums format=hires total=%d, want 1", albResp.Total)
	}
}

func TestHandleWebTracksRanksByRelevanceAndPopularity(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test_search.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()
	if err := store.UpsertLibrary("lib1", "Music", "/music", 4); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}

	now := time.Now().UTC()
	tracks := []db.TrackRecord{
		{
			TrackKey:     "brother-tag",
			LibraryID:    "lib1",
			RelativePath: "Morten/Brother.flac",
			Title:        "Brother",
			Artist:       "Morten Harket",
			Album:        "Brother",
			Tags:         []string{"a-ha"},
			Duration:     240,
			Format:       "flac",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "crying-aha",
			LibraryID:    "lib1",
			RelativePath: "Aha/Crying.mp3",
			Title:        "Crying In the Rain",
			Artist:       "a-ha",
			Album:        "1990s",
			Duration:     250,
			Format:       "mp3",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "takeonme-aha",
			LibraryID:    "lib1",
			RelativePath: "Aha/TakeOnMe.mp3",
			Title:        "Take On Me",
			Artist:       "A-Ha",
			Album:        "Hunting High and Low",
			Duration:     228,
			Format:       "mp3",
			ModifiedAt:   now,
		},
	}
	if _, err := store.CommitScanDelta("lib1", tracks, nil, len(tracks), 1000, 10); err != nil {
		t.Fatalf("CommitScanDelta: %v", err)
	}
	popHigh := 96
	popLow := 35
	if err := store.MergeTrackStats([]db.SharedTrackStats{
		{TrackID: "takeonme-aha", OnlinePopularity: &popHigh, UpdatedAt: now},
		{TrackID: "crying-aha", OnlinePopularity: &popLow, UpdatedAt: now},
	}); err != nil {
		t.Fatalf("MergeTrackStats: %v", err)
	}

	srv := &Server{store: store}

	// Artist query ranks by relevance & popularity, NOT alphabetically ("Brother" first)
	rr := httptest.NewRecorder()
	srv.handleWebTracks(rr, httptest.NewRequest(http.MethodGet, "/api/v2/web/tracks?q=a-ha", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d", rr.Code)
	}
	var resp struct {
		Tracks []webTrackDTO `json:"tracks"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Tracks) != 3 {
		t.Fatalf("expected 3 tracks, got %d", len(resp.Tracks))
	}
	if resp.Tracks[0].ID != "takeonme-aha" {
		t.Fatalf("expected most popular A-Ha track first, got %q", resp.Tracks[0].ID)
	}
	if resp.Tracks[1].ID != "crying-aha" {
		t.Fatalf("expected Crying In the Rain second, got %q", resp.Tracks[1].ID)
	}
	if resp.Tracks[2].ID != "brother-tag" {
		t.Fatalf("expected tag-only Brother last, got %q", resp.Tracks[2].ID)
	}
}

func TestWebSearchDiacriticsAndTypoFallback(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test_fuzzy.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()
	if err := store.UpsertLibrary("lib1", "Music", "/music", 4); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}

	now := time.Now().UTC()
	y2020 := 2020
	tracks := []db.TrackRecord{
		{
			TrackKey:     "dua-lev",
			LibraryID:    "lib1",
			RelativePath: "Dua Lipa/Levitating.flac",
			Title:        "Levitating",
			Artist:       "Dua Lipa",
			AlbumArtist:  "Dua Lipa",
			Album:        "Future Nostalgia",
			Year:         &y2020,
			Duration:     203,
			Format:       "flac",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "dua-live",
			LibraryID:    "lib1",
			RelativePath: "Dua Lipa/LevitatingLive.flac",
			Title:        "Levitating (Live)",
			Artist:       "Dua Lipa",
			AlbumArtist:  "Dua Lipa",
			Album:        "Future Nostalgia",
			Year:         &y2020,
			Duration:     215,
			Format:       "flac",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "bjork-joga",
			LibraryID:    "lib1",
			RelativePath: "Bjork/Joga.flac",
			Title:        "Jóga",
			Artist:       "Björk",
			AlbumArtist:  "Björk",
			Album:        "Homogenic",
			Duration:     305,
			Format:       "flac",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "vamp-mane",
			LibraryID:    "lib1",
			RelativePath: "Vamp/Manemannen.mp3",
			Title:        "Månemannen",
			Artist:       "Vamp",
			AlbumArtist:  "Vamp",
			Album:        "Månemannen",
			Duration:     175,
			Format:       "mp3",
			ModifiedAt:   now,
		},
		{
			TrackKey:     "aha-take",
			LibraryID:    "lib1",
			RelativePath: "Aha/TakeOnMe.mp3",
			Title:        "Take On Me",
			Artist:       "a-ha",
			AlbumArtist:  "a-ha",
			Album:        "Hunting High and Low",
			Duration:     228,
			Format:       "mp3",
			ModifiedAt:   now,
		},
	}
	if _, err := store.CommitScanDelta("lib1", tracks, nil, len(tracks), 1000, 10); err != nil {
		t.Fatalf("CommitScanDelta: %v", err)
	}

	srv := &Server{store: store}

	searchTracks := func(qs string) (ids []string, fuzzy bool) {
		rr := httptest.NewRecorder()
		srv.handleWebTracks(rr, httptest.NewRequest(http.MethodGet, "/api/v2/web/tracks?"+qs, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("tracks %q status=%d body=%s", qs, rr.Code, rr.Body.String())
		}
		var resp struct {
			Fuzzy  bool          `json:"fuzzy"`
			Tracks []webTrackDTO `json:"tracks"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal %q: %v", qs, err)
		}
		for _, tr := range resp.Tracks {
			ids = append(ids, tr.ID)
		}
		return ids, resp.Fuzzy
	}

	// Exact Dua Lipa should NOT trigger fuzzy
	if ids, fuzzy := searchTracks("q=" + url.QueryEscape("dua lipa")); len(ids) != 2 || fuzzy {
		t.Fatalf("dua lipa got ids=%v fuzzy=%v, want 2 tracks and fuzzy=false", ids, fuzzy)
	}

	// Typo "dua lippa" should fall back to fuzzy and still enforce "-live"
	if ids, fuzzy := searchTracks("q=" + url.QueryEscape("dua lippa -live")); len(ids) != 1 || ids[0] != "dua-lev" || !fuzzy {
		t.Fatalf("dua lippa -live got ids=%v fuzzy=%v, want [dua-lev] and fuzzy=true", ids, fuzzy)
	}

	// Diacritics & punctuation folding in strict mode
	if ids, fuzzy := searchTracks("q=bjork"); len(ids) != 1 || ids[0] != "bjork-joga" || fuzzy {
		t.Fatalf("bjork got ids=%v fuzzy=%v, want [bjork-joga] fuzzy=false", ids, fuzzy)
	}
	if ids, fuzzy := searchTracks("q=manemannen"); len(ids) != 1 || ids[0] != "vamp-mane" || fuzzy {
		t.Fatalf("manemannen got ids=%v fuzzy=%v, want [vamp-mane] fuzzy=false", ids, fuzzy)
	}
	if ids, fuzzy := searchTracks("q=aha"); len(ids) != 1 || ids[0] != "aha-take" || fuzzy {
		t.Fatalf("aha got ids=%v fuzzy=%v, want [aha-take] fuzzy=false", ids, fuzzy)
	}

	// Albums & Artists also support tokenized + fuzzy fallback
	rrAlb := httptest.NewRecorder()
	srv.handleWebAlbums(rrAlb, httptest.NewRequest(http.MethodGet, "/api/v2/web/albums?q="+url.QueryEscape("dua lippa"), nil))
	var albResp struct {
		Fuzzy  bool          `json:"fuzzy"`
		Albums []webAlbumDTO `json:"albums"`
	}
	_ = json.Unmarshal(rrAlb.Body.Bytes(), &albResp)
	if !albResp.Fuzzy || len(albResp.Albums) != 1 || albResp.Albums[0].AlbumKey != "future nostalgia" {
		t.Fatalf("albums fuzzy dua lippa got %+v", albResp)
	}

	rrArt := httptest.NewRecorder()
	srv.handleWebArtists(rrArt, httptest.NewRequest(http.MethodGet, "/api/v2/web/artists?q="+url.QueryEscape("dua lippa"), nil))
	var artResp struct {
		Fuzzy   bool           `json:"fuzzy"`
		Artists []webArtistDTO `json:"artists"`
	}
	_ = json.Unmarshal(rrArt.Body.Bytes(), &artResp)
	if !artResp.Fuzzy || len(artResp.Artists) != 1 || artResp.Artists[0].ArtistKey != "dua lipa" {
		t.Fatalf("artists fuzzy dua lippa got %+v", artResp)
	}
}

func TestWebCatalogInvalidationAndDetailPointLookups(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "test_invalidation.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()
	if err := store.UpsertLibrary("lib1", "Music", "/music", 4); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}

	now := time.Now().UTC()
	if _, err := store.CommitScanDelta("lib1", []db.TrackRecord{{
		TrackKey:     "t1",
		LibraryID:    "lib1",
		RelativePath: "Artist/Song1.flac",
		Title:        "Song One",
		Artist:       "Dua Lipa",
		AlbumArtist:  "Dua Lipa",
		Album:        "Debut",
		Duration:     200,
		Format:       "flac",
		ModifiedAt:   now,
	}}, nil, 1, 1000, 10); err != nil {
		t.Fatalf("CommitScanDelta: %v", err)
	}
	lbl := "Warner"
	if err := store.MergeAlbumEditorial([]db.AlbumEditorial{{
		AlbumKey: "debut", Label: &lbl, Genres: []string{"Pop"}, FetchedAt: now,
	}}); err != nil {
		t.Fatalf("MergeAlbumEditorial: %v", err)
	}
	nat := "British"
	if err := store.MergeArtistEditorial([]db.ArtistEditorial{{
		ArtistKey: "dua lipa", ArtistNationality: &nat, FetchedAt: now,
	}}); err != nil {
		t.Fatalf("MergeArtistEditorial: %v", err)
	}

	srv := &Server{store: store}
	srv.WarmCatalog()

	// Rate track via HTTP handler and verify immediate visibility on next search
	rateBody, _ := json.Marshal(map[string]any{"trackId": "t1", "rating": 5})
	rrRate := httptest.NewRecorder()
	srv.handleWebRate(rrRate, httptest.NewRequest(http.MethodPost, "/api/v2/web/rate", bytes.NewReader(rateBody)))
	if rrRate.Code != http.StatusOK {
		t.Fatalf("rate status=%d body=%s", rrRate.Code, rrRate.Body.String())
	}

	rrMin := httptest.NewRecorder()
	srv.handleWebTracks(rrMin, httptest.NewRequest(http.MethodGet, "/api/v2/web/tracks?minRating=5", nil))
	var minResp struct {
		Total  int           `json:"total"`
		Tracks []webTrackDTO `json:"tracks"`
	}
	_ = json.Unmarshal(rrMin.Body.Bytes(), &minResp)
	if minResp.Total != 1 || minResp.Tracks[0].UserRating != 5 {
		t.Fatalf("expected rated track immediately after handleWebRate, got %+v", minResp)
	}

	// Commit another track and verify snapshot invalidates automatically
	if _, err := store.CommitScanDelta("lib1", []db.TrackRecord{{
		TrackKey:     "t2",
		LibraryID:    "lib1",
		RelativePath: "Artist/Song2.flac",
		Title:        "Song Two",
		Artist:       "Dua Lipa",
		AlbumArtist:  "Dua Lipa",
		Album:        "Debut",
		Duration:     210,
		Format:       "flac",
		ModifiedAt:   now,
	}}, nil, 2, 2000, 10); err != nil {
		t.Fatalf("CommitScanDelta 2: %v", err)
	}

	// Point-lookup detail endpoints
	rrTD := httptest.NewRecorder()
	srv.handleWebTrackDetail(rrTD, httptest.NewRequest(http.MethodGet, "/api/v2/web/track?id=t2", nil))
	if rrTD.Code != http.StatusOK {
		t.Fatalf("track detail status=%d body=%s", rrTD.Code, rrTD.Body.String())
	}
	var tdResp struct {
		Track           webTrackDTO         `json:"track"`
		AlbumEditorial  *db.AlbumEditorial  `json:"albumEditorial"`
		ArtistEditorial *db.ArtistEditorial `json:"artistEditorial"`
	}
	_ = json.Unmarshal(rrTD.Body.Bytes(), &tdResp)
	if tdResp.Track.ID != "t2" || tdResp.AlbumEditorial == nil || tdResp.ArtistEditorial == nil {
		t.Fatalf("unexpected track detail response: %+v", tdResp)
	}

	rrAD := httptest.NewRecorder()
	srv.handleWebAlbumDetail(rrAD, httptest.NewRequest(http.MethodGet, "/api/v2/web/album?key=debut", nil))
	if rrAD.Code != http.StatusOK {
		t.Fatalf("album detail status=%d body=%s", rrAD.Code, rrAD.Body.String())
	}
	var adResp struct {
		Tracks    []webTrackDTO      `json:"tracks"`
		Editorial *db.AlbumEditorial `json:"editorial"`
	}
	_ = json.Unmarshal(rrAD.Body.Bytes(), &adResp)
	if len(adResp.Tracks) != 2 || adResp.Editorial == nil || *adResp.Editorial.Label != "Warner" {
		t.Fatalf("unexpected album detail response: %+v", adResp)
	}

	rrArtD := httptest.NewRecorder()
	srv.handleWebArtistDetail(rrArtD, httptest.NewRequest(http.MethodGet, "/api/v2/web/artist?key="+url.QueryEscape("dua lipa"), nil))
	if rrArtD.Code != http.StatusOK {
		t.Fatalf("artist detail status=%d body=%s", rrArtD.Code, rrArtD.Body.String())
	}
	var artDResp struct {
		TrackCount int                 `json:"trackCount"`
		AlbumCount int                 `json:"albumCount"`
		Editorial  *db.ArtistEditorial `json:"editorial"`
	}
	_ = json.Unmarshal(rrArtD.Body.Bytes(), &artDResp)
	if artDResp.TrackCount != 2 || artDResp.AlbumCount != 1 || artDResp.Editorial == nil {
		t.Fatalf("unexpected artist detail response: %+v", artDResp)
	}
}

func BenchmarkWebTracksSearch20k(b *testing.B) {
	store, err := db.Open(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("db.Open: %v", err)
	}
	defer store.Close()
	if err := store.UpsertLibrary("lib1", "Music", "/music", 16); err != nil {
		b.Fatalf("UpsertLibrary: %v", err)
	}

	now := time.Now().UTC()
	const total = 20000
	tracks := make([]db.TrackRecord, total)
	for i := 0; i < total; i++ {
		artist := fmt.Sprintf("Artist %04d", i%500)
		album := fmt.Sprintf("Album %04d", i%1500)
		title := fmt.Sprintf("Track Title Number %d", i)
		if i < 20 {
			artist = "Dua Lipa"
			album = "Future Nostalgia"
			title = fmt.Sprintf("Levitating %d", i)
		}
		tracks[i] = db.TrackRecord{
			TrackKey:     fmt.Sprintf("trk-%05d", i),
			LibraryID:    "lib1",
			RelativePath: fmt.Sprintf("%s/%s/%05d.flac", artist, album, i),
			Title:        title,
			Artist:       artist,
			AlbumArtist:  artist,
			Album:        album,
			Duration:     200,
			Format:       "flac",
			ModifiedAt:   now,
		}
	}
	if _, err := store.CommitScanDelta("lib1", tracks, nil, total, 1000000, 10); err != nil {
		b.Fatalf("CommitScanDelta: %v", err)
	}

	srv := &Server{store: store}
	srv.WarmCatalog()

	b.Run("Exact_DuaLipa", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			rr := httptest.NewRecorder()
			srv.handleWebTracks(rr, httptest.NewRequest(http.MethodGet, "/api/v2/web/tracks?q=dua+lipa", nil))
			if rr.Code != http.StatusOK {
				b.Fatalf("status=%d", rr.Code)
			}
		}
	})

	b.Run("Fuzzy_DuaLippa", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			rr := httptest.NewRecorder()
			srv.handleWebTracks(rr, httptest.NewRequest(http.MethodGet, "/api/v2/web/tracks?q=dua+lippa", nil))
			if rr.Code != http.StatusOK {
				b.Fatalf("status=%d", rr.Code)
			}
		}
	})
}
