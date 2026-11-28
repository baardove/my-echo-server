package api

import (
	"encoding/json"
	"io"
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

	writeJSON(w, http.StatusOK, map[string]any{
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
	})
}

// handleSyncAnalysis supports bulk pull (GET ?since=<unix_ts>) and merge push (POST) of TrackAnalysis rows.
func (s *Server) handleSyncAnalysis(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			Analysis []db.TrackAnalysis `json:"analysis"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 32_000_000)).Decode(&req); err != nil {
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
		if err := json.NewDecoder(io.LimitReader(r.Body, 48_000_000)).Decode(&req); err != nil && err != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid ERSP sync payload"})
			return
		}
	} else {
		req.SinceUnix, _ = strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("since")), 10, 64)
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
		filtered := make([]db.SharedTrackStats, 0, len(stats))
		for _, st := range stats {
			if st.UpdatedAt.Unix() >= req.SinceUnix {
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
	albEd, _ := s.store.ListAlbumEditorial()
	if albEd == nil {
		albEd = []db.AlbumEditorial{}
	}
	artEd, _ := s.store.ListArtistEditorial()
	if artEd == nil {
		artEd = []db.ArtistEditorial{}
	}

	includePlaylists := true
	if req.IncludePlaylists != nil {
		includePlaylists = *req.IncludePlaylists
	}
	var playlists []db.SharedPlaylist
	if includePlaylists {
		playlists, _ = s.store.ListPlaylists(false)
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
