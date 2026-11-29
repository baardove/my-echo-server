package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/baardove/my-echo-server/internal/db"
	"github.com/baardove/my-echo-server/internal/editorial"
)

const (
	ERSPProtocolName    = "ERSP"
	ERSPProtocolVersion = "1.0"
)

// decodeRequestJSON decodes a JSON request body, transparently decompressing Content-Encoding: gzip.
// maxBytes bounds the decoded stream to guard against oversized payloads or zip bombs.
func decodeRequestJSON(r *http.Request, maxBytes int64, dst any) error {
	var body io.Reader = r.Body
	if strings.Contains(strings.ToLower(r.Header.Get("Content-Encoding")), "gzip") {
		gzr, err := gzip.NewReader(r.Body)
		if err != nil {
			return err
		}
		defer gzr.Close()
		body = gzr
	}
	return json.NewDecoder(io.LimitReader(body, maxBytes)).Decode(dst)
}

func ptrUnix(t *time.Time) int64 {
	if t == nil || t.IsZero() {
		return 0
	}
	return t.Unix()
}

func trackStatsModifiedUnix(st db.SharedTrackStats) int64 {
	best := int64(0)
	if !st.UpdatedAt.IsZero() && st.UpdatedAt.Unix() > best {
		best = st.UpdatedAt.Unix()
	}
	for _, tp := range []*time.Time{
		st.RatingUpdatedAt,
		st.NationalityUpdatedAt,
		st.TagsUpdatedAt,
		st.LastPlayedAt,
		st.OnlineFetchedAt,
	} {
		if u := ptrUnix(tp); u > best {
			best = u
		}
	}
	return best
}

func albumEditorialModifiedUnix(ae db.AlbumEditorial) int64 {
	best := int64(0)
	if !ae.FetchedAt.IsZero() {
		best = ae.FetchedAt.Unix()
	}
	if u := ptrUnix(ae.NationalityUpdatedAt); u > best {
		best = u
	}
	return best
}

func artistEditorialModifiedUnix(ae db.ArtistEditorial) int64 {
	best := int64(0)
	if !ae.FetchedAt.IsZero() {
		best = ae.FetchedAt.Unix()
	}
	if u := ptrUnix(ae.NationalityUpdatedAt); u > best {
		best = u
	}
	return best
}

// handleSyncProtocol returns ERSP v1 protocol capabilities, library revisions, and metadata counts.
func (s *Server) handleSyncProtocol(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	libs, _ := s.store.ListLibraries()
	if libs == nil {
		libs = []db.LibraryMeta{}
	}
	analysisList, _ := s.store.ListTrackAnalysis(0)
	statsList, _ := s.store.ListTrackStats()
	pls, _ := s.store.ListPlaylists(false)
	var edMeta any
	if s.snap != nil {
		edMeta = s.snap.GetEditorialMeta()
	}

	pubBase := s.activePublicBaseURL(r)
	tunnelActive := s.tunnel != nil && strings.TrimSpace(s.tunnel.ActiveBaseURL()) != ""
	syncEndpoint := ""
	if pubBase != "" {
		syncEndpoint = pubBase + "/api/v2/sync/radio"
	}

	writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
		"protocol":        ERSPProtocolName,
		"protocolVersion": ERSPProtocolVersion,
		"serverName":      s.cfg.ServerName,
		"serverKind":      "echo-server",
		"serverTime":      time.Now().UTC(),
		"publicBaseURL":   pubBase,
		"tunnelActive":    tunnelActive,
		"syncEndpoint":    syncEndpoint,
		"capabilities": []string{
			"index-v2",
			"delta-shards",
			"shared-state",
			"analysis-sync",
			"radio-sync-v1",
			"nationality-audience",
			"artwork-proxy",
			"track-transcode-mp3",
			"cloudflare-tunnel-sync",
		},
		"libraries":     libs,
		"analysisCount": len(analysisList),
		"statsCount":    len(statsList),
		"playlistCount": len(pls),
		"editorialMeta": edMeta,
		"transcodePolicy": func() map[string]any {
			en, kbps := s.cfg.EffectiveSyncTranscode()
			return map[string]any{
				"forceTranscode": en,
				"bitrateKbps":    kbps,
				"format":         "mp3",
			}
		}(),
	})
}

