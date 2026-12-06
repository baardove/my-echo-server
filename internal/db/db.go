package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

// CanonicalPlaylistID normalizes valid UUID playlist IDs to canonical UPPERCASE
// (matching Apple/Swift UUID.uuidString) so case-sensitive SQLite primary keys never
// store duplicate lowercase/uppercase rows for the same playlist across server & Mac sync.
func CanonicalPlaylistID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if u, err := uuid.Parse(trimmed); err == nil {
		return strings.ToUpper(u.String())
	}
	return trimmed
}

// NewPlaylistID returns a canonical uppercase UUID string for newly created playlists.
func NewPlaylistID() string {
	return strings.ToUpper(uuid.NewString())
}

// TrackRecord is the canonical indexed track stored on My Echo Server and distributed in shards/deltas.
type TrackRecord struct {
	TrackKey           string     `json:"trackKey"`
	LegacyID           string     `json:"legacyId,omitempty"`
	LibraryID          string     `json:"libraryId"`
	RelativePath       string     `json:"relativePath"`
	FileName           string     `json:"fileName"`
	FileSize           int64      `json:"fileSize"`
	ModifiedAt         time.Time  `json:"modifiedAt"`
	AddedAt            *time.Time `json:"addedAt,omitempty"`
	Format             string     `json:"format"`
	FileExtension      string     `json:"fileExtension"`
	Title              string     `json:"title"`
	Artist             string     `json:"artist"`
	AlbumArtist        string     `json:"albumArtist"`
	Album              string     `json:"album"`
	TrackNumber        *int       `json:"trackNumber,omitempty"`
	DiscNumber         *int       `json:"discNumber,omitempty"`
	Year               *int       `json:"year,omitempty"`
	Genre                *string    `json:"genre,omitempty"`
	ArtistNationality    *string    `json:"artistNationality,omitempty"`
	Audience             []string   `json:"audience,omitempty"`
	NationalityUpdatedAt *time.Time `json:"nationalityUpdatedAt,omitempty"`
	Tags                 []string   `json:"tags,omitempty"`
	Duration           float64    `json:"duration"`
	SampleRate         *int       `json:"sampleRate,omitempty"`
	BitDepth           *int       `json:"bitDepth,omitempty"`
	Bitrate            *int       `json:"bitrate,omitempty"`
	ArtworkHash        *string    `json:"artworkHash,omitempty"`
	HasEmbeddedArtwork bool       `json:"hasEmbeddedArtwork"`
	LyricsRelativePath *string    `json:"lyricsRelativePath,omitempty"`
	ShardID            int        `json:"shardId"`
}

// EffectiveID returns LegacyID if configured so existing Mac playlists/ratings match 1:1, else TrackKey.
func (t TrackRecord) EffectiveID() string {
	if t.LegacyID != "" {
		return t.LegacyID
	}
	return t.TrackKey
}

// ShardMeta describes one pre-built compressed index shard.
type ShardMeta struct {
	LibraryID         string `json:"libraryId"`
	ShardID           int    `json:"shardId"`
	SHA256            string `json:"sha256"`
	TrackCount        int    `json:"trackCount"`
	CompressedBytes   int64  `json:"compressedBytes"`
	UncompressedBytes int64  `json:"uncompressedBytes"`
	UpdatedAtRevision int    `json:"updatedAtRevision"`
}

// LibraryMeta tracks revision & counts for one mounted library.
type LibraryMeta struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	RootPath        string     `json:"rootPath"`
	ShardCount      int        `json:"shardCount"`
	CurrentRevision int        `json:"currentRevision"`
	MinDeltaRev     int        `json:"minDeltaRevision"`
	TrackCount      int        `json:"trackCount"`
	TotalBytes      int64      `json:"totalBytes"`
	LastScannedAt   *time.Time `json:"lastScannedAt,omitempty"`
}

// DeltaEntry captures one track change at a given revision.
type DeltaEntry struct {
	Revision     int          `json:"revision"`
	Op           string       `json:"op"` // "upsert" or "delete"
	TrackKey     string       `json:"trackKey"`
	RelativePath string       `json:"relativePath,omitempty"`
	Track        *TrackRecord `json:"track,omitempty"`
}

// MissingTrackIDPrefix marks placeholder entries inside SharedPlaylist.TrackIDs that retain
// original playlist order for missing tracks while being skipped on playback, DJ, and sync.
const MissingTrackIDPrefix = "missing:"

// IsMissingTrackID reports whether a playlist trackID entry is a retained missing-track placeholder.
func IsMissingTrackID(id string) bool {
	return len(id) >= len(MissingTrackIDPrefix) && id[:len(MissingTrackIDPrefix)] == MissingTrackIDPrefix
}

// MissingTrack retains metadata and Lidarr auto-search state for an unavailable playlist track.
type MissingTrack struct {
	ID                 string     `json:"id"`
	Title              string     `json:"title"`
	Artist             string     `json:"artist"`
	Album              string     `json:"album,omitempty"`
	Duration           float64    `json:"duration,omitempty"`
	SpotifyTrackID     string     `json:"spotifyTrackID,omitempty"`
	SpotifyURI         string     `json:"spotifyURI,omitempty"`
	ArtworkURL         string     `json:"artworkURL,omitempty"`
	LidarrStatus       string     `json:"lidarrStatus,omitempty"` // "missing"|"searching"|"ordered"|"notFound"|"failed"
	LidarrAlbumTitle   string     `json:"lidarrAlbumTitle,omitempty"`
	LidarrAlbumID      int        `json:"lidarrAlbumID,omitempty"`
	LidarrStatusDetail string     `json:"lidarrStatusDetail,omitempty"`
	LastSearchedAt     *time.Time `json:"lastSearchedAt,omitempty"`
}

// SharedPlaylist is synced across Mac, Server, and Apple TV.
type SharedPlaylist struct {
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	Description       string         `json:"description"`
	TrackIDs          []string       `json:"trackIDs"`
	MissingTracks     []MissingTrack `json:"missingTracks,omitempty"`
	SpotifyPlaylistID string         `json:"spotifyPlaylistID,omitempty"`
	SpotifySourceURL  string         `json:"spotifySourceURL,omitempty"`
	CreatedAt         time.Time      `json:"createdAt"`
	UpdatedAt         time.Time      `json:"updatedAt"`
	Deleted           bool           `json:"deleted,omitempty"`
}

// PlayableTrackIDs returns only real local track IDs, skipping missing-track placeholders.
func (p SharedPlaylist) PlayableTrackIDs() []string {
	out := make([]string, 0, len(p.TrackIDs))
	for _, tid := range p.TrackIDs {
		if !IsMissingTrackID(tid) {
			out = append(out, tid)
		}
	}
	return out
}

// SharedTrackStats mirrors EchoCore TrackStats plus ERSP v1 shared radio metadata.
type SharedTrackStats struct {
	TrackID              string     `json:"trackID"`
	UserPlayCount        int        `json:"userPlayCount"`
	LastPlayedAt         *time.Time `json:"lastPlayedAt,omitempty"`
	UserRating           *int       `json:"userRating,omitempty"`
	RatingUpdatedAt      *time.Time `json:"ratingUpdatedAt,omitempty"`
	OnlinePopularity     *int       `json:"onlinePopularity,omitempty"`
	OnlinePlayCount      *int       `json:"onlinePlayCount,omitempty"`
	OnlineListeners      *int       `json:"onlineListeners,omitempty"`
	OnlineSource         *string    `json:"onlineSource,omitempty"`
	OnlineFetchedAt      *time.Time `json:"onlineFetchedAt,omitempty"`
	ArtistNationality    *string    `json:"artistNationality,omitempty"`
	Audience             []string   `json:"audience,omitempty"`
	NationalityUpdatedAt *time.Time `json:"nationalityUpdatedAt,omitempty"`
	Tags                 []string   `json:"tags,omitempty"`
	TagsUpdatedAt        *time.Time `json:"tagsUpdatedAt,omitempty"`
	UpdatedAt            time.Time  `json:"updatedAt"`
}

// SharedAlbumRating mirrors EchoCore AlbumUserRating.
type SharedAlbumRating struct {
	AlbumKey  string    `json:"albumKey"`
	Rating    int       `json:"rating"`
	UpdatedAt time.Time `json:"updatedAt"`
	Deleted   bool      `json:"deleted,omitempty"`
}

// SharedPodcastFeed mirrors WirelessSyncPodcastFeed.
type SharedPodcastFeed struct {
	ID                    string    `json:"id"`
	Title                 string    `json:"title"`
	Author                string    `json:"author"`
	Description           string    `json:"description"`
	FeedURL               string    `json:"feedURL"`
	ArtworkURL            *string   `json:"artworkURL,omitempty"`
	ArtworkHash           *string   `json:"artworkHash,omitempty"`
	EpisodesToKeep        int       `json:"episodesToKeep"`
	IsSelectedForAutoSync bool      `json:"isSelectedForAutoSync"`
	UpdatedAt             time.Time `json:"updatedAt"`
	Deleted               bool      `json:"deleted,omitempty"`
}

// AlbumEditorial mirrors EchoCore AlbumEditorialInfo.
type AlbumEditorial struct {
	AlbumKey             string     `json:"albumKey"`
	ReleaseDate          *string    `json:"releaseDate,omitempty"`
	Label                *string    `json:"label,omitempty"`
	Genres               []string   `json:"genres"`
	AlbumFans            *int       `json:"albumFans,omitempty"`
	ArtistFans           *int       `json:"artistFans,omitempty"`
	ArtistAlbumCount     *int       `json:"artistAlbumCount,omitempty"`
	AlbumSummary         *string    `json:"albumSummary,omitempty"`
	ArtistSummary        *string    `json:"artistSummary,omitempty"`
	ArtistImageURL       *string    `json:"artistImageURL,omitempty"`
	ArtistNationality    *string    `json:"artistNationality,omitempty"`
	Audience             []string   `json:"audience,omitempty"`
	NationalityUpdatedAt *time.Time `json:"nationalityUpdatedAt,omitempty"`
	FetchedAt            time.Time  `json:"fetchedAt"`
}

