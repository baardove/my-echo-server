package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/baardove/my-echo-server/internal/config"
)

func TestExplicitLogoutStaysLoggedOutOnLAN(t *testing.T) {
	cfg := &config.Config{
		ServerName:            "Test Echo",
		PairingPIN:            "123456",
		APIPort:               48721,
		PartyHTTPPort:         53333,
		PartyHTTPSPort:        53334,
		AuthRequireLoginOnLAN: false,
	}
	h := NewHandler(cfg, nil, nil, nil)

	// 1. Fresh LAN request without cookies grants auto-Admin WebUI
	reqFresh := httptest.NewRequest(http.MethodGet, "/", nil)
	reqFresh.RemoteAddr = "192.168.0.50:54321"
	recFresh := httptest.NewRecorder()
	h.ServeHTTP(recFresh, reqFresh)
	if recFresh.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recFresh.Code)
	}
	if strings.Contains(recFresh.Body.String(), "<title>Sign In") {
		t.Fatalf("expected fresh LAN request to enter WebUI directly without login screen")
	}

	// 2. After clicking Sign Out (echo_logged_out=1 cookie, no echo_session cookie),
	// navigating to "/" on LAN must stay on the Sign In screen and NEVER leak PairingPIN!
	reqOut := httptest.NewRequest(http.MethodGet, "/", nil)
	reqOut.RemoteAddr = "192.168.0.50:54321"
	reqOut.AddCookie(&http.Cookie{Name: LoggedOutCookieName, Value: "1"})
	recOut := httptest.NewRecorder()
	h.ServeHTTP(recOut, reqOut)
	bodyOut := recOut.Body.String()
	if !strings.Contains(bodyOut, "<title>Sign In") {
		t.Fatalf("expected explicitly logged-out LAN browser visiting / to stay on Sign In screen")
	}
	if strings.Contains(bodyOut, cfg.PairingPIN) {
		t.Fatalf("logged-out login page must NEVER contain PairingPIN")
	}

	// 3. After signing back in (valid session cookie present), "/" serves the WebUI again
	reqIn := httptest.NewRequest(http.MethodGet, "/", nil)
	reqIn.RemoteAddr = "192.168.0.50:54321"
	reqIn.AddCookie(&http.Cookie{
		Name:  SessionCookieName,
		Value: SignSessionCookie(AdminClaims(true, false), cfg.PairingPIN),
	})
	recIn := httptest.NewRecorder()
	h.ServeHTTP(recIn, reqIn)
	if strings.Contains(recIn.Body.String(), "<title>Sign In") {
		t.Fatalf("expected authenticated session cookie to enter WebUI")
	}
}

func TestWebUIEditorialSummaryUsesSafeLinkRenderer(t *testing.T) {
	html := string(webUIHTML)
	if !strings.Contains(html, "function renderEditorialHTML(raw)") {
		t.Fatalf("expected webui.html to define renderEditorialHTML")
	}
	for _, want := range []string{
		"renderEditorialHTML(ed.summary)",
		"renderEditorialHTML(data.editorial.albumSummary)",
		"renderEditorialHTML(albEd.albumSummary)",
		"renderEditorialHTML(artEd.summary)",
		"renderEditorialHTML(summary)",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("expected webui.html to render editorial summary via %q", want)
		}
	}
	for _, forbidden := range []string{
		"${esc(ed.summary)}",
		"${esc(data.editorial.albumSummary)}",
		"${esc(albEd.albumSummary)}",
		"${esc(artEd.summary)}",
	} {
		if strings.Contains(html, forbidden) {
			t.Fatalf("webui.html should not raw-escape editorial summary with %q", forbidden)
		}
	}
}

func TestWebUIPartySearchAndAutoExtendWiring(t *testing.T) {
	html := string(webUIHTML)
	for _, want := range []string{
		"/api/party/tracks?q=",
		"AbortController",
		"partySearchSeq",
		"partySearchPanel",
		"partyQueueList",
		"optAutoExtend",
		"autoExtendNow",
		"autoExtendEnabled",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("expected webui.html to contain %q", want)
		}
	}
	if strings.Contains(html, "/api/v2/web/tracks?q=${encodeURIComponent(q)}&limit=8") {
		t.Fatalf("party quick search should not call slow /api/v2/web/tracks endpoint")
	}
}

func TestWebUICrossfadeRespectsWebPlaybackToggle(t *testing.T) {
	html := string(webUIHTML)
	for _, want := range []string{
		`function getConfiguredCrossfadeSeconds(mode = playbackMode)`,
		`if (!xfEnabled) return 0;`,
		`transitionDeckToTrack(tr, !!opts.crossfade && xfEnabled, "normal");`,
		`if (!xfEnabled || normalCrossfading || playbackMode !== "normal" || !playQueue.length) return;`,
		`playAtIndex(insertIdx, { crossfade: xfEnabled && isAudioPlaying });`,
		`playAtIndex(i, { crossfade: xfEnabled });`,
		`playAtIndex(nextIdx, { crossfade: xfEnabled });`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("expected webui.html to contain %q", want)
		}
	}
	for _, forbidden := range []string{
		`playAtIndex(insertIdx, { crossfade: isAudioPlaying });`,
		`playAtIndex(i, { crossfade: true });`,
		`playAtIndex(nextIdx, { crossfade: true });`,
	} {
		if strings.Contains(html, forbidden) {
			t.Fatalf("webui.html should not unconditionally crossfade via %q", forbidden)
		}
	}
}

func TestWebUICrossfadeDurationRespectedAcrossTransitions(t *testing.T) {
	html := string(webUIHTML)
	for _, want := range []string{
		`playAtIndex(playIndex + 1, { crossfade: xfEnabled })`,
		`playAtIndex(playIndex - 1, { crossfade: xfEnabled })`,
		`onclick="playAtIndex(${i}, { crossfade: xfEnabled })"`,
		`onclick="playAtIndex(${idx}, { crossfade: xfEnabled })"`,
		`playAtIndex(startIndex, { crossfade: xfEnabled && wasPlaying })`,
		`!normalCrossfading && !djTransitionLock && !activeDeck._rampTimer`,
		`curve === "equal-power-in"`,
		`const effFadeSec = Math.min(xfDurationSec, Math.max(1, dur * 0.4));`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("expected webui.html to contain %q", want)
		}
	}
}

func TestWebUIPlayStateClearedOnStopAndPreservedAcrossTabs(t *testing.T) {
	html := string(webUIHTML)
	for _, want := range []string{
		`function isDeckActivelyPlaying(deck)`,
		`function isPlaybackActive()`,
		`function markPlaybackStopped(opts = {})`,
		`let hasStartedPlayback = false;`,
		`userPaused: !!userPaused`,
		`const shouldAutoResume = !saved.userPaused && !!saved.wasPlaying;`,
		`deck.dataset.priming === "1"`,
		`if (userPaused || !hasStartedPlayback || pendingRestoreResume || djTransitionLock) return;`,
		`updateTransportStreamLock();` + "\n  syncPlayingRows();",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("expected webui.html to contain %q", want)
		}
	}
	for _, forbidden := range []string{
		`window.addEventListener("pointerdown", autoUnlock`,
		`window.addEventListener("keydown", autoUnlock`,
	} {
		if strings.Contains(html, forbidden) {
			t.Fatalf("webui.html should not hijack arbitrary input to auto-resume via %q", forbidden)
		}
	}
}
