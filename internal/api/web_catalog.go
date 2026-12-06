package api

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/baardove/my-echo-server/internal/db"
)

type indexedWebTrack struct {
	rec              db.TrackRecord
	dto              webTrackDTO
	titleFold        string
	titleNorm        string
	titleCompact     string
	titleWords       []string
	artistFold       string
	artistNorm       string
	artistCompact    string
	artistWords      []string
	albArtistFold    string
	albArtistNorm    string
	albArtistCompact string
	albArtistWords   []string
	albumFold        string
	albumNorm        string
	albumCompact     string
	albumWords       []string
	genreFold        string
	genreNorm        string
	genreWords       []string
	tagsFold         []string
	tagsNorm         []string
	tagsWords        []string
	yearStr          string
	formatLower      string
	titleLower       string
	artistLower      string
	albumLower       string
	popScore         int
}

type indexedWebAlbum struct {
	dto             webAlbumDTO
	titleFold       string
	titleNorm       string
	titleCompact    string
	titleWords      []string
	artistFold      string
	artistNorm      string
	artistCompact   string
	artistWords     []string
	titleLower      string
	effRating       int
	trackRatingMask uint8
	genresLower     []string
	tagsLower       []string
	nats            []string
	auds            []string
	formats         map[string]bool
	hasHiRes        bool
	hasLossless     bool
	hasLossy        bool
	trackDurations  []float64
}

type indexedWebArtist struct {
	dto         webArtistDTO
	nameFold    string
	nameNorm    string
	nameCompact string
	nameWords   []string
	nameLower   string
}

type webCatalogSnapshot struct {
	version uint64

	tracks            []indexedWebTrack
	trackByID         map[string]int
	tracksByAlbum     map[string][]int
	tracksByArtist    map[string][]int
	tracksByRecent    []int
	tracksByRelease   []int
	tracksByRating    []int
	tracksByBPM       []int
	tracksByArtistIdx []int
	tracksByTitle     []int
	wordPostings      map[string][]int
	trigramPostings   map[string][]int

	albums          []indexedWebAlbum
	albumsByRecent  []int
	albumsByRelease []int
	albumsByRating  []int
	albumsByTitle   []int

	artists      []indexedWebArtist
	artistImgMap map[string]string

	edReleaseByAlb map[string]string
	albumRatings   map[string]int
	facets         map[string]any
}

type parsedWebToken struct {
	field       string
	val         string
	fold        string
	norm        string
	compact     string
	compactRune int
	trigrams    []string
	exclude     bool
}

const syncRebuildTrackThreshold = 2500

// WarmCatalog builds the in-memory web catalog snapshot eagerly if not yet built.
func (s *Server) WarmCatalog() {
	if s == nil || s.store == nil {
		return
	}
	_, _ = s.getWebCatalog()
}

// TriggerCatalogRefresh schedules a coalesced background rebuild of the web catalog snapshot.
func (s *Server) TriggerCatalogRefresh() {
	s.triggerCatalogRefresh(false)
}

// ForceCatalogRefresh schedules an unthrottled background rebuild of the web catalog snapshot.
func (s *Server) ForceCatalogRefresh() {
	s.triggerCatalogRefresh(true)
}

func (s *Server) triggerCatalogRefresh(force bool) {
	if s == nil || s.store == nil {
		return
	}
	if !s.webCatalogRefreshing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.webCatalogRefreshing.Store(false)
		if !force {
			s.webCatalogMu.Lock()
			since := time.Since(s.webCatalogLastBuild)
			s.webCatalogMu.Unlock()
			if since < 1500*time.Millisecond {
				time.Sleep(1500*time.Millisecond - since)
			}
		}
		_, _ = s.rebuildWebCatalog()
	}()
}

func (s *Server) getWebCatalog() (*webCatalogSnapshot, error) {
	curVer := s.store.CatalogVersion()
	if snap := s.webCatalog.Load(); snap != nil {
		if snap.version == curVer {
			return snap, nil
		}
		if len(snap.tracks) >= syncRebuildTrackThreshold {
			s.TriggerCatalogRefresh()
			return snap, nil
		}
	}
	return s.rebuildWebCatalog()
}

func (s *Server) rebuildWebCatalog() (*webCatalogSnapshot, error) {
	s.webCatalogMu.Lock()
	defer s.webCatalogMu.Unlock()

	curVer := s.store.CatalogVersion()
	if snap := s.webCatalog.Load(); snap != nil && snap.version == curVer {
		return snap, nil
	}

	snap, err := s.buildWebCatalogSnapshot(curVer)
	if err != nil {
		return nil, err
	}
	s.webCatalog.Store(snap)
	s.webCatalogLastBuild = time.Now()
	return snap, nil
}

