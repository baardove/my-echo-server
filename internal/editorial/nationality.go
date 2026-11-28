package editorial

import (
	"regexp"
	"strings"
)

// CommonNationalityPresets provides clean suggestions for UI pickers & quick chips.
var CommonNationalityPresets = []string{
	"Norwegian",
	"International",
	"Nordic",
	"Swedish",
	"Danish",
	"American",
	"British",
	"German",
	"French",
	"Canadian",
	"Australian",
	"Irish",
	"Dutch",
	"Italian",
	"Spanish",
	"Icelandic",
	"Finnish",
	"Japanese",
	"South Korean",
	"Brazilian",
}

type nationalityEntry struct {
	canonical string
	aliases   []string
	countries []string
	iso2      []string
}

var nationalityCatalog = []nationalityEntry{
	{canonical: "International", aliases: []string{"international", "global", "worldwide", "world", "int"}, countries: nil, iso2: nil},
	{canonical: "Nordic", aliases: []string{"nordic", "scandinavian", "scandinavia", "nordics"}, countries: []string{"scandinavia"}, iso2: nil},
	{canonical: "Norwegian", aliases: []string{"norwegian", "norsk", "norske", "norge"}, countries: []string{"norway"}, iso2: []string{"NO"}},
	{canonical: "Swedish", aliases: []string{"swedish", "svensk", "svenska", "sverige"}, countries: []string{"sweden"}, iso2: []string{"SE"}},
	{canonical: "Danish", aliases: []string{"danish", "dansk", "danske", "danmark"}, countries: []string{"denmark"}, iso2: []string{"DK"}},
	{canonical: "Finnish", aliases: []string{"finnish", "finsk"}, countries: []string{"finland"}, iso2: []string{"FI"}},
	{canonical: "Icelandic", aliases: []string{"icelandic", "islandsk"}, countries: []string{"iceland"}, iso2: []string{"IS"}},
	{canonical: "American", aliases: []string{"american", "amerikansk", "u.s.", "us"}, countries: []string{"united states", "u.s.", "usa"}, iso2: []string{"US"}},
	{canonical: "British", aliases: []string{"british", "english", "scottish", "welsh", "northern irish", "britisk", "engelsk", "uk"}, countries: []string{"united kingdom", "england", "scotland", "wales", "london", "manchester", "liverpool", "birmingham"}, iso2: []string{"GB", "UK"}},
	{canonical: "Irish", aliases: []string{"irish", "irsk"}, countries: []string{"ireland", "dublin"}, iso2: []string{"IE"}},
	{canonical: "Canadian", aliases: []string{"canadian", "kanadisk"}, countries: []string{"canada", "toronto", "montreal", "vancouver"}, iso2: []string{"CA"}},
	{canonical: "Australian", aliases: []string{"australian", "australsk"}, countries: []string{"australia", "sydney", "melbourne"}, iso2: []string{"AU"}},
	{canonical: "New Zealander", aliases: []string{"new zealander", "new zealand"}, countries: []string{"new zealand", "auckland"}, iso2: []string{"NZ"}},
	{canonical: "German", aliases: []string{"german", "tysk"}, countries: []string{"germany", "berlin", "munich", "hamburg"}, iso2: []string{"DE"}},
	{canonical: "French", aliases: []string{"french", "fransk"}, countries: []string{"france", "paris"}, iso2: []string{"FR"}},
	{canonical: "Dutch", aliases: []string{"dutch", "nederlandsk"}, countries: []string{"netherlands", "holland", "amsterdam"}, iso2: []string{"NL"}},
	{canonical: "Belgian", aliases: []string{"belgian", "belgisk"}, countries: []string{"belgium", "brussels"}, iso2: []string{"BE"}},
	{canonical: "Swiss", aliases: []string{"swiss", "sveitsisk"}, countries: []string{"switzerland", "zurich"}, iso2: []string{"CH"}},
	{canonical: "Austrian", aliases: []string{"austrian", "østerriksk"}, countries: []string{"austria", "vienna"}, iso2: []string{"AT"}},
	{canonical: "Italian", aliases: []string{"italian", "italiensk"}, countries: []string{"italy", "rome", "milan"}, iso2: []string{"IT"}},
	{canonical: "Spanish", aliases: []string{"spanish", "spansk"}, countries: []string{"spain", "madrid", "barcelona"}, iso2: []string{"ES"}},
	{canonical: "Portuguese", aliases: []string{"portuguese", "portugisisk"}, countries: []string{"portugal", "lisbon"}, iso2: []string{"PT"}},
	{canonical: "Polish", aliases: []string{"polish", "polsk"}, countries: []string{"poland", "warsaw"}, iso2: []string{"PL"}},
	{canonical: "Czech", aliases: []string{"czech", "tsjekkisk"}, countries: []string{"czech republic", "czechia", "prague"}, iso2: []string{"CZ"}},
	{canonical: "Slovak", aliases: []string{"slovak"}, countries: []string{"slovakia"}, iso2: []string{"SK"}},
	{canonical: "Hungarian", aliases: []string{"hungarian", "ungarsk"}, countries: []string{"hungary", "budapest"}, iso2: []string{"HU"}},
	{canonical: "Romanian", aliases: []string{"romanian", "rumensk"}, countries: []string{"romania"}, iso2: []string{"RO"}},
	{canonical: "Greek", aliases: []string{"greek", "gresk"}, countries: []string{"greece", "athens"}, iso2: []string{"GR"}},
	{canonical: "Turkish", aliases: []string{"turkish", "tyrkisk"}, countries: []string{"turkey", "istanbul"}, iso2: []string{"TR"}},
	{canonical: "Russian", aliases: []string{"russian", "russisk"}, countries: []string{"russia", "moscow"}, iso2: []string{"RU"}},
	{canonical: "Ukrainian", aliases: []string{"ukrainian", "ukrainsk"}, countries: []string{"ukraine", "kyiv"}, iso2: []string{"UA"}},
	{canonical: "Estonian", aliases: []string{"estonian"}, countries: []string{"estonia"}, iso2: []string{"EE"}},
	{canonical: "Latvian", aliases: []string{"latvian"}, countries: []string{"latvia"}, iso2: []string{"LV"}},
	{canonical: "Lithuanian", aliases: []string{"lithuanian"}, countries: []string{"lithuania"}, iso2: []string{"LT"}},
	{canonical: "Croatian", aliases: []string{"croatian"}, countries: []string{"croatia"}, iso2: []string{"HR"}},
	{canonical: "Serbian", aliases: []string{"serbian"}, countries: []string{"serbia"}, iso2: []string{"RS"}},
	{canonical: "Brazilian", aliases: []string{"brazilian", "brasiliansk"}, countries: []string{"brazil", "rio de janeiro", "são paulo"}, iso2: []string{"BR"}},
	{canonical: "Argentinian", aliases: []string{"argentinian", "argentine"}, countries: []string{"argentina", "buenos aires"}, iso2: []string{"AR"}},
	{canonical: "Mexican", aliases: []string{"mexican", "meksikansk"}, countries: []string{"mexico"}, iso2: []string{"MX"}},
	{canonical: "Colombian", aliases: []string{"colombian"}, countries: []string{"colombia"}, iso2: []string{"CO"}},
	{canonical: "Chilean", aliases: []string{"chilean"}, countries: []string{"chile"}, iso2: []string{"CL"}},
	{canonical: "Cuban", aliases: []string{"cuban"}, countries: []string{"cuba"}, iso2: []string{"CU"}},
	{canonical: "Puerto Rican", aliases: []string{"puerto rican"}, countries: []string{"puerto rico"}, iso2: []string{"PR"}},
	{canonical: "Jamaican", aliases: []string{"jamaican"}, countries: []string{"jamaica"}, iso2: []string{"JM"}},
	{canonical: "Japanese", aliases: []string{"japanese", "japansk"}, countries: []string{"japan", "tokyo"}, iso2: []string{"JP"}},
	{canonical: "South Korean", aliases: []string{"south korean", "korean", "koreansk"}, countries: []string{"south korea", "seoul"}, iso2: []string{"KR"}},
	{canonical: "Chinese", aliases: []string{"chinese", "kinesisk"}, countries: []string{"china", "beijing", "shanghai"}, iso2: []string{"CN"}},
	{canonical: "Taiwanese", aliases: []string{"taiwanese"}, countries: []string{"taiwan"}, iso2: []string{"TW"}},
	{canonical: "Indian", aliases: []string{"indian", "indisk"}, countries: []string{"india", "mumbai"}, iso2: []string{"IN"}},
	{canonical: "Indonesian", aliases: []string{"indonesian"}, countries: []string{"indonesia"}, iso2: []string{"ID"}},
	{canonical: "Filipino", aliases: []string{"filipino"}, countries: []string{"philippines"}, iso2: []string{"PH"}},
	{canonical: "Israeli", aliases: []string{"israeli"}, countries: []string{"israel"}, iso2: []string{"IL"}},
	{canonical: "Nigerian", aliases: []string{"nigerian"}, countries: []string{"nigeria"}, iso2: []string{"NG"}},
	{canonical: "South African", aliases: []string{"south african"}, countries: []string{"south africa"}, iso2: []string{"ZA"}},
	{canonical: "Moroccan", aliases: []string{"moroccan"}, countries: []string{"morocco"}, iso2: []string{"MA"}},
	{canonical: "Egyptian", aliases: []string{"egyptian"}, countries: []string{"egypt"}, iso2: []string{"EG"}},
	{canonical: "Senegalese", aliases: []string{"senegalese"}, countries: []string{"senegal"}, iso2: []string{"SN"}},
	{canonical: "Malian", aliases: []string{"malian"}, countries: []string{"mali"}, iso2: []string{"ML"}},
	{canonical: "Faroese", aliases: []string{"faroese"}, countries: []string{"faroe islands"}, iso2: []string{"FO"}},
	{canonical: "Latin American", aliases: []string{"latin american", "latin", "latam"}, countries: []string{"latin america"}, iso2: nil},
	{canonical: "European", aliases: []string{"european", "europe"}, countries: []string{"europe"}, iso2: nil},
}

