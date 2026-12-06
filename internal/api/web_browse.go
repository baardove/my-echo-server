package api

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	mathrand "math/rand"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/baardove/my-echo-server/internal/config"
	"github.com/baardove/my-echo-server/internal/db"
	"github.com/baardove/my-echo-server/internal/editorial"
	qrcode "github.com/skip2/go-qrcode"
	"golang.org/x/text/unicode/norm"
)

type webTrackDTO struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Artist        string   `json:"artist"`
	AlbumArtist   string   `json:"albumArtist"`
	Album         string   `json:"album"`
	AlbumKey      string   `json:"albumKey"`
	TrackNumber   *int     `json:"trackNumber,omitempty"`
	DiscNumber    *int     `json:"discNumber,omitempty"`
	Year              *int           `json:"year,omitempty"`
	Genre             *string        `json:"genre,omitempty"`
	ArtistNationality string         `json:"artistNationality,omitempty"`
	Audience          []string       `json:"audience,omitempty"`
	Duration          float64        `json:"duration"`
	Format            string         `json:"format"`
	FormatDetail      string         `json:"formatDetail,omitempty"`
	IsHiRes           bool           `json:"isHiRes"`
	ArtworkHash       *string        `json:"artworkHash,omitempty"`
	ArrivalUnix       int64          `json:"arrivalUnix"`
	UserRating        int            `json:"userRating"`
	UserPlayCount     int            `json:"userPlayCount,omitempty"`
	OnlinePopularity  int            `json:"onlinePopularity,omitempty"`
	OnlinePlayCount   *int           `json:"onlinePlayCount,omitempty"`
	OnlineListeners   *int           `json:"onlineListeners,omitempty"`
	OnlineSource      *string        `json:"onlineSource,omitempty"`
	BPM               float64        `json:"bpm,omitempty"`
	VocalStartSec     float64        `json:"vocalStartSec"`
	VocalEndSec       float64        `json:"vocalEndSec,omitempty"`
	IntroSilenceSec   float64        `json:"introSilenceSec,omitempty"`
	OutroSilenceSec   float64        `json:"outroSilenceSec,omitempty"`
	LoudnessDB        float64        `json:"loudnessDB,omitempty"`
	PeakDB            float64        `json:"peakDB,omitempty"`
	NormGainDB        float64        `json:"normGainDB,omitempty"`
	Energy            float64        `json:"energy,omitempty"`
	Tags              []string       `json:"tags,omitempty"`
	AudioFeatures     map[string]any `json:"audioFeatures,omitempty"`
}

type webAlbumDTO struct {
	AlbumKey          string   `json:"albumKey"`
	Title             string   `json:"title"`
	Artist            string   `json:"artist"`
	Year              *int     `json:"year,omitempty"`
	ReleaseDate       string   `json:"releaseDate,omitempty"`
	TrackCount        int      `json:"trackCount"`
	TotalDuration     float64  `json:"totalDuration"`
	ArtworkHash       *string  `json:"artworkHash,omitempty"`
	LatestArrivalUnix int64    `json:"latestArrivalUnix"`
	UserRating        int      `json:"userRating"`
	Genres            []string `json:"genres,omitempty"`
	Tags              []string `json:"tags,omitempty"`
}

type webArtistDTO struct {
	ArtistKey   string  `json:"artistKey"`
	Name        string  `json:"name"`
	AlbumCount  int     `json:"albumCount"`
	TrackCount  int     `json:"trackCount"`
	ArtworkHash *string `json:"artworkHash,omitempty"`
	ImageURL    *string `json:"imageURL,omitempty"`
}

type webPlaylistDTO struct {
	ID                string               `json:"id"`
	Name              string               `json:"name"`
	Description       string               `json:"description"`
	TrackCount        int                  `json:"trackCount"`
	MissingCount      int                  `json:"missingCount"`
	SpotifyPlaylistID string               `json:"spotifyPlaylistID,omitempty"`
	SpotifySourceURL  string               `json:"spotifySourceURL,omitempty"`
	Tracks            []webTrackDTO        `json:"tracks"`
	Items             []webPlaylistItemDTO `json:"items"`
}

func toWebTrack(tr db.TrackRecord) webTrackDTO {
	artist := strings.TrimSpace(tr.Artist)
	if artist == "" {
		artist = strings.TrimSpace(tr.AlbumArtist)
	}
	if artist == "" {
		artist = "Unknown Artist"
	}
	albArtist := strings.TrimSpace(tr.AlbumArtist)
	if albArtist == "" {
		albArtist = artist
	}
	alb := strings.TrimSpace(tr.Album)
	if alb == "" {
		alb = "Unknown Album"
	}
	arr := tr.ModifiedAt.Unix()
	if tr.AddedAt != nil && tr.AddedAt.Unix() > arr {
		arr = tr.AddedAt.Unix()
	}
	detail := formatQualityDetail(tr)
	hiRes := strings.EqualFold(tr.Format, "dsf") || strings.EqualFold(tr.Format, "dff") ||
		(tr.BitDepth != nil && *tr.BitDepth >= 24) ||
		(tr.SampleRate != nil && *tr.SampleRate >= 88200)
	return webTrackDTO{
		ID:           tr.EffectiveID(),
		Title:        tr.Title,
		Artist:       artist,
		AlbumArtist:  albArtist,
		Album:        alb,
		AlbumKey:     strings.ToLower(alb),
		TrackNumber:  tr.TrackNumber,
		DiscNumber:   tr.DiscNumber,
		Year:         tr.Year,
		Genre:        tr.Genre,
		Duration:     tr.Duration,
		Format:       strings.ToUpper(tr.Format),
		FormatDetail: detail,
		IsHiRes:      hiRes,
		ArtworkHash:  tr.ArtworkHash,
		ArrivalUnix:  arr,
	}
}

func formatQualityDetail(tr db.TrackRecord) string {
	f := strings.ToLower(tr.Format)
	if f == "dsf" || f == "dff" {
		if tr.SampleRate != nil && *tr.SampleRate >= 5644800 {
			return "DSD128"
		}
		return "DSD64"
	}
	if tr.BitDepth != nil && tr.SampleRate != nil && *tr.SampleRate > 0 {
		khz := float64(*tr.SampleRate) / 1000.0
		if khz == float64(int(khz)) {
			return fmt.Sprintf("%db/%dkHz", *tr.BitDepth, int(khz))
		}
		return fmt.Sprintf("%db/%.1fkHz", *tr.BitDepth, khz)
	}
	if tr.Bitrate != nil && *tr.Bitrate > 0 {
		return fmt.Sprintf("%dk", *tr.Bitrate)
	}
	return ""
}

type trackFilterParams struct {
	minRating         int
	avoidMaxRating    int
	exactRating       int
	unratedOnly       bool
	genreFilter       string
	tagFilter         string
	eraFilter         string
	nationalityFilter string
	audienceFilter    string
	formatFilter      string
	bpmMin            float64
	bpmMax            float64
	durationMin       float64
	durationMax       float64
}

func parseTrackFilterParams(q url.Values) trackFilterParams {
	minRating, _ := strconv.Atoi(q.Get("minRating"))
	avoidMaxRating, _ := strconv.Atoi(q.Get("avoidMaxRating"))
	exactRating, _ := strconv.Atoi(q.Get("exactRating"))
	bpmMin, _ := strconv.ParseFloat(q.Get("bpmMin"), 64)
	bpmMax, _ := strconv.ParseFloat(q.Get("bpmMax"), 64)
	return trackFilterParams{
		minRating:         minRating,
		avoidMaxRating:    avoidMaxRating,
		exactRating:       exactRating,
		unratedOnly:       parseBoolQuery(q.Get("unratedOnly")),
		genreFilter:       strings.ToLower(strings.TrimSpace(q.Get("genre"))),
		tagFilter:         strings.ToLower(strings.TrimSpace(q.Get("tag"))),
		eraFilter:         strings.ToLower(strings.TrimSpace(q.Get("era"))),
		nationalityFilter: strings.ToLower(strings.TrimSpace(q.Get("nationality"))),
		audienceFilter:    strings.ToLower(strings.TrimSpace(q.Get("audience"))),
		formatFilter:      strings.ToLower(strings.TrimSpace(q.Get("format"))),
		bpmMin:            bpmMin,
		bpmMax:            bpmMax,
		durationMin:       parseDurationFilter(q.Get("durationMin")),
		durationMax:       parseDurationFilter(q.Get("durationMax")),
	}
}

func (f trackFilterParams) hasAny() bool {
	return f.minRating > 0 || f.avoidMaxRating > 0 || f.exactRating > 0 || f.unratedOnly ||
		f.genreFilter != "" || f.tagFilter != "" || f.eraFilter != "" ||
		f.nationalityFilter != "" || f.audienceFilter != "" || f.formatFilter != "" ||
		f.bpmMin > 0 || f.bpmMax > 0 || f.durationMin > 0 || f.durationMax > 0
}