func (s *Server) buildWebCatalogSnapshot(version uint64) (*webCatalogSnapshot, error) {
	tracks, err := s.store.LoadAllTracks()
	if err != nil {
		return nil, err
	}

	statsMap := s.loadTrackStatsMap()
	analysisMap, _ := s.store.ListTrackAnalysisMap()
	albEdMap := s.loadAlbumEditorialMap()
	artEdMap := s.loadArtistEditorialMap()
	edGenresByAlb := albumEditorialGenresFromMap(albEdMap)
	albRatingMap := s.loadAlbumRatingsMap()

	edReleaseByAlb := make(map[string]string, len(albEdMap))
	for k, ed := range albEdMap {
		if ed.ReleaseDate != nil && strings.TrimSpace(*ed.ReleaseDate) != "" {
			edReleaseByAlb[k] = strings.TrimSpace(*ed.ReleaseDate)
		}
	}

	artImgMap := make(map[string]string, len(artEdMap))
	for k, ed := range artEdMap {
		if ed.ImageURL != nil && strings.TrimSpace(*ed.ImageURL) != "" {
			artImgMap[k] = strings.TrimSpace(*ed.ImageURL)
		}
	}

	indexedTracks := make([]indexedWebTrack, 0, len(tracks))
	trackByID := make(map[string]int, len(tracks)*2)
	tracksByAlbum := make(map[string][]int)
	tracksByArtist := make(map[string][]int)
	wordPostings := make(map[string][]int)
	trigramPostings := make(map[string][]int)

	// Album accumulators
	type albAcc struct {
		dto             webAlbumDTO
		artistCounts    map[string]int
		genreSet        map[string]bool
		tagSet          map[string]bool
		natSet          map[string]bool
		audSet          map[string]bool
		formats         map[string]bool
		hasHiRes        bool
		hasLossless     bool
		hasLossy        bool
		maxTrackRating  int
		trackRatingMask uint8
		trackDurations  []float64
	}
	albMap := make(map[string]*albAcc)

	// Artist accumulators
	type artAcc struct {
		dto    webArtistDTO
		albums map[string]struct{}
	}
	artMap := make(map[string]*artAcc)

	// Facet accumulators
	genreCnt := make(map[string]int)
	genreDisp := make(map[string]string)
	tagCnt := make(map[string]int)
	tagDisp := make(map[string]string)
	natCnt := make(map[string]int)
	natDisp := make(map[string]string)
	audCnt := make(map[string]int)
	audDisp := make(map[string]string)
	fmtCnt := make(map[string]int)
	fmtDisp := make(map[string]string)
	ratedTracks := 0

	addFacet := func(cnt map[string]int, disp map[string]string, val string) {
		val = strings.TrimSpace(val)
		if val == "" || strings.EqualFold(val, "unknown") {
			return
		}
		k := strings.ToLower(val)
		cnt[k]++
		if disp[k] == "" {
			disp[k] = val
		}
	}

	seenWords := make(map[string]struct{}, 32)
	seenTris := make(map[string]struct{}, 64)
	seenArtistKeys := make(map[string]struct{}, 8)

	addWordAndTrigram := func(idx int, normStr, compactStr string) {
		if normStr != "" {
			for _, w := range strings.Fields(normStr) {
				if _, ok := seenWords[w]; !ok {
					seenWords[w] = struct{}{}
					wordPostings[w] = append(wordPostings[w], idx)
				}
			}
			for _, tri := range uniqueTrigrams(normStr) {
				if _, ok := seenTris[tri]; !ok {
					seenTris[tri] = struct{}{}
					trigramPostings[tri] = append(trigramPostings[tri], idx)
				}
			}
		}
		if compactStr != "" && compactStr != normStr {
			for _, tri := range uniqueTrigrams(compactStr) {
				if _, ok := seenTris[tri]; !ok {
					seenTris[tri] = struct{}{}
					trigramPostings[tri] = append(trigramPostings[tri], idx)
				}
			}
		}
	}

	for _, tr := range tracks {
		dto := toWebTrack(tr)
		enrichTrackDTOWithEditorial(&dto, tr, statsMap, analysisMap, edGenresByAlb, albEdMap, artEdMap)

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

		genreStr := ""
		if dto.Genre != nil {
			genreStr = *dto.Genre
		}
		genreFold := webFoldText(genreStr)
		genreNorm := webNormWords(genreFold)

		var tagsFold []string
		var tagsNorm []string
		var tagsWords []string
		if len(dto.Tags) > 0 {
			tagsFold = make([]string, 0, len(dto.Tags))
			tagsNorm = make([]string, 0, len(dto.Tags))
			for _, tg := range dto.Tags {
				tf := webFoldText(tg)
				if tf == "" {
					continue
				}
				tn := webNormWords(tf)
				tagsFold = append(tagsFold, tf)
				tagsNorm = append(tagsNorm, tn)
				if tn != "" {
					tagsWords = append(tagsWords, strings.Fields(tn)...)
				}
			}
		}

		yearStr := ""
		if dto.Year != nil {
			yearStr = strconv.Itoa(*dto.Year)
		}

		idx := len(indexedTracks)
		it := indexedWebTrack{
			rec:              tr,
			dto:              dto,
			titleFold:        titleFold,
			titleNorm:        titleNorm,
			titleCompact:     titleCompact,
			titleWords:       strings.Fields(titleNorm),
			artistFold:       artistFold,
			artistNorm:       artistNorm,
			artistCompact:    artistCompact,
			artistWords:      strings.Fields(artistNorm),
			albArtistFold:    albArtistFold,
			albArtistNorm:    albArtistNorm,
			albArtistCompact: albArtistCompact,
			albArtistWords:   strings.Fields(albArtistNorm),
			albumFold:        albumFold,
			albumNorm:        albumNorm,
			albumCompact:     albumCompact,
			albumWords:       strings.Fields(albumNorm),
			genreFold:        genreFold,
			genreNorm:        genreNorm,
			genreWords:       strings.Fields(genreNorm),
			tagsFold:         tagsFold,
			tagsNorm:         tagsNorm,
			tagsWords:        tagsWords,
			yearStr:          yearStr,
			formatLower:      strings.ToLower(dto.Format),
			titleLower:       strings.ToLower(dto.Title),
			artistLower:      strings.ToLower(dto.Artist),
			albumLower:       strings.ToLower(dto.Album),
			popScore:         webTrackPopularityScore(dto),
		}
		indexedTracks = append(indexedTracks, it)

		if _, ok := trackByID[dto.ID]; !ok {
			trackByID[dto.ID] = idx
		}
		if tr.TrackKey != "" {
			if _, ok := trackByID[tr.TrackKey]; !ok {
				trackByID[tr.TrackKey] = idx
			}
		}
		if tr.LegacyID != "" {
			if _, ok := trackByID[tr.LegacyID]; !ok {
				trackByID[tr.LegacyID] = idx
			}
		}

		tracksByAlbum[dto.AlbumKey] = append(tracksByAlbum[dto.AlbumKey], idx)

		// Index artist credits for O(1) artist detail lookup
		clear(seenArtistKeys)
		for _, rawArt := range []string{dto.AlbumArtist, dto.Artist} {
			sLower := strings.ToLower(strings.TrimSpace(rawArt))
			if sLower == "" {
				continue
			}
			if _, ok := seenArtistKeys[sLower]; !ok {
				seenArtistKeys[sLower] = struct{}{}
				tracksByArtist[sLower] = append(tracksByArtist[sLower], idx)
			}
			for _, part := range splitArtistCredits(sLower) {
				if _, ok := seenArtistKeys[part]; !ok {
					seenArtistKeys[part] = struct{}{}
					tracksByArtist[part] = append(tracksByArtist[part], idx)
				}
			}
		}

		// Inverted word & trigram postings
		clear(seenWords)
		clear(seenTris)
		addWordAndTrigram(idx, titleNorm, titleCompact)
		addWordAndTrigram(idx, artistNorm, artistCompact)
		addWordAndTrigram(idx, albArtistNorm, albArtistCompact)
		addWordAndTrigram(idx, albumNorm, albumCompact)
		addWordAndTrigram(idx, genreNorm, webCompactAlnum(genreFold))
		for i, tn := range tagsNorm {
			addWordAndTrigram(idx, tn, webCompactAlnum(tagsFold[i]))
		}
		if yearStr != "" {
			addWordAndTrigram(idx, yearStr, yearStr)
		}

		// Album accumulation
		akey := dto.AlbumKey
		aa, ok := albMap[akey]
		if !ok {
			aa = &albAcc{
				dto: webAlbumDTO{
					AlbumKey:          akey,
					Title:             dto.Album,
					Artist:            dto.AlbumArtist,
					Year:              dto.Year,
					ArtworkHash:       dto.ArtworkHash,
					LatestArrivalUnix: dto.ArrivalUnix,
					UserRating:        albRatingMap[akey],
				},
				artistCounts: make(map[string]int),
				genreSet:     make(map[string]bool),
				tagSet:       make(map[string]bool),
				natSet:       make(map[string]bool),
				audSet:       make(map[string]bool),
				formats:      make(map[string]bool),
			}
			albMap[akey] = aa
		}
		aa.dto.TrackCount++
		aa.dto.TotalDuration += dto.Duration
		if aa.dto.ArtworkHash == nil && dto.ArtworkHash != nil {
			aa.dto.ArtworkHash = dto.ArtworkHash
		}
		if aa.dto.Year == nil && dto.Year != nil {
			aa.dto.Year = dto.Year
		}
		if dto.ArrivalUnix > aa.dto.LatestArrivalUnix {
			aa.dto.LatestArrivalUnix = dto.ArrivalUnix
		}
		aa.artistCounts[dto.Artist]++
		if dto.Genre != nil && strings.TrimSpace(*dto.Genre) != "" {
			aa.genreSet[strings.TrimSpace(*dto.Genre)] = true
		}
		if dto.UserRating > 0 {
			if dto.UserRating > aa.maxTrackRating {
				aa.maxTrackRating = dto.UserRating
			}
			if dto.UserRating <= 5 {
				aa.trackRatingMask |= 1 << uint(dto.UserRating)
			}
		}
		if dto.ArtistNationality != "" {
			aa.natSet[dto.ArtistNationality] = true
		}
		for _, a := range dto.Audience {
			if a != "" {
				aa.audSet[a] = true
			}
		}
		if it.formatLower != "" {
			aa.formats[it.formatLower] = true
			if isLosslessFormat(it.formatLower) {
				aa.hasLossless = true
			} else {
				aa.hasLossy = true
			}
		}
		if dto.IsHiRes {
			aa.hasHiRes = true
		}
		if dto.Duration > 0 {
			aa.trackDurations = append(aa.trackDurations, dto.Duration)
		}
		if an, ok := analysisMap[tr.TrackKey]; ok {
			if an.Genre != "" {
				aa.genreSet[an.Genre] = true
			}
			for _, t := range an.Tags {
				aa.tagSet[t] = true
			}
		}
		if dto.Year != nil && *dto.Year >= 1950 {
			aa.tagSet[fmt.Sprintf("%ds", (*dto.Year/10)*10)] = true
		}

		// Artist accumulation
		artName := dto.AlbumArtist
		if artName == "" {
			artName = dto.Artist
		}
		artKey := strings.ToLower(artName)
		ara, ok := artMap[artKey]
		if !ok {
			var imgPtr *string
			if u, ok := artImgMap[artKey]; ok {
				cp := u
				imgPtr = &cp
			}
			ara = &artAcc{
				dto:    webArtistDTO{ArtistKey: artKey, Name: artName, ArtworkHash: dto.ArtworkHash, ImageURL: imgPtr},
				albums: make(map[string]struct{}),
			}
			artMap[artKey] = ara
		}
		ara.dto.TrackCount++
		ara.albums[dto.AlbumKey] = struct{}{}
		if ara.dto.ArtworkHash == nil && dto.ArtworkHash != nil {
			ara.dto.ArtworkHash = dto.ArtworkHash
		}

		// Facet accumulation
		if tr.Genre != nil {
			addFacet(genreCnt, genreDisp, *tr.Genre)
		}
		albFacetKey := strings.ToLower(strings.TrimSpace(tr.Album))
		for _, g := range edGenresByAlb[albFacetKey] {
			addFacet(genreCnt, genreDisp, g)
		}
		if tr.Year != nil && *tr.Year >= 1950 {
			addFacet(tagCnt, tagDisp, fmt.Sprintf("%ds", (*tr.Year/10)*10))
		}
		if an, ok := analysisMap[tr.TrackKey]; ok {
			if an.Genre != "" {
				addFacet(genreCnt, genreDisp, an.Genre)
			}
			for _, t := range an.Tags {
				addFacet(tagCnt, tagDisp, t)
			}
		}
		if dto.ArtistNationality != "" {
			addFacet(natCnt, natDisp, dto.ArtistNationality)
		}
		for _, a := range dto.Audience {
			addFacet(audCnt, audDisp, a)
		}
		if dto.Format != "" {
			addFacet(fmtCnt, fmtDisp, strings.ToUpper(dto.Format))
		}
		if dto.UserRating > 0 {
			ratedTracks++
		}
	}

	// Merge editorial genres into album accumulators
	for k, ed := range albEdMap {
		if aa, ok := albMap[k]; ok {
			for _, g := range ed.Genres {
				if strings.TrimSpace(g) != "" {
					aa.genreSet[strings.TrimSpace(g)] = true
				}
			}
		}
	}

	// Sort each album's track slice by disc, track number, title
	for _, list := range tracksByAlbum {
		sort.Slice(list, func(i, j int) bool {
			a, b := indexedTracks[list[i]].dto, indexedTracks[list[j]].dto
			di, dj := 1, 1
			if a.DiscNumber != nil {
				di = *a.DiscNumber
			}
			if b.DiscNumber != nil {
				dj = *b.DiscNumber
			}
			if di != dj {
				return di < dj
			}
			ti, tj := 999, 999
			if a.TrackNumber != nil {
				ti = *a.TrackNumber
			}
			if b.TrackNumber != nil {
				tj = *b.TrackNumber
			}
			if ti != tj {
				return ti < tj
			}
			return strings.ToLower(a.Title) < strings.ToLower(b.Title)
		})
	}

	// Build pre-sorted track orderings
	nTracks := len(indexedTracks)
	makeRange := func(n int) []int {
		s := make([]int, n)
		for i := range s {
			s[i] = i
		}
		return s
	}
	tracksByRecent := makeRange(nTracks)
	sort.Slice(tracksByRecent, func(i, j int) bool {
		a, b := indexedTracks[tracksByRecent[i]], indexedTracks[tracksByRecent[j]]
		if a.dto.ArrivalUnix != b.dto.ArrivalUnix {
			return a.dto.ArrivalUnix > b.dto.ArrivalUnix
		}
		return a.titleLower < b.titleLower
	})

	tracksByRelease := makeRange(nTracks)
	sort.Slice(tracksByRelease, func(i, j int) bool {
		a, b := indexedTracks[tracksByRelease[i]], indexedTracks[tracksByRelease[j]]
		yi, yj := 0, 0
		if a.dto.Year != nil {
			yi = *a.dto.Year
		}
		if b.dto.Year != nil {
			yj = *b.dto.Year
		}
		if yi != yj {
			return yi > yj
		}
		if a.albumLower != b.albumLower {
			return a.albumLower < b.albumLower
		}
		return a.titleLower < b.titleLower
	})

	tracksByRating := makeRange(nTracks)
	sort.Slice(tracksByRating, func(i, j int) bool {
		a, b := indexedTracks[tracksByRating[i]], indexedTracks[tracksByRating[j]]
		if a.dto.UserRating != b.dto.UserRating {
			return a.dto.UserRating > b.dto.UserRating
		}
		return a.titleLower < b.titleLower
	})

	tracksByBPM := makeRange(nTracks)
	sort.Slice(tracksByBPM, func(i, j int) bool {
		a, b := indexedTracks[tracksByBPM[i]], indexedTracks[tracksByBPM[j]]
		if a.dto.BPM != b.dto.BPM {
			return a.dto.BPM > b.dto.BPM
		}
		return a.titleLower < b.titleLower
	})

	tracksByArtistIdx := makeRange(nTracks)
	sort.Slice(tracksByArtistIdx, func(i, j int) bool {
		a, b := indexedTracks[tracksByArtistIdx[i]], indexedTracks[tracksByArtistIdx[j]]
		if a.artistLower != b.artistLower {
			return a.artistLower < b.artistLower
		}
		return a.titleLower < b.titleLower
	})

	tracksByTitle := makeRange(nTracks)
	sort.Slice(tracksByTitle, func(i, j int) bool {
		a, b := indexedTracks[tracksByTitle[i]], indexedTracks[tracksByTitle[j]]
		if a.titleLower != b.titleLower {
			return a.titleLower < b.titleLower
		}
		return a.artistLower < b.artistLower
	})

	// Finalize albums
	albums := make([]indexedWebAlbum, 0, len(albMap))
	for key, aa := range albMap {
		bestArtist := aa.dto.Artist
		bestCnt := 0
		for name, cnt := range aa.artistCounts {
			if cnt > bestCnt {
				bestCnt = cnt
				bestArtist = name
			}
		}
		if bestCnt*2 < aa.dto.TrackCount {
			aa.dto.Artist = "Various Artists"
		} else if bestArtist != "" {
			aa.dto.Artist = bestArtist
		}
		if rd, ok := edReleaseByAlb[key]; ok {
			aa.dto.ReleaseDate = rd
			if aa.dto.Year == nil && len(rd) >= 4 {
				if y, err := strconv.Atoi(rd[:4]); err == nil && y > 1900 {
					aa.dto.Year = &y
				}
			}
		} else if aa.dto.Year != nil && *aa.dto.Year > 0 {
			aa.dto.ReleaseDate = fmt.Sprintf("%04d-00-00", *aa.dto.Year)
		}
		for g := range aa.genreSet {
			aa.dto.Genres = append(aa.dto.Genres, g)
		}
		sort.Strings(aa.dto.Genres)
		genresLower := make([]string, len(aa.dto.Genres))
		for i, g := range aa.dto.Genres {
			genresLower[i] = strings.ToLower(g)
		}

		for t := range aa.tagSet {
			aa.dto.Tags = append(aa.dto.Tags, t)
		}
		sort.Strings(aa.dto.Tags)
		tagsLower := make([]string, len(aa.dto.Tags))
		for i, t := range aa.dto.Tags {
			tagsLower[i] = strings.ToLower(t)
		}

		nats := make([]string, 0, len(aa.natSet))
		for n := range aa.natSet {
			nats = append(nats, n)
		}
		auds := make([]string, 0, len(aa.audSet))
		for a := range aa.audSet {
			auds = append(auds, a)
		}

		effRating := aa.dto.UserRating
		if effRating == 0 {
			effRating = aa.maxTrackRating
		}

		tFold := webFoldText(aa.dto.Title)
		tNorm := webNormWords(tFold)
		aFold := webFoldText(aa.dto.Artist)
		aNorm := webNormWords(aFold)

		albums = append(albums, indexedWebAlbum{
			dto:             aa.dto,
			titleFold:       tFold,
			titleNorm:       tNorm,
			titleCompact:    webCompactAlnum(tFold),
			titleWords:      strings.Fields(tNorm),
			artistFold:      aFold,
			artistNorm:      aNorm,
			artistCompact:   webCompactAlnum(aFold),
			artistWords:     strings.Fields(aNorm),
			titleLower:      strings.ToLower(aa.dto.Title),
			effRating:       effRating,
			trackRatingMask: aa.trackRatingMask,
			genresLower:     genresLower,
			tagsLower:       tagsLower,
			nats:            nats,
			auds:            auds,
			formats:         aa.formats,
			hasHiRes:        aa.hasHiRes,
			hasLossless:     aa.hasLossless,
			hasLossy:        aa.hasLossy,
			trackDurations:  aa.trackDurations,
		})
	}

	nAlbs := len(albums)
	albumsByRecent := makeRange(nAlbs)
	sort.Slice(albumsByRecent, func(i, j int) bool {
		a, b := albums[albumsByRecent[i]], albums[albumsByRecent[j]]
		if a.dto.LatestArrivalUnix != b.dto.LatestArrivalUnix {
			return a.dto.LatestArrivalUnix > b.dto.LatestArrivalUnix
		}
		return a.titleLower < b.titleLower
	})

	albumsByRelease := makeRange(nAlbs)
	sort.Slice(albumsByRelease, func(i, j int) bool {
		a, b := albums[albumsByRelease[i]], albums[albumsByRelease[j]]
		yi, yj := albumReleaseYear(a.dto), albumReleaseYear(b.dto)
		if yi != yj {
			return yi > yj
		}
		if a.dto.ReleaseDate != b.dto.ReleaseDate {
			return a.dto.ReleaseDate > b.dto.ReleaseDate
		}
		return a.titleLower < b.titleLower
	})

	albumsByRating := makeRange(nAlbs)
	sort.Slice(albumsByRating, func(i, j int) bool {
		a, b := albums[albumsByRating[i]], albums[albumsByRating[j]]
		if a.dto.UserRating != b.dto.UserRating {
			return a.dto.UserRating > b.dto.UserRating
		}
		return a.titleLower < b.titleLower
	})

	albumsByTitle := makeRange(nAlbs)
	sort.Slice(albumsByTitle, func(i, j int) bool {
		return albums[albumsByTitle[i]].titleLower < albums[albumsByTitle[j]].titleLower
	})

	// Finalize artists sorted A-Z
	artists := make([]indexedWebArtist, 0, len(artMap))
	for _, ara := range artMap {
		ara.dto.AlbumCount = len(ara.albums)
		nFold := webFoldText(ara.dto.Name)
		nNorm := webNormWords(nFold)
		artists = append(artists, indexedWebArtist{
			dto:         ara.dto,
			nameFold:    nFold,
			nameNorm:    nNorm,
			nameCompact: webCompactAlnum(nFold),
			nameWords:   strings.Fields(nNorm),
			nameLower:   strings.ToLower(ara.dto.Name),
		})
	}
	sort.Slice(artists, func(i, j int) bool {
		return artists[i].nameLower < artists[j].nameLower
	})

	// Finalize facets payload
	topKeys := func(cnt map[string]int, disp map[string]string, limit int) []string {
		type kv struct {
			name string
			n    int
		}
		arr := make([]kv, 0, len(cnt))
		for k, n := range cnt {
			arr = append(arr, kv{name: disp[k], n: n})
		}
		sort.Slice(arr, func(i, j int) bool {
			if arr[i].n != arr[j].n {
				return arr[i].n > arr[j].n
			}
			return arr[i].name < arr[j].name
		})
		if len(arr) > limit {
			arr = arr[:limit]
		}
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			out = append(out, item.name)
		}
		return out
	}

	facets := map[string]any{
		"genres":        topKeys(genreCnt, genreDisp, 40),
		"tags":          topKeys(tagCnt, tagDisp, 36),
		"nationalities": topKeys(natCnt, natDisp, 48),
		"audiences":     topKeys(audCnt, audDisp, 32),
		"formats":       topKeys(fmtCnt, fmtDisp, 24),
		"ratedTracks":   ratedTracks,
		"analyzedCount": len(analysisMap),
		"totalTracks":   len(tracks),
	}

	return &webCatalogSnapshot{
		version:           version,
		tracks:            indexedTracks,
		trackByID:         trackByID,
		tracksByAlbum:     tracksByAlbum,
		tracksByArtist:    tracksByArtist,
		tracksByRecent:    tracksByRecent,
		tracksByRelease:   tracksByRelease,
		tracksByRating:    tracksByRating,
		tracksByBPM:       tracksByBPM,
		tracksByArtistIdx: tracksByArtistIdx,
		tracksByTitle:     tracksByTitle,
		wordPostings:      wordPostings,
		trigramPostings:   trigramPostings,
		albums:            albums,
		albumsByRecent:    albumsByRecent,
		albumsByRelease:   albumsByRelease,
		albumsByRating:    albumsByRating,
		albumsByTitle:     albumsByTitle,
		artists:           artists,
		artistImgMap:      artImgMap,
		edReleaseByAlb:    edReleaseByAlb,
		albumRatings:      albRatingMap,
		facets:            facets,
	}, nil
}

