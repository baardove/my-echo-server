package config

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// UserAccount represents a managed My Echo user with per-feature permissions.
// Non-admin users automatically share the server's global Gemini API key for AI Radio DJ.
type UserAccount struct {
	ID              string `json:"id"`
	Username        string `json:"username"`
	DisplayName     string `json:"displayName"`
	Role            string `json:"role"` // "admin" | "user"
	PassSalt        string `json:"passSalt"`
	PassHash        string `json:"passHash"`
	AllowLibrary    bool   `json:"allowLibrary"`
	AllowDJ         bool   `json:"allowDJ"`
	AllowParty      bool   `json:"allowParty"`
	CanEditProfiles bool   `json:"canEditProfiles"`
	CreatedAt       string `json:"createdAt"`
}

// NewSalt generates a random 16-byte hex salt for user password hashing.
func NewSalt() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// HashPassword computes a salted multi-round SHA-256 digest.
func HashPassword(salt, password string) string {
	sum := sha256.Sum256([]byte("my-echo-user-v1:" + salt + ":" + password))
	for i := 0; i < 12000; i++ {
		sum = sha256.Sum256(append([]byte(salt), sum[:]...))
	}
	return hex.EncodeToString(sum[:])
}

// VerifyPassword checks candidate against salt+hash in constant time.
func VerifyPassword(salt, hash, candidate string) bool {
	if salt == "" || hash == "" {
		return false
	}
	got := HashPassword(salt, candidate)
	return subtle.ConstantTimeCompare([]byte(got), []byte(hash)) == 1
}

// LibraryConfig describes one mounted music volume inside the container.
type LibraryConfig struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Path            string `json:"path"`
	LegacyMacPrefix string `json:"legacyMacPrefix,omitempty"`
	ShardCount      int    `json:"shardCount"`
}