func (f trackFilterParams) matchesTrack(dto webTrackDTO) bool {
	if !ratingMatchesFilter(dto.UserRating, f.minRating, f.avoidMaxRating, f.exactRating, f.unratedOnly) {
		return false
	}
	if f.genreFilter != "" && !matchesAnyCSV(f.genreFilter, func(g string) bool { return trackMatchesGenre(dto, g) }) {
		return false
	}
	if f.tagFilter != "" && !matchesAnyCSV(f.tagFilter, func(t string) bool { return trackMatchesTag(dto, t) }) {
		return false
	}
	if f.eraFilter != "" && !yearMatchesEraCSV(dto.Year, "", f.eraFilter) {
		return false
	}
	if f.nationalityFilter != "" && !matchesAnyCSV(f.nationalityFilter, func(n string) bool { return trackMatchesNationality(dto.ArtistNationality, n) }) {
		return false
	}
	if f.audienceFilter != "" && !matchesAnyCSV(f.audienceFilter, func(a string) bool { return trackMatchesAudience(dto.Audience, a) }) {
		return false
	}
	if f.formatFilter != "" && !matchesAnyCSV(f.formatFilter, func(fm string) bool { return trackMatchesFormat(dto, fm) }) {
		return false
	}
	if f.bpmMin > 0 && (dto.BPM <= 0 || dto.BPM < f.bpmMin) {
		return false
	}
	if f.bpmMax > 0 && (dto.BPM <= 0 || dto.BPM > f.bpmMax) {
		return false
	}
	if f.durationMin > 0 && (dto.Duration <= 0 || dto.Duration < f.durationMin) {
		return false
	}
	if f.durationMax > 0 && (dto.Duration <= 0 || dto.Duration > f.durationMax) {
		return false
	}
	return true
}

func sortWebTrackSlice(items []webTrackDTO, sortMode string) {
	switch sortMode {
	case "recent":
		sort.Slice(items, func(i, j int) bool {
			if items[i].ArrivalUnix != items[j].ArrivalUnix {
				return items[i].ArrivalUnix > items[j].ArrivalUnix
			}
			return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title)
		})
	case "release":
		sort.Slice(items, func(i, j int) bool {
			yi, yj := 0, 0
			if items[i].Year != nil {
				yi = *items[i].Year
			}
			if items[j].Year != nil {
				yj = *items[j].Year
			}
			if yi != yj {
				return yi > yj
			}
			ai, aj := strings.ToLower(items[i].Album), strings.ToLower(items[j].Album)
			if ai != aj {
				return ai < aj
			}
			return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title)
		})
	case "rating":
		sort.Slice(items, func(i, j int) bool {
			if items[i].UserRating != items[j].UserRating {
				return items[i].UserRating > items[j].UserRating
			}
			return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title)
		})
	case "bpm":
		sort.Slice(items, func(i, j int) bool {
			if items[i].BPM != items[j].BPM {
				return items[i].BPM > items[j].BPM
			}
			return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title)
		})
	case "artist":
		sort.Slice(items, func(i, j int) bool {
			ai, aj := strings.ToLower(items[i].Artist), strings.ToLower(items[j].Artist)
			if ai != aj {
				return ai < aj
			}
			return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title)
		})
	default:
		sort.Slice(items, func(i, j int) bool {
			ti, tj := strings.ToLower(items[i].Title), strings.ToLower(items[j].Title)
			if ti != tj {
				return ti < tj
			}
			return strings.ToLower(items[i].Artist) < strings.ToLower(items[j].Artist)
		})
	}
}

func (s *Server) handleWebTracks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	scope := strings.ToLower(strings.TrimSpace(q.Get("scope")))
	sortMode := strings.ToLower(strings.TrimSpace(q.Get("sort")))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 60
	}
	if limit > 200 {
		limit = 200
	}

	snap, err := s.getWebCatalog()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	flt := parseTrackFilterParams(q)
	tokens := parseWebTokens(query)

	var ordered []int
	switch sortMode {
	case "recent":
		ordered = snap.tracksByRecent
	case "release":
		ordered = snap.tracksByRelease
	case "rating":
		ordered = snap.tracksByRating
	case "bpm":
		ordered = snap.tracksByBPM
	case "artist":
		ordered = snap.tracksByArtistIdx
	default:
		ordered = snap.tracksByTitle
	}

	// Fast O(1) slice when browsing without query or filters
	if len(tokens) == 0 && !flt.hasAny() {
		total := len(ordered)
		start := min(offset, total)
		end := min(start+limit, total)
		page := make([]webTrackDTO, 0, end-start)
		for _, idx := range ordered[start:end] {
			page = append(page, snap.tracks[idx].dto)
		}
		writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
			"total":   total,
			"offset":  start,
			"limit":   limit,
			"hasMore": end < total,
			"fuzzy":   false,
			"tracks":  page,
		})
		return
	}

	// Filter-only browse (already pre-sorted by ordered)
	if len(tokens) == 0 {
		var items []webTrackDTO
		for _, idx := range ordered {
			dto := snap.tracks[idx].dto
			if flt.matchesTrack(dto) {
				items = append(items, dto)
			}
		}
		total := len(items)
		start := min(offset, total)
		end := min(start+limit, total)
		page := items[start:end]
		if page == nil {
			page = []webTrackDTO{}
		}
		writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
			"total":   total,
			"offset":  start,
			"limit":   limit,
			"hasMore": end < total,
			"fuzzy":   false,
			"tracks":  page,
		})
		return
	}

	// Search query: Pass 1 (strict folded + trigram-narrowed), Pass 2 (fuzzy fallback on 0 hits)
	fuzzy := false
	var matchedIndices []int
	cands, narrowed := snap.strictCandidateIndices(tokens)
	if narrowed {
		for _, idx := range cands {
			it := snap.tracks[idx]
			if flt.matchesTrack(it.dto) && matchesIndexedTrackStrict(it, scope, tokens) {
				matchedIndices = append(matchedIndices, idx)
			}
		}
	} else {
		for _, idx := range ordered {
			it := snap.tracks[idx]
			if flt.matchesTrack(it.dto) && matchesIndexedTrackStrict(it, scope, tokens) {
				matchedIndices = append(matchedIndices, idx)
			}
		}
	}

	if len(matchedIndices) == 0 && hasPositiveTextToken(tokens) {
		fcands, fnarrowed := snap.fuzzyCandidateIndices(tokens)
		if fnarrowed {
			for _, idx := range fcands {
				it := snap.tracks[idx]
				if flt.matchesTrack(it.dto) {
					if _, ok := matchesIndexedTrackFuzzy(it, scope, tokens); ok {
						matchedIndices = append(matchedIndices, idx)
					}
				}
			}
		} else {
			for _, idx := range ordered {
				it := snap.tracks[idx]
				if flt.matchesTrack(it.dto) {
					if _, ok := matchesIndexedTrackFuzzy(it, scope, tokens); ok {
						matchedIndices = append(matchedIndices, idx)
					}
				}
			}
		}
		// Safeguard for rare 4-5 letter transpositions with 0 shared trigrams
		if len(matchedIndices) == 0 && fnarrowed {
			hasShortFuzzyTok := false
			for _, tok := range tokens {
				if !tok.exclude && (tok.field == "" || tok.field == "track" || tok.field == "artist" || tok.field == "album") &&
					tok.compactRune >= 4 && tok.compactRune <= 5 {
					hasShortFuzzyTok = true
					break
				}
			}
			if hasShortFuzzyTok {
				for _, idx := range ordered {
					it := snap.tracks[idx]
					if flt.matchesTrack(it.dto) {
						if _, ok := matchesIndexedTrackFuzzy(it, scope, tokens); ok {
							matchedIndices = append(matchedIndices, idx)
						}
					}
				}
			}
		}
		if len(matchedIndices) > 0 {
			fuzzy = true
		}
	}

	relevanceSort := sortMode == "" || sortMode == "relevance"
	var items []webTrackDTO
	if relevanceSort {
		type scoredIdx struct {
			idx   int
			score int
		}
		scored := make([]scoredIdx, len(matchedIndices))
		for i, idx := range matchedIndices {
			scored[i] = scoredIdx{
				idx:   idx,
				score: scoreIndexedTrackMatch(snap.tracks[idx], scope, tokens, fuzzy),
			}
		}
		sort.Slice(scored, func(i, j int) bool {
			if scored[i].score != scored[j].score {
				return scored[i].score > scored[j].score
			}
			a, b := snap.tracks[scored[i].idx], snap.tracks[scored[j].idx]
			if a.dto.OnlinePopularity != b.dto.OnlinePopularity {
				return a.dto.OnlinePopularity > b.dto.OnlinePopularity
			}
			if a.dto.UserRating != b.dto.UserRating {
				return a.dto.UserRating > b.dto.UserRating
			}
			if a.titleLower != b.titleLower {
				return a.titleLower < b.titleLower
			}
			return a.artistLower < b.artistLower
		})
		total := len(scored)
		start := min(offset, total)
		end := min(start+limit, total)
		page := make([]webTrackDTO, 0, end-start)
		for _, sc := range scored[start:end] {
			page = append(page, snap.tracks[sc.idx].dto)
		}
		writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
			"total":   total,
			"offset":  start,
			"limit":   limit,
			"hasMore": end < total,
			"fuzzy":   fuzzy,
			"tracks":  page,
		})
		return
	}

	items = make([]webTrackDTO, len(matchedIndices))
	for i, idx := range matchedIndices {
		items[i] = snap.tracks[idx].dto
	}
	if narrowed || fuzzy {
		sortWebTrackSlice(items, sortMode)
	}

	total := len(items)
	start := min(offset, total)
	end := min(start+limit, total)
	page := items[start:end]
	if page == nil {
		page = []webTrackDTO{}
	}
	writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
		"total":   total,
		"offset":  start,
		"limit":   limit,
		"hasMore": end < total,
		"fuzzy":   fuzzy,
		"tracks":  page,
	})
}

