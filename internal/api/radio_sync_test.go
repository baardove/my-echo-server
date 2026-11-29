package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baardove/my-echo-server/internal/artwork"
	"github.com/baardove/my-echo-server/internal/config"
	"github.com/baardove/my-echo-server/internal/db"
	"github.com/baardove/my-echo-server/internal/party"
	"github.com/baardove/my-echo-server/internal/snapshot"
)

func newTestERSPServer(t *testing.T) (*Server, *db.Store, *artwork.Cache, string, string) {
	t.Helper()
	dir := t.TempDir()
	musicDir := filepath.Join(dir, "music")
	if err := os.MkdirAll(musicDir, 0o755); err != nil {
		t.Fatalf("mkdir music: %v", err)
	}
	store, err := db.Open(filepath.Join(dir, "echo.sqlite"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	artCache, err := artwork.NewCache(filepath.Join(dir, "artwork"))
	if err != nil {
		t.Fatalf("artwork.NewCache: %v", err)
	}
	snap, err := snapshot.NewBuilder(filepath.Join(dir, "shards"), store)
	if err != nil {
		t.Fatalf("snapshot.NewBuilder: %v", err)
	}
	cfg := &config.Config{
		ConfigDir:  dir,
		ServerName: "Test Echo NAS",
		PairingPIN: "123456",
		Libraries: []config.LibraryConfig{
			{ID: "music", Name: "MUSIC", Path: musicDir, ShardCount: 2},
		},
	}
	_ = store.UpsertLibrary("music", "MUSIC", musicDir, 2)
	partyEngine := party.NewEngine(cfg, store, artCache)
	srv := New(cfg, store, artCache, snap, nil, partyEngine, nil)
	return srv, store, artCache, musicDir, cfg.PairingPIN
}

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func decodeMaybeGzipResponse(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	var r io.Reader = rec.Body
	if strings.Contains(strings.ToLower(rec.Header().Get("Content-Encoding")), "gzip") {
		gzr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatalf("gunzip response: %v", err)
		}
		defer gzr.Close()
		r = gzr
	}
	if err := json.NewDecoder(r).Decode(dst); err != nil {
		t.Fatalf("decode response json: %v", err)
	}
}

func TestERSPProtocolHandshakeAndBidirectionalRadioSync(t *testing.T) {
	srv, store, _, _, pin := newTestERSPServer(t)
	handler := srv.Handler()

	t1 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(2 * time.Hour)
	rating4 := 4
	natNO := "Norwegian"
	if err := store.MergeTrackStats([]db.SharedTrackStats{
		{
			TrackID:              "tk-1",
			UserPlayCount:        10,
			LastPlayedAt:         &t1,
			UserRating:           &rating4,
			RatingUpdatedAt:      &t2,
			ArtistNationality:    &natNO,
			Audience:             []string{"Norwegian"},
			NationalityUpdatedAt: &t1,
			Tags:                 []string{"Pop", "Classic"},
			UpdatedAt:            t2,
		},
	}); err != nil {
		t.Fatalf("seed stats: %v", err)
	}
	if err := store.UpsertTrackAnalysis(db.TrackAnalysis{
		TrackKey:      "tk-1",
		BPM:           124.0,
		VocalStartSec: 12.5,
		VocalEndSec:   195.0,
		Energy:        0.82,
		LoudnessDB:    -13.5,
		PeakLinear:    0.8913,
		NormGainDB:    -0.5,
		Genre:         "Pop",
		Tags:          []string{"Pop", "Upbeat"},
		AnalyzedAt:    t1,
		Version:       2,
	}); err != nil {
		t.Fatalf("seed analysis: %v", err)
	}

	// 1. Handshake
	req := httptest.NewRequest(http.MethodGet, "/api/v2/sync/protocol", nil)
	req.Header.Set("X-Echo-Token", pin)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("protocol status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var proto map[string]any
	decodeMaybeGzipResponse(t, rec, &proto)
	if proto["protocol"] != "ERSP" || proto["protocolVersion"] != "1.0" {
		t.Fatalf("unexpected protocol header: %+v", proto)
	}

	// 2. Push RadioGC updates via POST /api/v2/sync/radio with plain JSON
	rating2 := 2
	natNOUS := "norway"
	origin := "Bergen, Norway"
	formed := 2013
	pushPayload := radioSyncRequest{
		ClientID:        "radiogc",
		ProtocolVersion: "1.0",
		TrackStats: []db.SharedTrackStats{
			{
				TrackID:              "tk-1",
				UserPlayCount:        15,
				LastPlayedAt:         &t2,
				UserRating:           &rating2,
				RatingUpdatedAt:      &t1, // older than Echo's t2
				ArtistNationality:    &natNOUS,
				Audience:             []string{"international"},
				NationalityUpdatedAt: &t2, // newer than Echo's t1
				Tags:                 []string{"pop", "80s", "Synthpop"}, // untimestamped -> case-insensitive union
				UpdatedAt:            t2,
			},
		},
		TrackAnalysis: []db.TrackAnalysis{
			{
				TrackKey:        "tk-1",
				OutroSilenceSec: 8.5,
				AudioFeatures: map[string]any{
					"danceability": 0.77,
					"valence":      0.64,
				},
				AnalyzedAt: t2,
				Version:    2,
			},
		},
		ArtistEditorial: []db.ArtistEditorial{
			{
				ArtistKey:         "kygo",
				ArtistNationality: &natNO,
				Audience:          []string{"International"},
				Origin:            &origin,
				FormedYear:        &formed,
				VerifiedFacts:     []string{"Pioneered tropical house in Bergen."},
				FetchedAt:         t2,
			},
		},
	}
	bodyBytes, _ := json.Marshal(pushPayload)
	syncReq := httptest.NewRequest(http.MethodPost, "/api/v2/sync/radio", bytes.NewReader(bodyBytes))
	syncReq.Header.Set("X-Echo-Token", pin)
	syncReq.Header.Set("Content-Type", "application/json")
	syncRec := httptest.NewRecorder()
	handler.ServeHTTP(syncRec, syncReq)
	if syncRec.Code != http.StatusOK {
		t.Fatalf("radio sync status = %d, body=%s", syncRec.Code, syncRec.Body.String())
	}

	var resp radioSyncResponse
	decodeMaybeGzipResponse(t, syncRec, &resp)
	if resp.Merged.TrackStats != 1 || resp.Merged.TrackAnalysis != 1 || resp.Merged.ArtistEditorial != 1 {
		t.Fatalf("unexpected merged counts: %+v", resp.Merged)
	}
	if len(resp.TrackStats) != 1 {
		t.Fatalf("expected 1 trackStat, got %d", len(resp.TrackStats))
	}
	st := resp.TrackStats[0]
	if st.UserPlayCount != 15 {
		t.Fatalf("expected max play count 15, got %d", st.UserPlayCount)
	}
	if st.UserRating == nil || *st.UserRating != 4 {
		t.Fatalf("expected Echo's newer 4-star rating to win, got %v", st.UserRating)
	}
	if st.ArtistNationality == nil || *st.ArtistNationality != "Norwegian" {
		t.Fatalf("expected normalized ArtistNationality 'Norwegian', got %v", st.ArtistNationality)
	}
	if len(st.Audience) != 1 || st.Audience[0] != "International" {
		t.Fatalf("expected newer normalized Audience [International], got %v", st.Audience)
	}
	// Untimestamped tags should union case-insensitively: Pop, Classic, 80s, Synthpop
	if len(st.Tags) != 4 {
		t.Fatalf("expected 4 unioned tags [Pop Classic 80s Synthpop], got %v", st.Tags)
	}

	// Verify merged TrackAnalysis kept Echo's BPM/PeakDB and merged RadioGC's OutroSilenceSec + AudioFeatures
	if len(resp.TrackAnalysis) != 1 {
		t.Fatalf("expected 1 trackAnalysis, got %d", len(resp.TrackAnalysis))
	}
	an := resp.TrackAnalysis[0]
	if an.BPM != 124.0 || an.PeakDB == 0 || an.IntroSilenceSec != 12.5 || an.OutroSilenceSec != 8.5 {
		t.Fatalf("unexpected merged analysis: %+v", an)
	}
	if an.AudioFeatures["danceability"] != 0.77 {
		t.Fatalf("expected merged audioFeatures danceability=0.77, got %+v", an.AudioFeatures)
	}

	// Verify sync client was recorded
	clients, err := store.ListSyncClients()
	if err != nil || len(clients) != 1 || clients[0].ClientID != "radiogc" || clients[0].TotalSyncs != 1 {
		t.Fatalf("expected recorded sync client radiogc, err=%v clients=%+v", err, clients)
	}
}

func TestERSPGzipPostAndIncrementalSinceUnixFiltering(t *testing.T) {
	srv, store, _, _, pin := newTestERSPServer(t)
	handler := srv.Handler()

	tOld := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	tCut := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)
	tNew := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	lblOld := "Old Label"
	lblNew := "New Label"
	sumOld := "Old Bio"
	sumNew := "New Bio"

	// Seed old + new rows across all 4 synced collections
	_ = store.MergeTrackStats([]db.SharedTrackStats{
		{TrackID: "old-tk", UserPlayCount: 1, UpdatedAt: tOld},
		{TrackID: "new-tk", UserPlayCount: 2, UpdatedAt: tNew},
	})
	_ = store.UpsertTrackAnalysis(db.TrackAnalysis{TrackKey: "old-tk", BPM: 100, AnalyzedAt: tOld})
	_ = store.UpsertTrackAnalysis(db.TrackAnalysis{TrackKey: "new-tk", BPM: 128, AnalyzedAt: tNew})
	_ = store.MergeAlbumEditorial([]db.AlbumEditorial{
		{AlbumKey: "old-alb", Label: &lblOld, FetchedAt: tOld},
		{AlbumKey: "new-alb", Label: &lblNew, FetchedAt: tNew},
	})
	_ = store.MergeArtistEditorial([]db.ArtistEditorial{
		{ArtistKey: "old-art", Summary: &sumOld, FetchedAt: tOld},
		{ArtistKey: "new-art", Summary: &sumNew, FetchedAt: tNew},
	})

	// 1. Gzipped POST /api/v2/sync/analysis
	anPayload, _ := json.Marshal(map[string]any{
		"analysis": []db.TrackAnalysis{
			{TrackKey: "gz-tk", BPM: 132.5, Energy: 0.9, AnalyzedAt: tNew},
		},
	})
	anReq := httptest.NewRequest(http.MethodPost, "/api/v2/sync/analysis", bytes.NewReader(gzipBytes(t, anPayload)))
	anReq.Header.Set("X-Echo-Token", pin)
	anReq.Header.Set("Content-Type", "application/json")
	anReq.Header.Set("Content-Encoding", "gzip")
	anRec := httptest.NewRecorder()
	handler.ServeHTTP(anRec, anReq)
	if anRec.Code != http.StatusOK {
		t.Fatalf("gzip POST /api/v2/sync/analysis status=%d body=%s", anRec.Code, anRec.Body.String())
	}

	// 2. Gzipped POST /api/v2/sync/radio with sinceUnix=tCut (should return ONLY new rows!)
	incFalse := false
	reqPayload, _ := json.Marshal(radioSyncRequest{
		ClientID:         "radiogc",
		ProtocolVersion:  "1.0",
		SinceUnix:        tCut.Unix(),
		IncludePlaylists: &incFalse,
	})
	syncReq := httptest.NewRequest(http.MethodPost, "/api/v2/sync/radio", bytes.NewReader(gzipBytes(t, reqPayload)))
	syncReq.Header.Set("X-Echo-Token", pin)
	syncReq.Header.Set("Content-Type", "application/json")
	syncReq.Header.Set("Content-Encoding", "gzip")
	syncReq.Header.Set("Accept-Encoding", "gzip")
	syncRec := httptest.NewRecorder()
	handler.ServeHTTP(syncRec, syncReq)
	if syncRec.Code != http.StatusOK {
		t.Fatalf("gzip POST /api/v2/sync/radio status=%d body=%s", syncRec.Code, syncRec.Body.String())
	}

	var resp radioSyncResponse
	decodeMaybeGzipResponse(t, syncRec, &resp)
	if len(resp.TrackStats) != 1 || resp.TrackStats[0].TrackID != "new-tk" {
		t.Fatalf("expected only new-tk in trackStats since %d, got %+v", tCut.Unix(), resp.TrackStats)
	}
	if len(resp.TrackAnalysis) != 2 { // new-tk + gz-tk
		t.Fatalf("expected 2 recent trackAnalysis rows, got %d: %+v", len(resp.TrackAnalysis), resp.TrackAnalysis)
	}
	if len(resp.AlbumEditorial) != 1 || resp.AlbumEditorial[0].AlbumKey != "new-alb" {
		t.Fatalf("expected only new-alb in albumEditorial since %d, got %+v", tCut.Unix(), resp.AlbumEditorial)
	}
	if len(resp.ArtistEditorial) != 1 || resp.ArtistEditorial[0].ArtistKey != "new-art" {
		t.Fatalf("expected only new-art in artistEditorial since %d, got %+v", tCut.Unix(), resp.ArtistEditorial)
	}
}

func TestArtworkAndTrackStreamRangeAndHeadSupport(t *testing.T) {
	srv, store, artCache, musicDir, pin := newTestERSPServer(t)
	handler := srv.Handler()

	// Create valid 1x1 PNG in artwork cache
	tinyPNG := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D,
		0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xDE, 0x00, 0x00, 0x00,
		0x0C, 0x49, 0x44, 0x41, 0x54, 0x08, 0xD7, 0x63, 0xF8, 0xCF, 0xC0, 0x00,
		0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xDD, 0x8D, 0xB0, 0x00, 0x00, 0x00,
		0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE, 0x42, 0x60, 0x82,
	}
	artHash := artCache.Store(tinyPNG)
	if artHash == "" {
		t.Fatalf("failed to store test artwork")
	}

	// HEAD /api/v1/artwork/{hash}
	hReq := httptest.NewRequest(http.MethodHead, "/api/v1/artwork/"+artHash+"?size=orig", nil)
	hReq.Header.Set("X-Echo-Token", pin)
	hRec := httptest.NewRecorder()
	handler.ServeHTTP(hRec, hReq)
	if hRec.Code != http.StatusOK || hRec.Header().Get("Accept-Ranges") != "bytes" || hRec.Body.Len() != 0 {
		t.Fatalf("HEAD artwork failed: status=%d accept-ranges=%q bodyLen=%d", hRec.Code, hRec.Header().Get("Accept-Ranges"), hRec.Body.Len())
	}

	// Range GET /api/v1/artwork/{hash}
	rReq := httptest.NewRequest(http.MethodGet, "/api/v1/artwork/"+artHash+"?size=orig", nil)
	rReq.Header.Set("X-Echo-Token", pin)
	rReq.Header.Set("Range", "bytes=0-15")
	rRec := httptest.NewRecorder()
	handler.ServeHTTP(rRec, rReq)
	if rRec.Code != http.StatusPartialContent || rRec.Body.Len() != 16 || !strings.HasPrefix(rRec.Header().Get("Content-Range"), "bytes 0-15/") {
		t.Fatalf("Range artwork failed: status=%d len=%d content-range=%q", rRec.Code, rRec.Body.Len(), rRec.Header().Get("Content-Range"))
	}

	// Create sample audio file and register TrackRecord
	relPath := "Artist/Album/test.mp3"
	fullPath := filepath.Join(musicDir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatal(err)
	}
	audioBytes := bytes.Repeat([]byte("ID3AUDIO"), 64)
	if err := os.WriteFile(fullPath, audioBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := store.CommitScanDelta("music", []db.TrackRecord{{
		TrackKey:     "track-stream-1",
		LibraryID:    "music",
		RelativePath: relPath,
		FileName:     "test.mp3",
		FileSize:     int64(len(audioBytes)),
		ModifiedAt:   time.Now().UTC(),
		Format:       "mp3",
		Title:        "Test Song",
		Artist:       "Artist",
		Album:        "Album",
		ShardID:      0,
	}}, nil, 1, int64(len(audioBytes)), 50)
	if err != nil {
		t.Fatalf("commit track: %v", err)
	}

	// Range GET /api/v1/catalog/track/{key}
	trReq := httptest.NewRequest(http.MethodGet, "/api/v1/catalog/track/track-stream-1", nil)
	trReq.Header.Set("X-Echo-Token", pin)
	trReq.Header.Set("Range", "bytes=0-31")
	trRec := httptest.NewRecorder()
	handler.ServeHTTP(trRec, trReq)
	if trRec.Code != http.StatusPartialContent || trRec.Body.Len() != 32 {
		t.Fatalf("Range stream failed: status=%d len=%d", trRec.Code, trRec.Body.Len())
	}

	// HEAD /api/v1/catalog/track/{key}?transcode=1 (defaults to 192 kbps)
	thReq := httptest.NewRequest(http.MethodHead, "/api/v1/catalog/track/track-stream-1?transcode=1", nil)
	thReq.Header.Set("X-Echo-Token", pin)
	thRec := httptest.NewRecorder()
	handler.ServeHTTP(thRec, thReq)
	if thRec.Code != http.StatusOK {
		t.Fatalf("HEAD transcode failed: status=%d", thRec.Code)
	}
	if got := thRec.Header().Get("X-Echo-Transcode-Bitrate"); got != "" && got != "192" {
		t.Fatalf("expected default transcode bitrate 192, got %q", got)
	}

	// HEAD /api/v1/catalog/track/{key}?transcode=1&bitrate=256
	th256Req := httptest.NewRequest(http.MethodHead, "/api/v1/catalog/track/track-stream-1?transcode=1&bitrate=256", nil)
	th256Req.Header.Set("X-Echo-Token", pin)
	th256Rec := httptest.NewRecorder()
	handler.ServeHTTP(th256Rec, th256Req)
	if th256Rec.Code != http.StatusOK {
		t.Fatalf("HEAD transcode 256 failed: status=%d", th256Rec.Code)
	}
	if got := th256Rec.Header().Get("X-Echo-Transcode-Bitrate"); got != "" && got != "256" {
		t.Fatalf("expected custom transcode bitrate 256, got %q", got)
	}
}

func TestAdminSyncTriggerCallsWebhookWithEchoToken(t *testing.T) {
	srv, _, _, _, pin := newTestERSPServer(t)
	handler := srv.Handler()

	var gotToken, gotEvent string
	var gotBody map[string]any
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Echo-Token")
		gotEvent = r.Header.Get("X-Echo-Event")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"started":true,"message":"RadioGC sync started"}`))
	}))
	defer hookSrv.Close()

	body, _ := json.Marshal(map[string]any{
		"webhookUrl": hookSrv.URL,
		"forceFull":  true,
		"saveUrl":    true,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v2/admin/sync/trigger", bytes.NewReader(body))
	req.Header.Set("X-Echo-Token", pin)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin sync trigger status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotToken != pin {
		t.Fatalf("expected X-Echo-Token %q on outbound webhook, got %q", pin, gotToken)
	}
	if gotEvent != "sync.manual" {
		t.Fatalf("expected X-Echo-Event sync.manual, got %q", gotEvent)
	}
	if gotBody["forceFull"] != true {
		t.Fatalf("expected forceFull=true in webhook body, got %+v", gotBody)
	}
	if srv.cfg.SyncWebhookURL != hookSrv.URL {
		t.Fatalf("expected saved SyncWebhookURL %q, got %q", hookSrv.URL, srv.cfg.SyncWebhookURL)
	}
}

func TestAdminSyncRemoteStatusFetchesLiveProgress(t *testing.T) {
	srv, _, _, _, pin := newTestERSPServer(t)
	handler := srv.Handler()

	var gotMethod, gotToken string
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotToken = r.Header.Get("X-Echo-Token")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"status":{"running":true,"phase":"upsert_tracks","progress":500,"total":1200,"elapsed_sec":7,"message":"Matching & syncing tracks (500/1,200 · 14 new · 486 matched)...","current_summary":{"tracksPulled":1200,"tracksCreated":14,"tracksUpdated":480,"tracksLinked":6,"tracksRemoved":0}}}`))
	}))
	defer hookSrv.Close()

	srv.cfg.SyncWebhookURL = hookSrv.URL
	req := httptest.NewRequest(http.MethodGet, "/api/v2/admin/sync/remote-status", nil)
	req.Header.Set("X-Echo-Token", pin)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("remote-status HTTP %d: %s", rec.Code, rec.Body.String())
	}
	if gotMethod != http.MethodGet || gotToken != pin {
		t.Fatalf("expected GET with X-Echo-Token=%q, got method=%q token=%q", pin, gotMethod, gotToken)
	}
	var out struct {
		OK         bool           `json:"ok"`
		Configured bool           `json:"configured"`
		Status     map[string]any `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !out.OK || !out.Configured || out.Status["running"] != true || out.Status["phase"] != "upsert_tracks" {
		t.Fatalf("unexpected remote-status payload: %+v", out)
	}
}

func TestAdminSyncStopSendsStopWebhook(t *testing.T) {
	srv, _, _, _, pin := newTestERSPServer(t)
	handler := srv.Handler()

	var gotEvent, gotToken string
	var gotBody map[string]any
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEvent = r.Header.Get("X-Echo-Event")
		gotToken = r.Header.Get("X-Echo-Token")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"stopping":true,"message":"Stop requested for RadioGC sync"}`))
	}))
	defer hookSrv.Close()

	srv.cfg.SyncWebhookURL = hookSrv.URL
	req := httptest.NewRequest(http.MethodPost, "/api/v2/admin/sync/stop", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("X-Echo-Token", pin)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin sync stop status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotToken != pin || gotEvent != "sync.stop" || gotBody["action"] != "stop" {
		t.Fatalf("unexpected stop webhook: token=%q event=%q body=%+v", gotToken, gotEvent, gotBody)
	}
}