// --- Query Parsing, Trigram Postings, Fuzzy Matching & Scoring ---

func parseWebTokens(raw string) []parsedWebToken {
	simple := parseSimpleTokens(raw)
	if len(simple) == 0 {
		return nil
	}
	out := make([]parsedWebToken, 0, len(simple))
	for _, st := range simple {
		fold := webFoldText(st.val)
		norm := webNormWords(fold)
		compact := webCompactAlnum(fold)
		triSource := compact
		if len([]rune(triSource)) < 3 {
			triSource = norm
		}
		out = append(out, parsedWebToken{
			field:       st.field,
			val:         st.val,
			fold:        fold,
			norm:        norm,
			compact:     compact,
			compactRune: len([]rune(compact)),
			trigrams:    uniqueTrigrams(triSource),
			exclude:     st.exclude,
		})
	}
	return out
}

func uniqueTrigrams(s string) []string {
	if s == "" {
		return nil
	}
	runes := []rune(s)
	if len(runes) < 3 {
		return nil
	}
	out := make([]string, 0, len(runes)-2)
	seen := make(map[string]struct{}, len(runes)-2)
	for i := 0; i <= len(runes)-3; i++ {
		if runes[i] == ' ' && runes[i+1] == ' ' && runes[i+2] == ' ' {
			continue
		}
		tri := string(runes[i : i+3])
		if _, ok := seen[tri]; !ok {
			seen[tri] = struct{}{}
			out = append(out, tri)
		}
	}
	return out
}