func (s *Server) handleWebTrackDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Missing track id"})
		return
	}

	var tr db.TrackRecord
	var dto webTrackDTO
	foundInSnap := false
	if snap, err := s.getWebCatalog(); err == nil {
		if idx, ok := snap.trackByID[id]; ok {
			it := snap.tracks[idx]
			tr = it.rec
			dto = it.dto
			foundInSnap = true
		}
	}
	if !foundInSnap {
		rec, err := s.store.FindTrackByID(id)
		if err != nil || rec == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Track not found"})
			return
		}
		tr = *rec
		dto = toWebTrack(tr)
	}

	var statsPtr *db.SharedTrackStats
	for _, key := range []string{tr.EffectiveID(), tr.TrackKey, tr.LegacyID} {
		if key == "" {
			continue
		}
		if st, err := s.store.GetTrackStats(key); err == nil && st != nil {
			statsPtr = st
			break
		}
	}

	var analysisPtr *db.TrackAnalysis
	if an, ok := s.store.GetTrackAnalysis(tr.TrackKey); ok {
		cp := an
		analysisPtr = &cp
	}

	albKey := strings.ToLower(strings.TrimSpace(tr.Album))
	albEd, _ := s.store.GetAlbumEditorial(albKey)

	var artEd *db.ArtistEditorial
	for _, key := range []string{
		strings.ToLower(strings.TrimSpace(dto.AlbumArtist)),
		strings.ToLower(strings.TrimSpace(dto.Artist)),
		editorial.PrimaryArtistKey(dto.AlbumArtist),
		editorial.PrimaryArtistKey(dto.Artist),
	} {
		if key == "" {
			continue
		}
		if ed, err := s.store.GetArtistEditorial(key); err == nil && ed != nil {
			artEd = ed
			break
		}
	}

	if !foundInSnap {
		var statsMap map[string]db.SharedTrackStats
		if statsPtr != nil {
			statsMap = map[string]db.SharedTrackStats{statsPtr.TrackID: *statsPtr}
		}
		var analysisMap map[string]db.TrackAnalysis
		if analysisPtr != nil {
			analysisMap = map[string]db.TrackAnalysis{tr.TrackKey: *analysisPtr}
		}
		var albEdMap map[string]db.AlbumEditorial
		var edGenresByAlb map[string][]string
		if albEd != nil {
			albEdMap = map[string]db.AlbumEditorial{albKey: *albEd}
			edGenresByAlb = albumEditorialGenresFromMap(albEdMap)
		}
		var artEdMap map[string]db.ArtistEditorial
		if artEd != nil {
			artEdMap = map[string]db.ArtistEditorial{strings.ToLower(strings.TrimSpace(artEd.ArtistKey)): *artEd}
		}
		enrichTrackDTOWithEditorial(&dto, tr, statsMap, analysisMap, edGenresByAlb, albEdMap, artEdMap)
	}

	libName := tr.LibraryID
	if s.cfg != nil {
		if lib, ok := s.cfg.LibraryByID(tr.LibraryID); ok && lib.Name != "" {
			libName = lib.Name
		}
	}

	writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
		"track":           dto,
		"record":          tr,
		"libraryName":     libName,
		"analysis":        analysisPtr,
		"stats":           statsPtr,
		"albumEditorial":  albEd,
		"artistEditorial": artEd,
	})
}

func (s *Server) handleWebAlbums(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	sortMode := strings.ToLower(strings.TrimSpace(q.Get("sort")))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 48
	}
	if limit > 200 {
		limit = 200
	}

	snap, err := s.getWebCatalog()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	flt := parseTrackFilterParams(q)
	tokens := parseWebTokens(query)

	var ordered []int
	switch sortMode {
	case "title":
		ordered = snap.albumsByTitle
	case "release":
		ordered = snap.albumsByRelease
	case "rating":
		ordered = snap.albumsByRating
	default:
		ordered = snap.albumsByRecent
	}

	albumMatchesNonText := func(alb indexedWebAlbum) bool {
		if flt.exactRating > 0 {
			inMask := flt.exactRating <= 5 && (alb.trackRatingMask&(1<<uint(flt.exactRating))) != 0
			if alb.dto.UserRating != flt.exactRating && !inMask {
				return false
			}
		} else if !ratingMatchesFilter(alb.effRating, flt.minRating, flt.avoidMaxRating, 0, flt.unratedOnly) {
			return false
		}
		if flt.genreFilter != "" && !matchesAnyCSV(flt.genreFilter, func(want string) bool {
			for _, g := range alb.genresLower {
				if strings.Contains(g, want) {
					return true
				}
			}
			return false
		}) {
			return false
		}
		if flt.tagFilter != "" && !matchesAnyCSV(flt.tagFilter, func(want string) bool {
			for _, t := range alb.tagsLower {
				if strings.Contains(t, want) {
					return true
				}
			}
			for _, g := range alb.genresLower {
				if strings.Contains(g, want) {
					return true
				}
			}
			return false
		}) {
			return false
		}
		if flt.eraFilter != "" && !yearMatchesEraCSV(alb.dto.Year, alb.dto.ReleaseDate, flt.eraFilter) {
			return false
		}
		if flt.nationalityFilter != "" {
			if !matchesAnyCSV(flt.nationalityFilter, func(want string) bool {
				if len(alb.nats) == 0 {
					return trackMatchesNationality("", want)
				}
				for _, n := range alb.nats {
					if trackMatchesNationality(n, want) {
						return true
					}
				}
				return false
			}) {
				return false
			}
		}
		if flt.audienceFilter != "" {
			if !matchesAnyCSV(flt.audienceFilter, func(want string) bool {
				return trackMatchesAudience(alb.auds, want)
			}) {
				return false
			}
		}
		if flt.formatFilter != "" && !matchesAnyCSV(flt.formatFilter, func(want string) bool {
			switch want {
			case "hires", "hi-res":
				return alb.hasHiRes
			case "lossless":
				return alb.hasLossless
			case "lossy":
				return alb.hasLossy
			default:
				return alb.formats[want]
			}
		}) {
			return false
		}
		if flt.durationMin > 0 || flt.durationMax > 0 {
			okDur := false
			for _, dur := range alb.trackDurations {
				if flt.durationMin > 0 && dur < flt.durationMin {
					continue
				}
				if flt.durationMax > 0 && dur > flt.durationMax {
					continue
				}
				okDur = true
				break
			}
			if !okDur {
				return false
			}
		}
		return true
	}

	if len(tokens) == 0 && !flt.hasAny() {
		total := len(ordered)
		start := min(offset, total)
		end := min(start+limit, total)
		page := make([]webAlbumDTO, 0, end-start)
		for _, idx := range ordered[start:end] {
			page = append(page, snap.albums[idx].dto)
		}
		writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
			"total":   total,
			"offset":  start,
			"limit":   limit,
			"hasMore": end < total,
			"fuzzy":   false,
			"albums":  page,
		})
		return
	}

	var albums []webAlbumDTO
	for _, idx := range ordered {
		alb := snap.albums[idx]
		if !albumMatchesNonText(alb) {
			continue
		}
		if len(tokens) > 0 && !matchesAlbumTokens(alb, tokens, false) {
			continue
		}
		albums = append(albums, alb.dto)
	}

	fuzzy := false
	if len(albums) == 0 && hasPositiveTextToken(tokens) {
		for _, idx := range ordered {
			alb := snap.albums[idx]
			if !albumMatchesNonText(alb) {
				continue
			}
			if matchesAlbumTokens(alb, tokens, true) {
				albums = append(albums, alb.dto)
			}
		}
		if len(albums) > 0 {
			fuzzy = true
		}
	}

	total := len(albums)
	start := min(offset, total)
	end := min(start+limit, total)
	page := albums[start:end]
	if page == nil {
		page = []webAlbumDTO{}
	}
	writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
		"total":   total,
		"offset":  start,
		"limit":   limit,
		"hasMore": end < total,
		"fuzzy":   fuzzy,
		"albums":  page,
	})
}