// ArtistEditorial mirrors EchoCore ArtistEditorialInfo plus RadioGC artist knowledge fields.
type ArtistEditorial struct {
	ArtistKey            string     `json:"artistKey"`
	Summary              *string    `json:"summary,omitempty"`
	Fans                 *int       `json:"fans,omitempty"`
	AlbumCount           *int       `json:"albumCount,omitempty"`
	ImageURL             *string    `json:"imageURL,omitempty"`
	ArtistNationality    *string    `json:"artistNationality,omitempty"`
	Audience             []string   `json:"audience,omitempty"`
	NationalityUpdatedAt *time.Time `json:"nationalityUpdatedAt,omitempty"`
	Origin               *string    `json:"origin,omitempty"`
	FormedYear           *int       `json:"formedYear,omitempty"`
	VerifiedFacts        []string   `json:"verifiedFacts,omitempty"`
	FetchedAt            time.Time  `json:"fetchedAt"`
}

// TrackAnalysis stores deep audio DSP telemetry & audio features shared across Echo Server & RadioGC:
// BPM, vocal/silence cue points, loudness/peak for live normalization, energy, normalized genre, smart tags, and Spotify-style audio features.
type TrackAnalysis struct {
	TrackKey        string         `json:"trackKey"`
	BPM             float64        `json:"bpm"`
	VocalStartSec   float64        `json:"vocalStartSec"`
	VocalEndSec     float64        `json:"vocalEndSec"`
	IntroSilenceSec float64        `json:"introSilenceSec,omitempty"`
	OutroSilenceSec float64        `json:"outroSilenceSec,omitempty"`
	Energy          float64        `json:"energy"`
	LoudnessDB      float64        `json:"loudnessDB"`
	PeakLinear      float64        `json:"peakLinear"`
	PeakDB          float64        `json:"peakDB,omitempty"`
	NormGainDB      float64        `json:"normGainDB"`
	Genre           string         `json:"genre,omitempty"`
	Tags            []string       `json:"tags"`
	AudioFeatures   map[string]any `json:"audioFeatures,omitempty"`
	AnalyzedAt      time.Time      `json:"analyzedAt"`
	Version         int            `json:"version"`
}

type Store struct {
	sql            *sql.DB
	readSQL        *sql.DB
	mu             sync.Mutex
	catalogVersion atomic.Uint64
}

func Open(path string) (*Store, error) {
	if path != ":memory:" && !strings.HasPrefix(path, "file::memory:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=cache_size(-32768)&_pragma=temp_store(MEMORY)", path)
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1) // Serialize writes cleanly on SQLite WAL

	s := &Store{sql: conn}
	s.catalogVersion.Store(1)
	if err := s.migrate(); err != nil {
		_ = conn.Close()
		return nil, err
	}

	if path == ":memory:" || strings.HasPrefix(path, "file::memory:") {
		s.readSQL = conn
	} else {
		readDSN := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=query_only(ON)&_pragma=cache_size(-32768)&_pragma=temp_store(MEMORY)", path)
		readConn, err := sql.Open("sqlite", readDSN)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		readConn.SetMaxOpenConns(4)
		s.readSQL = readConn
	}
	return s, nil
}

func (s *Store) reader() *sql.DB {
	if s.readSQL != nil {
		return s.readSQL
	}
	return s.sql
}

// CatalogVersion returns a monotonically increasing version incremented whenever
// catalog tracks, stats, ratings, analysis, or editorial data change.
func (s *Store) CatalogVersion() uint64 {
	v := s.catalogVersion.Load()
	if v == 0 {
		return 1
	}
	return v
}

func (s *Store) bumpCatalogVersion() {
	s.catalogVersion.Add(1)
}

func (s *Store) Close() error {
	var err1 error
	if s.readSQL != nil && s.readSQL != s.sql {
		err1 = s.readSQL.Close()
	}
	err2 := s.sql.Close()
	if err1 != nil {
		return err1
	}
	return err2
}

func (s *Store) migrate() error {
	schema := `
	CREATE TABLE IF NOT EXISTS libraries (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		root_path TEXT NOT NULL,
		shard_count INTEGER NOT NULL DEFAULT 16,
		current_revision INTEGER NOT NULL DEFAULT 0,
		min_delta_revision INTEGER NOT NULL DEFAULT 0,
		track_count INTEGER NOT NULL DEFAULT 0,
		total_bytes INTEGER NOT NULL DEFAULT 0,
		last_scanned_at INTEGER
	);

	CREATE TABLE IF NOT EXISTS tracks (
		track_key TEXT PRIMARY KEY,
		legacy_id TEXT,
		library_id TEXT NOT NULL,
		relative_path TEXT NOT NULL,
		shard_id INTEGER NOT NULL,
		file_size INTEGER NOT NULL,
		modified_at INTEGER NOT NULL,
		json TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_tracks_library ON tracks(library_id);
	CREATE INDEX IF NOT EXISTS idx_tracks_lib_rel ON tracks(library_id, relative_path);
	CREATE INDEX IF NOT EXISTS idx_tracks_lib_shard ON tracks(library_id, shard_id);
	CREATE INDEX IF NOT EXISTS idx_tracks_legacy ON tracks(legacy_id);

	CREATE TABLE IF NOT EXISTS shards (
		library_id TEXT NOT NULL,
		shard_id INTEGER NOT NULL,
		sha256 TEXT NOT NULL,
		track_count INTEGER NOT NULL,
		compressed_bytes INTEGER NOT NULL,
		uncompressed_bytes INTEGER NOT NULL,
		updated_at_rev INTEGER NOT NULL,
		PRIMARY KEY (library_id, shard_id)
	);

	CREATE TABLE IF NOT EXISTS index_changelog (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		library_id TEXT NOT NULL,
		revision INTEGER NOT NULL,
		op TEXT NOT NULL,
		track_key TEXT NOT NULL,
		relative_path TEXT NOT NULL DEFAULT '',
		track_json TEXT
	);
	CREATE INDEX IF NOT EXISTS idx_changelog_lib_rev ON index_changelog(library_id, revision);

	CREATE TABLE IF NOT EXISTS playlists (
		id TEXT PRIMARY KEY,
		updated_at INTEGER NOT NULL,
		deleted INTEGER NOT NULL DEFAULT 0,
		json TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS track_stats (
		track_id TEXT PRIMARY KEY,
		updated_at INTEGER NOT NULL,
		json TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS album_ratings (
		album_key TEXT PRIMARY KEY,
		updated_at INTEGER NOT NULL,
		deleted INTEGER NOT NULL DEFAULT 0,
		json TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS podcasts (
		id TEXT PRIMARY KEY,
		updated_at INTEGER NOT NULL,
		deleted INTEGER NOT NULL DEFAULT 0,
		json TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS album_editorial (
		album_key TEXT PRIMARY KEY,
		fetched_at INTEGER NOT NULL,
		json TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS artist_editorial (
		artist_key TEXT PRIMARY KEY,
		fetched_at INTEGER NOT NULL,
		json TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS track_analysis (
		track_key TEXT PRIMARY KEY,
		bpm REAL NOT NULL DEFAULT 0,
		vocal_start_sec REAL NOT NULL DEFAULT 0,
		vocal_end_sec REAL NOT NULL DEFAULT 0,
		intro_silence_sec REAL NOT NULL DEFAULT 0,
		outro_silence_sec REAL NOT NULL DEFAULT 0,
		energy REAL NOT NULL DEFAULT 0,
		loudness_db REAL NOT NULL DEFAULT 0,
		peak_linear REAL NOT NULL DEFAULT 0,
		peak_db REAL NOT NULL DEFAULT 0,
		norm_gain_db REAL NOT NULL DEFAULT 0,
		genre TEXT NOT NULL DEFAULT '',
		tags_json TEXT NOT NULL DEFAULT '[]',
		audio_features_json TEXT NOT NULL DEFAULT '{}',
		analyzed_at INTEGER NOT NULL,
		version INTEGER NOT NULL DEFAULT 1
	);

	CREATE TABLE IF NOT EXISTS kv_store (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS sync_clients (
		client_id TEXT PRIMARY KEY,
		last_sync_at INTEGER NOT NULL,
		json TEXT NOT NULL
	);
	`
	_, err := s.sql.Exec(schema)
	if err != nil {
		return err
	}
	// Idempotent column migrations for existing databases
	for _, stmt := range []string{
		`ALTER TABLE track_analysis ADD COLUMN loudness_db REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE track_analysis ADD COLUMN peak_linear REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE track_analysis ADD COLUMN norm_gain_db REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE track_analysis ADD COLUMN intro_silence_sec REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE track_analysis ADD COLUMN outro_silence_sec REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE track_analysis ADD COLUMN peak_db REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE track_analysis ADD COLUMN audio_features_json TEXT NOT NULL DEFAULT '{}'`,
	} {
		_, _ = s.sql.Exec(stmt)
	}
	if err := s.deduplicatePlaylists(); err != nil {
		return err
	}
	if err := s.sanitizeLegacyNullTrackRows(); err != nil {
		return err
	}
	return nil
}

func playlistRowBeats(
	aUpdated int64, aDeleted int, aPl SharedPlaylist, aCanon bool,
	bUpdated int64, bDeleted int, bPl SharedPlaylist, bCanon bool,
) bool {
	if aUpdated != bUpdated {
		return aUpdated > bUpdated
	}
	if aDeleted != bDeleted {
		return aDeleted > bDeleted // deletion tombstone wins timestamp ties
	}
	aItems := len(aPl.TrackIDs) + len(aPl.MissingTracks)
	bItems := len(bPl.TrackIDs) + len(bPl.MissingTracks)
	if aItems != bItems {
		return aItems > bItems
	}
	if (aPl.SpotifyPlaylistID != "") != (bPl.SpotifyPlaylistID != "") {
		return aPl.SpotifyPlaylistID != ""
	}
	if (aPl.Description != "") != (bPl.Description != "") {
		return aPl.Description != ""
	}
	return aCanon && !bCanon
}

