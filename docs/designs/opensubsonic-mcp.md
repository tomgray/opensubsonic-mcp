# OpenSubsonic MCP Server (`opensubsonic-mcp`)

*   **Author:** Falken
*   **Status:** Implemented
*   **Date:** 2026-12-17
*   **OpenSubsonic Spec Baseline:** [`opensubsonic/opensubsonic.github.io@c980eb64`](https://github.com/opensubsonic/opensubsonic.github.io/commit/c980eb6410982a6baecf1f2c22b2b4fc657e5e4f) (`2026-12-11`, `v=1.16.1`)

--------------------------------------------------------------------------------

## Overview

`opensubsonic-mcp` is a standalone `stdio` [Model Context Protocol (MCP)](https://modelcontextprotocol.io/specification) server written in Go and packaged with Nix Flakes.

It connects an AI agent harness (such as Claude Code, Antigravity, or Cursor) to any [OpenSubsonic](https://opensubsonic.github.io/docs/api-reference/)-compatible server (`v=1.16.1`, JSON, ID3 tag model — e.g., Navidrome, Gonic, LMS (Lightweight Music Server), or Ampache) to explore libraries, run compound queries, and manage playlists and playback state under harness permission controls.

## The Problem

1. **No server-side compound discovery:** OpenSubsonic exposes single-axis endpoints (`getStarred2`, `getAlbumList2`, `search3`). It cannot answer combined queries such as *"build a playlist of tracks I like that I have not listened to recently"* in one call, and dumping an entire library overflows LLM context windows.
2. **Bundled safe and destructive writes:** `createPlaylist` creates or overwrites depending on `playlistId`; `updatePlaylist` mixes appends, metadata edits, visibility flips, and 0-based `songIndexToRemove` deletions; `setRating` clears a rating when given `0`. Bundled endpoints prevent harnesses from allowing safe creates/appends while blocking overwrites or deletions.
3. **Inconsistent server edge cases:** Servers differ on omitted vs. `""` `played` timestamps, `AlbumID3` `played`/`userRating` support, `formPost` and `apiKeyAuthentication`, and multi-index `songIndexToRemove` splicing. Agents need consistent schemas and explicit errors instead of silent partial results.

## Goals

*   **Portable OpenSubsonic Integration:** Target standard OpenSubsonic endpoints without server-specific APIs, failing fast on missing capabilities and warning on missing listening-history timestamps.
*   **Token-Bounded Compound Discovery:** Answer compound track, album, and artist queries in one call with bounded sorting, payload caps, selectable fields, and normalized optional timestamps — failing fast instead of returning prefix-biased subsets.
*   **Action-Scoped Write Tools & Harness Permissions:** Expose distinct `snake_case` CRUD tools (plus `start_scan`) with explicit MCP `ToolAnnotations` and a `--read-only` mode enforced at discovery and invocation.
*   **Pre-Write Verified Playlist Mutations:** Prevent accidental playlist overwrites, unintended metadata clears, and stale or off-by-one index deletions before mutating upstream state.
*   **Secret & Framing Safety:** Keep credentials out of logs, errors, and CLI flags, and keep `stdout` strictly reserved for MCP JSON-RPC frames.
*   **Reproducible Packaging & Automated Verification:** Ship Nix Flakes and tag-driven GoReleaser releases backed by Go table-driven unit tests and stateful fake-server E2E tests.

## Non-Goals

*   Supporting non-OpenSubsonic native server APIs (Navidrome API v1, Navidrome internal `/api/*`) or legacy Subsonic-only servers lacking OpenSubsonic (such as Airsonic).
*   User administration (`createUser`, `updateUser`, `deleteUser`, `changePassword`), public media sharing (`createShare`, `updateShare`, `deleteShare`), raw audio/binary/cover-art streaming (`stream`, `download`, `getCoverArt`), podcasts, internet radio, jukebox control, chat, directory-based (non-ID3) browsing, and playlist track reordering.
*   Streamable HTTP / SSE transport, server-side multi-category RBAC/ACL flags, persistent SQLite or cross-turn metadata caching, multi-server profiles in a single process, and password CLI flags.
*   Returning partial, prefix-biased datasets when a full-library scan hits its page or timeout cap.

## Critical User Journeys (CUJs)

### CUJ 1: Compound Track Discovery and Playlist Creation

*   **Given:** `opensubsonic-mcp` is connected over `stdio` to an OpenSubsonic server with a rated, starred, and played library, and the harness permits `list_*`, `get_*`, and `create_playlist`.
*   **When:** The user asks for a playlist of tracks they like that they have not listened to in a while; the agent calls `list_tracks` with preference/recency filters, `sort_by`, and `fields`, then calls `create_playlist`.
*   **Then:** The server scans the narrowest route (falling back to a full scan with bounded sorting), returns slim tracks with normalized timestamps, and creates a new playlist without touching existing ones.

### CUJ 2: Album Discovery Without Listening History Blind Spots

*   **Given:** An OpenSubsonic library where some albums lack `played` timestamps or `userRating` values.
*   **When:** The user asks for an album they like that they have not played recently, and the agent calls `list_albums` (or follows up with `list_tracks` / `get_album`).
*   **Then:**
    *   The server picks the narrowest album route and applies consistent local filtering and sorting.
    *   When filtering or sorting on `played` and scanned played items omit `played`, it returns `warnings` directing `list_albums` callers to `list_tracks` or `get_album` (or noting `include_null_played` for `played_before`).
    *   If a full scan exceeds its page or timeout limit, it fails fast with filter-narrowing guidance.

### CUJ 3: Pre-Write Verified Playlist Track Removal

*   **Given:** An existing non-readonly playlist inspected via `get_playlist` (each track carrying an explicit 0-based `index`).
*   **When:** The agent calls `remove_playlist_tracks` with `{index, track_id}` pairs.
*   **Then:** The server fetches the live playlist, rejects read-only playlists, duplicate indices, or any `{index, track_id}` mismatch (reporting actual vs. expected), and removes validated indices in one request without shifting unremoved positions.

### CUJ 4: Harness Permission Enforcement and Offline-Safe Startup

*   **Given:** An operator sets harness glob rules (e.g., allowing `get_*`/`list_*` while blocking `delete_*`, `set_*`, or `start_scan`), starts with `--read-only`, or launches while the upstream server is offline.
*   **When:** The harness initializes `opensubsonic-mcp`, lists tools (`tools/list`), or invokes a tool (`tools/call`).
*   **Then:**
    *   Local config conflicts fail fast at startup, while `initialize` and `tools/list` make zero upstream calls so an offline server never stalls startup.
    *   `--read-only` hides all mutating tools (including `start_scan`) from `tools/list` and rejects calls to them.
    *   When `--read-only` is unset, `start_scan` is statically listed and the upstream server enforces admin permissions on invocation.

### CUJ 5: Managing the User's Play Queue

*   **Given:** The harness permits `get_play_queue`, `add_to_play_queue`, `remove_play_queue_tracks`, and `set_play_queue` (`destructiveHint: true` on `remove_play_queue_tracks` and `set_play_queue`).
*   **When:** The user asks to enqueue tracks or whole albums (replacing, appending, or playing next), trim finished tracks before the active track, remove specific verified queue entries, or clear the queue.
*   **Then:**
    *   `add_to_play_queue` expands `album_ids` via `getAlbum` before acquiring `playQueueMu`, inserts tracks at the end or immediately after the live `current_index`, and preserves live `current_index` and `position_ms` (or initializes `current_index = 0` when empty).
    *   `remove_play_queue_tracks` verifies `{index, track_id}` pairs (rejecting the active track) or trims `0..current_index-1` while keeping `position_ms` intact; removing all non-active tracks clears the queue.
    *   `set_play_queue` validates `track_ids` (clearing the queue on explicit `track_ids: []`) and `current_index`/`current_track_id` bounds or membership.
    *   All play-queue tools select indexed or legacy endpoints based on advertised server capability (§3), returning effective cursor metadata plus any `fallback_note`.

## Technical Plan (Architecture)

### 1. Component Layout & Data Flow

`opensubsonic-mcp` is a single static pure-Go (`Go 1.27`, `CGO_ENABLED=0`) binary split into one command package and three internal packages (plus a stateful test fake). Its direct external runtime dependencies are `github.com/modelcontextprotocol/go-sdk` (`v1.9.1`) and its schema package `github.com/google/jsonschema-go` (`v0.4.3`); everything else uses the Go standard library.

*   **`cmd/opensubsonic-mcp`:** [`main.go`](../../cmd/opensubsonic-mcp/main.go), [`main_test.go`](../../cmd/opensubsonic-mcp/main_test.go)
*   **`internal/config`:** [`config.go`](../../internal/config/config.go), [`config_test.go`](../../internal/config/config_test.go)
*   **`internal/subsonic`:** [`client.go`](../../internal/subsonic/client.go), [`endpoints.go`](../../internal/subsonic/endpoints.go), [`types.go`](../../internal/subsonic/types.go), [`timestamp.go`](../../internal/subsonic/timestamp.go), [`client_test.go`](../../internal/subsonic/client_test.go), [`timestamp_test.go`](../../internal/subsonic/timestamp_test.go), [`live_conformance_test.go`](../../internal/subsonic/live_conformance_test.go)
*   **`internal/mcpserver`:** [`server.go`](../../internal/mcpserver/server.go), [`domain.go`](../../internal/mcpserver/domain.go), [`projection.go`](../../internal/mcpserver/projection.go), [`schema.go`](../../internal/mcpserver/schema.go), [`query.go`](../../internal/mcpserver/query.go), [`topk.go`](../../internal/mcpserver/topk.go), [`tools_read.go`](../../internal/mcpserver/tools_read.go), [`tools_write.go`](../../internal/mcpserver/tools_write.go), [`server_test.go`](../../internal/mcpserver/server_test.go), [`projection_test.go`](../../internal/mcpserver/projection_test.go), [`query_test.go`](../../internal/mcpserver/query_test.go)
*   **`internal/testfake`:** [`server.go`](../../internal/testfake/server.go)

#### `cmd/opensubsonic-mcp`

*   **CLI flags (not exposed as env vars; see [`CONFIG.md`](../../CONFIG.md#cli-flags)):** Parses `--read-only` (default `false`), `--log-level` (`debug|info|warn|error`, default `info`), `--log-format` (`text|json`, default `text`), `--max-pages` (default `100`), `--scan-timeout` (default `25s`), `--max-response-bytes` (default `16777216` / `16 MiB`), `--version`, and `--help` via `flag.NewFlagSet`. Log level/format match case-insensitively.
*   **Version output:** `--version` prints `opensubsonic-mcp <version> (<commit>)`, defaulting to `dev` and `unknown` when `-X main.version` / `-X main.commit` ldflags are unset.
*   **Exit codes:** Exits `0` on `--version`, `--help`, and `stdin` EOF; `2` on flag parse errors, unknown flags, positional arguments, invalid log options, or `<= 0` limits; `1` on `config.Load` or runtime errors.
*   **`stdout` isolation:** Writes `--version` and `--help` to the real `os.Stdout` before redirecting `os.Stdout`, `log.SetOutput`, and `log/slog` to `os.Stderr`; reserves the captured `stdout` solely for MCP JSON-RPC frames.
*   **Lifecycle & warnings:** Logs warnings from `config.Load` via `slog.Warn`, binds the root `context.Context` to `SIGINT`/`SIGTERM` via `signal.NotifyContext`, and exits once `mcp.Server.Run` returns.

#### `internal/config`

*   **Env vars (see [`CONFIG.md`](../../CONFIG.md#environment-variables)):** Loads `OPENSUBSONIC_URL`, `OPENSUBSONIC_USERNAME`, `OPENSUBSONIC_PASSWORD`, `OPENSUBSONIC_PASSWORD_FILE`, `OPENSUBSONIC_API_KEY`, `OPENSUBSONIC_API_KEY_FILE`, and optional default `OPENSUBSONIC_MUSIC_FOLDER_ID` (scoping rules in §4.2). Trims whitespace only on URL and username, never on secrets, and defers all network calls until `tools/call`.
*   **Secret files (`*_FILE`):** Reads at most `65537` bytes (`io.LimitReader`) and rejects files `> 64 KiB`. Strips at most one trailing `\r?\n`, rejects empty or whitespace-only values, preserves intentional spaces, and never echoes secret values in errors.
*   **URL & auth validation:** Requires `http`/`https` with non-empty host, no userinfo, no query (`ForceQuery` or `RawQuery`), and no raw `#` fragment; preserves `RawPath` subpaths while stripping trailing `/`. Rejects conflicting/incomplete auth (`apiKey` + `password`/`username`, username without password or vice versa, neither mode set, or both `VAR` and `VAR_FILE` including empty `VAR=""`).
*   **HTTP warning:** Returns a warning string (logged via `slog.Warn`) for non-loopback `http://`. Loopback means `localhost` (case-insensitive, ignoring a trailing `.`) or an IP where `netip.ParseAddr(...).Unmap().IsLoopback()` is true (`127.0.0.0/8`, `::1`, `::ffff:127.0.0.1`).

#### `internal/subsonic`

Stdlib `net/http` client targeting OpenSubsonic JSON endpoints (`v=1.16.1`, `f=json`, `c=opensubsonic-mcp`) joined via `url.JoinPath`. Implements 23 read methods (`retrySafe: true`) and 10 write methods (`retrySafe: false`).

*   **Authentication:** Uses either salted MD5 (`u`, 8-byte / 16 lowercase hex char `crypto/rand` salt `s`, `t = md5(password + s)`) per [OpenSubsonic authentication](https://opensubsonic.github.io/docs/api-reference/#authentication), or mutually exclusive [`apiKeyAuthentication`](https://opensubsonic.github.io/docs/extensions/apikeyauthentication/) (`apiKey`, omitting `u`).
*   **Lazy capability probe:** Guards cached flags (`formPost`, `indexBasedQueue`, `apiKeyAuthentication`, `topSongsByArtistId`, `sonicSimilarity`; case-sensitive names, merging duplicate entries for version `1`) with `sync.Mutex`.
    *   On a cache miss, unlocks during I/O and sends unauthenticated `GET /rest/getOpenSubsonicExtensions?v=1.16.1&c=opensubsonic-mcp&f=json` (`min(30s, callerCtx)`, `15s`/attempt, max 2 retries). `ping` runs only in `get_server_info`; `GetOpenSubsonicExtensions` skips the probe guard.
    *   Cold-start callers may send one duplicate ~200-byte `GET` before caching completes; cancelling a caller aborts its probe immediately, and no credentials are sent before success:
        1. Transient transport / HTTP `429`/`502`/`503`/`504` retry (up to 2 times); other `5xx` fail without retry. Neither caches or downgrades.
        2. HTTP `401`/`403` (`ErrProxyAuth`), HTTP `404` / `200` non-JSON / missing `subsonic-response` (`ErrInvalidEndpoint`), and JSON `status: "failed"` (`*APIError`) fail fast without caching or sending credentials.
        3. HTTP `200` `status: "ok"` caches all five flags for the process lifetime (absent/empty `openSubsonicExtensions` caches all `false`). If `apiKey` auth is configured and `apiKeyAuthentication` is absent, returns `ErrAPIKeyUnsupported` before sending `apiKey`.
*   **Transport, redirects & limits:**
    *   **`POST` vs. `GET`:** When `formPost = true`, sends all authenticated calls as `POST` (`application/x-www-form-urlencoded`, never downgrading failed `POST`s to `GET`). Otherwise uses single-request `GET` when the encoded URL is `<= 2048` bytes, failing fast with `ErrURLTooLong` and batch-splitting guidance above that limit.
    *   **Redirects:** Sets `CheckRedirect` to return `http.ErrUseLastResponse`; rejects any `3xx` immediately after `Do`, closing `resp.Body` and returning `ErrRedirect` pointing to `OPENSUBSONIC_URL` without echoing `Location`.
    *   **Response size cap:** Rejects positive `Content-Length > --max-response-bytes` upfront and streams JSON through a counting reader capped at `maxBytes + 1` (default `16 MiB`), checking `limitExceeded` before `dec.Decode`'s error and returning non-retryable `ErrResponseTooLarge`.
    *   **Connection cap:** Clones `http.DefaultTransport` with `MaxConnsPerHost = 4`.
*   **Timeouts & retries:**

    | Call Type | Overall Deadline | Per-Attempt Deadline |
    | :--- | :--- | :--- |
    | Single-call tools (incl. `start_scan`, `get_scan_status`) | `min(30s, callerCtx)` | `min(15s, remaining)` |
    | Multi-page scan loops (`list_tracks`, `list_albums`, `list_artists`) | `min(--scan-timeout [25s], callerCtx)` | `min(15s, remaining)` |

    *   **Retry scope:** Max 2 retries (3 total attempts) only when `retrySafe: true` (all 23 read endpoints; the 10 write endpoints are never retried, and `POST` form bodies are rebuilt per attempt).
    *   **Triggers & backoff:** Retries transient transport errors, per-attempt timeouts while overall deadline remains, and HTTP `429`/`502`/`503`/`504` using `200ms`/`600ms` `±20%` jittered backoff. Honors `429 Retry-After` (delta-seconds or RFC 9110 HTTP-date; clamps `<= 0`/past to `0`, fails immediately if exceeding remaining deadline, falls back to default backoff if unparseable).
    *   **Non-retryable:** Subsonic errors, other non-2xx statuses (`400`/`401`/`403`/`404`/`405`/`500`/`501`), `ErrResponseTooLarge`, and JSON decode errors.

#### `internal/mcpserver`

Registers tools via [`github.com/modelcontextprotocol/go-sdk/mcp`](https://pkg.go.dev/github.com/modelcontextprotocol/go-sdk/mcp) (`mcp.AddTool[In, any]`, omitting `OutputSchema` so dynamically projected JSON passes in `TextContent`) over `mcp.IOTransport` (`Reader: os.Stdin`, `Writer:` captured `os.Stdout`). Propagates MCP `notifications/cancelled` to handler `context.Context`. Houses domain mapping, `fields` projection, query planning, `TopKHeap[T]`, `Reservoir[T]`, playlist verification with `playlistMu`, play-queue mutations with `playQueueMu`, and `--read-only` gating.

#### `internal/testfake`

*   **Stateful fake server:** Wraps a stdlib `httptest.Server` (`New(opts Options) *Server`) holding in-memory library (`Folders`, `Genres`, `Artists`, `Albums`, `Songs`), `Playlists`, `PlayQueue`, `ScanStatus`, and scrobble state. Verifies salted-MD5 and `apiKey` auth, and records requests via `Requests() []RecordedRequest` (method, path, query, headers, form body).
*   **Quirk & fault toggles (`Options`):** Simulates extensions (`formPost`, `indexBasedQueue`, `apiKeyAuthentication`), quirks (Gonic `""` timestamps, omitted `played`, clamped or zero-progress pages, `readonly` playlists, empty-queue Error `70` vs. omitted payload, missing legacy `current`), and faults (probe errors, HTTP `429 Retry-After`/`502`/`504`/`3xx` redirects, oversized bodies, echoed-secret errors, Subsonic Errors `10`/`43`/`50`/`70`).

```text
+----------------------+    JSON-RPC (stdio)     +-----------------------------------+
|    Agent Harness     | <=====================> |          internal/mcpserver       |
| (Claude/Antigravity) | stdout = JSON-RPC only  |  - tools/list (static, local)     |
+----------------------+ stderr = slog telemetry |  - tools/call (--read-only guard) |
                                                 |  - Query Planner + TopKHeap[T]    |
                                                 |  - Playlist {index, track_id}     |
                                                 +-----------------+-----------------+
                                                                   |
                                                  context.Context (deadlines + cancel)
                                                                   |
                                                                   v
                                                 +-----------------------------------+
                                                 |         internal/subsonic         |
                                                 |  - Salted MD5 OR apiKey auth      |
                                                 |  - Process-lifetime cap. cache    |
                                                 |  - formPost + retrySafe retries   |
                                                 |  - All-error secret redaction     |
                                                 +-----------------+-----------------+
                                                                   |
                                                    HTTPS / HTTP (MaxConnsPerHost=4)
                                                                   v
                                                 +-----------------------------------+
                                                 |     OpenSubsonic Music Server     |
                                                 | (Navidrome, Gonic, LMS, Ampache)  |
                                                 +-----------------------------------+
```

### 2. Canonical Domain Model & Timestamp Normalization

All tool names, inputs, `fields` enums, and outputs use one `snake_case` ID3 vocabulary, translating OpenSubsonic wire fields at the boundary:

*   **Entity nouns:** `track` (never `song` or `entry`), `album`, `artist`, `genre`, `playlist`, `play_queue`, `star`, `rating`.
*   **Disambiguated wire fields:** `track_number` (`track`), `disc_number` (`discNumber`), `track_count` (`songCount`), `Track` (`child`/`song`/`entry`), `tracks` (`song`/`entry`), `starred` (bool) + `starred_at`, `rating` (`1..5`, `userRating`), `duration_seconds` (`duration`), `position_ms` (`position`), `genres` (merged from `genres[].name` + legacy `genre`, deduplicated case-insensitively preserving first-seen casing), `roles` (`artistID3.roles`).
*   **Absent values & timestamps (`OptionalTime`):**
    *   Inbound unmarshaling uses `time.RFC3339Nano`, converts offsets to UTC, treats `""`, `null`, omitted fields, and `time.Time.IsZero()` uniformly as `nil`, and errors on malformed non-empty strings.
    *   Outbound JSON (no `omitempty`; value-receiver `MarshalJSON`) emits UTC `time.RFC3339Nano` when present and explicit JSON `null` whenever a timestamp field is selected and absent (never `""` or omitted).
    *   Absent non-timestamp values serialize as `rating: null` (absent or `0`), `year: null` (`0`), empty `genres`/`roles` as `[]`, selected absent optional strings (`album_id`, `artist_id`, `comment`, `owner`, `sort_name`, `music_brainz_id`, `display_artist`, `suffix`) as `""`, other numbers as `0`, booleans as `false`, and nullable `PlayQueue` header fields as `null`.
    *   Date filters accept `YYYY-MM-DD` (UTC) and full RFC 3339 timestamps.

| Entity | Default Fields | Additional Selectable Fields | Selector |
| :--- | :--- | :--- | :--- |
| `Track` | `id, title, artist, album, year, genres, duration_seconds, rating, starred, play_count, played` (slim on `list_tracks`, `get_album`, `get_playlist`, `get_play_queue`; **full** default on `get_track`) | `album_id, artist_id, track_number, disc_number, starred_at, created, bpm, comment, sort_name, music_brainz_id, display_artist, bit_rate, suffix` | `fields` (`get_track`, `list_tracks`); `track_fields` (`get_album`, `get_playlist`, `get_play_queue`) |
| `Album` | `id, name, artist, year, genres, track_count, duration_seconds, rating, starred, play_count, played` | `artist_id, starred_at, created, music_brainz_id, display_artist, is_compilation` | `fields` (`list_albums`); `album_fields` (`get_artist`) |
| `Artist` | `id, name, album_count, rating, starred` | `starred_at, sort_name, music_brainz_id, roles` | `fields` (`list_artists`) |
| `Playlist` | Full always: `id, name, comment, owner, public, readonly, track_count, duration_seconds, created, changed` (+ paginated `tracks` in `get_playlist`) | — | none |
| `PlayQueue` | Full header always: `current_index, current_track_id, position_ms, username, changed` (+ paginated `tracks` in `get_play_queue`) | — | none |

*   **Helper schemas (no `fields` selector):** `ServerInfo` (`type, server_version, subsonic_version, open_subsonic, extensions` with `{name, versions}` elements), `ScanStatus` (`scanning, count`), `MusicFolder` (`id, name`; `id` normalizes wire string or integer IDs via `StringID` in `internal/subsonic/timestamp.go` to `string`), and `Genre` (`name, track_count, album_count` — no `id`). `list_music_folders`, `list_genres`, and `list_playlists` take no `fields`.
*   **Discovery & sonic extensions:** `get_artist_info` returns `{artist_id, biography, music_brainz_id, last_fm_url, similar_artists, route, warnings?}` (omits image URLs, keeps raw `biography`, and attaches `in_library: bool` to each projected `similar_artists` entry while normalizing sentinel wire `id: "-1"` to `""`). `get_sonic_similar_tracks` and `get_sonic_path` flatten `similarity` onto each projected `Track`, normalizing negative wire sentinel values (such as `-1`) to JSON `null`.
*   **Projection rules:** `id` is always included on selectable entities (`index` on `get_playlist` and `get_play_queue` tracks). The `fields`, `track_fields`, and `album_fields` JSON schemas expose alphabetically sorted `items.enum`, set `minItems: 1` (leaving `uniqueItems` unset so duplicate names deduplicate silently preserving first-seen order, and preserving `type: ["null", "array"]` so omitted/`null` values use defaults), and describe default vs. additional fields in domain order (noting `id`, and `index` on `get_playlist`/`get_play_queue`, are always included). Empty arrays (`[]`) and unknown field names return `IsError: true` listing valid field names (`go-sdk` upfront schema validation at the MCP boundary, and `unknown field "<name>" (valid fields: <sorted>)` in `ResolveFields` as the Go-level fallback).
*   **Top-level response shapes:** `get_track` returns a flat projected `Track`; `get_album` and `get_artist` return a flat full parent header (`Default` + `Additional` fields) plus an unpaginated `tracks` or `albums` array; `get_playlist` and `get_play_queue` return a flat full parent header plus a nested `tracks` pagination envelope.

### 3. Complete v1 MCP Tool Catalog & Permission Annotations

Every tool sets all four `ToolAnnotations` explicitly (`ReadOnlyHint` = `RO`, `DestructiveHint` = `Destr`, `IdempotentHint` = `Idemp`, `OpenWorldHint` = `Open`; `Destr` and `Open` passed as non-nil `*bool`):

*   **`Destr = true` rationale:** `start_scan` triggers server-wide re-indexing load, and `set_scrobble` irreversibly mutates play history. `update_playlist_metadata` and `remove_rating` carry `Destr = false` as reversible updates (note `comment: ""` clears comment text and `public: true` widens visibility on multi-user servers).
*   **`Open = true` rationale:** `set_scrobble` is the sole `Open = true` tool because servers may forward scrobbles to external services (Last.fm, ListenBrainz).
*   **`--read-only` enforcement:** Omits all 15 write tools (including `start_scan`) from registration so `tools/list` hides them and `go-sdk` rejects calls to them as unknown tools.
*   **Closed-set parameter enums:** Tool JSON schemas enforce `enum` constraints on `sort_by`, `played_state`, `target_type`, `mode`, and `add_to_play_queue.position` (omitting `""` on optional `sort_by`, `played_state`, and `position`, so omitted keys are valid while explicit `""` is rejected upfront with `IsError: true`).

**Shared tool guardrails:**

*   **Play-queue capability gate:** `get_play_queue`, `add_to_play_queue`, `remove_play_queue_tracks`, `set_play_queue`, and `delete_play_queue` switch between `*ByIndex` and legacy endpoints using the cached `indexBasedQueue` flag from the lazy capability probe (§1).
*   **Batch caps:** ID/pair arrays (`track_ids`, `album_ids`, `artist_ids`, `pairs`) cap at `500` items per call even when `formPost = true` (on `set_star`/`remove_star`, the `500` cap applies to the combined sum across all three arrays; on `add_to_play_queue`, `album_ids` caps at `50` albums and `500` resolved tracks while leaving total resulting queue length uncapped; non-`formPost` requests remain bounded by the `2048`-byte `GET` ceiling).
*   **Playlist & play-queue serialization:** `add_playlist_tracks`, `update_playlist_metadata`, `remove_playlist_tracks`, and `delete_playlist` serialize via one in-process `playlistMu sync.Mutex` (held across both `GetPlaylist` and `UpdatePlaylist` in `remove_playlist_tracks`; `get_playlist` does not acquire it). `add_to_play_queue`, `remove_play_queue_tracks`, `set_play_queue`, and `delete_play_queue` serialize via `playQueueMu sync.Mutex` (held across `getPlayQueue*` and `savePlayQueue*`, with `add_to_play_queue` resolving `album_ids` via `getAlbum` before locking; `get_play_queue` does not acquire it). `Lock` does not preempt on `ctx.Done()` while queued.
*   **Permission errors:** Upstream Error `50` (`readonly: true` playlists, missing `adminRole` on `start_scan`, or insufficient permission) maps uniformly to permission denied (§5).

#### Read Tools (18)

All 18 read tools carry annotations `RO: true / Destr: false / Idemp: true / Open: false`.

| Tool Name | Upstream Endpoint(s) | Key Behavioral Contract |
| :--- | :--- | :--- |
| `get_server_info` | `ping`, `getOpenSubsonicExtensions` | Input `{}`. Live probe (primes/updates cached capability flags on `200 status: "ok"`); returns `ServerInfo`. |
| `list_music_folders` | `getMusicFolders` | Input `{}`. Returns unpaginated `{folders}` of valid `music_folder_id` values. |
| `list_genres` | `getGenres` | Input `{}`. Returns unpaginated `{genres}` with track/album counts. |
| `get_track` | `getSong` | Input `{track_id, fields?}`. Returns single flat projected track (full default). |
| `list_tracks` | `getAlbum` / `getArtist` / `getStarred2` / `getRandomSongs` / `getSongsByGenre` / `getGenres` / `search3` | Compound filter + `sort_by` + `fields` + `limit`/`offset` (default `limit=50`). |
| `get_album` | `getAlbum` | Input `{album_id, track_fields?}`. Full album header + unpaginated `tracks` (`track_fields`, slim default). |
| `list_albums` | `getArtist` / `getAlbumList2` / `getGenres` / `search3` | Compound album filter + `sort_by` + `fields` + `limit`/`offset` (default `limit=50`). |
| `get_artist` | `getArtist` | Input `{artist_id, album_fields?}`. Full artist header + unpaginated `albums` (`album_fields`, slim default). |
| `list_artists` | `getStarred2` / `search3` | Filtered/paginated ID3 artists (including compilation/track-only artists) with `fields`. |
| `get_playlist` | `getPlaylist` | Input `{playlist_id, track_fields?, limit?, offset?}`. Full metadata (incl. `readonly`) + paginated `tracks` (slim default) with 0-based `index`. |
| `list_playlists` | `getPlaylists` | Input `{limit?, offset?}`. Local slice-paginated playlist summaries (`route: "getPlaylists"`). |
| `get_play_queue` | `getPlayQueueByIndex` / `getPlayQueue` | Input `{track_fields?, limit?, offset?}`. Full header + paginated `tracks` (slim default) with 0-based `index`; see edge cases below. |
| `get_scan_status` | `getScanStatus` | Input `{}`. Returns `{scanning, count}`. |
| `get_similar_tracks` | `getSimilarSongs2` / `getSimilarSongs` | Mutually exclusive `track_id`, `album_id`, or `artist_id` (`artist_id` → `getSimilarSongs2`; `track_id`/`album_id` → `getSimilarSongs`); `count` (`1..500`, default `50`); `fields` (slim default). Ignores `OPENSUBSONIC_MUSIC_FOLDER_ID`; preserves upstream order; emits `warnings` on empty results. |
| `get_artist_info` | `getArtistInfo2` | Input `{artist_id, count? (0..500, default 20; sent explicitly incl. 0), include_not_present? (default false), artist_fields? (slim default)}`. Omits image URLs; keeps raw `biography`; adds `in_library` normalizing sentinel `"-1"` to `""`; emits `warnings` when `biography == "" && len(similar_artists) == 0`. |
| `get_top_tracks` | `getTopSongs` / `getArtist+getTopSongs` | Mutually exclusive `artist_id` or `artist` (trimmed); `count` (`1..500`, default `50`); `fields` (slim default). Uses `id` directly when `topSongsByArtistId` v1 is cached, else resolves name via `getArtist`; preserves upstream order; warns on empty results pointing to `list_tracks`. |
| `get_sonic_similar_tracks` | `getSonicSimilarTracks` | Input `{track_id, count? (1..500, default 10), fields? (slim default)}`. Requires `sonicSimilarity` v1 (`ErrSonicSimilarityUnsupported` otherwise). Returns flat projected `Track` + `similarity` (`< 0` → `null`); warns on empty results. |
| `get_sonic_path` | `findSonicPath` | Input `{start_track_id, end_track_id, count? (1..500, default 25), fields? (slim default)}`. Passes identical start/end IDs through; requires `sonicSimilarity` v1. Returns flat projected `Track` + `similarity` (`< 0` → `null`); warns on empty results. |

#### Write Tools (15)

All 15 write tools carry `RO: false`.

| Tool Name | Upstream Endpoint(s) | `Destr / Idemp / Open` | Key Behavioral Contract |
| :--- | :--- | :--- | :--- |
| `create_playlist` | `createPlaylist` | `false / false / false` | Non-blank `name` (preserved untrimmed), optional `track_ids`; forbids `playlist_id`; errors if `playlist.id` omitted; returns `{playlist_id, name, track_count}`. |
| `add_playlist_tracks` | `updatePlaylist` (`songIdToAdd`) | `false / false / false` | Non-blank `playlist_id`, non-empty `track_ids` (non-blank elements); appends in one call; returns `{playlist_id, added_count}`. |
| `update_playlist_metadata` | `updatePlaylist` | `false / true / false` | Non-blank `playlist_id` and optional patch on `name` (non-blank, preserved untrimmed), `comment` (`""` clears), `public`; omitted stays unchanged; rejects all-omitted; returns `{ok: true, playlist_id}`. |
| `remove_playlist_tracks` | `getPlaylist` + `updatePlaylist` | `true / false / false` | Non-blank `playlist_id` and non-empty `{index, track_id}` `pairs`; verifies live playlist under `playlistMu` and sends `songIndexToRemove` descending; returns `{playlist_id, removed_count}`. |
| `delete_playlist` | `deletePlaylist` | `true / true / false` | Deletes by `playlist_id`; returns `{ok: true, playlist_id}`. |
| `set_star` | `star` | `false / true / false` | Typed targets (`track_ids`, `album_ids`, `artist_ids` → `id`/`albumId`/`artistId`); rejects all-empty; returns `{ok: true}`. |
| `remove_star` | `unstar` | `false / true / false` | Same typed targets and all-empty rejection as `set_star`; returns `{ok: true}`. |
| `set_rating` | `setRating` | `false / true / false` | `{target_type: "track" \| "album" \| "artist", target_id, rating: 1..5}`; rejects values outside `1..5` (incl. `0`); returns `{ok: true}`. |
| `remove_rating` | `setRating` (`rating=0`) | `false / true / false` | `{target_type, target_id}`; clears rating via `rating=0`; returns `{ok: true}`. |
| `add_to_play_queue` | `getAlbum`? + `getPlayQueue*` + `savePlayQueue*` | `false / false / false` | Mutually exclusive `track_ids` (`<= 500`) or `album_ids` (`<= 50` albums, `<= 500` resolved tracks); optional `position: "append" \| "next"` (default `"append"`); preserves live cursor/`position_ms` (see edge cases); returns `{added_count, queued_count, inserted_at_index, effective_current_index?, effective_current_track_id?, fallback_note?}`. |
| `remove_play_queue_tracks` | `getPlayQueue*` + `savePlayQueue*`? | `true / false / false` | Mutually exclusive `{index, track_id}` `pairs` (`<= 500`) or `remove_before_current: true`; rejects removing the active track; adjusts `current_index` while preserving `position_ms` (see edge cases); returns `{removed_count, queued_count, effective_current_index?, effective_current_track_id?, fallback_note?}`. |
| `set_play_queue` | `savePlayQueueByIndex` / `savePlayQueue` | `true / true / false` | Replaces full queue for required `track_ids` (explicit `track_ids: []` clears the queue) with optional target/position; returns `{queued_count, effective_current_index?, effective_current_track_id?, fallback_note?}`. |
| `delete_play_queue` | `savePlayQueueByIndex` / `savePlayQueue` | `true / true / false` | Clears queue with `id` omitted (never `id=""`); returns `{ok: true}` (Error `10` follows §5). Retained for `v1.x` compatibility. |
| `set_scrobble` | `scrobble` | `true / false / true` | `{track_id, mode: "now_playing" \| "played", played_at?: RFC3339}`; maps `"played"` → `submission=true`, `"now_playing"` → `false`; rejects `played_at` on `now_playing` and pre-1970 (permits future, omits wire `time` when absent, converts to epoch ms); returns `{ok: true}`. |
| `start_scan` | `startScan` | `true / true / false` | Statically listed unless `--read-only`; upstream enforces `adminRole`; returns `{ok: true, scanning, count?}` (omitting `count` when upstream `scanStatus.count` is absent). |

**Play-queue & playlist-removal edge cases:**

*   **`get_play_queue`:** Maps Error `70` and HTTP `200 status: "ok"` with an absent queue payload to the all-`null` header (`current_index`, `current_track_id`, `position_ms`, `username`, `changed`) plus an empty nested `tracks` envelope (`{items: [], returned: 0, limit, offset, has_more: false, scanned_count: 0, route, total: 0}`). On legacy `getPlayQueue`, sets `current_index` to the first matching 0-based index in `entry`, or `null` when absent.
*   **`add_to_play_queue`:**
    *   Resolves `album_ids` sequentially via `getAlbum` **before** acquiring `playQueueMu` (caching duplicate `album_id`s within the call while preserving repeated expansion and exact `getAlbum` track order); fails fast if any album is missing, has `0` tracks, or total resolved tracks exceed `500`. Leaves resulting total queue length uncapped.
    *   On an empty live queue (Error `70`, omitted payload, or `0` entries), creates the queue with `current_index = 0` (`inserted_at_index = 0`) and `position_ms` omitted.
    *   On a non-empty queue with `position: "append"`, appends at `len(entries)` preserving live `current_index` and `position_ms` (omitting both when absent/out-of-bounds). With `position: "next"`, inserts at `current_index + 1` preserving cursor/`position_ms`, or at index `0` (leaving `current_index`/`position_ms` unset) when the live queue has no active track.
*   **`remove_play_queue_tracks`:**
    *   With `remove_before_current: true`: fails fast if the queue is empty or has no active track; performs a 0-write no-op (`removed_count: 0`) when `current_index == 0`; otherwise drops `0..current_index-1`, sets `current_index = 0`, and preserves `position_ms`.
    *   With `pairs`: rejects out-of-bounds indices, duplicate indices, `{index, track_id}` mismatches (reporting actual vs. expected), and any pair matching the live `current_index` (directing callers to `set_play_queue`). Adjusts `current_index` for removed predecessors while preserving `position_ms`; removing all remaining non-active tracks (when `current_index` is `null`) clears the queue via empty `savePlayQueue*` (`queued_count: 0`).
*   **`set_play_queue`:**
    *   Requires `track_ids` (rejecting omitted or `null` `track_ids`); explicit `track_ids: []` clears the queue via empty `savePlayQueue*` returning `{queued_count: 0}` and rejects `current_index`, `current_track_id`, or `position_ms`.
    *   Validates `current_index` bounds or `current_track_id` membership; rejects setting both simultaneously, `position_ms < 0`, or `position_ms` without a target.
    *   Omits wire `position` when `position_ms` is absent, and omits `current`/`currentIndex` when neither target is passed.
    *   Emits both `effective_current_index` and `effective_current_track_id` whenever either target is passed (and omits both when neither is passed).
    *   With `indexBasedQueue = true`, `current_track_id` resolves to its first matching index. On legacy `savePlayQueue`, `current_index` sends `current=track_ids[current_index]`, emitting `fallback_note` only when a duplicate track collapses to an earlier first occurrence.
*   **`remove_playlist_tracks`:** Rejects out-of-bounds indices (`< 0` or `>= len(tracks)`), `readonly: true` playlists, duplicate indices, and `{index, track_id}` mismatches (reporting actual vs. expected) before writing. Sending `songIndexToRemove` descending prevents index shifts on sequential-splicing servers and is a no-op on set-based/sorting servers.

### 4. Query Planner, Bounded Top-K Engine & Fail-Fast Scan Caps

#### 4.1 Route Precedence

Requested upstream page size is `500` (`songCount=500`, `albumCount=500`, `artistCount=500`, `size=500`). Every `search3` route zeroes its two unused counts (`list_tracks`: `artistCount=0, albumCount=0`; `list_albums`: `artistCount=0, songCount=0`; `list_artists`: `albumCount=0, songCount=0`). Random endpoints are single-shot and never paginated.

When `len(genres) == 1` and a genre fast-path route is eligible, resolve `canonicalGenre` once per call via `getGenres` (exempt from `--max-pages`) using `strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))`, skipping the fast path if zero or multiple matches exist.

*   **`list_tracks` (first match wins; `route` value in parens):**
    1. `album_id` → single `getAlbum` (`getAlbum`).
    2. `starred=true` → single `getStarred2` (`getStarred2`).
    3. `artist_id` → `getArtist` + sequential `getAlbum` fan-out (`getArtist+getAlbum`; album-artist releases only, see `Risks & Limits`). Each call counts as 1 page toward `--max-pages`; fails fast upfront if `len(albums) + 1 > --max-pages` only when `sort_by` is set (allowing unsorted queries to exit early at `offset + limit + 1` matches).
    4. `sort_by="random"`, `offset=0`, and only native filters (`genres` len `<= 1`, `min_year`, `max_year`, `music_folder_id`) → single-shot `getRandomSongs(size=limit)` (`getRandomSongs`; independent `fromYear`/`toYear`, `canonicalGenre`).
    5. Non-empty `query` → paginated `search3` (`search3`).
    6. Single-element `genres` → paginated `getSongsByGenre` (`getSongsByGenre`; `canonicalGenre`, falling through on zero/multiple matches).
    7. Default → paginated empty-query `search3` (`search3`).
*   **`list_albums`:**
    1. `artist_id` → single `getArtist` (`getArtist`).
    2. `starred=true` → paginated `getAlbumList2(type="starred")` (`getAlbumList2:starred`).
    3. `sort_by="random"`, `offset=0`, no filters except optional `music_folder_id` → single-shot `getAlbumList2(type="random", size=limit)` (`getAlbumList2:random`).
    4. Non-empty `query` → paginated `search3` (`search3`).
    5. `min_year`/`max_year` → paginated `getAlbumList2(type="byYear")` (`getAlbumList2:byYear`; defaults omitted bounds to `0..9999` because OpenSubsonic requires both and reverses when `fromYear > toYear`).
    6. Single-element `genres` → paginated `getAlbumList2(type="byGenre")` (`getAlbumList2:byGenre`; `canonicalGenre`, falling through on zero/multiple matches).
    7. Default → paginated `getAlbumList2(type="alphabeticalByName")` (`getAlbumList2:alphabeticalByName`; avoids `highest`/`frequent`/`recent` which diverge on rating fields and omit unplayed items).
*   **`list_artists`:**
    1. `starred=true` → single `getStarred2` (`getStarred2`).
    2. Default → paginated `search3` with `query` or `""` (`search3`; covers compilation/track-only artists omitted by `getArtists`).

#### 4.2 Local Post-Filtering & Input Validation

Results from every route pass through the same AND-combined local predicates (except `query` on `search3` routes, which relies on upstream matching):

*   **Identity:** `artist_id` and `album_id` match exact IDs locally when paired with another fast path (e.g., `starred=true`).
*   **Folder scope (`music_folder_id`):** Opaque string matching `list_music_folders` IDs (omitted applies `OPENSUBSONIC_MUSIC_FOLDER_ID`; `""` overrides to all folders), passed on folder-aware routes (`search3`, `getStarred2`, `getRandomSongs`, `getAlbumList2`, `getSongsByGenre`). On ID-scoped routes (`getAlbum`, `getArtist`, `getArtist+getAlbum`), the env default is ignored and a non-empty per-call value fails fast.
*   **Preference & play counts:** `min_rating` (`rating >= N`), `min_rating_or_starred` (`rating >= N || starred`), `starred` (`true`/`false`/omitted), `min_play_count` (`play_count >= N`), and `played_state` (`"any"` default | `"played"`: `play_count > 0 || played != nil` | `"unplayed"`: `play_count == 0 && played == nil`).
*   **Dates:** `played_after`/`played_before` map `YYYY-MM-DD` to UTC day bounds (`>= day 00:00:00Z`, `< next day 00:00:00Z` so `played_before` includes that full UTC day); RFC 3339 compares directly with `>=`/`<`. `include_null_played` (`bool`, default `false`; `true` valid only with `played_before` set and `played_after` unset, `false` is a no-op otherwise) includes `played == nil` items matching `played_state`.
*   **Genres & years:** `genres` matches case-insensitively with OR. `min_year`/`max_year` matches `year != 0 && year >= min_year && year <= max_year` (excluding `year == null` when either bound is set).
*   **Local `query`:** On non-`search3` routes, `query` (whitespace-only treated as empty) matches every whitespace-separated token case-insensitively as a substring across primary text fields (`Track`: `title`, `artist`, `album`, `display_artist`; `Album`: `name`, `artist`, `display_artist`; `Artist`: `name`, `sort_name`).
*   **Per-tool scope:** `list_tracks` accepts all filters; `list_albums` accepts all except `album_id`; `list_artists` accepts `query`, `starred`, `min_rating`, `min_rating_or_starred`, and `music_folder_id`.
*   **Validation:** Reject `min_rating`/`min_rating_or_starred` outside `1..5`, `min_play_count < 0`, empty/whitespace `genres` elements, `played_after > played_before` (comparing parsed start instants — `day 00:00:00Z` for `YYYY-MM-DD`, allowing same-day `YYYY-MM-DD` bounds), negative years, `min_year > max_year`, `limit <= 0`, and `offset < 0`. JSON schemas enforce `enum` on `played_state` (and `sort_by`, §4.4), excluding `""`; `QueryEngine` keeps matching Go-level validation and lists valid `sort_by` values in its `unknown sort_by` fallback error.

#### 4.3 Pagination Envelope & Missing-`played` Warnings

*   **Envelope:** List and nested-collection tools return `{items, returned, limit, offset, has_more, scanned_count, route, total?, warnings?: string[]}` (`warnings` omitted when empty). Collection routes use `route` values `getPlaylist`, `getPlaylists`, `getPlayQueue`, and `getPlayQueueByIndex`.
*   **Limits:** Default `limit` is `50`. Scan tools (`list_tracks`, `list_albums`, `list_artists`) enforce `offset + limit <= 500`; single-call collections (`get_playlist`, `get_play_queue`, `list_playlists`) cap `limit <= 500` with unrestricted `offset >= 0`.
*   **`total` & `has_more`:** `total` is included when known without extra scanning (collection tools, non-random single-call routes, and completed scans including full-scan `sort_by="random"`). It is omitted on single-shot random routes (`getRandomSongs`, `getAlbumList2:random`) and incomplete unsorted multi-page scans that exit early at `offset + limit + 1`. `has_more` is always `false` when `sort_by="random"`.
*   **Page loop safety:** Advances `offset` by actual returned count (handling clamped pages), stops only on an empty page, deduplicates by `id` using an `O(scanned)` `map[string]struct{}`, tracks raw `scanned_count`, and aborts with `IsError: true` on a zero-progress page (non-empty page yielding zero unseen `id`s).
*   **Missing-`played` warnings:** On queries filtering or sorting on `played` (`played_before`, `played_after`, `sort_by="played_asc"`, `sort_by="played_desc"` — excluding `played_state`), track `with_play_count` (`play_count > 0`), `with_played_ts` (`played != nil`), and `missing_played_count` (`play_count > 0 && played == nil`) across scanned items and append human-readable strings to `warnings` without failing `list_*`:
    *   If `with_play_count > 0 && with_played_ts == 0`: warn that `0` of `N` played items carried `played` timestamps (directing `list_albums` callers to `list_tracks`/`get_album`, and `list_tracks` callers to `min_play_count`, `played_state`, or `sort_by="play_count_asc"`).
    *   If `missing_played_count > 0 && with_played_ts > 0`: warn how many played items lacked `played` timestamps and were treated as `null` (`NULLS LAST`, or excluded from `played_before` when `include_null_played` is `false`).

#### 4.4 Bounded Sorting & Random Sampling

*   **Unsorted early exit:** When `sort_by` is omitted, stop once `offset + limit + 1` matches are found so `has_more` is exact (still returning at most `limit` items).
*   **Bounded top-K heap (`TopKHeap[T]`):** Streams paginated scans via `container/heap`, retaining `O(offset + limit)` full decoded structs until final `fields` projection (unpaginated single-call routes hold one response bounded by `--max-response-bytes`). Always sorts `NULLS LAST` (on both `*_asc` and `*_desc`; absent/`0` `rating` and `year == 0` sort as `NULL`), with case-insensitive `title_asc`/`name_asc` and deterministic bytewise ascending `id` tie-breaking.
*   **Random sampling (`Reservoir[T]`):** Streams via `math/rand/v2` when `sort_by="random"` cannot use a single-shot random endpoint; disallows `offset > 0`.

| Tool | Supported `sort_by` Values |
| :--- | :--- |
| `list_tracks` | `played_asc`, `played_desc`, `play_count_asc`, `play_count_desc`, `rating_desc`, `rating_asc`, `starred_at_desc`, `year_desc`, `year_asc`, `title_asc`, `random` |
| `list_albums` | Same as `list_tracks`, with `name_asc` instead of `title_asc` |
| `list_artists` | `name_asc`, `album_count_desc`, `rating_desc`, `starred_at_desc`, `random` |

#### 4.5 Concurrency, Scan Caps & Progress Notifications

*   **Concurrency & fail-fast caps:** Parallel scans share `http.Transport.MaxConnsPerHost = 4` plus per-call/`--scan-timeout` deadlines. Exceeding `--max-pages` (`100`) or `--scan-timeout` (`25s`) returns `IsError: true` reporting pages/items scanned and suggesting narrower fast-path filters (`starred`, `genres`, `artist_id`, `album_id`, `min_year`/`max_year`).
*   **Progress & cancellation:** When `_meta.progressToken` (string or numeric) is supplied, emit `notifications/progress` via `NotifyProgress` at most once per page (throttled `>= 250ms`) with `items_scanned` as `progress` and `total` omitted. MCP `notifications/cancelled` propagates directly to the handler `context.Context`.

### 5. Error Mapping, Secret Redaction & Observability

*   **Secret redaction:** A per-call redactor (never stored on the shared `Client`) strips credential query parameters (`apiKey`, `u`, `t`, `s`, legacy `p`) and replaces raw, `url.QueryEscape`, and `url.PathEscape` substrings of configured `apiKey`/`password`, `t`, and `s` across all error strings (including echoed `error.message`). Never returns unwrapped `*url.Error`, never echoes raw upstream HTTP bodies, and never logs query strings or `POST` form bodies even at `--log-level=debug`.
*   **Error mapping (`CallToolResult{IsError: true}`):** Subsonic HTTP-200 `status: "failed"` envelopes ([OpenSubsonic error responses](https://opensubsonic.github.io/docs/responses/error/)) and client/transport errors map uniformly:

    | Upstream / Client Condition | MCP Error / Go Type |
    | :--- | :--- |
    | Subsonic error `0` | Generic upstream error (`*APIError`) |
    | Subsonic error `10` | Missing required parameter + upstream message, uniformly across all endpoints (`*APIError`) |
    | Subsonic errors `40`–`44` | Auth error, incl. `apiKey` + `u` conflict `43` and LDAP `41` (`*APIError`) |
    | Subsonic error `50` | Permission denied (`readonly: true` playlists, missing `adminRole`, insufficient permission; `*APIError`) |
    | Subsonic error `70` | Not found (`*APIError`; mapped to empty queue on `get_play_queue`) |
    | HTTP `401`/`403` on probe | Reverse-proxy auth error (`ErrProxyAuth`) |
    | HTTP `404`, `200` non-JSON, missing `subsonic-response` | Wrong base URL / non-OpenSubsonic endpoint (`ErrInvalidEndpoint`) |
    | HTTP `3xx` redirect | Redirect rejected; check `OPENSUBSONIC_URL` (`ErrRedirect`) |
    | Body or `Content-Length > --max-response-bytes` | Non-retryable payload limit exceeded (`ErrResponseTooLarge`) |
    | Non-`formPost` `GET` URL `> 2048` bytes | Batch-splitting guidance (`ErrURLTooLong`) |
    | `apiKey` auth without `apiKeyAuthentication` | Advise username/password auth or server upgrade (`ErrAPIKeyUnsupported`) |
    | Sonic similarity without `sonicSimilarity` v1 | Direct caller to `get_similar_tracks` (`ErrSonicSimilarityUnsupported`) |
    | Transient network / HTTP `429`/`5xx` | Upstream unavailable error |

*   **Indeterminate write outcomes:** When a mutating tool (`retrySafe = false`) fails on a transport timeout, connection reset, or HTTP `502`/`504`, return `ErrIndeterminateWrite` instructing the agent to inspect live state (`list_playlists`, `get_playlist`, `get_play_queue`, `get_track`, `get_album`, `get_artist`, or `get_scan_status`) before retrying. HTTP `429` and `503` are not indeterminate.
*   **Observability:** `log/slog` writes JSON or text records to `stderr` with one summary entry per tool call: `tool`, `route`, `upstream_calls`, `pages_scanned`, `items_scanned`, `items_matched`, `duration_ms`, and optional `subsonic_error_code` (omitted when absent).

### 6. Testing, Verification & Release Packaging

*   **Unit & MCP E2E tests:** Go table-driven unit tests cover CLI/config, wire timestamp parsing, HTTP client behavior, field projection, and query/top-K logic. The MCP E2E suite in [`internal/mcpserver/server_test.go`](../../internal/mcpserver/server_test.go) runs against the stdlib stateful fake ([`internal/testfake/server.go`](../../internal/testfake/server.go)) over `mcp.NewInMemoryTransports()`, plus a subprocess `stdio` test verifying `stdout` JSON-RPC framing and redirection.
*   **Live conformance tests:** Opt-in tests in [`internal/subsonic/live_conformance_test.go`](../../internal/subsonic/live_conformance_test.go) (`//go:build live`, excluded from `nix flake check`) verify `ping`, `getOpenSubsonicExtensions`, `search3(query="")`, `getAlbumList2`, and playlist lifecycle against live servers when `OPENSUBSONIC_LIVE_TEST=1` (and `OPENSUBSONIC_LIVE_TEST_WRITES=1` for mutations, deleting temporary playlists in `t.Cleanup`).
*   **Build, CI & Nix checks ([`go.mod`](../../go.mod), [`flake.nix`](../../flake.nix), [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml)):**
    *   Targets Go `1.27` with `nixpkgs` pinned to `nixos-26.11` across `x86_64-linux`, `aarch64-linux`, `x86_64-darwin`, and `aarch64-darwin`.
    *   `nix build` compiles the pure-Go binary (`CGO_ENABLED=0`) to `result/bin/opensubsonic-mcp`; `nix run` launches it, `nix run .#test` runs `CGO_ENABLED=1 go test -race ./...`, and `nix fmt` runs `treefmt` (`gofmt` + `nixfmt`, verified via `nix fmt -- --ci` in `ci.yml`).
    *   `nix flake check` runs `nixfmt --check`, `gofmt`, `goreleaser check`, `go vet ./...`, and `go test -race ./...` (stage new files with `git add` first; see [`DEVELOPMENT.md`](../../DEVELOPMENT.md)).
*   **Release packaging ([`.goreleaser.yaml`](../../.goreleaser.yaml), [`.github/workflows/release.yml`](../../.github/workflows/release.yml)):** On `v*` tag pushes, the release workflow verifies the tag matches `flake.nix`'s `version`, runs `nix flake check`, and publishes pure-Go (`CGO_ENABLED=0`, `-trimpath`) archives and SHA-256 `checksums.txt` to GitHub Releases: Linux `amd64`/`arm64` (`.tar.gz`, `.deb`, `.rpm`), universal macOS (`darwin/all` `.zip`), and Windows `amd64`/`arm64` (`.zip`). Archives and Linux packages include `LICENSE`, `README.md`, and `CONFIG.md`.
*   **Homebrew Cask automation:** GoReleaser generates `Casks/opensubsonic-mcp.rb` with `skip_upload: true`, including a post-install hook clearing `com.apple.quarantine` on the unsigned macOS binary. For stable releases (tags without `-`), the workflow opens a PR via `gh` on `chore/homebrew-cask-<tag>` against `main` so branch protection stays enabled.

## Alternatives Considered

### Alternative A: Navidrome API v1 (`/api/v1`) or Internal Web UI API (`/api/*`)

*   **Pros:** Native server-side filtering and compact response options (`include`).
*   **Cons:** In `navidrome/navidrome` `api/bundled/openapi.yaml` (checked 2026-12-17), every `/api/v1` endpoint is `alpha` and lacks playlists, ratings, starred state, `playCount`, and `played`. The `/api/*` Web UI API is unstable across releases and Navidrome-only.
*   **Reason for Rejection:** Breaks OpenSubsonic portability and cannot support playlist or listening-history workflows.

### Alternative B: Thin 1:1 OpenSubsonic Wrappers Without MCP-Side Filtering or Sorting

*   **Pros:** Minimal server code with no pagination loops or sorting.
*   **Cons:** Overflows context windows on multi-thousand-track libraries, forces sparse multi-turn scans, or biases results to server default order.
*   **Reason for Rejection:** Unusable for compound discovery on large libraries.

### Alternative C: Local SQLite or In-Memory TTL Cache (`--cache-ttl`) in v1

*   **Pros:** Avoids repeated upstream `search3` scans across multi-turn refinements.
*   **Cons:** Goes stale when plays, stars, or ratings happen in external players, adds schema/invalidation complexity, and adds initial sync latency.
*   **Reason for Rejection:** Out of scope for v1; caching can be added internally later without changing MCP schemas.

### Alternative D: Filtered Slice + `slices.SortFunc` Instead of Bounded Top-K Heap

*   **Pros:** Avoids maintaining a generic heap and reservoir sampler.
*   **Cons:** Retains `O(matched)` full decoded structs during sorted scans unless pre-stripped before `fields` projection.
*   **Reason for Rejection:** `TopKHeap[T]` + `Reservoir[T]` caps retained full structs at `O(offset + limit)` (`<= 500`) alongside the `O(scanned)` seen-ID set.

### Alternative E: Existing Go Subsonic Libraries (`delucks/go-subsonic`, `supersonic-app/go-subsonic`)

*   **Pros:** Pre-existing Subsonic structs and endpoint wrappers.
*   **Cons:** As checked 2026-12-19, both omit `context.Context` on core `Client` methods, use `map[string]string` (unsuited for repeated keys like `songIndexToRemove`/`songIdToAdd`), and lack `apiKeyAuthentication` and `*url.Error` secret redaction (`delucks/go-subsonic` also lacks `formPost` and `indexBasedQueue`).
*   **Reason for Rejection:** An stdlib `net/http` client scoped to 33 endpoints avoids third-party dependencies while supporting `context.Context`, repeated form keys, `formPost`, `apiKeyAuthentication`, and custom redaction.

### Alternative F: `getAlbumList2` + `getAlbum` Fan-Out or `getArtists` as Full-Library Defaults

*   **Pros:** Avoids relying on empty-query `search3(query="")`.
*   **Cons:** `getAlbumList2` + `getAlbum` makes one request per album (exhausting `--max-pages` past ~100 albums); `getArtists` may omit compilation or track-only artists on album-artist-scoped servers.
*   **Reason for Rejection:** Paginated `search3(query="")` scales to 50,000 items at `--max-pages=100` and covers track-only artists (server dependence noted in `Risks & Limits`).

### Other Rejected Options

| Alternative | Reason for Rejection |
| :--- | :--- |
| Fixed slim structs without selectable `fields` | Forces extra `get_track` round trips when callers need fields outside the slim default. |
| Omitting `notifications/progress` in v1 | Leaves multi-second scans with zero client feedback; token-gated progress takes minimal code. |
| Returning partial prefix-biased results on scan cap | Misrepresents a leading database prefix as global top-K or random results; fail fast instead. |
| Outbound JSON byte streaming to the MCP client | Incompatible with global sorting and MCP message framing; `limit <= 500` keeps payloads bounded. |
| Alternative verb prefixes (`read_*`/`write_*`/`delete_*`) | Non-standard prefixes diverge from CRUD conventions; standard verbs + `ToolAnnotations` + `--read-only` suffice. |
| Server-side multi-category ACL flags | Duplicates permission rules that agent harnesses already enforce at the tool boundary. |
| Omitting `start_scan`, `set_scrobble`, or play-queue tools | Drops rescanning, scrobbling, and queue control; `ToolAnnotations`, `adminRole`, explicit `mode`, and `indexBasedQueue` keep them safe. |
| Eager startup connectivity check | Offline NAS or VPN causes harnesses to treat the MCP server as failed; lazy probing keeps startup offline-safe. |
| Streamable HTTP transport in v1 | Introduces inbound network exposure and bearer-auth surface unnecessary for local `stdio` use. |
| Raw `songIndexToRemove` or blind `track_ids` removal | Risks off-by-one/stale deletions and cannot target one duplicate occurrence; verified `{index, track_id}` pairs prevent both. |

## Risks & Limits

1. **TOCTOU window on `remove_playlist_tracks` and incremental play-queue tools:** OpenSubsonic lacks ETags or compare-and-swap on `updatePlaylist` and `savePlayQueue*`, so external clients editing a playlist or changing playback between read and write can race with the mutation. *Mitigation:* pre-write `{index, track_id}` verification, descending indices, `playlistMu`/`playQueueMu` (serializing concurrent in-process MCP calls), and resolving `album_ids` before locking `playQueueMu` (§3).
2. **Server-side page-size clamping:** Servers clamping requested `500`-item pages to 50–100 items cap scans at 5,000–10,000 items under `--max-pages=100`. *Mitigation:* fail fast with narrower-filter guidance and configurable `--max-pages`.
3. **Unpaginated response-size ceiling:** `getStarred2` (also used by `list_artists(starred=true)`), `getPlaylist`, `getPlayQueue*`, and `getAlbum` are unpaginated and fail with `ErrResponseTooLarge` past `--max-response-bytes` (`16 MiB`). *Mitigation:* raise `--max-response-bytes`.
4. **Indeterminate write outcomes:** Non-retryable writes failing on timeout, reset, or HTTP `502`/`504` may have succeeded upstream. *Mitigation:* return `ErrIndeterminateWrite` directing live-state inspection (§5).
5. **Non-`formPost` `GET` URL ceiling:** Without `formPost`, the `2048`-byte URL cap fits roughly 38–50 UUID `track_ids` (or ~85–90 removal indices) per call. *Mitigation:* fail fast with `ErrURLTooLong` and batch-splitting guidance (§1).
6. **Non-loopback `http://` exposure:** Plaintext HTTP exposes `apiKey` directly and salted MD5 tokens to offline cracking; `stderr` warnings may not surface in `stdio` harnesses. *Mitigation:* emit `slog.Warn` and expect HTTPS or VPN transport.
7. **Process-lifetime capability cache:** Cached `formPost`, `indexBasedQueue`, `apiKeyAuthentication`, `topSongsByArtistId`, and `sonicSimilarity` flags persist until process restart. *Mitigation:* restart after upgrading or reconfiguring the upstream server.
8. **Legacy play-queue limits:** Without `indexBasedQueue`, `savePlayQueue` collapses duplicate-track `current_index` to first occurrence, and servers rejecting empty saves fail `delete_play_queue`, `set_play_queue([])`, and full `remove_play_queue_tracks` clears with Error `10`. *Mitigation:* enable `indexBasedQueue` or inspect `fallback_note` and Error `10` messages (§3).
9. **`list_tracks(artist_id)` album-artist scope:** `getArtist+getAlbum` omits guest and compilation appearances. *Mitigation:* use `list_tracks(query="<artist name>")` to include track-only appearances.
10. **Pure-Go `stdout` isolation (`CGO_ENABLED=0`):** Enabling CGO allows C writes to fd `1` to bypass `os.Stdout` redirection and corrupt JSON-RPC framing. *Mitigation:* keep `CGO_ENABLED=0` in Nix and Go builds.
11. **Unsorted `offset` stability:** Paginating unsorted queries with `offset > 0` assumes stable upstream ordering across calls. *Mitigation:* pass explicit `sort_by`.
12. **`search3(query="")` server dependence:** Empty-query `search3` is a convention (supported by Navidrome and Gonic; checked by `live_conformance_test.go`); rejecting servers fail default `list_tracks`/`list_artists` with Error `10`, and silent-empty servers return zero items. *Mitigation:* check `get_scan_status` or pass narrower filters.
13. **Missing `AlbumID3.userRating` indistinguishability:** Unlike missing `played` (detectable via `play_count > 0`), absent album ratings look identical to unrated libraries, so `list_albums` cannot warn. *Mitigation:* use `starred=true`, `list_tracks`, or `get_album`.
14. **HTTP/1.1 connection contention:** Four concurrent scans can occupy all `MaxConnsPerHost = 4` sockets on HTTP/1.1 servers, delaying `get_*` calls until a page finishes (HTTP/2 multiplexes). *Mitigation:* rely on page-level interleaving and deadlines; add a dedicated scan cap only if starvation occurs.
15. **External metadata & sonic provider dependence:** `get_similar_tracks`, `get_artist_info`, and `get_top_tracks` rely on upstream external metadata providers (e.g., Last.fm or ListenBrainz); `get_sonic_similar_tracks` and `get_sonic_path` require `sonicSimilarity` v1 and analyzed audio tracks. *Mitigation:* normalize omitted HTTP `200` payloads to empty slices/strings with actionable `warnings`, and fail fast with `ErrSonicSimilarityUnsupported` when `sonicSimilarity` v1 is absent.

--------------------------------------------------------------------------------

<!-- Provenance: Indicates initial structural drafting via EGM. -->

*Drafted with EGM*