func (s *Server) handleWebAlbumDetail(w http.ResponseWriter, r *http.Request) {
	key := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("key")))
	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Missing album key"})
		return
	}

	snap, err := s.getWebCatalog()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	idxList := snap.tracksByAlbum[key]
	matched := make([]webTrackDTO, 0, len(idxList))
	var albSummary *webAlbumDTO
	albRating := snap.albumRatings[key]
	for _, idx := range idxList {
		dto := snap.tracks[idx].dto
		matched = append(matched, dto)
		if albSummary == nil {
			albSummary = &webAlbumDTO{
				AlbumKey:          key,
				Title:             dto.Album,
				Artist:            dto.AlbumArtist,
				Year:              dto.Year,
				ArtworkHash:       dto.ArtworkHash,
				LatestArrivalUnix: dto.ArrivalUnix,
				UserRating:        albRating,
			}
		}
		albSummary.TrackCount++
		albSummary.TotalDuration += dto.Duration
		if albSummary.ArtworkHash == nil && dto.ArtworkHash != nil {
			albSummary.ArtworkHash = dto.ArtworkHash
		}
		if albSummary.Year == nil && dto.Year != nil {
			albSummary.Year = dto.Year
		}
	}

	editorial, _ := s.store.GetAlbumEditorial(key)
	if editorial == nil && s.editorial != nil && len(matched) > 0 {
		editorial = s.editorial.EnsureAlbum(r.Context(), key, matched[0].AlbumArtist, matched[0].Album)
	}

	writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
		"albumKey":   key,
		"album":      albSummary,
		"userRating": albRating,
		"tracks":     matched,
		"editorial":  editorial,
	})
}

func (s *Server) handleWebArtists(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 60
	}
	if limit > 200 {
		limit = 200
	}

	snap, err := s.getWebCatalog()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	flt := parseTrackFilterParams(q)
	tokens := parseWebTokens(query)
	hasTrackFilter := flt.hasAny()

	if !hasTrackFilter {
		if len(tokens) == 0 {
			total := len(snap.artists)
			start := min(offset, total)
			end := min(start+limit, total)
			page := make([]webArtistDTO, 0, end-start)
			for _, art := range snap.artists[start:end] {
				page = append(page, art.dto)
			}
			writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
				"total":   total,
				"offset":  start,
				"limit":   limit,
				"hasMore": end < total,
				"fuzzy":   false,
				"artists": page,
			})
			return
		}

		var out []webArtistDTO
		for _, art := range snap.artists {
			if matchesArtistTokens(art.nameFold, art.nameNorm, art.nameCompact, art.nameWords, tokens, false) {
				out = append(out, art.dto)
			}
		}
		fuzzy := false
		if len(out) == 0 && hasPositiveTextToken(tokens) {
			for _, art := range snap.artists {
				if matchesArtistTokens(art.nameFold, art.nameNorm, art.nameCompact, art.nameWords, tokens, true) {
					out = append(out, art.dto)
				}
			}
			if len(out) > 0 {
				fuzzy = true
			}
		}
		total := len(out)
		start := min(offset, total)
		end := min(start+limit, total)
		page := out[start:end]
		if page == nil {
			page = []webArtistDTO{}
		}
		writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
			"total":   total,
			"offset":  start,
			"limit":   limit,
			"hasMore": end < total,
			"fuzzy":   fuzzy,
			"artists": page,
		})
		return
	}

	type acc struct {
		dto    webArtistDTO
		albums map[string]struct{}
	}
	byKey := make(map[string]*acc)
	for _, it := range snap.tracks {
		dto := it.dto
		if !flt.matchesTrack(dto) {
			continue
		}
		name := dto.AlbumArtist
		if name == "" {
			name = dto.Artist
		}
		key := strings.ToLower(name)
		a, ok := byKey[key]
		if !ok {
			var imgPtr *string
			if u, ok := snap.artistImgMap[key]; ok {
				cp := u
				imgPtr = &cp
			}
			a = &acc{
				dto:    webArtistDTO{ArtistKey: key, Name: name, ArtworkHash: dto.ArtworkHash, ImageURL: imgPtr},
				albums: make(map[string]struct{}),
			}
			byKey[key] = a
		}
		a.dto.TrackCount++
		a.albums[dto.AlbumKey] = struct{}{}
		if a.dto.ArtworkHash == nil && dto.ArtworkHash != nil {
			a.dto.ArtworkHash = dto.ArtworkHash
		}
	}

	type candArtist struct {
		dto         webArtistDTO
		nameFold    string
		nameNorm    string
		nameCompact string
		nameWords   []string
		nameLower   string
	}
	all := make([]candArtist, 0, len(byKey))
	for _, a := range byKey {
		a.dto.AlbumCount = len(a.albums)
		nFold := webFoldText(a.dto.Name)
		nNorm := webNormWords(nFold)
		all = append(all, candArtist{
			dto:         a.dto,
			nameFold:    nFold,
			nameNorm:    nNorm,
			nameCompact: webCompactAlnum(nFold),
			nameWords:   strings.Fields(nNorm),
			nameLower:   strings.ToLower(a.dto.Name),
		})
	}
	sort.Slice(all, func(i, j int) bool {
		return all[i].nameLower < all[j].nameLower
	})

	var out []webArtistDTO
	fuzzy := false
	if len(tokens) == 0 {
		out = make([]webArtistDTO, len(all))
		for i, c := range all {
			out[i] = c.dto
		}
	} else {
		for _, c := range all {
			if matchesArtistTokens(c.nameFold, c.nameNorm, c.nameCompact, c.nameWords, tokens, false) {
				out = append(out, c.dto)
			}
		}
		if len(out) == 0 && hasPositiveTextToken(tokens) {
			for _, c := range all {
				if matchesArtistTokens(c.nameFold, c.nameNorm, c.nameCompact, c.nameWords, tokens, true) {
					out = append(out, c.dto)
				}
			}
			if len(out) > 0 {
				fuzzy = true
			}
		}
	}

	total := len(out)
	start := min(offset, total)
	end := min(start+limit, total)
	page := out[start:end]
	if page == nil {
		page = []webArtistDTO{}
	}
	writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
		"total":   total,
		"offset":  start,
		"limit":   limit,
		"hasMore": end < total,
		"fuzzy":   fuzzy,
		"artists": page,
	})
}