// deduplicatePlaylists merges any legacy case-variant UUID duplicates in the playlists table
// (e.g. lowercase Go UUID vs uppercase Swift UUID) into a single canonical UPPERCASE row.
func (s *Store) deduplicatePlaylists() error {
	rows, err := s.sql.Query(`SELECT id, updated_at, deleted, json FROM playlists`)
	if err != nil {
		return err
	}
	type rawRow struct {
		id        string
		updatedAt int64
		deleted   int
		rawJSON   string
		pl        SharedPlaylist
		validJSON bool
	}
	var all []rawRow
	for rows.Next() {
		var r rawRow
		if scanErr := rows.Scan(&r.id, &r.updatedAt, &r.deleted, &r.rawJSON); scanErr != nil {
			_ = rows.Close()
			return scanErr
		}
		if json.Unmarshal([]byte(r.rawJSON), &r.pl) == nil {
			r.validJSON = true
		}
		all = append(all, r)
	}
	_ = rows.Close()
	if len(all) == 0 {
		return nil
	}

	groups := make(map[string][]rawRow, len(all))
	var order []string
	for _, r := range all {
		canon := CanonicalPlaylistID(r.id)
		key := strings.ToUpper(canon)
		if _, exists := groups[key]; !exists {
			order = append(order, key)
		}
		groups[key] = append(groups[key], r)
	}

	needsWork := false
	for _, key := range order {
		grp := groups[key]
		canon := CanonicalPlaylistID(grp[0].id)
		if len(grp) > 1 || grp[0].id != canon || (grp[0].validJSON && grp[0].pl.ID != canon) {
			needsWork = true
			break
		}
	}
	if !needsWork {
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

	for _, key := range order {
		grp := groups[key]
		canon := CanonicalPlaylistID(grp[0].id)
		if len(grp) == 1 && grp[0].id == canon && (!grp[0].validJSON || grp[0].pl.ID == canon) {
			continue
		}
		winner := grp[0]
		for _, cand := range grp[1:] {
			if playlistRowBeats(
				cand.updatedAt, cand.deleted, cand.pl, cand.id == canon,
				winner.updatedAt, winner.deleted, winner.pl, winner.id == canon,
			) {
				winner = cand
			}
		}
		for _, r := range grp {
			if _, err = tx.Exec(`DELETE FROM playlists WHERE id = ?`, r.id); err != nil {
				return err
			}
		}
		rawOut := winner.rawJSON
		if winner.validJSON {
			winner.pl.ID = canon
			if b, mErr := json.Marshal(winner.pl); mErr == nil {
				rawOut = string(b)
			}
		}
		if _, err = tx.Exec(`
			INSERT INTO playlists (id, updated_at, deleted, json) VALUES (?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET updated_at=excluded.updated_at, deleted=excluded.deleted, json=excluded.json
		`, canon, winner.updatedAt, winner.deleted, rawOut); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpsertLibrary ensures a library row exists.
func (s *Store) UpsertLibrary(id, name, rootPath string, shardCount int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.sql.Exec(`
		INSERT INTO libraries (id, name, root_path, shard_count)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, root_path=excluded.root_path, shard_count=excluded.shard_count
	`, id, name, rootPath, shardCount)
	return err
}

func (s *Store) GetLibrary(id string) (*LibraryMeta, error) {
	row := s.reader().QueryRow(`
		SELECT id, name, root_path, shard_count, current_revision, min_delta_revision, track_count, total_bytes, last_scanned_at
		FROM libraries WHERE id = ?
	`, id)
	var m LibraryMeta
	var lastScan sql.NullInt64
	if err := row.Scan(&m.ID, &m.Name, &m.RootPath, &m.ShardCount, &m.CurrentRevision, &m.MinDeltaRev, &m.TrackCount, &m.TotalBytes, &lastScan); err != nil {
		return nil, err
	}
	if lastScan.Valid {
		t := time.Unix(lastScan.Int64, 0).UTC()
		m.LastScannedAt = &t
	}
	return &m, nil
}

func (s *Store) ListLibraries() ([]LibraryMeta, error) {
	rows, err := s.reader().Query(`
		SELECT id, name, root_path, shard_count, current_revision, min_delta_revision, track_count, total_bytes, last_scanned_at
		FROM libraries ORDER BY name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LibraryMeta
	for rows.Next() {
		var m LibraryMeta
		var lastScan sql.NullInt64
		if err := rows.Scan(&m.ID, &m.Name, &m.RootPath, &m.ShardCount, &m.CurrentRevision, &m.MinDeltaRev, &m.TrackCount, &m.TotalBytes, &lastScan); err != nil {
			return nil, err
		}
		if lastScan.Valid {
			t := time.Unix(lastScan.Int64, 0).UTC()
			m.LastScannedAt = &t
		}
		out = append(out, m)
	}
	return out, nil
}

// LoadTracksByLibrary loads all cached tracks for incremental comparison.
func (s *Store) LoadTracksByLibrary(libraryID string) (map[string]TrackRecord, error) {
	rows, err := s.reader().Query(`SELECT relative_path, json FROM tracks WHERE library_id = ?`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]TrackRecord)
	for rows.Next() {
		var rel, raw string
		if err := rows.Scan(&rel, &raw); err != nil {
			return nil, err
		}
		var tr TrackRecord
		if err := json.Unmarshal([]byte(raw), &tr); err == nil {
			SanitizeTrackRecord(&tr)
			out[rel] = tr
		}
	}
	return out, nil
}

// LoadAllTracks returns every track across all libraries.
func (s *Store) LoadAllTracks() ([]TrackRecord, error) {
	rows, err := s.reader().Query(`SELECT json FROM tracks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrackRecord
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var tr TrackRecord
		if err := json.Unmarshal([]byte(raw), &tr); err == nil {
			SanitizeTrackRecord(&tr)
			out = append(out, tr)
		}
	}
	return out, nil
}

// LoadTracksInShard loads all tracks in a specific library shard, deterministically ordered.
func (s *Store) LoadTracksInShard(libraryID string, shardID int) ([]TrackRecord, error) {
	rows, err := s.reader().Query(`SELECT json FROM tracks WHERE library_id = ? AND shard_id = ? ORDER BY relative_path ASC`, libraryID, shardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrackRecord
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var tr TrackRecord
		if err := json.Unmarshal([]byte(raw), &tr); err == nil {
			SanitizeTrackRecord(&tr)
			out = append(out, tr)
		}
	}
	return out, nil
}

// FindTrackByID looks up a track by either track_key or legacy_id.
func (s *Store) FindTrackByID(id string) (*TrackRecord, error) {
	row := s.reader().QueryRow(`SELECT json FROM tracks WHERE track_key = ? OR legacy_id = ? LIMIT 1`, id, id)
	var raw string
	if err := row.Scan(&raw); err != nil {
		return nil, err
	}
	var tr TrackRecord
	if err := json.Unmarshal([]byte(raw), &tr); err != nil {
		return nil, err
	}
	SanitizeTrackRecord(&tr)
	return &tr, nil
}

// CommitScanDelta atomically applies upserts and deletes, bumps library revision, and appends changelog entries.
func (s *Store) CommitScanDelta(
	libraryID string,
	upserted []TrackRecord,
	removed []TrackRecord,
	totalTracks int,
	totalBytes int64,
	maxDeltaRevs int,
) (newRevision int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var curRev int
	var minDelta int
	if err = tx.QueryRow(`SELECT current_revision, min_delta_revision FROM libraries WHERE id = ?`, libraryID).Scan(&curRev, &minDelta); err != nil {
		return 0, err
	}

	nowUnix := time.Now().UTC().Unix()
	hasChanges := len(upserted) > 0 || len(removed) > 0
	if !hasChanges {
		_, err = tx.Exec(`UPDATE libraries SET track_count = ?, total_bytes = ?, last_scanned_at = ? WHERE id = ?`,
			totalTracks, totalBytes, nowUnix, libraryID)
		if err != nil {
			return 0, err
		}
		if err = tx.Commit(); err != nil {
			return 0, err
		}
		return curRev, nil
	}

	newRevision = curRev + 1
	if minDelta == 0 {
		minDelta = 1
	}

	upsertStmt, err := tx.Prepare(`
		INSERT INTO tracks (track_key, legacy_id, library_id, relative_path, shard_id, file_size, modified_at, json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(track_key) DO UPDATE SET
			legacy_id=excluded.legacy_id,
			relative_path=excluded.relative_path,
			shard_id=excluded.shard_id,
			file_size=excluded.file_size,
			modified_at=excluded.modified_at,
			json=excluded.json
	`)
	if err != nil {
		return 0, err
	}
	defer upsertStmt.Close()

	logStmt, err := tx.Prepare(`
		INSERT INTO index_changelog (library_id, revision, op, track_key, relative_path, track_json)
		VALUES (?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer logStmt.Close()

	for _, tr := range upserted {
		SanitizeTrackRecord(&tr)
		raw, mErr := json.Marshal(tr)
		if mErr != nil {
			return 0, mErr
		}
		if _, err = upsertStmt.Exec(tr.TrackKey, tr.LegacyID, tr.LibraryID, tr.RelativePath, tr.ShardID, tr.FileSize, tr.ModifiedAt.Unix(), string(raw)); err != nil {
			return 0, err
		}
		if _, err = logStmt.Exec(libraryID, newRevision, "upsert", tr.TrackKey, tr.RelativePath, string(raw)); err != nil {
			return 0, err
		}
	}

	delStmt, err := tx.Prepare(`DELETE FROM tracks WHERE track_key = ?`)
	if err != nil {
		return 0, err
	}
	defer delStmt.Close()

	for _, tr := range removed {
		if _, err = delStmt.Exec(tr.TrackKey); err != nil {
			return 0, err
		}
		if _, err = logStmt.Exec(libraryID, newRevision, "delete", tr.TrackKey, tr.RelativePath, nil); err != nil {
			return 0, err
		}
	}

	// Prune changelog beyond retention window
	if maxDeltaRevs > 0 && newRevision-minDelta >= maxDeltaRevs {
		cutoff := newRevision - maxDeltaRevs + 1
		if cutoff > minDelta {
			minDelta = cutoff
			_, _ = tx.Exec(`DELETE FROM index_changelog WHERE library_id = ? AND revision < ?`, libraryID, minDelta)
		}
	}

	_, err = tx.Exec(`
		UPDATE libraries
		SET current_revision = ?, min_delta_revision = ?, track_count = ?, total_bytes = ?, last_scanned_at = ?
		WHERE id = ?
	`, newRevision, minDelta, totalTracks, totalBytes, nowUnix, libraryID)
	if err != nil {
		return 0, err
	}

	if err = tx.Commit(); err != nil {
		return 0, err
	}
	s.bumpCatalogVersion()
	return newRevision, nil
}

// SaveShardMeta persists shard checksum & size info.
func (s *Store) SaveShardMeta(meta ShardMeta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.sql.Exec(`
		INSERT INTO shards (library_id, shard_id, sha256, track_count, compressed_bytes, uncompressed_bytes, updated_at_rev)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(library_id, shard_id) DO UPDATE SET
			sha256=excluded.sha256,
			track_count=excluded.track_count,
			compressed_bytes=excluded.compressed_bytes,
			uncompressed_bytes=excluded.uncompressed_bytes,
			updated_at_rev=excluded.updated_at_rev
	`, meta.LibraryID, meta.ShardID, meta.SHA256, meta.TrackCount, meta.CompressedBytes, meta.UncompressedBytes, meta.UpdatedAtRevision)
	return err
}

func (s *Store) ListShards(libraryID string) ([]ShardMeta, error) {
	rows, err := s.reader().Query(`
		SELECT library_id, shard_id, sha256, track_count, compressed_bytes, uncompressed_bytes, updated_at_rev
		FROM shards WHERE library_id = ? ORDER BY shard_id ASC
	`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ShardMeta
	for rows.Next() {
		var m ShardMeta
		if err := rows.Scan(&m.LibraryID, &m.ShardID, &m.SHA256, &m.TrackCount, &m.CompressedBytes, &m.UncompressedBytes, &m.UpdatedAtRevision); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// LoadDeltaSince returns collapsed net upserts & deletes strictly after sinceRev.
func (s *Store) LoadDeltaSince(libraryID string, sinceRev int) (upserted []TrackRecord, removedKeys []string, removedRelPaths []string, err error) {
	rows, err := s.reader().Query(`
		SELECT op, track_key, relative_path, track_json
		FROM index_changelog
		WHERE library_id = ? AND revision > ?
		ORDER BY id ASC
	`, libraryID, sinceRev)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()

	type state struct {
		op      string
		relPath string
		track   *TrackRecord
	}
	finalByKey := make(map[string]state)
	var order []string
	for rows.Next() {
		var op, key, rel string
		var raw sql.NullString
		if err := rows.Scan(&op, &key, &rel, &raw); err != nil {
			return nil, nil, nil, err
		}
		if _, seen := finalByKey[key]; !seen {
			order = append(order, key)
		}
		if op == "upsert" && raw.Valid {
			var tr TrackRecord
			if json.Unmarshal([]byte(raw.String), &tr) == nil {
				SanitizeTrackRecord(&tr)
				finalByKey[key] = state{op: "upsert", relPath: rel, track: &tr}
			}
		} else if op == "delete" {
			finalByKey[key] = state{op: "delete", relPath: rel}
		}
	}

	for _, key := range order {
		st := finalByKey[key]
		if st.op == "upsert" && st.track != nil {
			upserted = append(upserted, *st.track)
		} else if st.op == "delete" {
			removedKeys = append(removedKeys, key)
			if st.relPath != "" {
				removedRelPaths = append(removedRelPaths, st.relPath)
			}
		}
	}
	return upserted, removedKeys, removedRelPaths, nil
}

// --- Shared Library State (Playlists, Stats, Ratings, Podcasts, Editorial) ---

func (s *Store) ListPlaylists(includeDeleted bool) ([]SharedPlaylist, error) {
	q := `SELECT json FROM playlists`
	if !includeDeleted {
		q += ` WHERE deleted = 0`
	}
	q += ` ORDER BY updated_at ASC`
	rows, err := s.reader().Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SharedPlaylist
	seenIdx := make(map[string]int)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var p SharedPlaylist
		if json.Unmarshal([]byte(raw), &p) == nil {
			p.ID = CanonicalPlaylistID(p.ID)
			key := strings.ToUpper(p.ID)
			if idx, exists := seenIdx[key]; exists {
				prev := out[idx]
				prevDel := 0
				if prev.Deleted {
					prevDel = 1
				}
				curDel := 0
				if p.Deleted {
					curDel = 1
				}
				if playlistRowBeats(p.UpdatedAt.Unix(), curDel, p, true, prev.UpdatedAt.Unix(), prevDel, prev, true) {
					out[idx] = p
				}
				continue
			}
			seenIdx[key] = len(out)
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Store) GetPlaylist(id string) (*SharedPlaylist, error) {
	canon := CanonicalPlaylistID(id)
	var raw string
	err := s.reader().QueryRow(`SELECT json FROM playlists WHERE id = ? AND deleted = 0`, canon).Scan(&raw)
	if err == sql.ErrNoRows {
		err = s.reader().QueryRow(`SELECT json FROM playlists WHERE LOWER(id) = LOWER(?) AND deleted = 0 LIMIT 1`, canon).Scan(&raw)
	}
	if err != nil {
		return nil, err
	}
	var p SharedPlaylist
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, err
	}
	p.ID = CanonicalPlaylistID(p.ID)
	return &p, nil
}

func (s *Store) SavePlaylist(p SharedPlaylist) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.ID = CanonicalPlaylistID(p.ID)
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now().UTC()
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now().UTC()
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	del := 0
	if p.Deleted {
		del = 1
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
	if _, err = tx.Exec(`DELETE FROM playlists WHERE LOWER(id) = LOWER(?) AND id != ?`, p.ID, p.ID); err != nil {
		return err
	}
	if _, err = tx.Exec(`
		INSERT INTO playlists (id, updated_at, deleted, json) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET updated_at=excluded.updated_at, deleted=excluded.deleted, json=excluded.json
	`, p.ID, p.UpdatedAt.Unix(), del, string(raw)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeletePlaylist(id string) error {
	existing, err := s.GetPlaylist(id)
	if err != nil {
		return err
	}
	existing.Deleted = true
	existing.UpdatedAt = time.Now().UTC()
	return s.SavePlaylist(*existing)
}

func (s *Store) MergePlaylists(incoming []SharedPlaylist) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.sql.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, p := range incoming {
		p.ID = CanonicalPlaylistID(p.ID)
		if p.ID == "" {
			continue
		}
		var hasExisting bool
		var existingUpdated int64
		var existingDeleted bool
		exRows, qErr := tx.Query(`SELECT updated_at, deleted FROM playlists WHERE LOWER(id) = LOWER(?)`, p.ID)
		if qErr == nil {
			for exRows.Next() {
				var u int64
				var d int
				if exRows.Scan(&u, &d) == nil {
					if !hasExisting || u > existingUpdated || (u == existingUpdated && d == 1) {
						hasExisting = true
						existingUpdated = u
						existingDeleted = d != 0
					}
				}
			}
			_ = exRows.Close()
		}
		if hasExisting {
			if p.UpdatedAt.Unix() < existingUpdated {
				continue
			}
			if p.UpdatedAt.Unix() == existingUpdated && !p.Deleted && existingDeleted {
				continue
			}
		}
		if _, err = tx.Exec(`DELETE FROM playlists WHERE LOWER(id) = LOWER(?) AND id != ?`, p.ID, p.ID); err != nil {
			return err
		}
		raw, _ := json.Marshal(p)
		del := 0
		if p.Deleted {
			del = 1
		}
		_, err = tx.Exec(`
			INSERT INTO playlists (id, updated_at, deleted, json) VALUES (?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET updated_at=excluded.updated_at, deleted=excluded.deleted, json=excluded.json
		`, p.ID, p.UpdatedAt.Unix(), del, string(raw))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListTrackStats() ([]SharedTrackStats, error) {
	rows, err := s.reader().Query(`SELECT json FROM track_stats`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SharedTrackStats
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var item SharedTrackStats
		if json.Unmarshal([]byte(raw), &item) == nil {
			out = append(out, item)
		}
	}
	return out, nil
}

// GetTrackStats returns a single SharedTrackStats row by track_id (or nil, nil if absent).
func (s *Store) GetTrackStats(trackID string) (*SharedTrackStats, error) {
	tid := strings.TrimSpace(trackID)
	if tid == "" {
		return nil, nil
	}
	var raw string
	err := s.reader().QueryRow(`SELECT json FROM track_stats WHERE track_id = ? LIMIT 1`, tid).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var item SharedTrackStats
	if err := json.Unmarshal([]byte(raw), &item); err != nil {
		return nil, err
	}
	return &item, nil
}

func timeAfterPtr(a, b *time.Time) bool {
	if a == nil || a.IsZero() {
		return false
	}
	if b == nil || b.IsZero() {
		return true
	}
	return a.After(*b)
}

func (s *Store) MergeTrackStats(incoming []SharedTrackStats) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.sql.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, item := range incoming {
		SanitizeTrackStats(&item)
		if strings.TrimSpace(item.TrackID) == "" {
			continue
		}
		var existingRaw string
		if scanErr := tx.QueryRow(`SELECT json FROM track_stats WHERE track_id = ?`, item.TrackID).Scan(&existingRaw); scanErr == nil {
			var cur SharedTrackStats
			if json.Unmarshal([]byte(existingRaw), &cur) == nil {
				// Play count: monotonic max so plays from neither server are lost
				if cur.UserPlayCount > item.UserPlayCount {
					item.UserPlayCount = cur.UserPlayCount
				}
				// LastPlayedAt: keep most recent timestamp
				if timeAfterPtr(cur.LastPlayedAt, item.LastPlayedAt) {
					item.LastPlayedAt = cur.LastPlayedAt
				}
				// UserRating: LWW by RatingUpdatedAt (fallback to UpdatedAt)
				curRateTS := cur.RatingUpdatedAt
				if curRateTS == nil && !cur.UpdatedAt.IsZero() && cur.UserRating != nil {
					t := cur.UpdatedAt
					curRateTS = &t
				}
				inRateTS := item.RatingUpdatedAt
				if inRateTS == nil && !item.UpdatedAt.IsZero() && item.UserRating != nil {
					t := item.UpdatedAt
					inRateTS = &t
				}
				if item.UserRating == nil && cur.UserRating != nil && (inRateTS == nil || timeAfterPtr(curRateTS, inRateTS)) {
					item.UserRating = cur.UserRating
					item.RatingUpdatedAt = curRateTS
				} else if timeAfterPtr(curRateTS, inRateTS) {
					item.UserRating = cur.UserRating
					item.RatingUpdatedAt = curRateTS
				}
				// Online popularity metrics: preserve if incoming omitted them or is older
				if item.OnlinePopularity == nil && cur.OnlinePopularity != nil {
					item.OnlinePopularity = cur.OnlinePopularity
					item.OnlinePlayCount = cur.OnlinePlayCount
					item.OnlineListeners = cur.OnlineListeners
					item.OnlineSource = cur.OnlineSource
					item.OnlineFetchedAt = cur.OnlineFetchedAt
				}
				// ArtistNationality & Audience: LWW by NationalityUpdatedAt, preserving non-empty
				if timeAfterPtr(cur.NationalityUpdatedAt, item.NationalityUpdatedAt) {
					item.ArtistNationality = cur.ArtistNationality
					item.Audience = cur.Audience
					item.NationalityUpdatedAt = cur.NationalityUpdatedAt
				} else if item.NationalityUpdatedAt == nil && cur.NationalityUpdatedAt != nil {
					item.ArtistNationality = cur.ArtistNationality
					item.Audience = cur.Audience
					item.NationalityUpdatedAt = cur.NationalityUpdatedAt
				} else {
					if (item.ArtistNationality == nil || strings.TrimSpace(*item.ArtistNationality) == "") && cur.ArtistNationality != nil {
						item.ArtistNationality = cur.ArtistNationality
					}
					if len(item.Audience) == 0 && len(cur.Audience) > 0 {
						item.Audience = cur.Audience
					}
				}
				// Tags: LWW by TagsUpdatedAt, otherwise case-insensitive deduplicated union
				if timeAfterPtr(cur.TagsUpdatedAt, item.TagsUpdatedAt) {
					item.Tags = DedupeTagsCaseInsensitive(cur.Tags)
					item.TagsUpdatedAt = cur.TagsUpdatedAt
				} else if timeAfterPtr(item.TagsUpdatedAt, cur.TagsUpdatedAt) {
					item.Tags = DedupeTagsCaseInsensitive(item.Tags)
				} else {
					item.Tags = DedupeTagsCaseInsensitive(cur.Tags, item.Tags)
					if item.TagsUpdatedAt == nil {
						item.TagsUpdatedAt = cur.TagsUpdatedAt
					}
				}
				if !cur.UpdatedAt.IsZero() && item.UpdatedAt.Before(cur.UpdatedAt) {
					item.UpdatedAt = cur.UpdatedAt
				}
			}
		}
		if item.UpdatedAt.IsZero() {
			item.UpdatedAt = time.Now().UTC()
		}
		raw, _ := json.Marshal(item)
		_, err = tx.Exec(`
			INSERT INTO track_stats (track_id, updated_at, json) VALUES (?, ?, ?)
			ON CONFLICT(track_id) DO UPDATE SET updated_at=excluded.updated_at, json=excluded.json
		`, item.TrackID, item.UpdatedAt.Unix(), string(raw))
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if len(incoming) > 0 {
		s.bumpCatalogVersion()
	}
	return nil
}

func (s *Store) ListAlbumRatings(includeDeleted bool) ([]SharedAlbumRating, error) {
	q := `SELECT json FROM album_ratings`
	if !includeDeleted {
		q += ` WHERE deleted = 0`
	}
	rows, err := s.reader().Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SharedAlbumRating
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var item SharedAlbumRating
		if json.Unmarshal([]byte(raw), &item) == nil {
			out = append(out, item)
		}
	}
	return out, nil
}

func (s *Store) MergeAlbumRatings(incoming []SharedAlbumRating) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.sql.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, item := range incoming {
		var existingUpdated int64
		if scanErr := tx.QueryRow(`SELECT updated_at FROM album_ratings WHERE album_key = ?`, item.AlbumKey).Scan(&existingUpdated); scanErr == nil {
			if item.UpdatedAt.Unix() < existingUpdated {
				continue
			}
		}
		raw, _ := json.Marshal(item)
		del := 0
		if item.Deleted {
			del = 1
		}
		_, err = tx.Exec(`
			INSERT INTO album_ratings (album_key, updated_at, deleted, json) VALUES (?, ?, ?, ?)
			ON CONFLICT(album_key) DO UPDATE SET updated_at=excluded.updated_at, deleted=excluded.deleted, json=excluded.json
		`, item.AlbumKey, item.UpdatedAt.Unix(), del, string(raw))
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if len(incoming) > 0 {
		s.bumpCatalogVersion()
	}
	return nil
}

func (s *Store) ListPodcasts(includeDeleted bool) ([]SharedPodcastFeed, error) {
	q := `SELECT json FROM podcasts`
	if !includeDeleted {
		q += ` WHERE deleted = 0`
	}
	rows, err := s.reader().Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SharedPodcastFeed
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var item SharedPodcastFeed
		if json.Unmarshal([]byte(raw), &item) == nil {
			out = append(out, item)
		}
	}
	return out, nil
}

func (s *Store) MergePodcasts(incoming []SharedPodcastFeed) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.sql.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, item := range incoming {
		var existingUpdated int64
		if scanErr := tx.QueryRow(`SELECT updated_at FROM podcasts WHERE id = ?`, item.ID).Scan(&existingUpdated); scanErr == nil {
			if item.UpdatedAt.Unix() < existingUpdated {
				continue
			}
		}
		if item.UpdatedAt.IsZero() {
			item.UpdatedAt = time.Now().UTC()
		}
		raw, _ := json.Marshal(item)
		del := 0
		if item.Deleted {
			del = 1
		}
		_, err = tx.Exec(`
			INSERT INTO podcasts (id, updated_at, deleted, json) VALUES (?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET updated_at=excluded.updated_at, deleted=excluded.deleted, json=excluded.json
		`, item.ID, item.UpdatedAt.Unix(), del, string(raw))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListAlbumEditorial() ([]AlbumEditorial, error) {
	rows, err := s.reader().Query(`SELECT json FROM album_editorial`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlbumEditorial
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var item AlbumEditorial
		if json.Unmarshal([]byte(raw), &item) == nil {
			out = append(out, item)
		}
	}
	return out, nil
}

// GetAlbumEditorial returns a single AlbumEditorial row by album_key (or nil, nil if absent).
func (s *Store) GetAlbumEditorial(albumKey string) (*AlbumEditorial, error) {
	key := strings.ToLower(strings.TrimSpace(albumKey))
	if key == "" {
		return nil, nil
	}
	var raw string
	err := s.reader().QueryRow(`SELECT json FROM album_editorial WHERE album_key = ? LIMIT 1`, key).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var item AlbumEditorial
	if err := json.Unmarshal([]byte(raw), &item); err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Store) MergeAlbumEditorial(incoming []AlbumEditorial) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.sql.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, item := range incoming {
		SanitizeAlbumEditorial(&item)
		key := strings.ToLower(strings.TrimSpace(item.AlbumKey))
		if key == "" {
			continue
		}
		item.AlbumKey = key
		var existingRaw string
		var existingFetched int64
		if scanErr := tx.QueryRow(`SELECT fetched_at, json FROM album_editorial WHERE album_key = ?`, key).Scan(&existingFetched, &existingRaw); scanErr == nil {
			var cur AlbumEditorial
			if json.Unmarshal([]byte(existingRaw), &cur) == nil {
				incomingNewer := item.FetchedAt.Unix() >= existingFetched
				if !incomingNewer {
					// Keep existing core fields but still merge newer nationality/audience or missing fields
					merged := cur
					if timeAfterPtr(item.NationalityUpdatedAt, cur.NationalityUpdatedAt) {
						merged.ArtistNationality = item.ArtistNationality
						merged.Audience = item.Audience
						merged.NationalityUpdatedAt = item.NationalityUpdatedAt
					} else {
						if (merged.ArtistNationality == nil || *merged.ArtistNationality == "") && item.ArtistNationality != nil {
							merged.ArtistNationality = item.ArtistNationality
						}
						if len(merged.Audience) == 0 && len(item.Audience) > 0 {
							merged.Audience = item.Audience
						}
					}
					if merged.Label == nil && item.Label != nil {
						merged.Label = item.Label
					}
					if merged.ReleaseDate == nil && item.ReleaseDate != nil {
						merged.ReleaseDate = item.ReleaseDate
					}
					if merged.AlbumSummary == nil && item.AlbumSummary != nil {
						merged.AlbumSummary = item.AlbumSummary
					}
					item = merged
				} else {
					// Preserve manual nationality/audience if existing edit is newer
					if timeAfterPtr(cur.NationalityUpdatedAt, item.NationalityUpdatedAt) {
						item.ArtistNationality = cur.ArtistNationality
						item.Audience = cur.Audience
						item.NationalityUpdatedAt = cur.NationalityUpdatedAt
					} else {
						if (item.ArtistNationality == nil || *item.ArtistNationality == "") && cur.ArtistNationality != nil {
							item.ArtistNationality = cur.ArtistNationality
						}
						if len(item.Audience) == 0 && len(cur.Audience) > 0 {
							item.Audience = cur.Audience
						}
					}
					if item.AlbumSummary == nil && cur.AlbumSummary != nil {
						item.AlbumSummary = cur.AlbumSummary
					}
					if item.ArtistSummary == nil && cur.ArtistSummary != nil {
						item.ArtistSummary = cur.ArtistSummary
					}
					if item.ArtistImageURL == nil && cur.ArtistImageURL != nil {
						item.ArtistImageURL = cur.ArtistImageURL
					}
					if item.Label == nil && cur.Label != nil {
						item.Label = cur.Label
					}
					if item.ReleaseDate == nil && cur.ReleaseDate != nil {
						item.ReleaseDate = cur.ReleaseDate
					}
					if len(item.Genres) == 0 && len(cur.Genres) > 0 {
						item.Genres = cur.Genres
					}
				}
			}
		}
		if item.FetchedAt.IsZero() {
			item.FetchedAt = time.Now().UTC()
		}
		if item.Genres == nil {
			item.Genres = []string{}
		}
		raw, _ := json.Marshal(item)
		_, err = tx.Exec(`
			INSERT INTO album_editorial (album_key, fetched_at, json) VALUES (?, ?, ?)
			ON CONFLICT(album_key) DO UPDATE SET fetched_at=excluded.fetched_at, json=excluded.json
		`, item.AlbumKey, item.FetchedAt.Unix(), string(raw))
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if len(incoming) > 0 {
		s.bumpCatalogVersion()
	}
	return nil
}

func (s *Store) ListArtistEditorial() ([]ArtistEditorial, error) {
	rows, err := s.reader().Query(`SELECT json FROM artist_editorial`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ArtistEditorial
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var item ArtistEditorial
		if json.Unmarshal([]byte(raw), &item) == nil {
			out = append(out, item)
		}
	}
	return out, nil
}

// GetArtistEditorial returns a single ArtistEditorial row by artist_key (or nil, nil if absent).
func (s *Store) GetArtistEditorial(artistKey string) (*ArtistEditorial, error) {
	key := strings.ToLower(strings.TrimSpace(artistKey))
	if key == "" {
		return nil, nil
	}
	var raw string
	err := s.reader().QueryRow(`SELECT json FROM artist_editorial WHERE artist_key = ? LIMIT 1`, key).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var item ArtistEditorial
	if err := json.Unmarshal([]byte(raw), &item); err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Store) MergeArtistEditorial(incoming []ArtistEditorial) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.sql.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, item := range incoming {
		SanitizeArtistEditorial(&item)
		key := strings.ToLower(strings.TrimSpace(item.ArtistKey))
		if key == "" {
			continue
		}
		item.ArtistKey = key
		var existingRaw string
		var existingFetched int64
		if scanErr := tx.QueryRow(`SELECT fetched_at, json FROM artist_editorial WHERE artist_key = ?`, key).Scan(&existingFetched, &existingRaw); scanErr == nil {
			var cur ArtistEditorial
			if json.Unmarshal([]byte(existingRaw), &cur) == nil {
				incomingNewer := item.FetchedAt.Unix() >= existingFetched
				if !incomingNewer {
					merged := cur
					if timeAfterPtr(item.NationalityUpdatedAt, cur.NationalityUpdatedAt) {
						merged.ArtistNationality = item.ArtistNationality
						merged.Audience = item.Audience
						merged.NationalityUpdatedAt = item.NationalityUpdatedAt
					} else {
						if (merged.ArtistNationality == nil || *merged.ArtistNationality == "") && item.ArtistNationality != nil {
							merged.ArtistNationality = item.ArtistNationality
						}
						if len(merged.Audience) == 0 && len(item.Audience) > 0 {
							merged.Audience = item.Audience
						}
					}
					if merged.Origin == nil && item.Origin != nil {
						merged.Origin = item.Origin
					}
					if merged.FormedYear == nil && item.FormedYear != nil {
						merged.FormedYear = item.FormedYear
					}
					if len(merged.VerifiedFacts) == 0 && len(item.VerifiedFacts) > 0 {
						merged.VerifiedFacts = item.VerifiedFacts
					}
					if merged.Summary == nil && item.Summary != nil {
						merged.Summary = item.Summary
					}
					if merged.ImageURL == nil && item.ImageURL != nil {
						merged.ImageURL = item.ImageURL
					}
					item = merged
				} else {
					if timeAfterPtr(cur.NationalityUpdatedAt, item.NationalityUpdatedAt) {
						item.ArtistNationality = cur.ArtistNationality
						item.Audience = cur.Audience
						item.NationalityUpdatedAt = cur.NationalityUpdatedAt
					} else {
						if (item.ArtistNationality == nil || *item.ArtistNationality == "") && cur.ArtistNationality != nil {
							item.ArtistNationality = cur.ArtistNationality
						}
						if len(item.Audience) == 0 && len(cur.Audience) > 0 {
							item.Audience = cur.Audience
						}
					}
					if item.Summary == nil && cur.Summary != nil {
						item.Summary = cur.Summary
					}
					if item.ImageURL == nil && cur.ImageURL != nil {
						item.ImageURL = cur.ImageURL
					}
					if item.Fans == nil && cur.Fans != nil {
						item.Fans = cur.Fans
					}
					if item.AlbumCount == nil && cur.AlbumCount != nil {
						item.AlbumCount = cur.AlbumCount
					}
					if item.Origin == nil && cur.Origin != nil {
						item.Origin = cur.Origin
					}
					if item.FormedYear == nil && cur.FormedYear != nil {
						item.FormedYear = cur.FormedYear
					}
					if len(item.VerifiedFacts) == 0 && len(cur.VerifiedFacts) > 0 {
						item.VerifiedFacts = cur.VerifiedFacts
					}
				}
			}
		}
		if item.FetchedAt.IsZero() {
			item.FetchedAt = time.Now().UTC()
		}
		raw, _ := json.Marshal(item)
		_, err = tx.Exec(`
			INSERT INTO artist_editorial (artist_key, fetched_at, json) VALUES (?, ?, ?)
			ON CONFLICT(artist_key) DO UPDATE SET fetched_at=excluded.fetched_at, json=excluded.json
		`, item.ArtistKey, item.FetchedAt.Unix(), string(raw))
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if len(incoming) > 0 {
		s.bumpCatalogVersion()
	}
	return nil
}

func (s *Store) GetKV(key string) (string, bool) {
	var val string
	if err := s.reader().QueryRow(`SELECT value FROM kv_store WHERE key = ?`, key).Scan(&val); err != nil {
		return "", false
	}
	return val, true
}

func (s *Store) SetKV(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.sql.Exec(`INSERT INTO kv_store (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// --- Advanced Track Analysis (BPM, Vocal Boundaries, Smart Tags) ---

// BackfillTrackMetadata fills missing year and/or genre on a track's JSON record without overwriting existing valid tags.
func (s *Store) BackfillTrackMetadata(trackKey string, year *int, genre *string) (bool, error) {
	if year == nil && genre == nil {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var raw string
	if err := s.sql.QueryRow(`SELECT json FROM tracks WHERE track_key = ?`, trackKey).Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	var tr TrackRecord
	if err := json.Unmarshal([]byte(raw), &tr); err != nil {
		return false, err
	}

	changed := false
	if year != nil && *year > 0 && (tr.Year == nil || *tr.Year == 0) {
		y := *year
		tr.Year = &y
		changed = true
	}
	if genre != nil {
		g := strings.TrimSpace(*genre)
		if g != "" {
			cur := ""
			if tr.Genre != nil {
				cur = strings.ToLower(strings.TrimSpace(*tr.Genre))
			}
			if cur == "" || cur == "unknown" || cur == "other" || cur == "misc" || cur == "none" {
				tr.Genre = &g
				changed = true
			}
		}
	}
	if !changed {
		return false, nil
	}
	updatedRaw, err := json.Marshal(tr)
	if err != nil {
		return false, err
	}
	if _, err := s.sql.Exec(`UPDATE tracks SET json = ? WHERE track_key = ?`, string(updatedRaw), trackKey); err != nil {
		return false, err
	}
	s.bumpCatalogVersion()
	return true, nil
}

// BackfillTrackArtwork sets ArtworkHash on the given track keys ONLY if they currently lack artwork.
// Never overwrites embedded or folder artwork. Returns the updated TrackRecord snapshots.
func (s *Store) BackfillTrackArtwork(trackKeys []string, artworkHash string) ([]TrackRecord, error) {
	hash := strings.TrimSpace(artworkHash)
	if hash == "" || len(trackKeys) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.sql.Begin()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var updated []TrackRecord
	seen := make(map[string]bool, len(trackKeys))
	for _, tk := range trackKeys {
		if tk == "" || seen[tk] {
			continue
		}
		seen[tk] = true

		var raw string
		if scanErr := tx.QueryRow(`SELECT json FROM tracks WHERE track_key = ?`, tk).Scan(&raw); scanErr != nil {
			continue
		}
		var tr TrackRecord
		if unmarshalErr := json.Unmarshal([]byte(raw), &tr); unmarshalErr != nil {
			continue
		}
		if tr.ArtworkHash != nil && strings.TrimSpace(*tr.ArtworkHash) != "" {
			continue
		}
		h := hash
		tr.ArtworkHash = &h
		updatedRaw, mErr := json.Marshal(tr)
		if mErr != nil {
			err = mErr
			return nil, err
		}
		if _, err = tx.Exec(`UPDATE tracks SET json = ? WHERE track_key = ?`, string(updatedRaw), tk); err != nil {
			return nil, err
		}
		updated = append(updated, tr)
	}

	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if len(updated) > 0 {
		s.bumpCatalogVersion()
	}
	return updated, nil
}

// RecordTrackDeltaUpdates bumps library revisions and appends upsert changelog entries for tracks whose
// metadata or artwork was enriched out-of-band so Mac/Apple TV delta sync and shards stay up to date.
func (s *Store) RecordTrackDeltaUpdates(updated []TrackRecord, maxDeltaRevs int) (revisions map[string]int, dirtyShards map[string][]int, err error) {
	if len(updated) == 0 {
		return nil, nil, nil
	}
	byLib := make(map[string][]TrackRecord)
	for _, tr := range updated {
		if tr.LibraryID == "" {
			continue
		}
		byLib[tr.LibraryID] = append(byLib[tr.LibraryID], tr)
	}
	if len(byLib) == 0 {
		return nil, nil, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.sql.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	revisions = make(map[string]int, len(byLib))
	dirtyShards = make(map[string][]int, len(byLib))

	logStmt, err := tx.Prepare(`
		INSERT INTO index_changelog (library_id, revision, op, track_key, relative_path, track_json)
		VALUES (?, ?, 'upsert', ?, ?, ?)
	`)
	if err != nil {
		return nil, nil, err
	}
	defer logStmt.Close()

	for libID, list := range byLib {
		var curRev, minDelta int
		if scanErr := tx.QueryRow(`SELECT current_revision, min_delta_revision FROM libraries WHERE id = ?`, libID).Scan(&curRev, &minDelta); scanErr != nil {
			continue
		}
		newRev := curRev + 1
		if minDelta == 0 {
			minDelta = 1
		}
		shardSet := make(map[int]bool)
		for _, tr := range list {
			raw, mErr := json.Marshal(tr)
			if mErr != nil {
				err = mErr
				return nil, nil, err
			}
			if _, err = logStmt.Exec(libID, newRev, tr.TrackKey, tr.RelativePath, string(raw)); err != nil {
				return nil, nil, err
			}
			shardSet[tr.ShardID] = true
		}

		if maxDeltaRevs > 0 && newRev-minDelta >= maxDeltaRevs {
			cutoff := newRev - maxDeltaRevs + 1
			if cutoff > minDelta {
				minDelta = cutoff
				_, _ = tx.Exec(`DELETE FROM index_changelog WHERE library_id = ? AND revision < ?`, libID, minDelta)
			}
		}

		if _, err = tx.Exec(`UPDATE libraries SET current_revision = ?, min_delta_revision = ? WHERE id = ?`, newRev, minDelta, libID); err != nil {
			return nil, nil, err
		}

		revisions[libID] = newRev
		shards := make([]int, 0, len(shardSet))
		for sid := range shardSet {
			shards = append(shards, sid)
		}
		dirtyShards[libID] = shards
	}

	if err = tx.Commit(); err != nil {
		return nil, nil, err
	}
	if len(revisions) > 0 {
		s.bumpCatalogVersion()
	}
	return revisions, dirtyShards, nil
}

func normalizeTrackAnalysis(a *TrackAnalysis) {
	SanitizeTrackAnalysis(a)
	if a.Tags == nil {
		a.Tags = []string{}
	}
	if a.AnalyzedAt.IsZero() {
		a.AnalyzedAt = time.Now().UTC()
	}
	if a.Version <= 0 {
		a.Version = 1
	}
	// Derive PeakDB <-> PeakLinear so both Echo Server and RadioGC units stay in sync
	if a.PeakLinear > 0 && a.PeakDB == 0 {
		a.PeakDB = math.Round(20.0*math.Log10(a.PeakLinear)*100) / 100
	} else if a.PeakDB < 0 && a.PeakLinear == 0 {
		a.PeakLinear = math.Round(math.Pow(10.0, a.PeakDB/20.0)*10000) / 10000
	}
	// Mirror vocal start <-> intro silence when one is missing
	if a.IntroSilenceSec == 0 && a.VocalStartSec > 0 {
		a.IntroSilenceSec = a.VocalStartSec
	} else if a.VocalStartSec == 0 && a.IntroSilenceSec > 0 {
		a.VocalStartSec = a.IntroSilenceSec
	}
}

func (s *Store) UpsertTrackAnalysis(a TrackAnalysis) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	normalizeTrackAnalysis(&a)
	tagsRaw, _ := json.Marshal(a.Tags)
	afRaw := "{}"
	if len(a.AudioFeatures) > 0 {
		if b, err := json.Marshal(a.AudioFeatures); err == nil {
			afRaw = string(b)
		}
	}
	_, err := s.sql.Exec(`
		INSERT INTO track_analysis (
			track_key, bpm, vocal_start_sec, vocal_end_sec, intro_silence_sec, outro_silence_sec,
			energy, loudness_db, peak_linear, peak_db, norm_gain_db, genre, tags_json, audio_features_json, analyzed_at, version
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(track_key) DO UPDATE SET
			bpm=excluded.bpm,
			vocal_start_sec=excluded.vocal_start_sec,
			vocal_end_sec=excluded.vocal_end_sec,
			intro_silence_sec=excluded.intro_silence_sec,
			outro_silence_sec=excluded.outro_silence_sec,
			energy=excluded.energy,
			loudness_db=excluded.loudness_db,
			peak_linear=excluded.peak_linear,
			peak_db=excluded.peak_db,
			norm_gain_db=excluded.norm_gain_db,
			genre=excluded.genre,
			tags_json=excluded.tags_json,
			audio_features_json=excluded.audio_features_json,
			analyzed_at=excluded.analyzed_at,
			version=excluded.version
	`, a.TrackKey, a.BPM, a.VocalStartSec, a.VocalEndSec, a.IntroSilenceSec, a.OutroSilenceSec,
		a.Energy, a.LoudnessDB, a.PeakLinear, a.PeakDB, a.NormGainDB, a.Genre, string(tagsRaw), afRaw, a.AnalyzedAt.Unix(), a.Version)
	if err == nil {
		s.bumpCatalogVersion()
	}
	return err
}

// MergeTrackAnalysis merges incoming TrackAnalysis rows (e.g. from RadioGC ERSP v1 sync)
// without overwriting existing non-zero DSP fields with zeroes, while merging audioFeatures maps.
func (s *Store) MergeTrackAnalysis(incoming []TrackAnalysis) (int, error) {
	if len(incoming) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	mergedCount := 0
	for _, in := range incoming {
		in.TrackKey = strings.TrimSpace(in.TrackKey)
		if in.TrackKey == "" {
			continue
		}
		normalizeTrackAnalysis(&in)

		var cur TrackAnalysis
		var tagsRaw, afRaw string
		var ts int64
		scanErr := tx.QueryRow(`
			SELECT track_key, bpm, vocal_start_sec, vocal_end_sec, intro_silence_sec, outro_silence_sec,
			       energy, loudness_db, peak_linear, peak_db, norm_gain_db, genre, tags_json, audio_features_json, analyzed_at, version
			FROM track_analysis WHERE track_key=?`, in.TrackKey).
			Scan(&cur.TrackKey, &cur.BPM, &cur.VocalStartSec, &cur.VocalEndSec, &cur.IntroSilenceSec, &cur.OutroSilenceSec,
				&cur.Energy, &cur.LoudnessDB, &cur.PeakLinear, &cur.PeakDB, &cur.NormGainDB, &cur.Genre, &tagsRaw, &afRaw, &ts, &cur.Version)

		out := in
		if scanErr == nil {
			_ = json.Unmarshal([]byte(tagsRaw), &cur.Tags)
			_ = json.Unmarshal([]byte(afRaw), &cur.AudioFeatures)
			cur.AnalyzedAt = time.Unix(ts, 0).UTC()
			normalizeTrackAnalysis(&cur)

			incomingNewer := !in.AnalyzedAt.Before(cur.AnalyzedAt)
			if incomingNewer {
				if out.BPM == 0 {
					out.BPM = cur.BPM
				}
				if out.VocalStartSec == 0 {
					out.VocalStartSec = cur.VocalStartSec
				}
				if out.VocalEndSec == 0 {
					out.VocalEndSec = cur.VocalEndSec
				}
				if out.IntroSilenceSec == 0 {
					out.IntroSilenceSec = cur.IntroSilenceSec
				}
				if out.OutroSilenceSec == 0 {
					out.OutroSilenceSec = cur.OutroSilenceSec
				}
				if out.Energy == 0 {
					out.Energy = cur.Energy
				}
				if out.LoudnessDB == 0 {
					out.LoudnessDB = cur.LoudnessDB
				}
				if out.PeakLinear == 0 {
					out.PeakLinear = cur.PeakLinear
				}
				if out.PeakDB == 0 {
					out.PeakDB = cur.PeakDB
				}
				if out.NormGainDB == 0 {
					out.NormGainDB = cur.NormGainDB
				}
				if out.Genre == "" {
					out.Genre = cur.Genre
				}
				if len(out.Tags) == 0 {
					out.Tags = cur.Tags
				}
				if cur.Version > out.Version {
					out.Version = cur.Version
				}
				// Merge audio features maps (incoming overwrites same keys, existing extra keys preserved)
				if len(cur.AudioFeatures) > 0 {
					mergedAF := make(map[string]any, len(cur.AudioFeatures)+len(out.AudioFeatures))
					for k, v := range cur.AudioFeatures {
						mergedAF[k] = v
					}
					for k, v := range out.AudioFeatures {
						mergedAF[k] = v
					}
					out.AudioFeatures = mergedAF
				}
			} else {
				// Keep existing as primary, backfill any missing fields from incoming
				out = cur
				if out.BPM == 0 && in.BPM > 0 {
					out.BPM = in.BPM
				}
				if out.VocalStartSec == 0 && in.VocalStartSec > 0 {
					out.VocalStartSec = in.VocalStartSec
				}
				if out.VocalEndSec == 0 && in.VocalEndSec > 0 {
					out.VocalEndSec = in.VocalEndSec
				}
				if out.IntroSilenceSec == 0 && in.IntroSilenceSec > 0 {
					out.IntroSilenceSec = in.IntroSilenceSec
				}
				if out.OutroSilenceSec == 0 && in.OutroSilenceSec > 0 {
					out.OutroSilenceSec = in.OutroSilenceSec
				}
				if out.Energy == 0 && in.Energy > 0 {
					out.Energy = in.Energy
				}
				if out.LoudnessDB == 0 && in.LoudnessDB != 0 {
					out.LoudnessDB = in.LoudnessDB
				}
				if out.PeakLinear == 0 && in.PeakLinear > 0 {
					out.PeakLinear = in.PeakLinear
				}
				if out.PeakDB == 0 && in.PeakDB != 0 {
					out.PeakDB = in.PeakDB
				}
				if out.NormGainDB == 0 && in.NormGainDB != 0 {
					out.NormGainDB = in.NormGainDB
				}
				if out.Genre == "" && in.Genre != "" {
					out.Genre = in.Genre
				}
				if len(out.Tags) == 0 && len(in.Tags) > 0 {
					out.Tags = in.Tags
				}
				if len(in.AudioFeatures) > 0 {
					mergedAF := make(map[string]any, len(out.AudioFeatures)+len(in.AudioFeatures))
					for k, v := range in.AudioFeatures {
						mergedAF[k] = v
					}
					for k, v := range out.AudioFeatures {
						mergedAF[k] = v
					}
					out.AudioFeatures = mergedAF
				}
			}
		}

		normalizeTrackAnalysis(&out)
		outTagsRaw, _ := json.Marshal(out.Tags)
		outAFRaw := "{}"
		if len(out.AudioFeatures) > 0 {
			if b, mErr := json.Marshal(out.AudioFeatures); mErr == nil {
				outAFRaw = string(b)
			}
		}
		_, err = tx.Exec(`
			INSERT INTO track_analysis (
				track_key, bpm, vocal_start_sec, vocal_end_sec, intro_silence_sec, outro_silence_sec,
				energy, loudness_db, peak_linear, peak_db, norm_gain_db, genre, tags_json, audio_features_json, analyzed_at, version
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(track_key) DO UPDATE SET
				bpm=excluded.bpm,
				vocal_start_sec=excluded.vocal_start_sec,
				vocal_end_sec=excluded.vocal_end_sec,
				intro_silence_sec=excluded.intro_silence_sec,
				outro_silence_sec=excluded.outro_silence_sec,
				energy=excluded.energy,
				loudness_db=excluded.loudness_db,
				peak_linear=excluded.peak_linear,
				peak_db=excluded.peak_db,
				norm_gain_db=excluded.norm_gain_db,
				genre=excluded.genre,
				tags_json=excluded.tags_json,
				audio_features_json=excluded.audio_features_json,
				analyzed_at=excluded.analyzed_at,
				version=excluded.version
		`, out.TrackKey, out.BPM, out.VocalStartSec, out.VocalEndSec, out.IntroSilenceSec, out.OutroSilenceSec,
			out.Energy, out.LoudnessDB, out.PeakLinear, out.PeakDB, out.NormGainDB, out.Genre, string(outTagsRaw), outAFRaw, out.AnalyzedAt.Unix(), out.Version)
		if err != nil {
			return 0, err
		}
		mergedCount++
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	if mergedCount > 0 {
		s.bumpCatalogVersion()
	}
	return mergedCount, nil
}

func (s *Store) GetTrackAnalysis(trackKey string) (TrackAnalysis, bool) {
	var a TrackAnalysis
	var tagsRaw, afRaw string
	var ts int64
	err := s.reader().QueryRow(`
		SELECT track_key, bpm, vocal_start_sec, vocal_end_sec, intro_silence_sec, outro_silence_sec,
		       energy, loudness_db, peak_linear, peak_db, norm_gain_db, genre, tags_json, audio_features_json, analyzed_at, version
		FROM track_analysis WHERE track_key=?`, trackKey).
		Scan(&a.TrackKey, &a.BPM, &a.VocalStartSec, &a.VocalEndSec, &a.IntroSilenceSec, &a.OutroSilenceSec,
			&a.Energy, &a.LoudnessDB, &a.PeakLinear, &a.PeakDB, &a.NormGainDB, &a.Genre, &tagsRaw, &afRaw, &ts, &a.Version)
	if err != nil {
		return TrackAnalysis{}, false
	}
	_ = json.Unmarshal([]byte(tagsRaw), &a.Tags)
	if strings.TrimSpace(afRaw) != "" && afRaw != "{}" {
		_ = json.Unmarshal([]byte(afRaw), &a.AudioFeatures)
	}
	a.AnalyzedAt = time.Unix(ts, 0).UTC()
	normalizeTrackAnalysis(&a)
	return a, true
}

func (s *Store) ListTrackAnalysisMap() (map[string]TrackAnalysis, error) {
	rows, err := s.reader().Query(`
		SELECT track_key, bpm, vocal_start_sec, vocal_end_sec, intro_silence_sec, outro_silence_sec,
		       energy, loudness_db, peak_linear, peak_db, norm_gain_db, genre, tags_json, audio_features_json, analyzed_at, version
		FROM track_analysis`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]TrackAnalysis)
	for rows.Next() {
		var a TrackAnalysis
		var tagsRaw, afRaw string
		var ts int64
		if err := rows.Scan(&a.TrackKey, &a.BPM, &a.VocalStartSec, &a.VocalEndSec, &a.IntroSilenceSec, &a.OutroSilenceSec,
			&a.Energy, &a.LoudnessDB, &a.PeakLinear, &a.PeakDB, &a.NormGainDB, &a.Genre, &tagsRaw, &afRaw, &ts, &a.Version); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(tagsRaw), &a.Tags)
		if strings.TrimSpace(afRaw) != "" && afRaw != "{}" {
			_ = json.Unmarshal([]byte(afRaw), &a.AudioFeatures)
		}
		a.AnalyzedAt = time.Unix(ts, 0).UTC()
		normalizeTrackAnalysis(&a)
		out[a.TrackKey] = a
	}
	return out, nil
}

// ListTrackAnalysis returns TrackAnalysis records optionally filtered by analyzed_at >= sinceUnix.
func (s *Store) ListTrackAnalysis(sinceUnix int64) ([]TrackAnalysis, error) {
	var rows *sql.Rows
	var err error
	if sinceUnix > 0 {
		rows, err = s.reader().Query(`
			SELECT track_key, bpm, vocal_start_sec, vocal_end_sec, intro_silence_sec, outro_silence_sec,
			       energy, loudness_db, peak_linear, peak_db, norm_gain_db, genre, tags_json, audio_features_json, analyzed_at, version
			FROM track_analysis WHERE analyzed_at >= ?`, sinceUnix)
	} else {
		rows, err = s.reader().Query(`
			SELECT track_key, bpm, vocal_start_sec, vocal_end_sec, intro_silence_sec, outro_silence_sec,
			       energy, loudness_db, peak_linear, peak_db, norm_gain_db, genre, tags_json, audio_features_json, analyzed_at, version
			FROM track_analysis`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TrackAnalysis, 0)
	for rows.Next() {
		var a TrackAnalysis
		var tagsRaw, afRaw string
		var ts int64
		if err := rows.Scan(&a.TrackKey, &a.BPM, &a.VocalStartSec, &a.VocalEndSec, &a.IntroSilenceSec, &a.OutroSilenceSec,
			&a.Energy, &a.LoudnessDB, &a.PeakLinear, &a.PeakDB, &a.NormGainDB, &a.Genre, &tagsRaw, &afRaw, &ts, &a.Version); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(tagsRaw), &a.Tags)
		if strings.TrimSpace(afRaw) != "" && afRaw != "{}" {
			_ = json.Unmarshal([]byte(afRaw), &a.AudioFeatures)
		}
		a.AnalyzedAt = time.Unix(ts, 0).UTC()
		normalizeTrackAnalysis(&a)
		out = append(out, a)
	}
	return out, nil
}

func (s *Store) SetTrackRating(trackID string, rating int) (SharedTrackStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var item SharedTrackStats
	var existingRaw string
	if err := s.sql.QueryRow(`SELECT json FROM track_stats WHERE track_id = ?`, trackID).Scan(&existingRaw); err == nil {
		_ = json.Unmarshal([]byte(existingRaw), &item)
	}
	item.TrackID = trackID
	if rating <= 0 {
		item.UserRating = nil
	} else {
		if rating > 5 {
			rating = 5
		}
		r := rating
		item.UserRating = &r
	}
	item.UpdatedAt = time.Now().UTC()
	raw, _ := json.Marshal(item)
	_, err := s.sql.Exec(`
		INSERT INTO track_stats (track_id, updated_at, json) VALUES (?, ?, ?)
		ON CONFLICT(track_id) DO UPDATE SET updated_at=excluded.updated_at, json=excluded.json
	`, item.TrackID, item.UpdatedAt.Unix(), string(raw))
	if err == nil {
		s.bumpCatalogVersion()
	}
	return item, err
}

func (s *Store) SetAlbumRating(albumKey string, rating int) (SharedAlbumRating, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	del := 0
	item := SharedAlbumRating{
		AlbumKey:  albumKey,
		Rating:    rating,
		UpdatedAt: now,
		Deleted:   rating <= 0,
	}
	if rating <= 0 {
		item.Rating = 0
		del = 1
	} else if item.Rating > 5 {
		item.Rating = 5
	}
	raw, _ := json.Marshal(item)
	_, err := s.sql.Exec(`
		INSERT INTO album_ratings (album_key, updated_at, deleted, json) VALUES (?, ?, ?, ?)
		ON CONFLICT(album_key) DO UPDATE SET updated_at=excluded.updated_at, deleted=excluded.deleted, json=excluded.json
	`, item.AlbumKey, item.UpdatedAt.Unix(), del, string(raw))
	if err == nil {
		s.bumpCatalogVersion()
	}
	return item, err
}