func intersectSortedInts(a, b []int) []int {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	out := make([]int, 0, min(len(a), len(b)))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i] == b[j] {
			out = append(out, a[i])
			i++
			j++
		} else if a[i] < b[j] {
			i++
		} else {
			j++
		}
	}
	return out
}

func unionSortedInts(lists [][]int) []int {
	if len(lists) == 0 {
		return nil
	}
	if len(lists) == 1 {
		return lists[0]
	}
	total := 0
	for _, l := range lists {
		total += len(l)
	}
	if total == 0 {
		return nil
	}
	merged := make([]int, 0, total)
	for _, l := range lists {
		merged = append(merged, l...)
	}
	sort.Ints(merged)
	w := 0
	for _, v := range merged {
		if w == 0 || merged[w-1] != v {
			merged[w] = v
			w++
		}
	}
	return merged[:w]
}

// damerauLevenshteinMax computes optimal string alignment distance, returning maxDist+1 early if exceeded.
func damerauLevenshteinMax(a, b string, maxDist int) int {
	if a == b {
		return 0
	}
	ra := []rune(a)
	rb := []rune(b)
	la, lb := len(ra), len(rb)
	diff := la - lb
	if diff < 0 {
		diff = -diff
	}
	if diff > maxDist {
		return maxDist + 1
	}
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}

	prev2 := make([]int, lb+1)
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		rowMin := curr[0]
		for j := 1; j <= lb; j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d := prev[j] + 1
			if ins := curr[j-1] + 1; ins < d {
				d = ins
			}
			if sub := prev[j-1] + cost; sub < d {
				d = sub
			}
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				if trans := prev2[j-2] + 1; trans < d {
					d = trans
				}
			}
			curr[j] = d
			if d < rowMin {
				rowMin = d
			}
		}
		if rowMin > maxDist {
			return maxDist + 1
		}
		prev2, prev, curr = prev, curr, prev2
	}
	if prev[lb] > maxDist {
		return maxDist + 1
	}
	return prev[lb]
}