func (s *Server) handleWebArtistDetail(w http.ResponseWriter, r *http.Request) {
	rawKey := strings.TrimSpace(r.URL.Query().Get("key"))
	key := strings.ToLower(rawKey)
	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Missing artist key"})
		return
	}
	displayHint := strings.TrimSpace(r.URL.Query().Get("name"))

	snap, err := s.getWebCatalog()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	ownAlbumsByKey := make(map[string]*webAlbumDTO)
	albGenreSet := make(map[string]map[string]bool)
	artistGenreCounts := make(map[string]int)
	artistGenreDisplay := make(map[string]string)

	var matched []webTrackDTO
	var appearsOn []webTrackDTO
	var totalDuration float64
	var totalBytes int64
	var canonicalName string
	var heroArtHash *string

	for _, idx := range snap.tracksByArtist[key] {
		it := snap.tracks[idx]
		dto := it.dto
		ownMatch := artistFieldMatchesKey(dto.AlbumArtist, key)
		trackMatch := !ownMatch && artistFieldMatchesKey(dto.Artist, key)
		if !ownMatch && !trackMatch {
			continue
		}

		if canonicalName == "" {
			if strings.EqualFold(strings.TrimSpace(dto.AlbumArtist), key) {
				canonicalName = strings.TrimSpace(dto.AlbumArtist)
			} else if strings.EqualFold(strings.TrimSpace(dto.Artist), key) {
				canonicalName = strings.TrimSpace(dto.Artist)
			}
		}
		if heroArtHash == nil && dto.ArtworkHash != nil {
			heroArtHash = dto.ArtworkHash
		}

		totalDuration += dto.Duration
		totalBytes += it.rec.FileSize
		matched = append(matched, dto)

		if dto.Genre != nil && strings.TrimSpace(*dto.Genre) != "" {
			g := strings.TrimSpace(*dto.Genre)
			gk := strings.ToLower(g)
			artistGenreCounts[gk]++
			if artistGenreDisplay[gk] == "" {
				artistGenreDisplay[gk] = g
			}
		}

		if ownMatch {
			alb, ok := ownAlbumsByKey[dto.AlbumKey]
			if !ok {
				alb = &webAlbumDTO{
					AlbumKey:          dto.AlbumKey,
					Title:             dto.Album,
					Artist:            dto.AlbumArtist,
					Year:              dto.Year,
					ArtworkHash:       dto.ArtworkHash,
					LatestArrivalUnix: dto.ArrivalUnix,
					UserRating:        snap.albumRatings[dto.AlbumKey],
				}
				ownAlbumsByKey[dto.AlbumKey] = alb
				albGenreSet[dto.AlbumKey] = make(map[string]bool)
			}
			alb.TrackCount++
			alb.TotalDuration += dto.Duration
			if alb.ArtworkHash == nil && dto.ArtworkHash != nil {
				alb.ArtworkHash = dto.ArtworkHash
			}
			if alb.Year == nil && dto.Year != nil {
				alb.Year = dto.Year
			}
			if dto.ArrivalUnix > alb.LatestArrivalUnix {
				alb.LatestArrivalUnix = dto.ArrivalUnix
			}
			if dto.Genre != nil && strings.TrimSpace(*dto.Genre) != "" {
				albGenreSet[dto.AlbumKey][strings.TrimSpace(*dto.Genre)] = true
			}
		} else {
			appearsOn = append(appearsOn, dto)
		}
	}

	if canonicalName == "" {
		if displayHint != "" {
			canonicalName = displayHint
		} else {
			canonicalName = rawKey
		}
	}

	albums := make([]webAlbumDTO, 0, len(ownAlbumsByKey))
	for ak, alb := range ownAlbumsByKey {
		if rd, ok := snap.edReleaseByAlb[ak]; ok {
			alb.ReleaseDate = rd
			if alb.Year == nil && len(rd) >= 4 {
				if y, err := strconv.Atoi(rd[:4]); err == nil && y > 1900 {
					alb.Year = &y
				}
			}
		} else if alb.Year != nil && *alb.Year > 0 {
			alb.ReleaseDate = fmt.Sprintf("%04d-00-00", *alb.Year)
		}
		for g := range albGenreSet[ak] {
			alb.Genres = append(alb.Genres, g)
		}
		sort.Strings(alb.Genres)
		if heroArtHash == nil && alb.ArtworkHash != nil {
			heroArtHash = alb.ArtworkHash
		}
		albums = append(albums, *alb)
	}
	sort.Slice(albums, func(i, j int) bool {
		yi, yj := albumReleaseYear(albums[i]), albumReleaseYear(albums[j])
		if yi != yj {
			return yi > yj
		}
		if albums[i].ReleaseDate != albums[j].ReleaseDate {
			return albums[i].ReleaseDate > albums[j].ReleaseDate
		}
		return strings.ToLower(albums[i].Title) < strings.ToLower(albums[j].Title)
	})

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].AlbumKey != matched[j].AlbumKey {
			yi, yj := 0, 0
			if matched[i].Year != nil {
				yi = *matched[i].Year
			}
			if matched[j].Year != nil {
				yj = *matched[j].Year
			}
			if yi != yj {
				return yi > yj
			}
			return matched[i].AlbumKey < matched[j].AlbumKey
		}
		di, dj := 1, 1
		if matched[i].DiscNumber != nil {
			di = *matched[i].DiscNumber
		}
		if matched[j].DiscNumber != nil {
			dj = *matched[j].DiscNumber
		}
		if di != dj {
			return di < dj
		}
		ti, tj := 999, 999
		if matched[i].TrackNumber != nil {
			ti = *matched[i].TrackNumber
		}
		if matched[j].TrackNumber != nil {
			tj = *matched[j].TrackNumber
		}
		if ti != tj {
			return ti < tj
		}
		return strings.ToLower(matched[i].Title) < strings.ToLower(matched[j].Title)
	})

	// Popular / Top-Rated tracks (top 5 by onlinePopularity, userRating, userPlayCount)
	var popular []webTrackDTO
	for _, tr := range matched {
		if tr.OnlinePopularity > 0 || tr.UserRating >= 3 || tr.UserPlayCount > 0 {
			popular = append(popular, tr)
		}
	}
	sort.Slice(popular, func(i, j int) bool {
		if popular[i].OnlinePopularity != popular[j].OnlinePopularity {
			return popular[i].OnlinePopularity > popular[j].OnlinePopularity
		}
		if popular[i].UserRating != popular[j].UserRating {
			return popular[i].UserRating > popular[j].UserRating
		}
		if popular[i].UserPlayCount != popular[j].UserPlayCount {
			return popular[i].UserPlayCount > popular[j].UserPlayCount
		}
		return strings.ToLower(popular[i].Title) < strings.ToLower(popular[j].Title)
	})
	if len(popular) > 5 {
		popular = popular[:5]
	}

	// Top genres for artist hero
	type gkv struct {
		name string
		n    int
	}
	var gList []gkv
	for gk, n := range artistGenreCounts {
		gList = append(gList, gkv{name: artistGenreDisplay[gk], n: n})
	}
	sort.Slice(gList, func(i, j int) bool {
		if gList[i].n != gList[j].n {
			return gList[i].n > gList[j].n
		}
		return gList[i].name < gList[j].name
	})
	genres := make([]string, 0, min(len(gList), 6))
	for _, item := range gList {
		if len(genres) >= 6 {
			break
		}
		genres = append(genres, item.name)
	}

	artistEditorial, _ := s.store.GetArtistEditorial(key)
	if artistEditorial == nil && canonicalName != "" {
		if pk := editorial.PrimaryArtistKey(canonicalName); pk != "" && pk != key {
			artistEditorial, _ = s.store.GetArtistEditorial(pk)
		}
	}
	if artistEditorial == nil && s.editorial != nil && canonicalName != "" {
		artistEditorial = s.editorial.EnsureArtist(r.Context(), key, canonicalName)
	}

	if matched == nil {
		matched = []webTrackDTO{}
	}
	if appearsOn == nil {
		appearsOn = []webTrackDTO{}
	}
	if popular == nil {
		popular = []webTrackDTO{}
	}

	writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
		"artistKey":        key,
		"name":             canonicalName,
		"artworkHash":      heroArtHash,
		"albumCount":       len(albums),
		"trackCount":       len(matched),
		"totalDuration":    totalDuration,
		"totalBytes":       totalBytes,
		"genres":           genres,
		"albums":           albums,
		"popularTracks":    popular,
		"appearsOnTracks":  appearsOn,
		"tracks":           matched,
		"editorial":        artistEditorial,
		"lidarrConfigured": s.lidarr != nil && s.lidarr.IsConfigured(),
	})
}

func artistFieldMatchesKey(raw, key string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || key == "" {
		return false
	}
	if s == key {
		return true
	}
	for _, part := range splitArtistCredits(s) {
		if part == key {
			return true
		}
	}
	return false
}

func splitArtistCredits(lower string) []string {
	replacer := strings.NewReplacer(
		" feat. ", "|",
		" feat ", "|",
		" ft. ", "|",
		" ft ", "|",
		" featuring ", "|",
		" & ", "|",
		"; ", "|",
		", ", "|",
		" / ", "|",
		" x ", "|",
		" with ", "|",
	)
	cleaned := strings.NewReplacer("(", " ", ")", " ", "[", " ", "]", " ").Replace(lower)
	parts := strings.Split(replacer.Replace(cleaned), "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (s *Server) loadTrackStatsMap() map[string]db.SharedTrackStats {
	stats, err := s.store.ListTrackStats()
	if err != nil {
		return nil
	}
	m := make(map[string]db.SharedTrackStats, len(stats))
	for _, st := range stats {
		m[st.TrackID] = st
	}
	return m
}

func lookupTrackStats(statsMap map[string]db.SharedTrackStats, tr db.TrackRecord) (db.SharedTrackStats, bool) {
	if statsMap == nil {
		return db.SharedTrackStats{}, false
	}
	if st, ok := statsMap[tr.EffectiveID()]; ok {
		return st, true
	}
	if st, ok := statsMap[tr.TrackKey]; ok {
		return st, true
	}
	if tr.LegacyID != "" {
		if st, ok := statsMap[tr.LegacyID]; ok {
			return st, true
		}
	}
	return db.SharedTrackStats{}, false
}

func (s *Server) handleWebPlaylists(w http.ResponseWriter, r *http.Request) {
	pls, err := s.store.ListPlaylists(false)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	byID := s.loadWebTrackLookup()
	out := make([]webPlaylistDTO, 0, len(pls))
	for _, p := range pls {
		out = append(out, s.buildWebPlaylistDTO(p, byID))
	}
	writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
		"playlists":        out,
		"lidarrConfigured": s.lidarr != nil && s.lidarr.IsConfigured(),
	})
}

func (s *Server) handlePartyQR(w http.ResponseWriter, r *http.Request) {
	st := s.party.Status()
	targetURL := fmt.Sprintf("http://%s:%d", s.cfg.EffectiveAdvertiseHost(), s.cfg.PartyHTTPPort)
	if st.JoinURL != nil && *st.JoinURL != "" {
		targetURL = *st.JoinURL
	}
	if strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode"))) != "lan" {
		if pubBase := s.activePublicBaseURL(r); pubBase != "" {
			switch s.cfg.Remote.PublicPartyAccess {
			case config.RemoteAccessPublic:
				targetURL = pubBase + "/party"
			case config.RemoteAccessToken:
				targetURL = pubBase + "/party/" + url.PathEscape(s.cfg.Remote.PartyShareToken)
			}
		}
	}
	if custom := strings.TrimSpace(r.URL.Query().Get("url")); custom != "" {
		targetURL = custom
	}
	pngBytes, err := qrcode.Encode(targetURL, qrcode.Medium, 320)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "QR generation failed"})
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(pngBytes)
}

// --- Simple multi-field token matcher for Web Browse ---

type simpleToken struct {
	field   string
	val     string
	exclude bool
}

func parseSimpleTokens(raw string) []simpleToken {
	var out []simpleToken
	for _, tok := range strings.Fields(raw) {
		t := simpleToken{}
		if strings.HasPrefix(tok, "-") {
			t.exclude = true
			tok = tok[1:]
		} else if strings.HasPrefix(tok, "+") {
			tok = tok[1:]
		}
		if c := strings.IndexByte(tok, ':'); c > 0 {
			f := strings.ToLower(tok[:c])
			v := strings.ToLower(strings.TrimSpace(tok[c+1:]))
			switch f {
			case "artist", "track", "title", "album", "genre", "year", "format", "tag", "stars", "rating", "nationality", "origin", "audience":
				if f == "title" {
					f = "track"
				}
				if f == "rating" {
					f = "stars"
				}
				if f == "origin" {
					f = "nationality"
				}
				t.field = f
				t.val = v
			default:
				t.val = strings.ToLower(tok)
			}
		} else {
			t.val = strings.ToLower(tok)
		}
		if t.val != "" {
			out = append(out, t)
		}
	}
	return out
}

