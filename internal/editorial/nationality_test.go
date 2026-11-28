package editorial

import (
	"reflect"
	"testing"
)

func strPtr(s string) *string { return &s }
func intPtr(v int) *int       { return &v }

func TestExtractNationalityFromSummary(t *testing.T) {
	cases := []struct {
		name    string
		summary string
		want    string
	}{
		{
			name:    "Alan Walker British-Norwegian prefers Norwegian",
			summary: "Alan Olav Walker (born 24 August 1997) is a British-Norwegian DJ and record producer.",
			want:    "Norwegian",
		},
		{
			name:    "Vamp Norwegian folk rock band",
			summary: "Vamp is a Norwegian folk rock band from Haugesund formed in 1991.",
			want:    "Norwegian",
		},
		{
			name:    "ABBA Swedish pop group",
			summary: "ABBA is a Swedish pop group formed in Stockholm in 1972.",
			want:    "Swedish",
		},
		{
			name:    "Bruce Springsteen American singer",
			summary: "Bruce Frederick Joseph Springsteen is an American rock singer, songwriter, and guitarist.",
			want:    "American",
		},
		{
			name:    "Daft Punk French electronic duo",
			summary: "Daft Punk were a French electronic music duo formed in 1993 in Paris.",
			want:    "French",
		},
		{
			name:    "Sigur Ros Icelandic post-rock band",
			summary: "Sigur Rós is an Icelandic post-rock band from Reykjavík.",
			want:    "Icelandic",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractNationalityFromSummary(tc.summary)
			if got != tc.want {
				t.Fatalf("ExtractNationalityFromSummary(%q) = %q, want %q", tc.summary, got, tc.want)
			}
		})
	}
}

func TestInferAudienceAlanWalkerVsVamp(t *testing.T) {
	// Alan Walker: Norwegian origin, 7.5M fans -> International audience
	nat, aud := InferNationalityAndAudience(
		"Alan Olav Walker is a British-Norwegian DJ and record producer who achieved international fame.",
		intPtr(7_500_000),
	)
	if nat != "Norwegian" {
		t.Fatalf("expected Alan Walker origin Norwegian, got %q", nat)
	}
	if !reflect.DeepEqual(aud, []string{"International"}) {
		t.Fatalf("expected Alan Walker audience [International], got %v", aud)
	}

	// Vamp: Norwegian origin, 20k fans -> Norwegian audience
	nat2, aud2 := InferNationalityAndAudience(
		"Vamp is a Norwegian folk rock band from Haugesund.",
		intPtr(20_000),
	)
	if nat2 != "Norwegian" {
		t.Fatalf("expected Vamp origin Norwegian, got %q", nat2)
	}
	if !reflect.DeepEqual(aud2, []string{"Norwegian"}) {
		t.Fatalf("expected Vamp audience [Norwegian], got %v", aud2)
	}

	// Karpe: Norwegian hip hop duo, 120k fans -> still primarily Norwegian audience
	nat3, aud3 := InferNationalityAndAudience(
		"Karpe is a Norwegian hip hop duo from Oslo.",
		intPtr(120_000),
	)
	if nat3 != "Norwegian" || !reflect.DeepEqual(aud3, []string{"Norwegian"}) {
		t.Fatalf("expected Karpe origin Norwegian / audience [Norwegian], got %q / %v", nat3, aud3)
	}

	// Kygo: Norwegian DJ with 5M fans -> International audience
	nat4, aud4 := InferNationalityAndAudience(
		"Kyrre Gørvell-Dahll, known professionally as Kygo, is a Norwegian DJ and music producer.",
		intPtr(5_000_000),
	)
	if nat4 != "Norwegian" || !reflect.DeepEqual(aud4, []string{"International"}) {
		t.Fatalf("expected Kygo origin Norwegian / audience [International], got %q / %v", nat4, aud4)
	}
}

func TestResolveEffectiveNationalityAudienceCascade(t *testing.T) {
	// Artist editorial only -> inherited by album and track
	nat, aud := ResolveEffectiveNationalityAudience(
		nil, nil,
		nil, nil,
		nil, nil, nil, nil,
		strPtr("Norwegian"), []string{"International"}, nil, nil,
	)
	if nat != "Norwegian" || !reflect.DeepEqual(aud, []string{"International"}) {
		t.Fatalf("artist inherit failed: nat=%q aud=%v", nat, aud)
	}

	// Album overrides audience to Norwegian while keeping artist nationality
	nat, aud = ResolveEffectiveNationalityAudience(
		nil, nil,
		nil, nil,
		nil, []string{"Norwegian"}, nil, nil,
		strPtr("Norwegian"), []string{"International"}, nil, nil,
	)
	if nat != "Norwegian" || !reflect.DeepEqual(aud, []string{"Norwegian"}) {
		t.Fatalf("album override failed: nat=%q aud=%v", nat, aud)
	}

	// Track stats override beats both album and artist
	nat, aud = ResolveEffectiveNationalityAudience(
		strPtr("Swedish"), []string{"Nordic", "International"},
		nil, nil,
		strPtr("Norwegian"), []string{"Norwegian"}, nil, nil,
		strPtr("Norwegian"), []string{"International"}, nil, nil,
	)
	if nat != "Swedish" || !reflect.DeepEqual(aud, []string{"Nordic", "International"}) {
		t.Fatalf("track override failed: nat=%q aud=%v", nat, aud)
	}
}