func maxFuzzyEditDist(runeLen int) int {
	switch {
	case runeLen <= 3:
		return 0
	case runeLen <= 6:
		return 1
	default:
		return 2
	}
}

func fuzzyWordListMatch(words []string, fieldCompact string, tok parsedWebToken) (dist int, ok bool) {
	needle := tok.compact
	if needle == "" {
		needle = tok.norm
	}
	nLen := len([]rune(needle))
	maxD := maxFuzzyEditDist(nLen)
	if maxD == 0 {
		return 0, false
	}
	best := maxD + 1
	for _, w := range words {
		wRunes := []rune(w)
		if len(wRunes) < 3 {
			continue
		}
		if d := damerauLevenshteinMax(needle, w, best-1); d < best {
			best = d
			if best == 1 {
				break
			}
		}
	}
	if fieldCompact != "" && len([]rune(fieldCompact)) >= 4 {
		if d := damerauLevenshteinMax(needle, fieldCompact, best-1); d < best {
			best = d
		}
	}
	if best <= maxD {
		return best, true
	}
	return 0, false
}

func (snap *webCatalogSnapshot) strictCandidateIndices(tokens []parsedWebToken) ([]int, bool) {
	var cand []int
	hasCand := false
	for _, tok := range tokens {
		if tok.exclude {
			continue
		}
		switch tok.field {
		case "", "track", "artist", "album", "genre", "tag":
		default:
			continue
		}
		if len(tok.trigrams) == 0 {
			continue
		}
		for _, tri := range tok.trigrams {
			list := snap.trigramPostings[tri]
			if len(list) == 0 {
				return nil, true
			}
			if !hasCand {
				cand = list
				hasCand = true
			} else {
				cand = intersectSortedInts(cand, list)
				if len(cand) == 0 {
					return nil, true
				}
			}
		}
	}
	return cand, hasCand
}