var (
	aliasToCanonical   map[string]string
	iso2ToCanonical    map[string]string
	demonymPatterns    []struct {
		re        *regexp.Regexp
		canonical string
	}
	countryPatterns []struct {
		re        *regexp.Regexp
		canonical string
	}
	hyphenDualRe = regexp.MustCompile(`\b([A-Za-z]+)-([A-Za-z]+)\b`)
)

func init() {
	aliasToCanonical = make(map[string]string, len(nationalityCatalog)*3)
	iso2ToCanonical = make(map[string]string, len(nationalityCatalog))
	for _, entry := range nationalityCatalog {
		aliasToCanonical[strings.ToLower(entry.canonical)] = entry.canonical
		for _, a := range entry.aliases {
			aliasToCanonical[strings.ToLower(a)] = entry.canonical
		}
		for _, c := range entry.countries {
			aliasToCanonical[strings.ToLower(c)] = entry.canonical
		}
		for _, code := range entry.iso2 {
			iso2ToCanonical[strings.ToUpper(code)] = entry.canonical
		}
		// Skip meta-regions ("International", "Nordic", "European") for artist origin summary scanning
		if entry.canonical == "International" || entry.canonical == "Nordic" || entry.canonical == "European" || entry.canonical == "Latin American" {
			continue
		}
		for _, a := range entry.aliases {
			// Only use multi-char English demonyms for summary regex matching
			if len(a) < 4 || a == "norsk" || a == "norske" || a == "norge" || a == "svensk" || a == "svenska" || a == "sverige" || a == "dansk" || a == "danske" || a == "danmark" || a == "finsk" || a == "islandsk" || a == "tysk" || a == "fransk" || a == "spansk" || a == "polsk" || a == "gresk" || a == "irsk" || a == "u.s." {
				continue
			}
			re := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(a) + `\b`)
			demonymPatterns = append(demonymPatterns, struct {
				re        *regexp.Regexp
				canonical string
			}{re: re, canonical: entry.canonical})
		}
		for _, c := range entry.countries {
			if len(c) < 4 {
				continue
			}
			re := regexp.MustCompile(`(?i)\b(?:from|in|of)\s+(?:[A-Za-z\s]+,\s*)?` + regexp.QuoteMeta(c) + `\b`)
			countryPatterns = append(countryPatterns, struct {
				re        *regexp.Regexp
				canonical string
			}{re: re, canonical: entry.canonical})
		}
	}
}

