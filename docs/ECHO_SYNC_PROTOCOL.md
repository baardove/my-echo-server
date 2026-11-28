# Echo–Radio Sync Protocol (`ERSP v1`)

**Version:** `1.0`  
**Participants:**
- **Server (Catalog Authority):** `my-echo-server` / `Echo/Server` (Go + SQLite NAS music indexer & streamer)
- **Client (Broadcast Station):** `RadioGC` (FastAPI + SQLAlchemy + PostgreSQL + Liquidsoap + Next.js Admin)

ERSP v1 synchronizes the music catalog, DSP audio analysis, ratings, play statistics, artist nationality & listener audience classifications, tags, and editorial/knowledge metadata between **My Echo Server** and **RadioGC** with deterministic conflict resolution.

---

## 1. Authentication & Transport

- **Header:** `X-Echo-Token: <6-digit Echo Server PIN>` (or authenticated Echo Server session cookie).
- **Compression:**
  - Response compression: clients send `Accept-Encoding: gzip`; Echo Server responds with gzip-compressed JSON or `.ndjson.gz` shards.
  - Request compression: clients may send `Content-Encoding: gzip` on `POST /api/v2/sync/radio` and `POST /api/v2/sync/analysis` (recommended for large bidirectional payloads over Cloudflare Tunnel).
- **Range & HEAD Support:** `GET /api/v1/catalog/track/{trackKey}` and `GET /api/v1/artwork/{artworkHash}?size=thumb|orig` support `HEAD` and HTTP `Range` (`206 Partial Content`, `Accept-Ranges: bytes`, `Content-Range`, `Content-Length`).
- **PostgreSQL UTF-8 Hygiene:** All ID3v2.4 / Vorbis / APE / WAV / ffprobe strings are stripped of NUL bytes (`\x00`), and multi-value or long semicolon-separated genre strings are split into a concise primary `genre` (<= 50 chars) plus deduplicated `tags[]`.
- **Browser Safety:** RadioGC never exposes the Echo Server PIN to web clients. Cover art and Admin audio previews are served through RadioGC's backend proxies:
  - `GET /api/echo-sync/artwork/{artwork_hash}?size=thumb|orig`
  - `GET /api/echo-sync/stream/{track_key}` (authenticated host/agent, HTTP `Range` passthrough)

---

## 2. Unified Track & Metadata Schema

| Concept | My Echo Server (`db.*`) | RadioGC (`SongModel` / `music_*`) | Conversion / Normalization |
| :--- | :--- | :--- | :--- |
| **Canonical ID** | `TrackRecord.trackKey`, `legacyId`, `libraryId`, `relativePath` | `echo_track_key`, `echo_legacy_id`, `echo_library_id`, `echo_relative_path` | Primary match key is `trackKey`; fallback `legacyId`, then normalized `(artist, title, album)`. |
| **Core Tags** | `title`, `artist`, `albumArtist`, `album`, `trackNumber`, `discNumber`, `year`, `genre`, `tags` | `title`, `artist`, `album_artist`, `album`, `track_number`, `disc_number`, `year`, `genre`, `tags` | Primary `genre` <= 50 chars; sub-genres & tags deduplicated case-insensitively; zero `\x00` bytes. |
| **File & Quality** | `duration` (float s), `format`, `bitDepth`, `bitrate`, `sampleRate`, `fileSize`, `artworkHash`, `lyricsRelativePath` | `duration` (int s), `audio_format`, `bit_depth`, `bitrate`, `sample_rate`, `file_size`, `artwork_hash`, `lyrics_path`, `cover_url` | `duration = round(float)`. `cover_url = /api/echo-sync/artwork/{artworkHash}`. |
| **DSP & Loudness** | `TrackAnalysis`: `bpm`, `vocalStartSec`, `vocalEndSec`, `introSilenceSec`, `outroSilenceSec`, `energy`, `loudnessDB`, `peakLinear`, `peakDB`, `normGainDB`, `audioFeatures` | `bpm`, `intro_silence`, `outro_silence`, `energy`, `loudness_db`, `peak_db`, `volume_adjustment`, `audio_features` | `peakDB = 20 * log10(peakLinear)`, `introSilenceSec <-> vocalStartSec`, `outroSilenceSec <-> max(0, duration - vocalEndSec)`. |
| **Origin & Audience** | `artistNationality`, `audience`, `nationalityUpdatedAt` (on `TrackRecord`, `SharedTrackStats`, `AlbumEditorial`, `ArtistEditorial`) | `artist_nationality`, `audience`, `nationality_updated_at` | Normalized with shared nationality catalog (`editorial/nationality.go` ↔ `services/nationality_service.py`). |
| **Plays & Ratings** | `SharedTrackStats`: `userPlayCount`, `lastPlayedAt`, `userRating` (1–5), `ratingUpdatedAt`, `onlinePopularity`, `onlinePlayCount`, `onlineListeners`, `onlineSource` | `play_count`, `last_played`, `user_rating`, `rating_updated_at`, `online_popularity`, `online_play_count`, `online_listeners`, `online_source` | Monotonic max for play counts & last played; LWW by `ratingUpdatedAt` for ratings. |
| **Editorial / Knowledge** | `ArtistEditorial` (`summary`, `fans`, `albumCount`, `imageURL`, `origin`, `formedYear`, `verifiedFacts`, `artistNationality`, `audience`) & `AlbumEditorial` (`releaseDate`, `label`, `genres`, `albumSummary`, `artistSummary`, `artistImageURL`, `artistNationality`, `audience`) | `MusicArtistModel` (`bio_short`, `bio_full`, `image_url`, `origin`, `formed_year`, `verified_facts`) & `MusicAlbumModel` (`release_date`, `release_year`, `label`, `verified_facts`) | Non-destructive merge; never overwrites existing manually verified facts. |