func (snap *webCatalogSnapshot) fuzzyCandidateIndices(tokens []parsedWebToken) ([]int, bool) {
	var cand []int
	hasCand := false
	for _, tok := range tokens {
		if tok.exclude {
			continue
		}
		switch tok.field {
		case "", "track", "artist", "album":
		default:
			continue
		}
		var lists [][]int
		if tok.norm != "" {
			if wl := snap.wordPostings[tok.norm]; len(wl) > 0 {
				lists = append(lists, wl)
			}
		}
		for _, tri := range tok.trigrams {
			if tl := snap.trigramPostings[tri]; len(tl) > 0 {
				lists = append(lists, tl)
			}
		}
		if len(lists) == 0 {
			continue
		}
		tokUnion := unionSortedInts(lists)
		if len(tokUnion) == 0 {
			return nil, true
		}
		if !hasCand {
			cand = tokUnion
			hasCand = true
		} else {
			cand = intersectSortedInts(cand, tokUnion)
			if len(cand) == 0 {
				return nil, true
			}
		}
	}
	return cand, hasCand
}

func sliceFoldContains(items []string, tok parsedWebToken) bool {
	for _, it := range items {
		if it == "" {
			continue
		}
		if (tok.fold != "" && strings.Contains(it, tok.fold)) ||
			(tok.norm != "" && strings.Contains(it, tok.norm)) {
			return true
		}
	}
	return false
}

func matchesIndexedFieldTier(fieldFold, fieldNorm, fieldCompact string, tok parsedWebToken) int {
	return webFieldTier(fieldFold, fieldNorm, fieldCompact, tok.fold, tok.norm, tok.compact)
}