// handleSyncAnalysis supports bulk pull (GET ?since=<unix_ts>) and merge push (POST, plain or gzip) of TrackAnalysis rows.
func (s *Server) handleSyncAnalysis(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			Analysis []db.TrackAnalysis `json:"analysis"`
		}
		if err := decodeRequestJSON(r, 48_000_000, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid analysis JSON"})
			return
		}
		merged, err := s.store.MergeTrackAnalysis(req.Analysis)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"protocolVersion": ERSPProtocolVersion,
			"merged":          merged,
		})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST required"})
		return
	}

	sinceUnix, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("since")), 10, 64)
	list, err := s.store.ListTrackAnalysis(sinceUnix)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if list == nil {
		list = []db.TrackAnalysis{}
	}
	writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
		"protocol":        ERSPProtocolName,
		"protocolVersion": ERSPProtocolVersion,
		"serverTime":      time.Now().UTC(),
		"sinceUnix":       sinceUnix,
		"count":           len(list),
		"analysis":        list,
	})
}

type radioSyncRequest struct {
	ClientID         string                `json:"clientId"`
	ProtocolVersion  string                `json:"protocolVersion,omitempty"`
	PushedAt         *time.Time            `json:"pushedAt,omitempty"`
	SinceUnix        int64                 `json:"sinceUnix,omitempty"`
	IncludePlaylists *bool                 `json:"includePlaylists,omitempty"`
	TrackStats       []db.SharedTrackStats `json:"trackStats,omitempty"`
	TrackAnalysis    []db.TrackAnalysis    `json:"trackAnalysis,omitempty"`
	AlbumEditorial   []db.AlbumEditorial   `json:"albumEditorial,omitempty"`
	ArtistEditorial  []db.ArtistEditorial  `json:"artistEditorial,omitempty"`
}

type radioSyncMergedCounts struct {
	TrackStats      int `json:"trackStats"`
	TrackAnalysis   int `json:"trackAnalysis"`
	AlbumEditorial  int `json:"albumEditorial"`
	ArtistEditorial int `json:"artistEditorial"`
}

type radioSyncResponse struct {
	Protocol        string                 `json:"protocol"`
	ProtocolVersion string                 `json:"protocolVersion"`
	ServerName      string                 `json:"serverName"`
	ServerTime      time.Time              `json:"serverTime"`
	Libraries       []db.LibraryMeta       `json:"libraries"`
	Merged          radioSyncMergedCounts  `json:"merged"`
	TrackStats      []db.SharedTrackStats  `json:"trackStats"`
	TrackAnalysis   []db.TrackAnalysis     `json:"trackAnalysis"`
	AlbumRatings    []db.SharedAlbumRating `json:"albumRatings"`
	AlbumEditorial  []db.AlbumEditorial    `json:"albumEditorial"`
	ArtistEditorial []db.ArtistEditorial   `json:"artistEditorial"`
	Playlists       []db.SharedPlaylist    `json:"playlists,omitempty"`
}

