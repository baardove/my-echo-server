package db

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// SyncClientStatus records the latest ERSP v1 sync telemetry for an external client (e.g. RadioGC).
type SyncClientStatus struct {
	ClientID              string         `json:"clientId"`
	ProtocolVersion       string         `json:"protocolVersion"`
	RemoteAddr            string         `json:"remoteAddr,omitempty"`
	LastSyncAt            time.Time      `json:"lastSyncAt"`
	LastSinceUnix         int64          `json:"lastSinceUnix"`
	LastLibraryRevisions  map[string]int `json:"lastLibraryRevisions,omitempty"`
	MergedTrackStats      int            `json:"mergedTrackStats"`
	MergedTrackAnalysis   int            `json:"mergedTrackAnalysis"`
	MergedAlbumEditorial  int            `json:"mergedAlbumEditorial"`
	MergedArtistEditorial int            `json:"mergedArtistEditorial"`
	TotalSyncs            int            `json:"totalSyncs"`
}

const maxPrimaryGenreRunes = 50

var (
	dbGenreParenRe = regexp.MustCompile(`\(\d+\)\s*`)
	dbMultiSpaceRe = regexp.MustCompile(`\s+`)
)

// SanitizeString removes NUL bytes (\x00), joining NUL-separated multi-values with "; ".
func SanitizeString(s string) string {
	if !strings.ContainsRune(s, '\x00') {
		return strings.TrimSpace(s)
	}
	parts := strings.Split(s, "\x00")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(strings.ReplaceAll(p, "\x00", "")); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	return strings.Join(cleaned, "; ")
}

func SanitizeStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := SanitizeString(*p)
	if v == "" {
		return nil
	}
	return &v
}

func SanitizeStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, item := range in {
		for _, seg := range strings.Split(item, "\x00") {
			c := strings.TrimSpace(strings.ReplaceAll(seg, "\x00", ""))
			if c == "" {
				continue
			}
			k := strings.ToLower(c)
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// DedupeTagsCaseInsensitive merges tag slices into a NUL-free, case-insensitively deduplicated slice.
func DedupeTagsCaseInsensitive(groups ...[]string) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, grp := range groups {
		for _, raw := range grp {
			for _, seg := range strings.Split(raw, "\x00") {
				c := dbMultiSpaceRe.ReplaceAllString(strings.TrimSpace(strings.ReplaceAll(seg, "\x00", "")), " ")
				if c == "" {
					continue
				}
				k := strings.ToLower(c)
				if _, ok := seen[k]; ok {
					continue
				}
				seen[k] = struct{}{}
				out = append(out, c)
			}
		}
	}
	return out
}

func normalizeGenreAndTags(rawGenre string, existingTags []string) (string, []string) {
	hadMultiOrLong := strings.ContainsRune(rawGenre, '\x00') || len([]rune(strings.TrimSpace(rawGenre))) > maxPrimaryGenreRunes
	s := dbGenreParenRe.ReplaceAllString(rawGenre, ";")
	s = strings.ReplaceAll(s, "\x00", ";")
	s = strings.ReplaceAll(s, "|", ";")
	s = strings.ReplaceAll(s, " / ", ";")
	if strings.Contains(s, ",") {
		s = strings.ReplaceAll(s, ",", ";")
	}
	var tokens []string
	seen := make(map[string]struct{})
	for _, piece := range strings.Split(s, ";") {
		tok := dbMultiSpaceRe.ReplaceAllString(strings.TrimSpace(strings.ReplaceAll(piece, "\x00", "")), " ")
		tok = strings.Trim(tok, ";,|/ ")
		if tok == "" {
			continue
		}
		k := strings.ToLower(tok)
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		tokens = append(tokens, tok)
	}
	if len(tokens) > 1 {
		hadMultiOrLong = true
	}
	var primary string
	if len(tokens) > 0 {
		primary = tokens[0]
		runes := []rune(primary)
		if len(runes) > maxPrimaryGenreRunes {
			cut := string(runes[:maxPrimaryGenreRunes])
			if idx := strings.LastIndexAny(cut, " /-&"); idx >= maxPrimaryGenreRunes/2 {
				cut = cut[:idx]
			}
			primary = strings.TrimSpace(cut)
		}
	}
	if hadMultiOrLong {
		return primary, DedupeTagsCaseInsensitive(existingTags, tokens)
	}
	return primary, DedupeTagsCaseInsensitive(existingTags)
}

// SanitizeTrackRecord guarantees NUL-free strings and normalized Genre/Tags on every TrackRecord.
func SanitizeTrackRecord(tr *TrackRecord) {
	if tr == nil {
		return
	}
	tr.Title = SanitizeString(tr.Title)
	tr.Artist = SanitizeString(tr.Artist)
	tr.AlbumArtist = SanitizeString(tr.AlbumArtist)
	tr.Album = SanitizeString(tr.Album)
	tr.FileName = SanitizeString(tr.FileName)
	tr.RelativePath = strings.ReplaceAll(tr.RelativePath, "\x00", "")
	tr.Format = SanitizeString(tr.Format)
	tr.FileExtension = SanitizeString(tr.FileExtension)
	tr.ArtistNationality = SanitizeStringPtr(tr.ArtistNationality)
	tr.Audience = SanitizeStringSlice(tr.Audience)
	tr.LyricsRelativePath = SanitizeStringPtr(tr.LyricsRelativePath)
	rawGenre := ""
	if tr.Genre != nil {
		rawGenre = *tr.Genre
	}
	primary, tags := normalizeGenreAndTags(rawGenre, tr.Tags)
	if primary != "" {
		tr.Genre = &primary
	} else {
		tr.Genre = nil
	}
	tr.Tags = tags
}

// SanitizeTrackStats strips any NUL bytes and deduplicates tags/audience on SharedTrackStats.
func SanitizeTrackStats(st *SharedTrackStats) {
	if st == nil {
		return
	}
	st.TrackID = SanitizeString(st.TrackID)
	st.OnlineSource = SanitizeStringPtr(st.OnlineSource)
	st.ArtistNationality = SanitizeStringPtr(st.ArtistNationality)
	st.Audience = SanitizeStringSlice(st.Audience)
	st.Tags = DedupeTagsCaseInsensitive(st.Tags)
}

// SanitizeTrackAnalysis strips NUL bytes and normalizes genre/tags on TrackAnalysis.
func SanitizeTrackAnalysis(a *TrackAnalysis) {
	if a == nil {
		return
	}
	a.TrackKey = SanitizeString(a.TrackKey)
	if a.Genre != "" || len(a.Tags) > 0 {
		primary, tags := normalizeGenreAndTags(a.Genre, a.Tags)
		a.Genre = primary
		if tags == nil {
			tags = []string{}
		}
		a.Tags = tags
	}
}

// SanitizeAlbumEditorial strips NUL bytes from AlbumEditorial fields.
func SanitizeAlbumEditorial(ae *AlbumEditorial) {
	if ae == nil {
		return
	}
	ae.AlbumKey = strings.ToLower(SanitizeString(ae.AlbumKey))
	ae.ReleaseDate = SanitizeStringPtr(ae.ReleaseDate)
	ae.Label = SanitizeStringPtr(ae.Label)
	ae.Genres = DedupeTagsCaseInsensitive(ae.Genres)
	if ae.Genres == nil {
		ae.Genres = []string{}
	}
	ae.AlbumSummary = SanitizeStringPtr(ae.AlbumSummary)
	ae.ArtistSummary = SanitizeStringPtr(ae.ArtistSummary)
	ae.ArtistImageURL = SanitizeStringPtr(ae.ArtistImageURL)
	ae.ArtistNationality = SanitizeStringPtr(ae.ArtistNationality)
	ae.Audience = SanitizeStringSlice(ae.Audience)
}

// SanitizeArtistEditorial strips NUL bytes from ArtistEditorial fields.
func SanitizeArtistEditorial(ae *ArtistEditorial) {
	if ae == nil {
		return
	}
	ae.ArtistKey = strings.ToLower(SanitizeString(ae.ArtistKey))
	ae.Summary = SanitizeStringPtr(ae.Summary)
	ae.ImageURL = SanitizeStringPtr(ae.ImageURL)
	ae.ArtistNationality = SanitizeStringPtr(ae.ArtistNationality)
	ae.Audience = SanitizeStringSlice(ae.Audience)
	ae.Origin = SanitizeStringPtr(ae.Origin)
	ae.VerifiedFacts = SanitizeStringSlice(ae.VerifiedFacts)
}

// sanitizeLegacyNullTrackRows cleans any previously indexed SQLite rows that contain escaped or raw NUL bytes.
func (s *Store) sanitizeLegacyNullTrackRows() error {
	rows, err := s.sql.Query(`SELECT track_key, json FROM tracks WHERE instr(json, '\u0000') > 0 OR instr(json, char(0)) > 0`)
	if err != nil {
		return nil
	}
	type dirtyRow struct {
		key string
		raw string
	}
	var dirty []dirtyRow
	for rows.Next() {
		var d dirtyRow
		if err := rows.Scan(&d.key, &d.raw); err == nil {
			dirty = append(dirty, d)
		}
	}
	_ = rows.Close()
	if len(dirty) == 0 {
		return nil
	}
	tx, err := s.sql.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, d := range dirty {
		var tr TrackRecord
		if json.Unmarshal([]byte(d.raw), &tr) != nil {
			continue
		}
		SanitizeTrackRecord(&tr)
		if b, mErr := json.Marshal(tr); mErr == nil {
			if _, err = tx.Exec(`UPDATE tracks SET json = ? WHERE track_key = ?`, string(b), d.key); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// RecordSyncClient upserts ERSP v1 sync client status (incrementing totalSyncs).
func (s *Store) RecordSyncClient(st SyncClientStatus) error {
	st.ClientID = SanitizeString(st.ClientID)
	if st.ClientID == "" {
		st.ClientID = "unknown"
	}
	if st.ProtocolVersion == "" {
		st.ProtocolVersion = "1.0"
	}
	if st.LastSyncAt.IsZero() {
		st.LastSyncAt = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var existingRaw string
	if err := s.sql.QueryRow(`SELECT json FROM sync_clients WHERE client_id = ?`, st.ClientID).Scan(&existingRaw); err == nil {
		var prev SyncClientStatus
		if json.Unmarshal([]byte(existingRaw), &prev) == nil {
			st.TotalSyncs = prev.TotalSyncs + 1
		}
	}
	if st.TotalSyncs <= 0 {
		st.TotalSyncs = 1
	}
	raw, _ := json.Marshal(st)
	_, err := s.sql.Exec(`
		INSERT INTO sync_clients (client_id, last_sync_at, json) VALUES (?, ?, ?)
		ON CONFLICT(client_id) DO UPDATE SET last_sync_at=excluded.last_sync_at, json=excluded.json
	`, st.ClientID, st.LastSyncAt.Unix(), string(raw))
	return err
}

// ListSyncClients returns all known ERSP v1 sync clients ordered by most recent sync first.
func (s *Store) ListSyncClients() ([]SyncClientStatus, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, err := s.sql.Query(`SELECT json FROM sync_clients ORDER BY last_sync_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SyncClientStatus, 0)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var item SyncClientStatus
		if json.Unmarshal([]byte(raw), &item) == nil {
			out = append(out, item)
		}
	}
	return out, nil
}