func matchesIndexedTokenStrict(it indexedWebTrack, field string, tok parsedWebToken) bool {
	switch field {
	case "track":
		return matchesIndexedFieldTier(it.titleFold, it.titleNorm, it.titleCompact, tok) > 0
	case "artist":
		return matchesIndexedFieldTier(it.artistFold, it.artistNorm, it.artistCompact, tok) > 0 ||
			matchesIndexedFieldTier(it.albArtistFold, it.albArtistNorm, it.albArtistCompact, tok) > 0
	case "album":
		return matchesIndexedFieldTier(it.albumFold, it.albumNorm, it.albumCompact, tok) > 0
	case "genre":
		return (tok.fold != "" && strings.Contains(it.genreFold, tok.fold)) ||
			(tok.norm != "" && strings.Contains(it.genreNorm, tok.norm)) ||
			sliceFoldContains(it.tagsFold, tok) ||
			sliceFoldContains(it.tagsNorm, tok)
	case "tag":
		return sliceFoldContains(it.tagsFold, tok) || sliceFoldContains(it.tagsNorm, tok)
	case "stars":
		minR, _ := strconv.Atoi(strings.TrimSuffix(tok.val, "+"))
		return it.dto.UserRating >= minR
	case "year":
		return it.yearStr != "" && tok.val != "" && strings.Contains(it.yearStr, tok.val)
	case "format":
		return trackMatchesFormat(it.dto, tok.val) || strings.Contains(it.formatLower, tok.val)
	case "nationality":
		return trackMatchesNationality(it.dto.ArtistNationality, tok.val)
	case "audience":
		return trackMatchesAudience(it.dto.Audience, tok.val)
	default:
		return matchesIndexedFieldTier(it.titleFold, it.titleNorm, it.titleCompact, tok) > 0 ||
			matchesIndexedFieldTier(it.artistFold, it.artistNorm, it.artistCompact, tok) > 0 ||
			matchesIndexedFieldTier(it.albArtistFold, it.albArtistNorm, it.albArtistCompact, tok) > 0 ||
			matchesIndexedFieldTier(it.albumFold, it.albumNorm, it.albumCompact, tok) > 0 ||
			(tok.fold != "" && strings.Contains(it.genreFold, tok.fold)) ||
			(tok.norm != "" && strings.Contains(it.genreNorm, tok.norm)) ||
			sliceFoldContains(it.tagsFold, tok) ||
			sliceFoldContains(it.tagsNorm, tok) ||
			(it.yearStr != "" && tok.val != "" && strings.Contains(it.yearStr, tok.val))
	}
}

func matchesIndexedTrackStrict(it indexedWebTrack, scope string, tokens []parsedWebToken) bool {
	scopeField := ""
	if scope == "track" || scope == "artist" || scope == "album" {
		scopeField = scope
	}
	for _, tok := range tokens {
		f := tok.field
		if f == "" && !tok.exclude {
			f = scopeField
		}
		hit := matchesIndexedTokenStrict(it, f, tok)
		if tok.exclude && hit {
			return false
		}
		if !tok.exclude && !hit {
			return false
		}
	}
	return true
}

func matchesIndexedTokenFuzzy(it indexedWebTrack, field string, tok parsedWebToken) (dist int, ok bool) {
	if matchesIndexedTokenStrict(it, field, tok) {
		return 0, true
	}
	if maxFuzzyEditDist(tok.compactRune) == 0 {
		return 0, false
	}
	switch field {
	case "track":
		return fuzzyWordListMatch(it.titleWords, it.titleCompact, tok)
	case "artist":
		d1, ok1 := fuzzyWordListMatch(it.artistWords, it.artistCompact, tok)
		d2, ok2 := fuzzyWordListMatch(it.albArtistWords, it.albArtistCompact, tok)
		if ok1 && ok2 {
			return min(d1, d2), true
		}
		if ok1 {
			return d1, true
		}
		return d2, ok2
	case "album":
		return fuzzyWordListMatch(it.albumWords, it.albumCompact, tok)
	case "":
		best := 99
		if d, hit := fuzzyWordListMatch(it.titleWords, it.titleCompact, tok); hit && d < best {
			best = d
		}
		if d, hit := fuzzyWordListMatch(it.artistWords, it.artistCompact, tok); hit && d < best {
			best = d
		}
		if d, hit := fuzzyWordListMatch(it.albArtistWords, it.albArtistCompact, tok); hit && d < best {
			best = d
		}
		if d, hit := fuzzyWordListMatch(it.albumWords, it.albumCompact, tok); hit && d < best {
			best = d
		}
		if best < 99 {
			return best, true
		}
		return 0, false
	default:
		return 0, false
	}
}

func matchesIndexedTrackFuzzy(it indexedWebTrack, scope string, tokens []parsedWebToken) (totalEditDist int, ok bool) {
	scopeField := ""
	if scope == "track" || scope == "artist" || scope == "album" {
		scopeField = scope
	}
	for _, tok := range tokens {
		if tok.exclude {
			if matchesIndexedTokenStrict(it, tok.field, tok) {
				return 0, false
			}
			continue
		}
		f := tok.field
		if f == "" {
			f = scopeField
		}
		d, hit := matchesIndexedTokenFuzzy(it, f, tok)
		if !hit {
			return 0, false
		}
		totalEditDist += d
	}
	return totalEditDist, true
}

