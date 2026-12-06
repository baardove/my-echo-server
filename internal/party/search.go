package party

import (
	"math"
	mathrand "math/rand"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// searchClause represents one parsed token from a Party Mode catalog query.
type searchClause struct {
	field       string
	text        string
	textFold    string
	textNorm    string
	textCompact string
	exclude     bool
	required    bool
}

func foldSearchText(s string) string {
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

func normalizeWordsText(folded string) string {
	if folded == "" {
		return ""
	}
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

func compactAlnum(folded string) string {
	if folded == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(folded))
	for _, r := range folded {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func containsWordPhrase(normHaystack, normNeedle string) bool {
	if normHaystack == "" || normNeedle == "" {
		return false
	}
	if normHaystack == normNeedle {
		return true
	}
	if strings.HasPrefix(normHaystack, normNeedle+" ") {
		return true
	}
	if strings.HasSuffix(normHaystack, " "+normNeedle) {
		return true
	}
	return strings.Contains(normHaystack, " "+normNeedle+" ")
}

func computePopularityScore(onlinePop, onlineListeners, onlinePlays, userRating, userPlays, artistFans int) int {
	popPts := 0
	if onlinePop > 0 {
		p := onlinePop
		if p > 100 {
			p = 100
		}
		popPts = p * 80 / 100
	} else if onlineListeners > 0 {
		popPts = min(70, int(math.Log10(float64(onlineListeners+1))*12))
	} else if onlinePlays > 0 {
		popPts = min(65, int(math.Log10(float64(onlinePlays+1))*9))
	} else if artistFans > 0 {
		popPts = min(16, int(math.Log10(float64(artistFans+1))*2.6))
	}

	ratingPts := 0
	switch userRating {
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
	if userPlays > 0 {
		playPts = min(15, int(math.Log2(float64(userPlays+1))*4))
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

func parseSearchClauses(raw string) []searchClause {
	fields := strings.Fields(raw)
	var out []searchClause
	for _, tok := range fields {
		c := searchClause{}
		if strings.HasPrefix(tok, "-") {
			c.exclude = true
			tok = tok[1:]
		} else if strings.HasPrefix(tok, "+") {
			c.required = true
			tok = tok[1:]
		}
		if colon := strings.IndexByte(tok, ':'); colon > 0 {
			prefix := strings.ToLower(tok[:colon])
			val := strings.TrimSpace(tok[colon+1:])
			switch prefix {
			case "artist", "track", "title", "album", "genre", "year", "format", "tag":
				if prefix == "title" {
					prefix = "track"
				}
				c.field = prefix
				c.text = strings.ToLower(val)
			default:
				c.text = strings.ToLower(tok)
			}
		} else {
			c.text = strings.ToLower(tok)
		}
		if c.text == "" {
			continue
		}
		c.textFold = foldSearchText(c.text)
		c.textNorm = normalizeWordsText(c.textFold)
		c.textCompact = compactAlnum(c.textFold)
		if c.textFold == "" && c.textNorm == "" && c.textCompact == "" {
			continue
		}
		out = append(out, c)
	}
	return out
}

// fieldMatchTier scores how strongly a single field matches a query clause:
// 4 = exact field match, 3 = whole word/phrase, 2 = word prefix, 1 = substring, 0 = no match.
func fieldMatchTier(fieldFold, fieldNorm, fieldCompact string, words []string, c searchClause) int {
	if c.textFold == "" && c.textNorm == "" && c.textCompact == "" {
		return 0
	}
	if (c.textFold != "" && fieldFold == c.textFold) ||
		(c.textNorm != "" && fieldNorm == c.textNorm) ||
		(len(c.textCompact) >= 3 && fieldCompact == c.textCompact) {
		return 4
	}
	if c.textNorm != "" && containsWordPhrase(fieldNorm, c.textNorm) {
		return 3
	}
	if c.textFold != "" {
		for _, w := range words {
			if w == c.textFold || (c.textNorm != "" && w == c.textNorm) {
				return 3
			}
		}
	}
	if c.textNorm != "" && (strings.HasPrefix(fieldNorm, c.textNorm) || strings.Contains(fieldNorm, " "+c.textNorm)) {
		return 2
	}
	if c.textFold != "" {
		for _, w := range words {
			if strings.HasPrefix(w, c.textFold) || (c.textNorm != "" && strings.HasPrefix(w, c.textNorm)) {
				return 2
			}
		}
	}
	if len(c.textCompact) >= 3 && strings.HasPrefix(fieldCompact, c.textCompact) {
		return 2
	}
	if (c.textFold != "" && strings.Contains(fieldFold, c.textFold)) ||
		(c.textNorm != "" && strings.Contains(fieldNorm, c.textNorm)) ||
		(len(c.textCompact) >= 4 && strings.Contains(fieldCompact, c.textCompact)) {
		return 1
	}
	return 0
}

func sliceHasMatch(items []string, c searchClause) bool {
	for _, it := range items {
		if it == "" {
			continue
		}
		if (c.textFold != "" && strings.Contains(it, c.textFold)) ||
			(c.textNorm != "" && strings.Contains(it, c.textNorm)) {
			return true
		}
	}
	return false
}

func entryMatchesField(ent indexedEntry, field string, c searchClause) bool {
	switch field {
	case "track":
		return fieldMatchTier(ent.titleFold, ent.titleNorm, ent.titleCompact, ent.titleWords, c) > 0
	case "artist":
		return fieldMatchTier(ent.artistFold, ent.artistNorm, ent.artistCompact, ent.artistWords, c) > 0 ||
			fieldMatchTier(ent.albumArtistFold, ent.albumArtistNorm, ent.albumArtistCompact, ent.albumArtistWords, c) > 0
	case "album":
		return fieldMatchTier(ent.albumFold, ent.albumNorm, ent.albumCompact, ent.albumWords, c) > 0
	case "genre":
		return (c.textFold != "" && strings.Contains(ent.genreFold, c.textFold)) || sliceHasMatch(ent.tagsFold, c)
	case "tag":
		return sliceHasMatch(ent.tagsFold, c)
	case "year":
		return ent.yearString != "" && c.textFold != "" && strings.Contains(ent.yearString, c.textFold)
	case "format":
		return c.textFold != "" && strings.Contains(strings.ToLower(ent.formatBadge), c.textFold)
	default:
		return fieldMatchTier(ent.titleFold, ent.titleNorm, ent.titleCompact, ent.titleWords, c) > 0 ||
			fieldMatchTier(ent.artistFold, ent.artistNorm, ent.artistCompact, ent.artistWords, c) > 0 ||
			fieldMatchTier(ent.albumArtistFold, ent.albumArtistNorm, ent.albumArtistCompact, ent.albumArtistWords, c) > 0 ||
			fieldMatchTier(ent.albumFold, ent.albumNorm, ent.albumCompact, ent.albumWords, c) > 0 ||
			(c.textFold != "" && strings.Contains(ent.genreFold, c.textFold)) ||
			sliceHasMatch(ent.tagsFold, c) ||
			(ent.yearString != "" && c.textFold != "" && strings.Contains(ent.yearString, c.textFold))
	}
}

func titleTierScore(tier int) int {
	switch tier {
	case 4:
		return 110
	case 3:
		return 95
	case 2:
		return 75
	case 1:
		return 38
	default:
		return 0
	}
}

func artistTierScore(tier int) int {
	switch tier {
	case 4:
		return 100
	case 3:
		return 82
	case 2:
		return 62
	case 1:
		return 28
	default:
		return 0
	}
}

func albumTierScore(tier int) int {
	switch tier {
	case 4:
		return 45
	case 3:
		return 34
	case 2:
		return 24
	case 1:
		return 12
	default:
		return 0
	}
}

func scoreEntryForClauses(
	ent indexedEntry,
	clauses []searchClause,
	scopeField string,
	allNoField bool,
	fullFold, fullNorm, fullCompact string,
) (int, bool) {
	return scoreEntryForClausesMode(ent, clauses, scopeField, allNoField, fullFold, fullNorm, fullCompact, false)
}

func partyDamerauLevenshteinMax(a, b string, maxDist int) int {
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

func partyFuzzyMaxDist(runeLen int) int {
	switch {
	case runeLen <= 3:
		return 0
	case runeLen <= 6:
		return 1
	default:
		return 2
	}
}

func partyFuzzyWordMatch(words []string, fieldCompact string, c searchClause) (int, bool) {
	needle := c.textCompact
	if needle == "" {
		needle = c.textNorm
	}
	nLen := len([]rune(needle))
	maxD := partyFuzzyMaxDist(nLen)
	if maxD == 0 {
		return 0, false
	}
	best := maxD + 1
	for _, w := range words {
		if len([]rune(w)) < 3 {
			continue
		}
		if d := partyDamerauLevenshteinMax(needle, w, best-1); d < best {
			best = d
			if best == 1 {
				break
			}
		}
	}
	if fieldCompact != "" && len([]rune(fieldCompact)) >= 4 {
		if d := partyDamerauLevenshteinMax(needle, fieldCompact, best-1); d < best {
			best = d
		}
	}
	if best <= maxD {
		return best, true
	}
	return 0, false
}

func scoreEntryForClausesMode(
	ent indexedEntry,
	clauses []searchClause,
	scopeField string,
	allNoField bool,
	fullFold, fullNorm, fullCompact string,
	fuzzy bool,
) (int, bool) {
	for _, c := range clauses {
		if c.exclude && entryMatchesField(ent, c.field, c) {
			return 0, false
		}
	}

	var posClauses []searchClause
	for _, c := range clauses {
		if !c.exclude {
			posClauses = append(posClauses, c)
		}
	}
	if len(posClauses) == 0 {
		return 100 + ent.popularityScore, true
	}

	total := 0
	primaryCovered := 0
	matchedTitleChars := 0
	var titleToks, artistToks, titleOnlyToks, artistOnlyToks []string

	for _, c := range posClauses {
		tf := c.field
		if tf == "" {
			tf = scopeField
		}

		tTier, aTier, albTier := 0, 0, 0
		auxHit := false
		fuzzyDist := 0

		switch tf {
		case "track":
			tTier = fieldMatchTier(ent.titleFold, ent.titleNorm, ent.titleCompact, ent.titleWords, c)
			if tTier == 0 && fuzzy {
				if d, ok := partyFuzzyWordMatch(ent.titleWords, ent.titleCompact, c); ok {
					tTier = 1
					fuzzyDist = d
				}
			}
			if tTier == 0 {
				return 0, false
			}
		case "artist":
			a1 := fieldMatchTier(ent.artistFold, ent.artistNorm, ent.artistCompact, ent.artistWords, c)
			a2 := fieldMatchTier(ent.albumArtistFold, ent.albumArtistNorm, ent.albumArtistCompact, ent.albumArtistWords, c)
			aTier = max(a1, a2)
			if aTier == 0 && fuzzy {
				d1, ok1 := partyFuzzyWordMatch(ent.artistWords, ent.artistCompact, c)
				d2, ok2 := partyFuzzyWordMatch(ent.albumArtistWords, ent.albumArtistCompact, c)
				if ok1 || ok2 {
					aTier = 1
					if ok1 && ok2 {
						fuzzyDist = min(d1, d2)
					} else if ok1 {
						fuzzyDist = d1
					} else {
						fuzzyDist = d2
					}
				}
			}
			if aTier == 0 {
				return 0, false
			}
		case "album":
			albTier = fieldMatchTier(ent.albumFold, ent.albumNorm, ent.albumCompact, ent.albumWords, c)
			if albTier == 0 && fuzzy {
				if d, ok := partyFuzzyWordMatch(ent.albumWords, ent.albumCompact, c); ok {
					albTier = 1
					fuzzyDist = d
				}
			}
			if albTier == 0 {
				return 0, false
			}
		case "genre", "tag", "year", "format":
			if !entryMatchesField(ent, tf, c) {
				return 0, false
			}
			auxHit = true
		default:
			tTier = fieldMatchTier(ent.titleFold, ent.titleNorm, ent.titleCompact, ent.titleWords, c)
			a1 := fieldMatchTier(ent.artistFold, ent.artistNorm, ent.artistCompact, ent.artistWords, c)
			a2 := fieldMatchTier(ent.albumArtistFold, ent.albumArtistNorm, ent.albumArtistCompact, ent.albumArtistWords, c)
			aTier = max(a1, a2)
			albTier = fieldMatchTier(ent.albumFold, ent.albumNorm, ent.albumCompact, ent.albumWords, c)
			auxHit = (c.textFold != "" && strings.Contains(ent.genreFold, c.textFold)) ||
				sliceHasMatch(ent.tagsFold, c) ||
				(ent.yearString != "" && c.textFold != "" && strings.Contains(ent.yearString, c.textFold))
			if tTier == 0 && aTier == 0 && albTier == 0 && !auxHit && fuzzy {
				if d, ok := partyFuzzyWordMatch(ent.titleWords, ent.titleCompact, c); ok {
					tTier = 1
					fuzzyDist = d
				}
				d1, ok1 := partyFuzzyWordMatch(ent.artistWords, ent.artistCompact, c)
				d2, ok2 := partyFuzzyWordMatch(ent.albumArtistWords, ent.albumArtistCompact, c)
				if ok1 || ok2 {
					aTier = 1
					d := d1
					if !ok1 || (ok2 && d2 < d1) {
						d = d2
					}
					if fuzzyDist == 0 || d < fuzzyDist {
						fuzzyDist = d
					}
				}
				if d, ok := partyFuzzyWordMatch(ent.albumWords, ent.albumCompact, c); ok {
					albTier = 1
					if fuzzyDist == 0 || d < fuzzyDist {
						fuzzyDist = d
					}
				}
			}
			if tTier == 0 && aTier == 0 && albTier == 0 && !auxHit {
				return 0, false
			}
		}

		bestTok := max(titleTierScore(tTier), max(artistTierScore(aTier), albumTierScore(albTier)))
		if bestTok == 0 && auxHit {
			bestTok = 10
		}
		if tTier > 0 && aTier > 0 {
			bestTok += 15
		}
		if c.field != "" {
			bestTok += 30
		}
		if c.required {
			bestTok += 20
		}
		if fuzzyDist > 0 {
			bestTok -= fuzzyDist * 12
		}
		total += bestTok

		tokWord := c.textNorm
		if tokWord == "" {
			tokWord = c.textFold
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

	if allNoField && fullNorm != "" {
		phraseBonus := 0
		switch {
		case ent.titleNorm == fullNorm || (fullFold != "" && ent.titleFold == fullFold) || (len(fullCompact) >= 3 && ent.titleCompact == fullCompact):
			phraseBonus = 1000
		case strings.HasPrefix(ent.titleNorm, fullNorm+" ") || (fullFold != "" && strings.HasPrefix(ent.titleFold, fullFold)):
			phraseBonus = 820
		case containsWordPhrase(ent.titleNorm, fullNorm):
			phraseBonus = 680
		case fullFold != "" && strings.Contains(ent.titleFold, fullFold):
			phraseBonus = 580
		case ent.artistNorm == fullNorm || (fullFold != "" && ent.artistFold == fullFold) || (len(fullCompact) >= 3 && ent.artistCompact == fullCompact) ||
			ent.albumArtistNorm == fullNorm || (len(fullCompact) >= 3 && ent.albumArtistCompact == fullCompact):
			phraseBonus = 640
		case strings.HasPrefix(ent.artistNorm, fullNorm+" ") || (fullFold != "" && strings.HasPrefix(ent.artistFold, fullFold)):
			phraseBonus = 500
		case containsWordPhrase(ent.artistNorm, fullNorm):
			phraseBonus = 420
		case ent.albumNorm == fullNorm || (fullFold != "" && ent.albumFold == fullFold):
			phraseBonus = 340
		case strings.HasPrefix(ent.albumNorm, fullNorm+" ") || (fullFold != "" && strings.HasPrefix(ent.albumFold, fullFold)):
			phraseBonus = 240
		}
		total += phraseBonus
	}

	// Split Artist + Title combo bonus (e.g. "a-ha take on me" or "take on me a-ha")
	if len(titleToks) > 0 && len(artistToks) > 0 {
		if primaryCovered == len(posClauses) {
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
			tCompact := compactAlnum(tPhrase)
			switch {
			case ent.titleNorm == tPhrase || (len(tCompact) >= 3 && ent.titleCompact == tCompact):
				total += 480
			case strings.HasPrefix(ent.titleNorm, tPhrase+" ") || strings.HasPrefix(ent.titleNorm, tPhrase):
				total += 320
			case containsWordPhrase(ent.titleNorm, tPhrase):
				total += 200
			}
		}
		if aPhrase != "" {
			aCompact := compactAlnum(aPhrase)
			switch {
			case ent.artistNorm == aPhrase || ent.albumArtistNorm == aPhrase || (len(aCompact) >= 3 && (ent.artistCompact == aCompact || ent.albumArtistCompact == aCompact)):
				total += 160
			case containsWordPhrase(ent.artistNorm, aPhrase) || containsWordPhrase(ent.albumArtistNorm, aPhrase):
				total += 80
			}
		}
	}

	if matchedTitleChars > 0 && len(ent.titleNorm) > 0 {
		concise := min(25, (25*matchedTitleChars)/max(1, len(ent.titleNorm)))
		total += concise
	}

	total += ent.popularityScore
	return total, true
}

// --- Auto-Extend Track Selection ---

func (e *Engine) recordPlayedLocked(trackID string) {
	if trackID == "" {
		return
	}
	filtered := make([]string, 0, len(e.recentPlayedIDs)+1)
	for _, id := range e.recentPlayedIDs {
		if id != trackID {
			filtered = append(filtered, id)
		}
	}
	filtered = append(filtered, trackID)
	if len(filtered) > 20 {
		filtered = filtered[len(filtered)-20:]
	}
	e.recentPlayedIDs = filtered
}

func (e *Engine) upNextCountLocked() int {
	if e.currentIndex < 0 {
		return len(e.queue)
	}
	if e.currentIndex+1 >= len(e.queue) {
		return 0
	}
	return len(e.queue) - (e.currentIndex + 1)
}

func (e *Engine) appendAutoExtendLocked(now time.Time) (indexedEntry, bool) {
	ent, ok := e.pickAutoExtendEntryLocked()
	if !ok {
		return indexedEntry{}, false
	}
	e.queue = append(e.queue, persistedQueueItem{
		TrackID:        ent.effectiveID,
		AddedBy:        "Auto-Extend",
		AddedByGuestID: "auto-extend",
		AddedAt:        now,
		IsAutoExtended: true,
	})
	return ent, true
}

func (e *Engine) pickAutoExtendEntryLocked() (indexedEntry, bool) {
	if len(e.entries) == 0 {
		return indexedEntry{}, false
	}

	var seeds []indexedEntry
	seedSeen := make(map[string]bool)
	addSeedByID := func(tid string) {
		if len(seeds) >= 8 || tid == "" || seedSeen[tid] {
			return
		}
		if idx, ok := e.entryByID[tid]; ok {
			seedSeen[tid] = true
			seeds = append(seeds, e.entries[idx])
		}
	}

	// Most recent played/current tracks in queue first
	if e.currentIndex >= 0 && len(e.queue) > 0 {
		end := min(e.currentIndex, len(e.queue)-1)
		for i := end; i >= 0 && len(seeds) < 8; i-- {
			addSeedByID(e.queue[i].TrackID)
		}
	}
	// Supplement with recentPlayedIDs (persisted across clearPlayed)
	for i := len(e.recentPlayedIDs) - 1; i >= 0 && len(seeds) < 8; i-- {
		addSeedByID(e.recentPlayedIDs[i])
	}
	// Fallback to any tracks currently in queue
	if len(seeds) == 0 {
		for i := len(e.queue) - 1; i >= 0 && len(seeds) < 8; i-- {
			addSeedByID(e.queue[i].TrackID)
		}
	}

	inQueue := make(map[string]bool, len(e.queue))
	recentIDs := make(map[string]bool, len(e.recentPlayedIDs))
	seenTitleArtist := make(map[string]bool, len(e.queue)+len(e.recentPlayedIDs))
	recordKey := func(tid string) {
		if idx, ok := e.entryByID[tid]; ok {
			se := e.entries[idx]
			if se.titleNorm != "" && se.artistNorm != "" {
				seenTitleArtist[se.titleNorm+"|"+se.artistNorm] = true
			}
		}
	}
	for _, qi := range e.queue {
		inQueue[qi.TrackID] = true
		recordKey(qi.TrackID)
	}
	for _, id := range e.recentPlayedIDs {
		recentIDs[id] = true
		recordKey(id)
	}

	lastArtist := ""
	recentArtists := make(map[string]bool, 3)
	if len(seeds) > 0 {
		lastArtist = seeds[0].artistNorm
		for i := 0; i < len(seeds) && i < 3; i++ {
			if seeds[i].artistNorm != "" {
				recentArtists[seeds[i].artistNorm] = true
			}
		}
	}

	genreWeights := make(map[string]float64)
	genreWordWeights := make(map[string]float64)
	tagWeights := make(map[string]float64)
	natWeights := make(map[string]float64)
	audWeights := make(map[string]float64)
	var yearSum, yearW float64
	var bpmSum, bpmW float64
	var energySum, energyW float64

	w := 1.0
	for _, s := range seeds {
		if s.genreFold != "" {
			genreWeights[s.genreFold] += w
			for _, gw := range strings.Fields(normalizeWordsText(s.genreFold)) {
				if len(gw) >= 3 {
					genreWordWeights[gw] += w
				}
			}
		}
		for _, tg := range s.tagsFold {
			if tg != "" {
				tagWeights[tg] += w
			}
		}
		if s.nationalityFold != "" {
			natWeights[s.nationalityFold] += w
		}
		for _, au := range s.audienceFold {
			if au != "" {
				audWeights[au] += w
			}
		}
		if s.year > 1900 {
			yearSum += float64(s.year) * w
			yearW += w
		}
		if s.bpm > 0 {
			bpmSum += s.bpm * w
			bpmW += w
		}
		if s.energy > 0 {
			energySum += s.energy * w
			energyW += w
		}
		w *= 0.85
	}

	avgYear := 0.0
	if yearW > 0 {
		avgYear = yearSum / yearW
	}
	avgBPM := 0.0
	if bpmW > 0 {
		avgBPM = bpmSum / bpmW
	}
	avgEnergy := 0.0
	if energyW > 0 {
		avgEnergy = energySum / energyW
	}

	type cand struct {
		idx   int
		score float64
	}

	collectCandidates := func(strict bool) []cand {
		var out []cand
		for idx, ent := range e.entries {
			if inQueue[ent.effectiveID] {
				continue
			}
			if strict {
				if recentIDs[ent.effectiveID] {
					continue
				}
				if ent.titleNorm != "" && ent.artistNorm != "" && seenTitleArtist[ent.titleNorm+"|"+ent.artistNorm] {
					continue
				}
			}

			sc := 0.0
			if ent.rec.Duration > 0 && ent.rec.Duration < 45 {
				sc -= 100
			} else if ent.rec.Duration > 600 {
				sc -= 40
			}
			if lastArtist != "" && ent.artistNorm == lastArtist {
				sc -= 250
			} else if ent.artistNorm != "" && recentArtists[ent.artistNorm] {
				sc -= 120
			}
			if ent.userRating == 1 {
				sc -= 100
			} else if ent.userRating == 2 {
				sc -= 50
			}

			if len(seeds) > 0 {
				if ent.genreFold != "" {
					if gw := genreWeights[ent.genreFold]; gw > 0 {
						sc += min(45.0, gw*28.0)
					} else {
						bestWord := 0.0
						for _, gword := range strings.Fields(normalizeWordsText(ent.genreFold)) {
							if ww := genreWordWeights[gword]; ww > bestWord {
								bestWord = ww
							}
						}
						if bestWord > 0 {
							sc += min(25.0, bestWord*16.0)
						}
					}
				}
				tagPts := 0.0
				for _, tg := range ent.tagsFold {
					if tw := tagWeights[tg]; tw > 0 {
						tagPts += min(18.0, tw*11.0)
					}
				}
				sc += min(54.0, tagPts)

				if avgYear > 0 && ent.year > 1900 {
					diff := math.Abs(float64(ent.year) - avgYear)
					switch {
					case diff <= 4:
						sc += 35
					case diff <= 8 || int(avgYear)/10 == ent.year/10:
						sc += 24
					case diff <= 14:
						sc += 12
					case diff > 25:
						sc -= 15
					}
				}
				if avgBPM > 0 && ent.bpm > 0 {
					ratioDiff := bestBPMRatioDiff(ent.bpm, avgBPM)
					switch {
					case ratioDiff <= 0.10:
						sc += 30
					case ratioDiff <= 0.20:
						sc += 18
					case ratioDiff > 0.35:
						sc -= 10
					}
				}
				if avgEnergy > 0 && ent.energy > 0 {
					ediff := math.Abs(ent.energy - avgEnergy)
					if ediff <= 0.15 {
						sc += 25
					} else if ediff <= 0.30 {
						sc += 14
					}
				}
				if ent.nationalityFold != "" && natWeights[ent.nationalityFold] > 0 {
					sc += 15
				}
				for _, au := range ent.audienceFold {
					if audWeights[au] > 0 {
						sc += 12
						break
					}
				}
			}

			sc += float64(ent.popularityScore) * 35.0 / 115.0
			out = append(out, cand{idx: idx, score: sc})
		}
		return out
	}

	cands := collectCandidates(true)
	if len(cands) == 0 {
		cands = collectCandidates(false)
	}
	if len(cands) == 0 {
		return indexedEntry{}, false
	}

	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return e.entries[cands[i].idx].popularityScore > e.entries[cands[j].idx].popularityScore
	})

	topK := min(12, len(cands))
	top := cands[:topK]
	minTop := top[topK-1].score

	rng := e.rng
	if rng == nil {
		rng = mathrand.New(mathrand.NewSource(time.Now().UnixNano()))
	}
	totalWeight := 0.0
	weights := make([]float64, topK)
	for i, c := range top {
		wt := (c.score - minTop) + 10.0
		wt = wt * wt
		weights[i] = wt
		totalWeight += wt
	}
	if totalWeight <= 0 {
		return e.entries[top[0].idx], true
	}
	pick := rng.Float64() * totalWeight
	acc := 0.0
	for i, wt := range weights {
		acc += wt
		if pick <= acc {
			return e.entries[top[i].idx], true
		}
	}
	return e.entries[top[0].idx], true
}

func bestBPMRatioDiff(bpm, target float64) float64 {
	if bpm <= 0 || target <= 0 {
		return 1.0
	}
	best := math.Abs(bpm-target) / target
	for _, mult := range []float64{0.5, 2.0} {
		d := math.Abs(bpm*mult-target) / target
		if d < best {
			best = d
		}
	}
	return best
}
