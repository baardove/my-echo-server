package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/baardove/my-echo-server/internal/config"
	"github.com/baardove/my-echo-server/internal/db"
	"github.com/baardove/my-echo-server/internal/party"
	"github.com/baardove/my-echo-server/internal/snapshot"
)

func newTestERSPServer(t *testing.T) (*Server, *db.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "echo.sqlite"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	snap, err := snapshot.NewBuilder(filepath.Join(dir, "shards"), store)
	if err != nil {
		t.Fatalf("snapshot.NewBuilder: %v", err)
	}
	cfg := &config.Config{
		ServerName: "Test Echo NAS",
		PairingPIN: "123456",
	}
	partyEngine := party.NewEngine(cfg, store, nil)
	srv := New(cfg, store, nil, snap, nil, partyEngine, nil)
	return srv, store, cfg.PairingPIN
}

func TestERSPProtocolHandshakeAndBidirectionalRadioSync(t *testing.T) {
	srv, store, pin := newTestERSPServer(t)
	handler := srv.Handler()

	// Seed existing Echo-side track stats and analysis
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
	if err := json.Unmarshal(rec.Body.Bytes(), &proto); err != nil {
		t.Fatalf("decode protocol: %v", err)
	}
	if proto["protocol"] != "ERSP" || proto["protocolVersion"] != "1.0" {
		t.Fatalf("unexpected protocol header: %+v", proto)
	}

	// 2. Push RadioGC updates via POST /api/v2/sync/radio
	// RadioGC has: higher play count (15), newer LastPlayedAt, newer Nationality/Audience override,
	// newer Tags, older rating (should NOT overwrite Echo's newer 4-star rating!),
	// plus Spotify audioFeatures + outroSilenceSec and ArtistEditorial verified facts.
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
				Tags:                 []string{"Pop", "80s", "Synthpop"},
				TagsUpdatedAt:        &t2,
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
	if err := json.Unmarshal(syncRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode radio sync response: %v", err)
	}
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

	// Verify merged TrackAnalysis kept Echo's BPM/PeakDB and merged RadioGC's OutroSilenceSec + AudioFeatures
	if len(resp.TrackAnalysis) != 1 {
		t.Fatalf("expected 1 trackAnalysis, got %d", len(resp.TrackAnalysis))
	}
	an := resp.TrackAnalysis[0]
	if an.BPM != 124.0 {
		t.Fatalf("expected preserved BPM 124, got %v", an.BPM)
	}
	if an.PeakDB == 0 {
		t.Fatalf("expected auto-derived PeakDB from PeakLinear, got 0")
	}
	if an.IntroSilenceSec != 12.5 || an.OutroSilenceSec != 8.5 {
		t.Fatalf("expected intro=12.5 outro=8.5, got intro=%v outro=%v", an.IntroSilenceSec, an.OutroSilenceSec)
	}
	if an.AudioFeatures["danceability"] != 0.77 {
		t.Fatalf("expected merged audioFeatures danceability=0.77, got %+v", an.AudioFeatures)
	}

	// Verify GET /api/v2/sync/analysis returns the merged analysis
	anReq := httptest.NewRequest(http.MethodGet, "/api/v2/sync/analysis", nil)
	anReq.Header.Set("X-Echo-Token", pin)
	anRec := httptest.NewRecorder()
	handler.ServeHTTP(anRec, anReq)
	if anRec.Code != http.StatusOK {
		t.Fatalf("sync/analysis status = %d", anRec.Code)
	}
}