// CountryCodeToNationality maps an ISO-3166-1 alpha-2 country code (e.g. "NO", "SE", "US") to canonical nationality.
func CountryCodeToNationality(code string) string {
	return iso2ToCanonical[strings.ToUpper(strings.TrimSpace(code))]
}

// NormalizeNationality normalizes user or tag input into a clean canonical label (e.g. "norway" -> "Norwegian").
func NormalizeNationality(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if canon, ok := aliasToCanonical[strings.ToLower(trimmed)]; ok {
		return canon
	}
	// Preserve clean title-cased custom value
	words := strings.Fields(trimmed)
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
		}
	}
	return strings.Join(words, " ")
}

// NormalizeAudienceList splits comma/semicolon values, normalizes each entry, and deduplicates while keeping order.
func NormalizeAudienceList(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '/' }) {
			norm := NormalizeNationality(part)
			if norm == "" {
				continue
			}
			k := strings.ToLower(norm)
			if !seen[k] {
				seen[k] = true
				out = append(out, norm)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ExtractNationalityFromSummary extracts an artist's primary nationality from the opening sentences of a Wikipedia bio.
func ExtractNationalityFromSummary(summary string) string {
	s := strings.TrimSpace(summary)
	if s == "" {
		return ""
	}
	// Inspect opening ~320 chars (lead sentence + second sentence)
	lead := s
	if len(lead) > 340 {
		lead = lead[:340]
	}

	// First check hyphenated dual nationalities like "British-Norwegian" -> "Norwegian", "Cuban-American" -> "American"
	// In English, the second demonym in a hyphenated compound expresses the primary national identity.
	for _, m := range hyphenDualRe.FindAllStringSubmatch(lead, -1) {
		if len(m) == 3 {
			first, ok1 := aliasToCanonical[strings.ToLower(m[1])]
			second, ok2 := aliasToCanonical[strings.ToLower(m[2])]
			if ok1 && ok2 && first != "International" && second != "International" {
				return second
			}
		}
	}

	// Find earliest demonym match in the lead text
	bestPos := len(lead) + 1
	bestCanon := ""
	for _, p := range demonymPatterns {
		if loc := p.re.FindStringIndex(lead); loc != nil && loc[0] < bestPos {
			bestPos = loc[0]
			bestCanon = p.canonical
		}
	}
	if bestCanon != "" {
		return bestCanon
	}

	// Fallback: "formed in Oslo, Norway" / "from Sweden"
	bestPos = len(lead) + 1
	for _, p := range countryPatterns {
		if loc := p.re.FindStringIndex(lead); loc != nil && loc[0] < bestPos {
			bestPos = loc[0]
			bestCanon = p.canonical
		}
	}
	return bestCanon
}

var internationalSummaryHints = []string{
	"internationally",
	"international success",
	"international acclaim",
	"international fame",
	"international recognition",
	"worldwide",
	"global phenomenon",
	"global success",
	"billboard hot 100",
	"uk singles chart",
	"best-selling music artists",
	"grammy award",
	"eurovision song contest",
}

// InferAudience estimates which nationalities/audience listen to an artist using nationality,
// Deezer global fan count, and Wikipedia summary cues.
// Default: domestic audience matching the artist's nationality, switching to ["International"]
// for global breakout acts (e.g. Alan Walker, Kygo, a-ha, ABBA, Coldplay).
func InferAudience(artistNationality string, artistFans *int, summary string) []string {
	nat := NormalizeNationality(artistNationality)
	fans := 0
	if artistFans != nil {
		fans = *artistFans
	}
	lower := strings.ToLower(summary)
	hasGlobalHint := false
	for _, hint := range internationalSummaryHints {
		if strings.Contains(lower, hint) {
			hasGlobalHint = true
			break
		}
	}

	if nat == "" {
		if fans >= 250_000 || hasGlobalHint {
			return []string{"International"}
		}
		return nil
	}
	if nat == "International" {
		return []string{"International"}
	}

	// Thresholds calibrated to Deezer's global fan counts:
	// - Anglophone global markets (US/UK/CA/AU): 180k+ fans or global hint -> International
	// - Large domestic non-English Deezer markets (FR/BR/DE/ES/IT/MX/JP/KR): 1.2M+ fans or global hint -> International
	// - Smaller/Nordic/other nations (NO/SE/DK/IS/FI/NL/etc.): 250k+ fans (Alan Walker ~7M, Kygo ~5M, a-ha ~2M, Aurora ~1.5M)
	//   while domestic stars (Vamp ~20k, DumDum Boys ~30k, Postgirobygget ~40k, Karpe ~120k) stay domestic!
	switch nat {
	case "American", "British", "Canadian", "Australian":
		if fans >= 180_000 || hasGlobalHint {
			return []string{"International"}
		}
	case "French", "Brazilian", "German", "Spanish", "Italian", "Mexican", "Japanese", "South Korean":
		if fans >= 1_200_000 || hasGlobalHint {
			return []string{"International"}
		}
	default:
		if fans >= 250_000 || (hasGlobalHint && fans >= 100_000) || (hasGlobalHint && fans == 0) {
			return []string{"International"}
		}
	}

	return []string{nat}
}

// InferNationalityAndAudience infers both artist nationality and listener audience from bio + fan count.
func InferNationalityAndAudience(summary string, artistFans *int) (nationality string, audience []string) {
	nationality = ExtractNationalityFromSummary(summary)
	audience = InferAudience(nationality, artistFans, summary)
	return nationality, audience
}

// PrimaryArtistKey extracts the lowercase primary artist key from a raw artist credit string.
func PrimaryArtistKey(raw string) string {
	return strings.ToLower(primaryArtistName(raw))
}

// ResolveEffectiveNationalityAudience cascades explicit overrides & auto-inferred values:
// Track stats override -> Track file tags -> Album editorial -> Artist editorial -> Wikipedia summary inference -> default audience = [artistNationality].
func ResolveEffectiveNationalityAudience(
	trackOverrideNat *string,
	trackOverrideAud []string,
	trackTagNat *string,
	trackTagAud []string,
	albNat *string,
	albAud []string,
	albArtistSummary *string,
	albArtistFans *int,
	artNat *string,
	artAud []string,
	artSummary *string,
	artFans *int,
) (nationality string, audience []string) {
	if trackOverrideNat != nil && strings.TrimSpace(*trackOverrideNat) != "" {
		nationality = NormalizeNationality(*trackOverrideNat)
	} else if trackTagNat != nil && strings.TrimSpace(*trackTagNat) != "" {
		nationality = NormalizeNationality(*trackTagNat)
	} else if albNat != nil && strings.TrimSpace(*albNat) != "" {
		nationality = NormalizeNationality(*albNat)
	} else if artNat != nil && strings.TrimSpace(*artNat) != "" {
		nationality = NormalizeNationality(*artNat)
	}

	if len(trackOverrideAud) > 0 {
		audience = NormalizeAudienceList(trackOverrideAud)
	} else if len(trackTagAud) > 0 {
		audience = NormalizeAudienceList(trackTagAud)
	} else if len(albAud) > 0 {
		audience = NormalizeAudienceList(albAud)
	} else if len(artAud) > 0 {
		audience = NormalizeAudienceList(artAud)
	}

	// On-the-fly fallback inference from cached Wikipedia summary & Deezer fans if not yet stored
	if nationality == "" || len(audience) == 0 {
		summary := ""
		if artSummary != nil && strings.TrimSpace(*artSummary) != "" {
			summary = *artSummary
		} else if albArtistSummary != nil && strings.TrimSpace(*albArtistSummary) != "" {
			summary = *albArtistSummary
		}
		fans := artFans
		if fans == nil {
			fans = albArtistFans
		}
		if nationality == "" && summary != "" {
			nationality = ExtractNationalityFromSummary(summary)
		}
		if len(audience) == 0 {
			audience = InferAudience(nationality, fans, summary)
		}
	}

	// Default rule: if audience is still empty but artist nationality is known, audience defaults to [nationality]
	if len(audience) == 0 && nationality != "" {
		audience = []string{nationality}
	}
	return nationality, audience
}