// handleRadioSync implements the ERSP v1 bidirectional metadata, analysis, stats & editorial sync endpoint.
func (s *Server) handleRadioSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST required"})
		return
	}

	var req radioSyncRequest
	if r.Method == http.MethodPost {
		if err := decodeRequestJSON(r, 64_000_000, &req); err != nil && err != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid ERSP sync payload"})
			return
		}
		if req.SinceUnix == 0 {
			if q := strings.TrimSpace(r.URL.Query().Get("since")); q != "" {
				req.SinceUnix, _ = strconv.ParseInt(q, 10, 64)
			}
		}
	} else {
		req.SinceUnix, _ = strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("since")), 10, 64)
		req.ClientID = strings.TrimSpace(r.URL.Query().Get("clientId"))
	}

	var merged radioSyncMergedCounts
	editorialChanged := false

	if len(req.TrackStats) > 0 {
		for i := range req.TrackStats {
			if req.TrackStats[i].ArtistNationality != nil {
				norm := editorial.NormalizeNationality(*req.TrackStats[i].ArtistNationality)
				if norm == "" {
					req.TrackStats[i].ArtistNationality = nil
				} else {
					req.TrackStats[i].ArtistNationality = &norm
				}
			}
			if len(req.TrackStats[i].Audience) > 0 {
				req.TrackStats[i].Audience = editorial.NormalizeAudienceList(req.TrackStats[i].Audience)
			}
		}
		if err := s.store.MergeTrackStats(req.TrackStats); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to merge trackStats: " + err.Error()})
			return
		}
		merged.TrackStats = len(req.TrackStats)
	}

	if len(req.TrackAnalysis) > 0 {
		n, err := s.store.MergeTrackAnalysis(req.TrackAnalysis)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to merge trackAnalysis: " + err.Error()})
			return
		}
		merged.TrackAnalysis = n
	}

	if len(req.AlbumEditorial) > 0 {
		for i := range req.AlbumEditorial {
			if req.AlbumEditorial[i].ArtistNationality != nil {
				norm := editorial.NormalizeNationality(*req.AlbumEditorial[i].ArtistNationality)
				if norm == "" {
					req.AlbumEditorial[i].ArtistNationality = nil
				} else {
					req.AlbumEditorial[i].ArtistNationality = &norm
				}
			}
			if len(req.AlbumEditorial[i].Audience) > 0 {
				req.AlbumEditorial[i].Audience = editorial.NormalizeAudienceList(req.AlbumEditorial[i].Audience)
			}
		}
		if err := s.store.MergeAlbumEditorial(req.AlbumEditorial); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to merge albumEditorial: " + err.Error()})
			return
		}
		merged.AlbumEditorial = len(req.AlbumEditorial)
		editorialChanged = true
	}

	if len(req.ArtistEditorial) > 0 {
		for i := range req.ArtistEditorial {
			if req.ArtistEditorial[i].ArtistNationality != nil {
				norm := editorial.NormalizeNationality(*req.ArtistEditorial[i].ArtistNationality)
				if norm == "" {
					req.ArtistEditorial[i].ArtistNationality = nil
				} else {
					req.ArtistEditorial[i].ArtistNationality = &norm
				}
			}
			if len(req.ArtistEditorial[i].Audience) > 0 {
				req.ArtistEditorial[i].Audience = editorial.NormalizeAudienceList(req.ArtistEditorial[i].Audience)
			}
		}
		if err := s.store.MergeArtistEditorial(req.ArtistEditorial); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to merge artistEditorial: " + err.Error()})
			return
		}
		merged.ArtistEditorial = len(req.ArtistEditorial)
		editorialChanged = true
	}

	if editorialChanged && s.snap != nil {
		_, _ = s.snap.BuildEditorialBundle()
	}

	libs, _ := s.store.ListLibraries()
	if libs == nil {
		libs = []db.LibraryMeta{}
	}
	stats, _ := s.store.ListTrackStats()
	if stats == nil {
		stats = []db.SharedTrackStats{}
	}
	if req.SinceUnix > 0 {
		filtered := make([]db.SharedTrackStats, 0)
		for _, st := range stats {
			if trackStatsModifiedUnix(st) >= req.SinceUnix {
				filtered = append(filtered, st)
			}
		}
		stats = filtered
	}
	analyses, _ := s.store.ListTrackAnalysis(req.SinceUnix)
	if analyses == nil {
		analyses = []db.TrackAnalysis{}
	}
	albRatings, _ := s.store.ListAlbumRatings(false)
	if albRatings == nil {
		albRatings = []db.SharedAlbumRating{}
	}
	if req.SinceUnix > 0 {
		filtered := make([]db.SharedAlbumRating, 0)
		for _, ar := range albRatings {
			if ar.UpdatedAt.Unix() >= req.SinceUnix {
				filtered = append(filtered, ar)
			}
		}
		albRatings = filtered
	}
	albEd, _ := s.store.ListAlbumEditorial()
	if albEd == nil {
		albEd = []db.AlbumEditorial{}
	}
	if req.SinceUnix > 0 {
		filtered := make([]db.AlbumEditorial, 0)
		for _, ae := range albEd {
			if albumEditorialModifiedUnix(ae) >= req.SinceUnix {
				filtered = append(filtered, ae)
			}
		}
		albEd = filtered
	}
	artEd, _ := s.store.ListArtistEditorial()
	if artEd == nil {
		artEd = []db.ArtistEditorial{}
	}
	if req.SinceUnix > 0 {
		filtered := make([]db.ArtistEditorial, 0)
		for _, ae := range artEd {
			if artistEditorialModifiedUnix(ae) >= req.SinceUnix {
				filtered = append(filtered, ae)
			}
		}
		artEd = filtered
	}

	includePlaylists := true
	if req.IncludePlaylists != nil {
		includePlaylists = *req.IncludePlaylists
	}
	var playlists []db.SharedPlaylist
	if includePlaylists {
		playlists, _ = s.store.ListPlaylists(false)
	}

	// Record client sync status for Admin UI & operational visibility
	clientID := strings.TrimSpace(req.ClientID)
	if clientID != "" || r.Method == http.MethodPost {
		if clientID == "" {
			clientID = "ersp-client"
		}
		protoVer := strings.TrimSpace(req.ProtocolVersion)
		if protoVer == "" {
			protoVer = ERSPProtocolVersion
		}
		libRevs := make(map[string]int, len(libs))
		for _, l := range libs {
			libRevs[l.ID] = l.CurrentRevision
		}
		_ = s.store.RecordSyncClient(db.SyncClientStatus{
			ClientID:              clientID,
			ProtocolVersion:       protoVer,
			RemoteAddr:            clientIPKey(r),
			LastSyncAt:            time.Now().UTC(),
			LastSinceUnix:         req.SinceUnix,
			LastLibraryRevisions:  libRevs,
			MergedTrackStats:      merged.TrackStats,
			MergedTrackAnalysis:   merged.TrackAnalysis,
			MergedAlbumEditorial:  merged.AlbumEditorial,
			MergedArtistEditorial: merged.ArtistEditorial,
		})
		log.Printf("[ersp] sync client=%s since=%d merged=(stats:%d analysis:%d albumEd:%d artistEd:%d) returned=(stats:%d analysis:%d albumEd:%d artistEd:%d)",
			clientID, req.SinceUnix, merged.TrackStats, merged.TrackAnalysis, merged.AlbumEditorial, merged.ArtistEditorial,
			len(stats), len(analyses), len(albEd), len(artEd))
	}

	writeMaybeGzipJSON(w, r, http.StatusOK, radioSyncResponse{
		Protocol:        ERSPProtocolName,
		ProtocolVersion: ERSPProtocolVersion,
		ServerName:      s.cfg.ServerName,
		ServerTime:      time.Now().UTC(),
		Libraries:       libs,
		Merged:          merged,
		TrackStats:      stats,
		TrackAnalysis:   analyses,
		AlbumRatings:    albRatings,
		AlbumEditorial:  albEd,
		ArtistEditorial: artEd,
		Playlists:       playlists,
	})
}