func matchesWebTokens(dto webTrackDTO, scope string, tokens []simpleToken) bool {
	titleL := strings.ToLower(dto.Title)
	artistL := strings.ToLower(dto.Artist)
	albArtistL := strings.ToLower(dto.AlbumArtist)
	albumL := strings.ToLower(dto.Album)
	genreL := ""
	if dto.Genre != nil {
		genreL = strings.ToLower(*dto.Genre)
	}
	yearS := ""
	if dto.Year != nil {
		yearS = strconv.Itoa(*dto.Year)
	}
	fmtL := strings.ToLower(dto.Format)

	matchField := func(field, needle string) bool {
		switch field {
		case "track":
			return strings.Contains(titleL, needle)
		case "artist":
			return strings.Contains(artistL, needle) || strings.Contains(albArtistL, needle)
		case "album":
			return strings.Contains(albumL, needle)
		case "genre":
			return trackMatchesGenre(dto, needle)
		case "tag":
			return trackMatchesTag(dto, needle)
		case "stars":
			minR, _ := strconv.Atoi(strings.TrimSuffix(needle, "+"))
			return dto.UserRating >= minR
		case "year":
			return yearS != "" && strings.Contains(yearS, needle)
		case "format":
			return trackMatchesFormat(dto, needle) || strings.Contains(fmtL, needle)
		case "nationality":
			return trackMatchesNationality(dto.ArtistNationality, needle)
		case "audience":
			return trackMatchesAudience(dto.Audience, needle)
		default:
			return strings.Contains(titleL, needle) ||
				strings.Contains(artistL, needle) ||
				strings.Contains(albArtistL, needle) ||
				strings.Contains(albumL, needle) ||
				strings.Contains(genreL, needle) ||
				trackMatchesTag(dto, needle) ||
				(yearS != "" && strings.Contains(yearS, needle))
		}
	}

	scopeField := ""
	if scope == "track" || scope == "artist" || scope == "album" {
		scopeField = scope
	}
	for _, tok := range tokens {
		f := tok.field
		if f == "" && !tok.exclude {
			f = scopeField
		}
		hit := matchField(f, tok.val)
		if tok.exclude && hit {
			return false
		}
		if !tok.exclude && !hit {
			return false
		}
	}
	return true
}