// DJProfile defines a reusable AI Radio DJ station profile (music filters + optional host vibe).
type DJProfile struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Description      string   `json:"description,omitempty"`
	Keywords         []string `json:"keywords,omitempty"`
	ExcludeKeywords  []string `json:"excludeKeywords,omitempty"`
	Genres           []string `json:"genres,omitempty"`
	ExcludeGenres    []string `json:"excludeGenres,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	Eras             []string `json:"eras,omitempty"`
	Nationalities    []string `json:"nationalities,omitempty"`
	Audiences        []string `json:"audiences,omitempty"`
	Formats          []string `json:"formats,omitempty"`
	MinBPM           float64  `json:"minBPM,omitempty"`
	MaxBPM           float64  `json:"maxBPM,omitempty"`
	MinDuration      float64  `json:"minDuration,omitempty"`
	MaxDuration      float64  `json:"maxDuration,omitempty"`
	MinRating        int      `json:"minRating,omitempty"`
	AvoidMaxRating   int      `json:"avoidMaxRating,omitempty"`
	ExactRating      int      `json:"exactRating,omitempty"`
	UnratedOnly      bool     `json:"unratedOnly,omitempty"`
	MinYear          int      `json:"minYear,omitempty"`
	MaxYear          int      `json:"maxYear,omitempty"`
	PreferBPMFlow        bool     `json:"preferBPMFlow"`
	IntroOutroEveryTrack *bool    `json:"introOutroEveryTrack,omitempty"`
	StationName          string   `json:"stationName,omitempty"`
	Persona              string   `json:"persona,omitempty"`
	VoiceName            string   `json:"voiceName,omitempty"`
	Language             string   `json:"language,omitempty"`
	TalkFrequency        *float64 `json:"talkFrequency,omitempty"`
	CrossfadeSeconds     *float64 `json:"crossfadeSeconds,omitempty"`
	CustomPrompt         string   `json:"customPrompt,omitempty"`
}

// WantsIntroOutroEveryTrack returns true unless the profile explicitly disables it,
// ensuring every track gets either an intro or an outro (never stranded between two crossfades).
func (p *DJProfile) WantsIntroOutroEveryTrack() bool {
	if p == nil || p.IntroOutroEveryTrack == nil {
		return true
	}
	return *p.IntroOutroEveryTrack
}

// DJConfig holds AI Radio DJ (LLM + TTS + broadcast crossfade/ducking + profiles) settings.
type DJConfig struct {
	Provider         string      `json:"provider"`
	GeminiAPIKey     string      `json:"geminiAPIKey,omitempty"`
	LLMModel         string      `json:"llmModel"`
	TTSModel         string      `json:"ttsModel"`
	VoiceName        string      `json:"voiceName"`
	Persona          string      `json:"persona"`
	Language         string      `json:"language"`
	RadioStationName string      `json:"radioStationName"`
	TalkFrequency    float64     `json:"talkFrequency"`
	CrossfadeSeconds float64     `json:"crossfadeSeconds"`
	DuckVolume       float64     `json:"duckVolume"`
	AutoRefill       bool        `json:"autoRefill"`
	MinQueueAhead    int         `json:"minQueueAhead"`
	MaxScriptWords   int         `json:"maxScriptWords"`
	CustomPrompt     string      `json:"customPrompt,omitempty"`
	ActiveProfileID  string      `json:"activeProfileId,omitempty"`
	Profiles         []DJProfile `json:"profiles,omitempty"`
}

func DefaultDJProfiles() []DJProfile {
	return []DJProfile{
		{
			ID:            "all-discovery",
			Name:          "All-Library Discovery",
			Description:   "Endless mix across your entire library with smooth BPM flow",
			ExcludeGenres: []string{"Christmas"},
			PreferBPMFlow: true,
			StationName:   "Echo FM",
			Persona:       "late-night-fm",
		},
		{
			ID:            "late-night-chill",
			Name:          "Late Night Chill",
			Description:   "Mellow, atmospheric & slower grooves (65–114 BPM)",
			Genres:        []string{"Ambient", "Downtempo", "Jazz", "Folk", "Soul", "Acoustic", "Soft Rock", "New Age"},
			ExcludeGenres: []string{"Metal", "Hardcore", "Christmas"},
			MinBPM:        65,
			MaxBPM:        114,
			PreferBPMFlow: true,
			StationName:   "Echo Midnight",
			Persona:       "nordic-chill",
		},
		{
			ID:            "prime-favorites",
			Name:          "Top Rated Favorites (4–5★)",
			Description:   "Your starred 4 & 5-star library favorites",
			ExcludeGenres: []string{"Christmas"},
			MinRating:     4,
			PreferBPMFlow: true,
			StationName:   "Echo Gold",
			Persona:       "upbeat-radio",
		},
		{
			ID:            "high-energy-drive",
			Name:          "High Energy Drive",
			Description:   "Upbeat, dance & energetic tracks (116–168 BPM)",
			Genres:        []string{"Electronic", "Dance", "Pop", "Rock", "Synth", "Disco", "House", "Electro"},
			ExcludeGenres: []string{"Christmas", "Classical"},
			MinBPM:        116,
			MaxBPM:        168,
			PreferBPMFlow: true,
			StationName:   "Echo Pulse",
			Persona:       "party-hype",
		},
		{
			ID:            "80s-90s-throwback",
			Name:          "80s & 90s Throwback",
			Description:   "Classic tracks from the 1980s & 1990s with deep liner-note stories",
			ExcludeGenres: []string{"Christmas"},
			Eras:          []string{"1980s", "1990s"},
			PreferBPMFlow: true,
			StationName:   "Echo Retro FM",
			Persona:       "vinyl-nerd",
		},
	}
}

func DefaultDJConfig() DJConfig {
	return DJConfig{
		Provider:         "gemini",
		LLMModel:         "gemini-3.8-flash",
		TTSModel:         "gemini-3.8-flash-tts",
		VoiceName:        "Kore",
		Persona:          "late-night-fm",
		Language:         "English",
		RadioStationName: "Echo FM",
		TalkFrequency:    0.65,
		CrossfadeSeconds: 5.0,
		DuckVolume:       0.35,
		AutoRefill:       true,
		MinQueueAhead:    3,
		MaxScriptWords:   38,
		ActiveProfileID:  "all-discovery",
		Profiles:         DefaultDJProfiles(),
	}
}

// RemoteAccessMode controls how a remote URL surface is exposed through the single Cloudflare domain.
const (
	RemoteAccessOff    = "off"
	RemoteAccessLogin  = "login"
	RemoteAccessToken  = "token"
	RemoteAccessPublic = "public"
)

// RemoteConfig holds remote access settings centered on Cloudflare Tunnel (one domain for all remote access)
// plus optional legacy UPnP-IGD/NAT-PMP router auto-port-forwarding.
type RemoteConfig struct {
	// Cloudflare Tunnel (zero open router ports, automatic trusted HTTPS, ONE domain for all remote access)
	CloudflareEnabled      bool   `json:"cloudflareEnabled"`
	CloudflareMode         string `json:"cloudflareMode"`                   // "token" (custom domain) | "quick" (single trycloudflare.com)
	CloudflareToken        string `json:"cloudflareToken,omitempty"`        // Cloudflare Zero Trust Tunnel Token
	CloudflarePublicDomain string `json:"cloudflarePublicDomain,omitempty"` // Single domain for all remote URLs, e.g. "echo.example.com"

	// Unified single-domain URL access modes ("off" | "login" | "token" | "public")
	PublicPartyAccess string `json:"publicPartyAccess"` // /party or /party/<token>
	PlayerURLAccess   string `json:"playerURLAccess"`   // /player or /player/<token>
	RadioDJURLAccess  string `json:"radioDJURLAccess"`  // /radio or /radio/<token> + /stream/dj/<token>.mp3
	AllowUserLogin    bool   `json:"allowUserLogin"`    // /login with username + password
	AllowPINLogin     bool   `json:"allowPINLogin"`     // Allow 6-digit Pairing PIN fallback on /login

	// Unguessable URL-only share tokens (rotatable anytime from Settings)
	PlayerShareToken  string `json:"playerShareToken,omitempty"`
	RadioDJShareToken string `json:"radioDJShareToken,omitempty"`
	PartyShareToken   string `json:"partyShareToken,omitempty"`

	// Persistent HMAC signing secret for URL-token sessions
	SessionSecret string `json:"sessionSecret,omitempty"`

	// Legacy fields kept for backwards compatibility
	CloudflareExposeDJ    bool   `json:"cloudflareExposeDJ"`
	CloudflareExposeParty bool   `json:"cloudflareExposeParty"`

	// UPnP-IGD / NAT-PMP Router Auto-Port-Forwarding (off by default, secondary to Cloudflare)
	UPnPEnabled         bool   `json:"upnpEnabled"`
	UPnPExposeParty     bool   `json:"upnpExposeParty"`
	UPnPExposeDJ        bool   `json:"upnpExposeDJ"`
	UPnPExternalParty   int    `json:"upnpExternalParty"` // 0 = same as PartyHTTPPort
	UPnPExternalDJ      int    `json:"upnpExternalDJ"`    // 0 = same as APIPort
	UPnPGatewayOverride string `json:"upnpGatewayOverride,omitempty"`
	RequirePINOnRemote  bool   `json:"requirePINOnRemote"` // Always true by default for WAN security
}

// DLNAConfig holds DLNA / UPnP MediaServer advertisement & LAN speaker/AVR casting settings.
type DLNAConfig struct {
	Enabled      bool   `json:"enabled"`
	FriendlyName string `json:"friendlyName,omitempty"`
}

func DefaultRemoteConfig() RemoteConfig {
	return RemoteConfig{
		CloudflareMode:        "token",
		PublicPartyAccess:     RemoteAccessPublic,
		PlayerURLAccess:       RemoteAccessToken,
		RadioDJURLAccess:      RemoteAccessToken,
		AllowUserLogin:        true,
		AllowPINLogin:         true,
		CloudflareExposeDJ:    true,
		CloudflareExposeParty: true,
		UPnPExposeParty:       true,
		UPnPExposeDJ:          false,
		RequirePINOnRemote:    true,
	}
}

// NormalizedPublicBaseURL returns "https://<domain>" (with no trailing slash) if a custom public domain is configured.
func (r *RemoteConfig) NormalizedPublicBaseURL() string {
	raw := strings.TrimSpace(r.CloudflarePublicDomain)
	if raw == "" {
		return ""
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "https://" + raw
	}
	return strings.TrimRight(raw, "/")
}

// NormalizeRemoteConfig ensures all single-domain remote access fields, access modes, and secret tokens are valid.
func NormalizeRemoteConfig(r *RemoteConfig) {
	if r == nil {
		return
	}
	r.CloudflareMode = strings.ToLower(strings.TrimSpace(r.CloudflareMode))
	if r.CloudflareMode != "quick" && r.CloudflareMode != "token" {
		if strings.TrimSpace(r.CloudflareToken) != "" || strings.TrimSpace(r.CloudflarePublicDomain) != "" {
			r.CloudflareMode = "token"
		} else {
			r.CloudflareMode = "quick"
		}
	}
	r.CloudflarePublicDomain = strings.TrimRight(strings.TrimSpace(r.CloudflarePublicDomain), "/")
	r.PublicPartyAccess = normalizeAccessMode(r.PublicPartyAccess, RemoteAccessPublic)
	r.PlayerURLAccess = normalizeAccessMode(r.PlayerURLAccess, RemoteAccessToken)
	r.RadioDJURLAccess = normalizeAccessMode(r.RadioDJURLAccess, RemoteAccessToken)
	if !r.AllowUserLogin && !r.AllowPINLogin {
		r.AllowUserLogin = true
		r.AllowPINLogin = true
	}
	if strings.TrimSpace(r.SessionSecret) == "" {
		r.SessionSecret = GenerateSecretHex(32)
	}
	if strings.TrimSpace(r.PlayerShareToken) == "" {
		r.PlayerShareToken = GenerateURLToken(18)
	}
	if strings.TrimSpace(r.RadioDJShareToken) == "" {
		r.RadioDJShareToken = GenerateURLToken(18)
	}
	if strings.TrimSpace(r.PartyShareToken) == "" {
		r.PartyShareToken = GenerateURLToken(18)
	}
}

func normalizeAccessMode(v, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case RemoteAccessOff, RemoteAccessLogin, RemoteAccessToken, RemoteAccessPublic:
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return fallback
	}
}

// GenerateURLToken returns a URL-safe random token (no padding, clean path segment).
func GenerateURLToken(numBytes int) string {
	if numBytes < 12 {
		numBytes = 18
	}
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("echo%d", time.Now().UnixNano())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// GenerateSecretHex returns a cryptographically random hex string.
func GenerateSecretHex(numBytes int) string {
	if numBytes < 16 {
		numBytes = 32
	}
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func DefaultDLNAConfig() DLNAConfig {
	return DLNAConfig{
		Enabled: true,
	}
}

// Config holds persisted + environment-overridden server configuration.
type Config struct {
	ConfigDir               string          `json:"-"`
	ServerName              string          `json:"serverName"`
	PairingPIN              string          `json:"pairingPIN"`
	APIPort                 int             `json:"apiPort"`
	PartyHTTPPort           int             `json:"partyHTTPPort"`
	PartyHTTPSPort          int             `json:"partyHTTPSPort"`
	AdvertiseHost           string          `json:"advertiseHost,omitempty"`
	ScanInterval            time.Duration   `json:"-"`
	ScanIntervalS           string          `json:"scanInterval"`
	ShardCount              int             `json:"shardCount"`
	MaxDeltaRevs            int             `json:"maxDeltaRevs"`
	EnableMDNS              bool            `json:"enableMDNS"`
	AutoFetchEditorial      bool            `json:"autoFetchEditorial"`
	MirrorToShare           bool            `json:"mirrorToShare"`
	LidarrURL               string          `json:"lidarrURL,omitempty"`
	LidarrAPIKey            string          `json:"lidarrAPIKey,omitempty"`
	LidarrPollEnabled       bool            `json:"lidarrPollEnabled"`
	SyncWebhookURL           string          `json:"syncWebhookURL,omitempty"`
	SyncForceTranscode       *bool           `json:"syncForceTranscode,omitempty"`
	SyncTranscodeBitrateKbps int             `json:"syncTranscodeBitrateKbps,omitempty"`
	AdvancedAnalysisEnabled  bool            `json:"advancedAnalysisEnabled"`
	MetadataBackfillModel   string          `json:"metadataBackfillModel,omitempty"`
	AutoMetadataBackfill    bool            `json:"autoMetadataBackfill,omitempty"`
	NormEnabled             *bool           `json:"normEnabled,omitempty"`
	NormTargetDB            float64         `json:"normTargetDB,omitempty"`
	AuthRequireLoginOnLAN   bool            `json:"authRequireLoginOnLAN,omitempty"`
	Users                   []UserAccount   `json:"users,omitempty"`
	DJ                      DJConfig        `json:"dj"`
	Remote                  RemoteConfig    `json:"remote"`
	DLNA                    DLNAConfig      `json:"dlna"`
	Libraries               []LibraryConfig `json:"libraries"`
}

// EffectiveNormTargetDB returns the configured target loudness in dBFS (default -14.0)
// and whether on-the-fly loudness normalization is enabled (true by default).
func (c *Config) EffectiveNormTargetDB() (float64, bool) {
	if c == nil {
		return -14.0, true
	}
	if c.NormEnabled != nil && !*c.NormEnabled {
		return 0, false
	}
	t := c.NormTargetDB
	if t == 0 || t < -24.0 || t > -6.0 {
		t = -14.0
	}
	return t, true
}

// EffectiveSyncTranscode returns whether synced radio tracks must be transcoded to MP3
// (true by default) and the target MP3 bitrate in kbps (default 192, clamped 64..320).
func (c *Config) EffectiveSyncTranscode() (bool, int) {
	enabled := true
	bitrate := 192
	if c == nil {
		return enabled, bitrate
	}
	if c.SyncForceTranscode != nil {
		enabled = *c.SyncForceTranscode
	}
	if c.SyncTranscodeBitrateKbps >= 64 && c.SyncTranscodeBitrateKbps <= 320 {
		bitrate = c.SyncTranscodeBitrateKbps
	}
	return enabled, bitrate
}

func (c *Config) FindUserByUsername(username string) *UserAccount {
	want := strings.ToLower(strings.TrimSpace(username))
	if want == "" {
		return nil
	}
	for i := range c.Users {
		if strings.ToLower(strings.TrimSpace(c.Users[i].Username)) == want {
			return &c.Users[i]
		}
	}
	return nil
}

func (c *Config) FindUserByID(id string) *UserAccount {
	for i := range c.Users {
		if c.Users[i].ID == id {
			return &c.Users[i]
		}
	}
	return nil
}

func (c *Config) AuthenticateUser(username, password string) (*UserAccount, bool) {
	u := c.FindUserByUsername(username)
	if u == nil {
		return nil, false
	}
	if !VerifyPassword(u.PassSalt, u.PassHash, password) {
		return nil, false
	}
	return u, true
}

func Load() (*Config, error) {
	cfgDir := envOr("ECHO_CONFIG_DIR", "/config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		return nil, fmt.Errorf("create config dir %s: %w", cfgDir, err)
	}

	cfg := &Config{
		ConfigDir:          cfgDir,
		ServerName:         "My Echo Server",
		APIPort:            48721,
		PartyHTTPPort:      53333,
		PartyHTTPSPort:     53334,
		ScanIntervalS:      "30m",
		ShardCount:         16,
		MaxDeltaRevs:       100,
		EnableMDNS:         true,
		AutoFetchEditorial: true,
		MirrorToShare:      true,
		LidarrPollEnabled:  true,
		NormTargetDB:       -14.0,
		DJ:                 DefaultDJConfig(),
		Remote:             DefaultRemoteConfig(),
		DLNA:               DefaultDLNAConfig(),
	}

	cfgFile := filepath.Join(cfgDir, "config.json")
	if data, err := os.ReadFile(cfgFile); err == nil {
		_ = json.Unmarshal(data, cfg)
	}

	// Environment overrides
	if v := strings.TrimSpace(os.Getenv("ECHO_SERVER_NAME")); v != "" {
		cfg.ServerName = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_PIN")); v != "" {
		cfg.PairingPIN = v
	}
	if v := envInt("ECHO_API_PORT", 0); v > 0 {
		cfg.APIPort = v
	}
	if v := envInt("ECHO_PARTY_PORT", 0); v > 0 {
		cfg.PartyHTTPPort = v
	}
	if v := envInt("ECHO_PARTY_HTTPS_PORT", 0); v > 0 {
		cfg.PartyHTTPSPort = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_ADVERTISE_HOST")); v != "" {
		cfg.AdvertiseHost = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_SCAN_INTERVAL")); v != "" {
		cfg.ScanIntervalS = v
	}
	if v := envInt("ECHO_SHARD_COUNT", 0); v >= 1 && v <= 256 {
		cfg.ShardCount = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_ENABLE_MDNS")); v != "" {
		cfg.EnableMDNS = v != "0" && strings.ToLower(v) != "false"
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_LIDARR_URL")); v != "" {
		cfg.LidarrURL = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_LIDARR_API_KEY")); v != "" {
		cfg.LidarrAPIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_SYNC_WEBHOOK_URL")); v != "" {
		cfg.SyncWebhookURL = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_SYNC_FORCE_TRANSCODE")); v != "" {
		b := v != "0" && strings.ToLower(v) != "false"
		cfg.SyncForceTranscode = &b
	}
	if v := envInt("ECHO_SYNC_TRANSCODE_BITRATE", 0); v >= 64 && v <= 320 {
		cfg.SyncTranscodeBitrateKbps = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_GEMINI_API_KEY")); v != "" {
		cfg.DJ.GeminiAPIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_DJ_LLM_MODEL")); v != "" {
		cfg.DJ.LLMModel = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_DJ_TTS_MODEL")); v != "" {
		cfg.DJ.TTSModel = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_DJ_VOICE")); v != "" {
		cfg.DJ.VoiceName = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_PUBLIC_DOMAIN")); v != "" {
		cfg.Remote.CloudflarePublicDomain = v
	}
	if v := strings.TrimSpace(os.Getenv("ECHO_CF_TUNNEL_TOKEN")); v != "" {
		cfg.Remote.CloudflareToken = v
		cfg.Remote.CloudflareMode = "token"
		if strings.TrimSpace(os.Getenv("ECHO_CF_ENABLED")) != "0" && strings.ToLower(strings.TrimSpace(os.Getenv("ECHO_CF_ENABLED"))) != "false" {
			cfg.Remote.CloudflareEnabled = true
		}
	}
	NormalizeDJConfig(&cfg.DJ)
	NormalizeRemoteConfig(&cfg.Remote)

	// Parse libraries from ECHO_LIBRARIES (format: "id:Name:/path[|/Volumes/...],...") or default /music
	if rawLibs := strings.TrimSpace(os.Getenv("ECHO_LIBRARIES")); rawLibs != "" {
		cfg.Libraries = parseLibrariesEnv(rawLibs, cfg.ShardCount)
	} else if len(cfg.Libraries) == 0 {
		musicDir := envOr("ECHO_MUSIC_DIR", "/music")
		legacyPrefix := strings.TrimSpace(os.Getenv("ECHO_LEGACY_PATH_PREFIX"))
		cfg.Libraries = []LibraryConfig{
			{
				ID:              "music",
				Name:            envOr("ECHO_LIBRARY_NAME", "MUSIC"),
				Path:            musicDir,
				LegacyMacPrefix: legacyPrefix,
				ShardCount:      cfg.ShardCount,
			},
		}
	}

	for i := range cfg.Libraries {
		if cfg.Libraries[i].ShardCount <= 0 {
			cfg.Libraries[i].ShardCount = cfg.ShardCount
		}
		if cfg.Libraries[i].ID == "" {
			cfg.Libraries[i].ID = fmt.Sprintf("lib-%d", i+1)
		}
		if cfg.Libraries[i].Name == "" {
			cfg.Libraries[i].Name = filepath.Base(cfg.Libraries[i].Path)
		}
	}

	if strings.TrimSpace(cfg.PairingPIN) == "" {
		cfg.PairingPIN = generateSixDigitPIN()
	}

	if strings.ToLower(cfg.ScanIntervalS) == "manual" || cfg.ScanIntervalS == "0" {
		cfg.ScanInterval = 0
	} else if d, err := time.ParseDuration(cfg.ScanIntervalS); err == nil && d >= time.Minute {
		cfg.ScanInterval = d
	} else {
		cfg.ScanInterval = 30 * time.Minute
	}

	if cfg.MaxDeltaRevs < 10 {
		cfg.MaxDeltaRevs = 100
	}

	_ = cfg.Save()
	return cfg, nil
}

func (c *Config) Save() error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(c.ConfigDir, "config.json.tmp")
	final := filepath.Join(c.ConfigDir, "config.json")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, final)
}

func (c *Config) EffectiveAdvertiseHost() string {
	if c.AdvertiseHost != "" {
		return c.AdvertiseHost
	}
	return DetectLANIP()
}

func (c *Config) DBPath() string {
	return filepath.Join(c.ConfigDir, "echo-server.sqlite")
}

func (c *Config) ArtworkDir() string {
	return filepath.Join(c.ConfigDir, "artwork")
}

func (c *Config) ShardsDir() string {
	return filepath.Join(c.ConfigDir, "shards")
}

func (c *Config) TLSDir() string {
	return filepath.Join(c.ConfigDir, "tls")
}

func (c *Config) IntrosDir() string {
	return filepath.Join(c.ConfigDir, "party-intros")
}

func (c *Config) DJCacheDir() string {
	return filepath.Join(c.ConfigDir, "dj-audio")
}

func NormalizeDJConfig(dj *DJConfig) {
	def := DefaultDJConfig()
	if strings.TrimSpace(dj.Provider) == "" {
		dj.Provider = def.Provider
	}
	if strings.TrimSpace(dj.LLMModel) == "" {
		dj.LLMModel = def.LLMModel
	}
	if strings.TrimSpace(dj.TTSModel) == "" {
		dj.TTSModel = def.TTSModel
	}
	if strings.TrimSpace(dj.VoiceName) == "" {
		dj.VoiceName = def.VoiceName
	}
	if strings.TrimSpace(dj.Persona) == "" {
		dj.Persona = def.Persona
	}
	if strings.TrimSpace(dj.Language) == "" {
		dj.Language = def.Language
	}
	if strings.TrimSpace(dj.RadioStationName) == "" {
		dj.RadioStationName = def.RadioStationName
	}
	if dj.TalkFrequency < 0 || dj.TalkFrequency > 1 {
		dj.TalkFrequency = def.TalkFrequency
	}
	if dj.CrossfadeSeconds < 0 || dj.CrossfadeSeconds > 15 {
		dj.CrossfadeSeconds = def.CrossfadeSeconds
	}
	if dj.DuckVolume < 0.1 || dj.DuckVolume > 0.85 {
		dj.DuckVolume = def.DuckVolume
	}
	if dj.MinQueueAhead < 1 {
		dj.MinQueueAhead = def.MinQueueAhead
	}
	if dj.MinQueueAhead > 12 {
		dj.MinQueueAhead = 12
	}
	if dj.MaxScriptWords < 15 || dj.MaxScriptWords > 120 {
		dj.MaxScriptWords = def.MaxScriptWords
	}
	if len(dj.Profiles) == 0 {
		dj.Profiles = DefaultDJProfiles()
		// Preserve AutoRefill default on migration from older config.json
		dj.AutoRefill = true
	}
	if strings.TrimSpace(dj.ActiveProfileID) == "" && len(dj.Profiles) > 0 {
		dj.ActiveProfileID = dj.Profiles[0].ID
	}
}

func (c *Config) LibraryByID(id string) (LibraryConfig, bool) {
	for _, lib := range c.Libraries {
		if lib.ID == id {
			return lib, true
		}
	}
	return LibraryConfig{}, false
}

func parseLibrariesEnv(raw string, defaultShards int) []LibraryConfig {
	var out []LibraryConfig
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		var legacyPrefix string
		if idx := strings.Index(entry, "|"); idx >= 0 {
			legacyPrefix = strings.TrimSpace(entry[idx+1:])
			entry = strings.TrimSpace(entry[:idx])
		}
		parts := strings.SplitN(entry, ":", 3)
		switch len(parts) {
		case 3:
			out = append(out, LibraryConfig{
				ID:              sanitizeSlug(parts[0]),
				Name:            strings.TrimSpace(parts[1]),
				Path:            strings.TrimSpace(parts[2]),
				LegacyMacPrefix: legacyPrefix,
				ShardCount:      defaultShards,
			})
		case 2:
			out = append(out, LibraryConfig{
				ID:              sanitizeSlug(parts[0]),
				Name:            strings.TrimSpace(parts[0]),
				Path:            strings.TrimSpace(parts[1]),
				LegacyMacPrefix: legacyPrefix,
				ShardCount:      defaultShards,
			})
		default:
			base := filepath.Base(entry)
			out = append(out, LibraryConfig{
				ID:              sanitizeSlug(base),
				Name:            base,
				Path:            entry,
				LegacyMacPrefix: legacyPrefix,
				ShardCount:      defaultShards,
			})
		}
	}
	return out
}

func sanitizeSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteRune('-')
		}
	}
	if b.Len() == 0 {
		return "music"
	}
	return b.String()
}

func generateSixDigitPIN() string {
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return "487210"
	}
	return fmt.Sprintf("%06d", n.Int64()+100000)
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

// DetectLANIP returns the best non-loopback IPv4 LAN address.
func DetectLANIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	var fallback string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() {
				continue
			}
			ip4 := ip.To4()
			if ip4 == nil {
				continue
			}
			s := ip4.String()
			if strings.HasPrefix(s, "169.254.") {
				continue
			}
			if strings.HasPrefix(s, "192.168.") || strings.HasPrefix(s, "10.") || strings.HasPrefix(s, "172.") {
				return s
			}
			if fallback == "" {
				fallback = s
			}
		}
	}
	if fallback != "" {
		return fallback
	}
	return "127.0.0.1"
}