// handleAdminSyncTrigger lets an admin trigger an outbound ERSP v1 sync webhook
// (e.g. RadioGC's POST /api/echo-sync/webhook) directly from Echo Server's #server UI.
func (s *Server) handleAdminSyncTrigger(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req struct {
		WebhookURL           string `json:"webhookUrl"`
		ForceFull            bool   `json:"forceFull"`
		SaveURL              bool   `json:"saveUrl"`
		ForceTranscode       *bool  `json:"forceTranscode"`
		TranscodeBitrateKbps *int   `json:"transcodeBitrateKbps"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16_384)).Decode(&req); err != nil && err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}

	cfgDirty := false
	if req.ForceTranscode != nil {
		b := *req.ForceTranscode
		s.cfg.SyncForceTranscode = &b
		cfgDirty = true
	}
	if req.TranscodeBitrateKbps != nil {
		kbps := *req.TranscodeBitrateKbps
		if kbps < 64 {
			kbps = 64
		}
		if kbps > 320 {
			kbps = 320
		}
		s.cfg.SyncTranscodeBitrateKbps = kbps
		cfgDirty = true
	}

	targetURL := strings.TrimSpace(req.WebhookURL)
	if targetURL != "" {
		if req.SaveURL || strings.TrimSpace(s.cfg.SyncWebhookURL) == "" {
			s.cfg.SyncWebhookURL = targetURL
			cfgDirty = true
		}
	} else {
		targetURL = strings.TrimSpace(s.cfg.SyncWebhookURL)
	}
	if cfgDirty {
		_ = s.cfg.Save()
	}
	if targetURL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "No Sync Webhook URL configured — enter RadioGC's webhook URL (e.g. https://radiograncanaria.com/api/echo-sync/webhook) first.",
		})
		return
	}
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		targetURL = "https://" + targetURL
	}

	syncTranscodeEnabled, syncTranscodeBitrate := s.cfg.EffectiveSyncTranscode()
	libs, _ := s.store.ListLibraries()
	payload := map[string]any{
		"event":                "sync.manual",
		"protocol":             ERSPProtocolName,
		"protocolVersion":      ERSPProtocolVersion,
		"serverName":           s.cfg.ServerName,
		"publicBaseURL":        s.activePublicBaseURL(r),
		"forceFull":            req.ForceFull,
		"force_full":           req.ForceFull,
		"background":           true,
		"transcodeMp3":         syncTranscodeEnabled,
		"transcodeBitrateKbps": syncTranscodeBitrate,
		"libraries":            libs,
		"timestamp":            time.Now().UTC(),
	}
	rawBody, _ := json.Marshal(payload)

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(rawBody))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid webhook URL: " + err.Error()})
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "my-echo-server/ersp-v1")
	httpReq.Header.Set("X-Echo-Event", "sync.manual")
	if pin := strings.TrimSpace(s.cfg.PairingPIN); pin != "" {
		httpReq.Header.Set("X-Echo-Token", pin)
	}

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		log.Printf("[ersp-trigger] POST %s failed: %v", targetURL, err)
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":         false,
			"webhookUrl": targetURL,
			"error":      "Could not reach sync target: " + err.Error(),
		})
		return
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 65_536))
	var remoteAny any
	if len(respBytes) > 0 {
		if json.Unmarshal(respBytes, &remoteAny) != nil {
			remoteAny = strings.TrimSpace(string(respBytes))
		}
	}

	if resp.StatusCode >= 300 {
		errMsg := fmt.Sprintf("Remote sync target returned HTTP %d", resp.StatusCode)
		if m, ok := remoteAny.(map[string]any); ok {
			if det, ok := m["detail"].(string); ok && det != "" {
				errMsg = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, det)
			} else if eStr, ok := m["error"].(string); ok && eStr != "" {
				errMsg = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, eStr)
			}
		}
		log.Printf("[ersp-trigger] POST %s -> %s", targetURL, errMsg)
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":           false,
			"webhookUrl":   targetURL,
			"remoteStatus": resp.StatusCode,
			"remote":       remoteAny,
			"error":        errMsg,
		})
		return
	}

	log.Printf("[ersp-trigger] POST %s (forceFull=%v) -> HTTP %d", targetURL, req.ForceFull, resp.StatusCode)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"webhookUrl":   targetURL,
		"forceFull":    req.ForceFull,
		"remoteStatus": resp.StatusCode,
		"remote":       remoteAny,
		"message":      "Sync triggered on remote client!",
	})
}

// handleAdminSyncRemoteStatus polls the configured ERSP v1 sync webhook URL (GET with X-Echo-Token)
// so Echo Server's #server UI can show live sync phase, progress, new tracks, matched tracks, etc.
func (s *Server) handleAdminSyncRemoteStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET required"})
		return
	}
	targetURL := strings.TrimSpace(r.URL.Query().Get("webhookUrl"))
	if targetURL == "" {
		targetURL = strings.TrimSpace(s.cfg.SyncWebhookURL)
	}
	if targetURL == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"configured": false,
		})
		return
	}
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		targetURL = "https://" + targetURL
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         false,
			"configured": true,
			"webhookUrl": targetURL,
			"error":      "Invalid webhook URL: " + err.Error(),
		})
		return
	}
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("User-Agent", "my-echo-server/ersp-v1")
	if pin := strings.TrimSpace(s.cfg.PairingPIN); pin != "" {
		httpReq.Header.Set("X-Echo-Token", pin)
	}

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         false,
			"configured": true,
			"webhookUrl": targetURL,
			"error":      "Could not reach remote sync status: " + err.Error(),
		})
		return
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 131_072))
	var remoteMap map[string]any
	_ = json.Unmarshal(respBytes, &remoteMap)

	if resp.StatusCode >= 300 {
		errMsg := fmt.Sprintf("Remote status returned HTTP %d", resp.StatusCode)
		if remoteMap != nil {
			if det, ok := remoteMap["detail"].(string); ok && det != "" {
				errMsg = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, det)
			} else if eStr, ok := remoteMap["error"].(string); ok && eStr != "" {
				errMsg = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, eStr)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           false,
			"configured":   true,
			"webhookUrl":   targetURL,
			"remoteStatus": resp.StatusCode,
			"error":        errMsg,
		})
		return
	}

	var statusObj any = remoteMap
	if remoteMap != nil {
		if st, ok := remoteMap["status"]; ok {
			statusObj = st
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"configured":   true,
		"webhookUrl":   targetURL,
		"remoteStatus": resp.StatusCode,
		"status":       statusObj,
	})
}

// handleAdminSyncStop requests cooperative cancellation of a currently running remote ERSP v1 sync
// by sending an authenticated POST {event: "sync.stop", action: "stop"} to the configured webhook URL.
func (s *Server) handleAdminSyncStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req struct {
		WebhookURL string `json:"webhookUrl"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 8_192)).Decode(&req)

	targetURL := strings.TrimSpace(req.WebhookURL)
	if targetURL == "" {
		targetURL = strings.TrimSpace(s.cfg.SyncWebhookURL)
	}
	if targetURL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "No Sync Webhook URL configured"})
		return
	}
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		targetURL = "https://" + targetURL
	}

	rawBody, _ := json.Marshal(map[string]any{
		"event":     "sync.stop",
		"action":    "stop",
		"timestamp": time.Now().UTC(),
	})

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(rawBody))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid webhook URL: " + err.Error()})
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "my-echo-server/ersp-v1")
	httpReq.Header.Set("X-Echo-Event", "sync.stop")
	if pin := strings.TrimSpace(s.cfg.PairingPIN); pin != "" {
		httpReq.Header.Set("X-Echo-Token", pin)
	}

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		log.Printf("[ersp-stop] POST %s failed: %v", targetURL, err)
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":         false,
			"webhookUrl": targetURL,
			"error":      "Could not reach sync target: " + err.Error(),
		})
		return
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 65_536))
	var remoteAny any
	if len(respBytes) > 0 && json.Unmarshal(respBytes, &remoteAny) != nil {
		remoteAny = strings.TrimSpace(string(respBytes))
	}

	if resp.StatusCode >= 300 {
		errMsg := fmt.Sprintf("Remote sync target returned HTTP %d", resp.StatusCode)
		if m, ok := remoteAny.(map[string]any); ok {
			if det, ok := m["detail"].(string); ok && det != "" {
				errMsg = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, det)
			} else if eStr, ok := m["error"].(string); ok && eStr != "" {
				errMsg = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, eStr)
			}
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":           false,
			"webhookUrl":   targetURL,
			"remoteStatus": resp.StatusCode,
			"remote":       remoteAny,
			"error":        errMsg,
		})
		return
	}

	log.Printf("[ersp-stop] POST %s -> HTTP %d", targetURL, resp.StatusCode)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"webhookUrl":   targetURL,
		"remoteStatus": resp.StatusCode,
		"remote":       remoteAny,
		"message":      "Stop requested on remote sync client",
	})
}