func webFoldText(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ToLower(strings.TrimSpace(s))
	var pre strings.Builder
	pre.Grow(len(s))
	for _, r := range s {
		switch r {
		case 'ø':
			pre.WriteString("o")
		case 'æ':
			pre.WriteString("ae")
		case 'å':
			pre.WriteString("a")
		case 'ß':
			pre.WriteString("ss")
		case 'ð':
			pre.WriteString("d")
		case 'þ':
			pre.WriteString("th")
		case 'ł':
			pre.WriteString("l")
		case 'œ':
			pre.WriteString("oe")
		default:
			pre.WriteRune(r)
		}
	}
	decomposed := norm.NFD.String(pre.String())
	var out strings.Builder
	out.Grow(len(decomposed))
	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

func webNormWords(folded string) string {
	var b strings.Builder
	b.Grow(len(folded))
	lastSpace := true
	for _, r := range folded {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func webCompactAlnum(folded string) string {
	var b strings.Builder
	b.Grow(len(folded))
	for _, r := range folded {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func webContainsPhrase(normHaystack, normNeedle string) bool {
	if normHaystack == "" || normNeedle == "" {
		return false
	}
	return normHaystack == normNeedle ||
		strings.HasPrefix(normHaystack, normNeedle+" ") ||
		strings.HasSuffix(normHaystack, " "+normNeedle) ||
		strings.Contains(normHaystack, " "+normNeedle+" ")
}

func webFieldTier(fieldFold, fieldNorm, fieldCompact, tokFold, tokNorm, tokCompact string) int {
	if (tokFold != "" && fieldFold == tokFold) ||
		(tokNorm != "" && fieldNorm == tokNorm) ||
		(len(tokCompact) >= 3 && fieldCompact == tokCompact) {
		return 4
	}
	if tokNorm != "" && webContainsPhrase(fieldNorm, tokNorm) {
		return 3
	}
	if tokNorm != "" && (strings.HasPrefix(fieldNorm, tokNorm) || strings.Contains(fieldNorm, " "+tokNorm)) {
		return 2
	}
	if len(tokCompact) >= 3 && strings.HasPrefix(fieldCompact, tokCompact) {
		return 2
	}
	if (tokFold != "" && strings.Contains(fieldFold, tokFold)) ||
		(tokNorm != "" && strings.Contains(fieldNorm, tokNorm)) ||
		(len(tokCompact) >= 4 && strings.Contains(fieldCompact, tokCompact)) {
		return 1
	}
	return 0
}

func webTrackPopularityScore(dto webTrackDTO) int {
	popPts := 0
	if dto.OnlinePopularity > 0 {
		p := min(100, dto.OnlinePopularity)
		popPts = p * 80 / 100
	} else if dto.OnlineListeners != nil && *dto.OnlineListeners > 0 {
		popPts = min(70, int(math.Log10(float64(*dto.OnlineListeners+1))*12))
	} else if dto.OnlinePlayCount != nil && *dto.OnlinePlayCount > 0 {
		popPts = min(65, int(math.Log10(float64(*dto.OnlinePlayCount+1))*9))
	}
	ratingPts := 0
	switch dto.UserRating {
	case 5:
		ratingPts = 20
	case 4:
		ratingPts = 14
	case 3:
		ratingPts = 6
	case 2:
		ratingPts = -5
	case 1:
		ratingPts = -15
	}
	playPts := 0
	if dto.UserPlayCount > 0 {
		playPts = min(15, int(math.Log2(float64(dto.UserPlayCount+1))*4))
	}
	total := popPts + ratingPts + playPts
	if total < -15 {
		return -15
	}
	if total > 115 {
		return 115
	}
	return total
}

func scoreWebTrackMatch(dto webTrackDTO, scope string, tokens []simpleToken) int {
	popScore := webTrackPopularityScore(dto)
	titleFold := webFoldText(dto.Title)
	titleNorm := webNormWords(titleFold)
	titleCompact := webCompactAlnum(titleFold)
	artistFold := webFoldText(dto.Artist)
	artistNorm := webNormWords(artistFold)
	artistCompact := webCompactAlnum(artistFold)
	albArtistFold := webFoldText(dto.AlbumArtist)
	albArtistNorm := webNormWords(albArtistFold)
	albArtistCompact := webCompactAlnum(albArtistFold)
	albumFold := webFoldText(dto.Album)
	albumNorm := webNormWords(albumFold)
	albumCompact := webCompactAlnum(albumFold)

	var posWords []string
	var titleToks, artistToks, titleOnlyToks, artistOnlyToks []string
	allNoField := true
	primaryCovered := 0
	posCount := 0
	matchedTitleChars := 0
	total := 0

	scopeField := ""
	if scope == "track" || scope == "artist" || scope == "album" {
		scopeField = scope
	}

	for _, tok := range tokens {
		if tok.exclude {
			continue
		}
		posCount++
		if tok.field != "" {
			allNoField = false
		}
		f := tok.field
		if f == "" {
			f = scopeField
		}
		tokFold := webFoldText(tok.val)
		tokNorm := webNormWords(tokFold)
		tokCompact := webCompactAlnum(tokFold)
		if tokNorm != "" {
			posWords = append(posWords, tokNorm)
		} else if tokFold != "" {
			posWords = append(posWords, tokFold)
		}

		tTier, aTier, albTier := 0, 0, 0
		if f == "" || f == "track" {
			tTier = webFieldTier(titleFold, titleNorm, titleCompact, tokFold, tokNorm, tokCompact)
		}
		if f == "" || f == "artist" {
			a1 := webFieldTier(artistFold, artistNorm, artistCompact, tokFold, tokNorm, tokCompact)
			a2 := webFieldTier(albArtistFold, albArtistNorm, albArtistCompact, tokFold, tokNorm, tokCompact)
			aTier = max(a1, a2)
		}
		if f == "" || f == "album" {
			albTier = webFieldTier(albumFold, albumNorm, albumCompact, tokFold, tokNorm, tokCompact)
		}

		titleScores := [5]int{0, 38, 75, 95, 110}
		artistScores := [5]int{0, 28, 62, 82, 100}
		albumScores := [5]int{0, 12, 24, 34, 45}
		bestTok := max(titleScores[tTier], max(artistScores[aTier], albumScores[albTier]))
		if bestTok == 0 {
			bestTok = 10
		}
		if tTier > 0 && aTier > 0 {
			bestTok += 15
		}
		if tok.field != "" {
			bestTok += 30
		}
		total += bestTok

		tokWord := tokNorm
		if tokWord == "" {
			tokWord = tokFold
		}
		if tTier > 0 || aTier > 0 {
			primaryCovered++
		}
		if tTier > 0 {
			titleToks = append(titleToks, tokWord)
			matchedTitleChars += len(tokWord)
			if aTier == 0 {
				titleOnlyToks = append(titleOnlyToks, tokWord)
			}
		}
		if aTier > 0 {
			artistToks = append(artistToks, tokWord)
			if tTier == 0 {
				artistOnlyToks = append(artistOnlyToks, tokWord)
			}
		}
	}

	if posCount == 0 {
		return 100 + popScore
	}

	fullNorm := strings.Join(posWords, " ")
	fullFold := webFoldText(fullNorm)
	fullCompact := webCompactAlnum(fullFold)
	if allNoField && fullNorm != "" {
		switch {
		case titleNorm == fullNorm || (fullFold != "" && titleFold == fullFold) || (len(fullCompact) >= 3 && titleCompact == fullCompact):
			total += 1000
		case strings.HasPrefix(titleNorm, fullNorm+" ") || (fullFold != "" && strings.HasPrefix(titleFold, fullFold)):
			total += 820
		case webContainsPhrase(titleNorm, fullNorm):
			total += 680
		case fullFold != "" && strings.Contains(titleFold, fullFold):
			total += 580
		case artistNorm == fullNorm || (fullFold != "" && artistFold == fullFold) || (len(fullCompact) >= 3 && artistCompact == fullCompact) ||
			albArtistNorm == fullNorm || (len(fullCompact) >= 3 && albArtistCompact == fullCompact):
			total += 640
		case strings.HasPrefix(artistNorm, fullNorm+" ") || (fullFold != "" && strings.HasPrefix(artistFold, fullFold)):
			total += 500
		case webContainsPhrase(artistNorm, fullNorm):
			total += 420
		case albumNorm == fullNorm || (fullFold != "" && albumFold == fullFold):
			total += 340
		case strings.HasPrefix(albumNorm, fullNorm+" ") || (fullFold != "" && strings.HasPrefix(albumFold, fullFold)):
			total += 240
		}
	}

	if len(titleToks) > 0 && len(artistToks) > 0 {
		if primaryCovered == posCount {
			total += 520
		} else {
			total += 180
		}
		tSlice := titleOnlyToks
		if len(tSlice) == 0 {
			tSlice = titleToks
		}
		aSlice := artistOnlyToks
		if len(aSlice) == 0 {
			aSlice = artistToks
		}
		tPhrase := strings.Join(tSlice, " ")
		aPhrase := strings.Join(aSlice, " ")
		if tPhrase != "" {
			tCompact := webCompactAlnum(tPhrase)
			switch {
			case titleNorm == tPhrase || (len(tCompact) >= 3 && titleCompact == tCompact):
				total += 480
			case strings.HasPrefix(titleNorm, tPhrase+" ") || strings.HasPrefix(titleNorm, tPhrase):
				total += 320
			case webContainsPhrase(titleNorm, tPhrase):
				total += 200
			}
		}
		if aPhrase != "" {
			aCompact := webCompactAlnum(aPhrase)
			switch {
			case artistNorm == aPhrase || albArtistNorm == aPhrase || (len(aCompact) >= 3 && (artistCompact == aCompact || albArtistCompact == aCompact)):
				total += 160
			case webContainsPhrase(artistNorm, aPhrase) || webContainsPhrase(albArtistNorm, aPhrase):
				total += 80
			}
		}
	}

	if matchedTitleChars > 0 && len(titleNorm) > 0 {
		total += min(25, (25*matchedTitleChars)/max(1, len(titleNorm)))
	}

	return total + popScore
}

// --- Star Ratings & Advanced Search Facets ---

func (s *Server) handleWebRate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req struct {
		TrackID  string `json:"trackId"`
		AlbumKey string `json:"albumKey"`
		Rating   int    `json:"rating"` // 0 clears rating, 1..5 sets stars
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	if req.Rating < 0 {
		req.Rating = 0
	}
	if req.Rating > 5 {
		req.Rating = 5
	}
	if strings.TrimSpace(req.TrackID) != "" {
		st, err := s.store.SetTrackRating(strings.TrimSpace(req.TrackID), req.Rating)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if snap := s.webCatalog.Load(); snap != nil && len(snap.tracks) >= syncRebuildTrackThreshold {
			s.ForceCatalogRefresh()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "trackId": st.TrackID, "rating": req.Rating})
		return
	}
	if strings.TrimSpace(req.AlbumKey) != "" {
		ar, err := s.store.SetAlbumRating(strings.ToLower(strings.TrimSpace(req.AlbumKey)), req.Rating)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if snap := s.webCatalog.Load(); snap != nil && len(snap.tracks) >= syncRebuildTrackThreshold {
			s.ForceCatalogRefresh()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "albumKey": ar.AlbumKey, "rating": ar.Rating})
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Provide trackId or albumKey"})
}

func (s *Server) handleWebFacets(w http.ResponseWriter, r *http.Request) {
	snap, err := s.getWebCatalog()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeMaybeGzipJSON(w, r, http.StatusOK, snap.facets)
}

func (s *Server) loadTrackRatingsMap() map[string]int {
	stats, err := s.store.ListTrackStats()
	if err != nil {
		return nil
	}
	m := make(map[string]int, len(stats))
	for _, st := range stats {
		if st.UserRating != nil && *st.UserRating > 0 {
			m[st.TrackID] = *st.UserRating
		}
	}
	return m
}

func (s *Server) loadAlbumRatingsMap() map[string]int {
	albs, err := s.store.ListAlbumRatings(false)
	if err != nil {
		return nil
	}
	m := make(map[string]int, len(albs))
	for _, a := range albs {
		if a.Rating > 0 {
			m[strings.ToLower(a.AlbumKey)] = a.Rating
		}
	}
	return m
}

func (s *Server) loadAlbumEditorialMap() map[string]db.AlbumEditorial {
	eds, err := s.store.ListAlbumEditorial()
	if err != nil {
		return nil
	}
	m := make(map[string]db.AlbumEditorial, len(eds))
	for _, ed := range eds {
		m[strings.ToLower(strings.TrimSpace(ed.AlbumKey))] = ed
	}
	return m
}

func (s *Server) loadArtistEditorialMap() map[string]db.ArtistEditorial {
	eds, err := s.store.ListArtistEditorial()
	if err != nil {
		return nil
	}
	m := make(map[string]db.ArtistEditorial, len(eds))
	for _, ed := range eds {
		m[strings.ToLower(strings.TrimSpace(ed.ArtistKey))] = ed
	}
	return m
}

func albumEditorialGenresFromMap(albEdMap map[string]db.AlbumEditorial) map[string][]string {
	if len(albEdMap) == 0 {
		return nil
	}
	m := make(map[string][]string, len(albEdMap))
	for k, ed := range albEdMap {
		if len(ed.Genres) > 0 {
			m[k] = ed.Genres
		}
	}
	return m
}

func lookupArtistEditorial(artEdMap map[string]db.ArtistEditorial, albumArtist, artist string) *db.ArtistEditorial {
	if len(artEdMap) == 0 {
		return nil
	}
	for _, key := range []string{
		strings.ToLower(strings.TrimSpace(albumArtist)),
		strings.ToLower(strings.TrimSpace(artist)),
		editorial.PrimaryArtistKey(albumArtist),
		editorial.PrimaryArtistKey(artist),
	} {
		if key == "" {
			continue
		}
		if ed, ok := artEdMap[key]; ok {
			cp := ed
			return &cp
		}
	}
	return nil
}

func (s *Server) loadAlbumEditorialGenresMap() map[string][]string {
	return albumEditorialGenresFromMap(s.loadAlbumEditorialMap())
}

func lookupTrackRating(ratingMap map[string]int, tr db.TrackRecord) int {
	if ratingMap == nil {
		return 0
	}
	if r := ratingMap[tr.EffectiveID()]; r > 0 {
		return r
	}
	if r := ratingMap[tr.TrackKey]; r > 0 {
		return r
	}
	if tr.LegacyID != "" {
		if r := ratingMap[tr.LegacyID]; r > 0 {
			return r
		}
	}
	return 0
}

func enrichTrackDTO(dto *webTrackDTO, tr db.TrackRecord, statsMap map[string]db.SharedTrackStats, analysisMap map[string]db.TrackAnalysis, edGenresByAlb map[string][]string) {
	enrichTrackDTOWithEditorial(dto, tr, statsMap, analysisMap, edGenresByAlb, nil, nil)
}

func enrichTrackDTOWithEditorial(
	dto *webTrackDTO,
	tr db.TrackRecord,
	statsMap map[string]db.SharedTrackStats,
	analysisMap map[string]db.TrackAnalysis,
	edGenresByAlb map[string][]string,
	albEdMap map[string]db.AlbumEditorial,
	artEdMap map[string]db.ArtistEditorial,
) {
	seen := make(map[string]bool)
	addTag := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" {
			return
		}
		k := strings.ToLower(t)
		if !seen[k] {
			seen[k] = true
			dto.Tags = append(dto.Tags, t)
		}
	}
	for _, t := range tr.Tags {
		addTag(t)
	}
	var stNat *string
	var stAud []string
	if st, ok := lookupTrackStats(statsMap, tr); ok {
		if st.UserRating != nil && *st.UserRating > 0 {
			dto.UserRating = *st.UserRating
		}
		dto.UserPlayCount = st.UserPlayCount
		if st.OnlinePopularity != nil {
			dto.OnlinePopularity = *st.OnlinePopularity
		}
		dto.OnlinePlayCount = st.OnlinePlayCount
		dto.OnlineListeners = st.OnlineListeners
		dto.OnlineSource = st.OnlineSource
		stNat = st.ArtistNationality
		stAud = st.Audience
		for _, t := range st.Tags {
			addTag(t)
		}
	}
	var albNat *string
	var albAud []string
	var albArtSummary *string
	if albEdMap != nil {
		if aed, ok := albEdMap[dto.AlbumKey]; ok {
			albNat = aed.ArtistNationality
			albAud = aed.Audience
			albArtSummary = aed.ArtistSummary
		}
	}
	var artNat *string
	var artAud []string
	var artSummary *string
	var artFans *int
	if artEd := lookupArtistEditorial(artEdMap, dto.AlbumArtist, dto.Artist); artEd != nil {
		artNat = artEd.ArtistNationality
		artAud = artEd.Audience
		artSummary = artEd.Summary
		artFans = artEd.Fans
	}
	nat, aud := editorial.ResolveEffectiveNationalityAudience(
		stNat, stAud,
		tr.ArtistNationality, tr.Audience,
		albNat, albAud, albArtSummary, nil,
		artNat, artAud, artSummary, artFans,
	)
	dto.ArtistNationality = nat
	dto.Audience = aud
	if an, ok := analysisMap[tr.TrackKey]; ok {
		dto.BPM = an.BPM
		dto.VocalStartSec = an.VocalStartSec
		dto.VocalEndSec = an.VocalEndSec
		dto.IntroSilenceSec = an.IntroSilenceSec
		dto.OutroSilenceSec = an.OutroSilenceSec
		dto.LoudnessDB = an.LoudnessDB
		dto.PeakDB = an.PeakDB
		dto.NormGainDB = an.NormGainDB
		dto.Energy = an.Energy
		if len(an.AudioFeatures) > 0 {
			dto.AudioFeatures = an.AudioFeatures
		}
		if (dto.Genre == nil || *dto.Genre == "") && an.Genre != "" {
			g := an.Genre
			dto.Genre = &g
		}
		for _, t := range an.Tags {
			addTag(t)
		}
	}
	if edGenresByAlb != nil {
		for _, g := range edGenresByAlb[dto.AlbumKey] {
			if dto.Genre == nil || *dto.Genre == "" {
				cp := g
				dto.Genre = &cp
			}
			addTag(g)
		}
	}
	if dto.Year != nil && *dto.Year >= 1950 {
		addTag(fmt.Sprintf("%ds", (*dto.Year/10)*10))
	}
}

func trackMatchesGenre(dto webTrackDTO, needle string) bool {
	if dto.Genre != nil && strings.Contains(strings.ToLower(*dto.Genre), needle) {
		return true
	}
	for _, t := range dto.Tags {
		if strings.Contains(strings.ToLower(t), needle) {
			return true
		}
	}
	return false
}

func trackMatchesTag(dto webTrackDTO, needle string) bool {
	for _, t := range dto.Tags {
		if strings.Contains(strings.ToLower(t), needle) {
			return true
		}
	}
	return false
}

func parseBoolQuery(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func ratingMatchesFilter(rating int, minRating, avoidMaxRating, exactRating int, unratedOnly bool) bool {
	if unratedOnly {
		return rating == 0
	}
	if exactRating > 0 {
		return rating == exactRating
	}
	if minRating > 0 && rating < minRating {
		return false
	}
	if avoidMaxRating > 0 && rating > 0 && rating <= avoidMaxRating {
		return false
	}
	return true
}

func trackMatchesNationality(nat string, want string) bool {
	w := strings.TrimSpace(want)
	if w == "" {
		return true
	}
	if strings.EqualFold(w, "__none__") || strings.EqualFold(w, "unset") || strings.EqualFold(w, "unknown") {
		return strings.TrimSpace(nat) == ""
	}
	norm := editorial.NormalizeNationality(w)
	if norm == "" {
		norm = w
	}
	return strings.EqualFold(nat, norm) || strings.EqualFold(nat, w)
}

func trackMatchesAudience(aud []string, want string) bool {
	w := strings.TrimSpace(want)
	if w == "" {
		return true
	}
	if strings.EqualFold(w, "__none__") || strings.EqualFold(w, "unset") || strings.EqualFold(w, "unknown") {
		return len(aud) == 0
	}
	norm := editorial.NormalizeNationality(w)
	if norm == "" {
		norm = w
	}
	for _, a := range aud {
		if strings.EqualFold(a, norm) || strings.EqualFold(a, w) {
			return true
		}
	}
	return false
}

func isLosslessFormat(format string) bool {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "flac", "alac", "wav", "aiff", "aif", "dsf", "dff", "ape", "wv", "pcm":
		return true
	default:
		return false
	}
}

func trackMatchesFormat(dto webTrackDTO, want string) bool {
	w := strings.ToLower(strings.TrimSpace(want))
	if w == "" {
		return true
	}
	fmtL := strings.ToLower(strings.TrimSpace(dto.Format))
	switch w {
	case "hires", "hi-res":
		return dto.IsHiRes
	case "lossless":
		return isLosslessFormat(fmtL)
	case "lossy":
		return fmtL != "" && !isLosslessFormat(fmtL)
	default:
		return fmtL == w
	}
}

// parseDurationFilter parses seconds ("180"), mm:ss ("3:30"), hh:mm:ss ("1:05:00"), or Go durations ("3m30s", "4m", "90s").
func parseDurationFilter(raw string) float64 {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return 0
	}
	if strings.Contains(s, ":") {
		parts := strings.Split(s, ":")
		if len(parts) == 2 {
			m, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
			sec, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			if err1 == nil && err2 == nil && m >= 0 && sec >= 0 {
				return m*60 + sec
			}
			return 0
		}
		if len(parts) == 3 {
			h, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
			m, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			sec, err3 := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
			if err1 == nil && err2 == nil && err3 == nil && h >= 0 && m >= 0 && sec >= 0 {
				return h*3600 + m*60 + sec
			}
			return 0
		}
		return 0
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d.Seconds()
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil && v > 0 {
		return v
	}
	return 0
}

// handleWebRandomQueue returns a fresh random queue of tracks (optionally honoring active stars/genre/tag/bpm/nationality/audience/format/duration/query filters).
func (s *Server) handleWebRandomQueue(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	count, _ := strconv.Atoi(q.Get("count"))
	if count <= 0 {
		count = 35
	}
	if count > 150 {
		count = 150
	}
	query := strings.TrimSpace(q.Get("q"))
	flt := parseTrackFilterParams(q)

	snap, err := s.getWebCatalog()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	tokens := parseWebTokens(query)
	var pool []webTrackDTO
	for _, it := range snap.tracks {
		if !flt.matchesTrack(it.dto) {
			continue
		}
		if len(tokens) > 0 && !matchesIndexedTrackStrict(it, "", tokens) {
			continue
		}
		pool = append(pool, it.dto)
	}
	if len(pool) == 0 && hasPositiveTextToken(tokens) {
		for _, it := range snap.tracks {
			if !flt.matchesTrack(it.dto) {
				continue
			}
			if _, ok := matchesIndexedTrackFuzzy(it, "", tokens); ok {
				pool = append(pool, it.dto)
			}
		}
	}

	rng := mathrand.New(mathrand.NewSource(time.Now().UnixNano()))
	rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	if len(pool) > count {
		pool = pool[:count]
	}
	if pool == nil {
		pool = []webTrackDTO{}
	}
	writeMaybeGzipJSON(w, r, http.StatusOK, map[string]any{
		"count":  len(pool),
		"tracks": pool,
	})
}

func albumReleaseYear(alb webAlbumDTO) int {
	if alb.Year != nil && *alb.Year > 0 {
		return *alb.Year
	}
	if len(alb.ReleaseDate) >= 4 {
		if y, err := strconv.Atoi(alb.ReleaseDate[:4]); err == nil && y > 1800 {
			return y
		}
	}
	return 0
}

func matchesAnyCSV(csv string, fn func(string) bool) bool {
	for _, part := range strings.Split(csv, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p != "" && fn(p) {
			return true
		}
	}
	return false
}

func yearMatchesEraCSV(year *int, releaseDate string, eraCSV string) bool {
	yr := 0
	if year != nil && *year > 0 {
		yr = *year
	} else if len(releaseDate) >= 4 {
		if y, err := strconv.Atoi(releaseDate[:4]); err == nil && y > 1800 {
			yr = y
		}
	}
	if yr <= 0 {
		return false
	}
	decade := fmt.Sprintf("%ds", (yr/10)*10)
	return matchesAnyCSV(eraCSV, func(e string) bool {
		return strings.EqualFold(e, decade)
	})
}