---

## 3. Sync Sequence

### Step 1: Protocol Handshake
`GET /api/v2/sync/protocol`

Returns server identity, `protocol: "ERSP"`, `protocolVersion: "1.0"`, `publicBaseURL`, `tunnelActive`, `syncEndpoint`, capabilities, library list with current revisions, and metadata counts.

### Step 2: Catalog Pull (Delta or Shards)
1. `GET /api/v2/index/manifest?libraryId=<id>` — inspect `revision`, `minDeltaRevision`, and `shards[]`.
2. If client has a saved `lastRevision > 0` and not forcing a full resync:
   - `GET /api/v2/index/delta?libraryId=<id>&since=<lastRevision>`
   - Applies `upserted[]` and `removedTrackKeys[]`.
3. If `lastRevision == 0`, `force_full == true`, or delta returns `requiresShardSync: true`:
   - Downloads each compressed NDJSON shard via `GET /api/v2/index/shards/{libraryId}/{shardId}?raw=1`.

### Step 3: Bidirectional Metadata, Analysis & Editorial Exchange
`POST /api/v2/sync/radio` (supports `Content-Encoding: gzip` and `Accept-Encoding: gzip`)

Request body:
```json
{
  "clientId": "radiogc",
  "protocolVersion": "1.0",
  "pushedAt": "2026-11-28T19:30:00Z",
  "sinceUnix": 0,
  "includePlaylists": false,
  "trackStats": [],
  "trackAnalysis": [],
  "albumEditorial": [],
  "artistEditorial": []
}
```
When `sinceUnix > 0`, the server returns only `trackStats`, `trackAnalysis`, `albumRatings`, `albumEditorial`, and `artistEditorial` modified at or after `sinceUnix`.

Standalone bulk analysis endpoint is also available:
- `GET /api/v2/sync/analysis?since=<unix_ts>`
- `POST /api/v2/sync/analysis` (supports `Content-Encoding: gzip`)

### Optional Scan Webhook (`ECHO_SYNC_WEBHOOK_URL`)
When configured (via `ECHO_SYNC_WEBHOOK_URL` or Admin UI → Remote Access), Echo Server sends an asynchronous `POST` (`X-Echo-Event: index.updated`) whenever a NAS scan bumps a library revision so external clients can trigger an immediate delta sync.

---

## 4. Conflict Resolution Rules

| Field Group | Rule |
| :--- | :--- |
| `userPlayCount` / `play_count` | **Monotonic Max:** `max(echo, radio)` |
| `lastPlayedAt` / `last_played` | **Monotonic Max:** latest timestamp wins |
| `userRating` / `user_rating` | **LWW** by `ratingUpdatedAt` (fallback `updatedAt`) |
| `artistNationality` & `audience` | **LWW** by `nationalityUpdatedAt`; explicit user edits beat auto-inferred editorial values |
| `tags` | **LWW** by `tagsUpdatedAt`; if untimestamped/tied, union deduplicated case-insensitively |
| `TrackAnalysis` | Newer `analyzedAt` wins on conflicting non-zero values; zero values never overwrite non-zero values; `audioFeatures` maps are key-merged |
| `ArtistEditorial` / `AlbumEditorial` | Newer `fetchedAt` wins for general fields while preserving non-empty fields (`origin`, `formedYear`, `verifiedFacts`, `label`, `summary`) and honoring newer `nationalityUpdatedAt` |

---

## 5. Audio Resolution Modes

Synced tracks store `file_path = "echo://<trackKey>"` (or a direct local mount path if configured and readable).

1. **Stream & Cache Mode (`echoAudioMode: "stream"`):** RadioGC's playout agent resolves `echo://<trackKey>` to `GET {echoServerUrl}/api/v1/catalog/track/{trackKey}` (appending `?transcode=1` for 320 kbps MP3 when `echoTranscodeMp3` is enabled) with `X-Echo-Token`, caching audio locally in `audio_cache/` for Liquidsoap.
2. **Shared Local / NAS Mount Mode (`echoAudioMode: "local_mount"`):** Resolves `{echoLocalMountPath}/{echo_relative_path}` directly on disk with path-traversal protection; falls back seamlessly to authenticated HTTP streaming if a file isn't mounted locally.