func scoreIndexedTrackMatch(it indexedWebTrack, scope string, tokens []parsedWebToken, fuzzy bool) int {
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

	titleScores := [5]int{0, 38, 75, 95, 110}
	artistScores := [5]int{0, 28, 62, 82, 100}
	albumScores := [5]int{0, 12, 24, 34, 45}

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
		if tok.norm != "" {
			posWords = append(posWords, tok.norm)
		} else if tok.fold != "" {
			posWords = append(posWords, tok.fold)
		}

		tTier, aTier, albTier := 0, 0, 0
		if f == "" || f == "track" {
			tTier = webFieldTier(it.titleFold, it.titleNorm, it.titleCompact, tok.fold, tok.norm, tok.compact)
		}
		if f == "" || f == "artist" {
			a1 := webFieldTier(it.artistFold, it.artistNorm, it.artistCompact, tok.fold, tok.norm, tok.compact)
			a2 := webFieldTier(it.albArtistFold, it.albArtistNorm, it.albArtistCompact, tok.fold, tok.norm, tok.compact)
			aTier = max(a1, a2)
		}
		if f == "" || f == "album" {
			albTier = webFieldTier(it.albumFold, it.albumNorm, it.albumCompact, tok.fold, tok.norm, tok.compact)
		}

		bestTok := max(titleScores[tTier], max(artistScores[aTier], albumScores[albTier]))
		fuzzyDist := 0
		if bestTok == 0 && fuzzy {
			var tD, aD, albD int
			var tOk, aOk, albOk bool
			if f == "" || f == "track" {
				tD, tOk = fuzzyWordListMatch(it.titleWords, it.titleCompact, tok)
			}
			if f == "" || f == "artist" {
				a1D, a1Ok := fuzzyWordListMatch(it.artistWords, it.artistCompact, tok)
				a2D, a2Ok := fuzzyWordListMatch(it.albArtistWords, it.albArtistCompact, tok)
				if a1Ok && a2Ok {
					aD, aOk = min(a1D, a2D), true
				} else if a1Ok {
					aD, aOk = a1D, true
				} else if a2Ok {
					aD, aOk = a2D, true
				}
			}
			if f == "" || f == "album" {
				albD, albOk = fuzzyWordListMatch(it.albumWords, it.albumCompact, tok)
			}
			if tOk {
				bestTok = max(bestTok, 60-tD*20)
				fuzzyDist = tD
				tTier = 1
			}
			if aOk {
				sc := 55 - aD*20
				if sc > bestTok {
					bestTok = sc
					fuzzyDist = aD
				}
				aTier = 1
			}
			if albOk {
				sc := 20 - albD*8
				if sc > bestTok {
					bestTok = sc
					if fuzzyDist == 0 {
						fuzzyDist = albD
					}
				}
			}
		}
		if bestTok == 0 {
			bestTok = 10
		}
		if tTier > 0 && aTier > 0 {
			bestTok += 15
		}
		if tok.field != "" {
			bestTok += 30
		}
		if fuzzyDist > 0 {
			bestTok -= fuzzyDist * 15
		}
		total += bestTok

		tokWord := tok.norm
		if tokWord == "" {
			tokWord = tok.fold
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
		return 100 + it.popScore
	}

	fullNorm := strings.Join(posWords, " ")
	fullFold := webFoldText(fullNorm)
	fullCompact := webCompactAlnum(fullFold)
	if allNoField && fullNorm != "" {
		switch {
		case it.titleNorm == fullNorm || (fullFold != "" && it.titleFold == fullFold) || (len(fullCompact) >= 3 && it.titleCompact == fullCompact):
			total += 1000
		case strings.HasPrefix(it.titleNorm, fullNorm+" ") || (fullFold != "" && strings.HasPrefix(it.titleFold, fullFold)):
			total += 820
		case webContainsPhrase(it.titleNorm, fullNorm):
			total += 680
		case fullFold != "" && strings.Contains(it.titleFold, fullFold):
			total += 580
		case it.artistNorm == fullNorm || (fullFold != "" && it.artistFold == fullFold) || (len(fullCompact) >= 3 && it.artistCompact == fullCompact) ||
			it.albArtistNorm == fullNorm || (len(fullCompact) >= 3 && it.albArtistCompact == fullCompact):
			total += 640
		case strings.HasPrefix(it.artistNorm, fullNorm+" ") || (fullFold != "" && strings.HasPrefix(it.artistFold, fullFold)):
			total += 500
		case webContainsPhrase(it.artistNorm, fullNorm):
			total += 420
		case it.albumNorm == fullNorm || (fullFold != "" && it.albumFold == fullFold):
			total += 340
		case strings.HasPrefix(it.albumNorm, fullNorm+" ") || (fullFold != "" && strings.HasPrefix(it.albumFold, fullFold)):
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
			case it.titleNorm == tPhrase || (len(tCompact) >= 3 && it.titleCompact == tCompact):
				total += 480
			case strings.HasPrefix(it.titleNorm, tPhrase+" ") || strings.HasPrefix(it.titleNorm, tPhrase):
				total += 320
			case webContainsPhrase(it.titleNorm, tPhrase):
				total += 200
			}
		}
		if aPhrase != "" {
			aCompact := webCompactAlnum(aPhrase)
			switch {
			case it.artistNorm == aPhrase || it.albArtistNorm == aPhrase || (len(aCompact) >= 3 && (it.artistCompact == aCompact || it.albArtistCompact == aCompact)):
				total += 160
			case webContainsPhrase(it.artistNorm, aPhrase) || webContainsPhrase(it.albArtistNorm, aPhrase):
				total += 80
			}
		}
	}

	if matchedTitleChars > 0 && len(it.titleNorm) > 0 {
		total += min(25, (25*matchedTitleChars)/max(1, len(it.titleNorm)))
	}

	return total + it.popScore
}

func matchesAlbumTokens(alb indexedWebAlbum, tokens []parsedWebToken, fuzzy bool) bool {
	for _, tok := range tokens {
		hit := matchesIndexedFieldTier(alb.titleFold, alb.titleNorm, alb.titleCompact, tok) > 0 ||
			matchesIndexedFieldTier(alb.artistFold, alb.artistNorm, alb.artistCompact, tok) > 0
		if !hit && fuzzy && !tok.exclude && maxFuzzyEditDist(tok.compactRune) > 0 {
			if _, ok := fuzzyWordListMatch(alb.titleWords, alb.titleCompact, tok); ok {
				hit = true
			} else if _, ok := fuzzyWordListMatch(alb.artistWords, alb.artistCompact, tok); ok {
				hit = true
			}
		}
		if tok.exclude && hit {
			return false
		}
		if !tok.exclude && !hit {
			return false
		}
	}
	return true
}

func matchesArtistTokens(nameFold, nameNorm, nameCompact string, nameWords []string, tokens []parsedWebToken, fuzzy bool) bool {
	for _, tok := range tokens {
		hit := matchesIndexedFieldTier(nameFold, nameNorm, nameCompact, tok) > 0
		if !hit && fuzzy && !tok.exclude && maxFuzzyEditDist(tok.compactRune) > 0 {
			if _, ok := fuzzyWordListMatch(nameWords, nameCompact, tok); ok {
				hit = true
			}
		}
		if tok.exclude && hit {
			return false
		}
		if !tok.exclude && !hit {
			return false
		}
	}
	return true
}

func hasPositiveTextToken(tokens []parsedWebToken) bool {
	for _, tok := range tokens {
		if tok.exclude {
			continue
		}
		switch tok.field {
		case "", "track", "artist", "album":
			if tok.compactRune > 0 || tok.norm != "" {
				return true
			}
		}
	}
	return false
}
