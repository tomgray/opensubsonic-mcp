# Tools

`opensubsonic-mcp` exposes 33 MCP tools: 18 read-only tools and 15 write tools.

## Read Tools (18)

| Tool | Description |
| :--- | :--- |
| `get_server_info` | Reports server type, version, OpenSubsonic status, and advertised extensions. |
| `list_music_folders` | Lists valid `music_folder_id` values for scoped library queries. |
| `list_genres` | Lists available library genres with track and album counts. |
| `get_track` | Returns a single track with selectable fields. |
| `list_tracks` | Queries tracks with compound filters, bounded sorting, selectable fields, and pagination. |
| `get_album` | Returns an album header and its tracks with selectable `track_fields`. |
| `list_albums` | Queries albums with compound filters, bounded sorting, selectable fields, and pagination. |
| `get_artist` | Returns artist details and albums with selectable `album_fields`. |
| `list_artists` | Queries ID3 artists with selectable fields and pagination. |
| `get_playlist` | Returns playlist metadata (including `readonly`) and paginated tracks with 0-based indices. |
| `list_playlists` | Returns paginated playlist summaries. |
| `get_play_queue` | Returns the saved cross-device play queue and paginated tracks with 0-based indices. |
| `get_scan_status` | Returns whether a library scan is active and the total indexed item count. |
| `get_similar_tracks` | Returns tracks similar to a track, album, or artist using server-side similarity. |
| `get_artist_info` | Returns artist biography, external IDs, and similar artists. |
| `get_top_tracks` | Returns an artist's top tracks by artist ID or name. |
| `get_sonic_similar_tracks` | Returns sonically similar tracks with scores (requires `sonicSimilarity` v1). |
| `get_sonic_path` | Returns a sonic path between two tracks with scores (requires `sonicSimilarity` v1). |

## Write Tools (15)

All write tools are hidden and disabled when `--read-only` is passed.

| Tool | Description |
| :--- | :--- |
| `create_playlist` | Creates a new playlist without modifying existing playlists. |
| `add_playlist_tracks` | Appends tracks to an existing playlist in a single call. |
| `update_playlist_metadata` | Updates optional playlist metadata fields (`comment: ""` clears comment). |
| `remove_playlist_tracks` | Verifies `{index, track_id}` pairs against live `get_playlist` before removing them descending. |
| `delete_playlist` | Deletes a playlist by `playlist_id`. |
| `set_star` | Stars tracks, albums, and/or artists (up to 500 IDs). |
| `remove_star` | Unstars tracks, albums, and/or artists (up to 500 IDs). |
| `set_rating` | Sets a user rating (1–5) on a track, album, or artist. |
| `remove_rating` | Clears the user rating on a track, album, or artist. |
| `add_to_play_queue` | Appends tracks or whole albums (`album_ids`) to the play queue, or inserts them next after the active track (supports `indexBasedQueue` with legacy fallback). |
| `remove_play_queue_tracks` | Removes verified `{index, track_id}` pairs (refusing the active track) or trims tracks before the active track while keeping `position_ms` intact (supports `indexBasedQueue` with legacy fallback). |
| `set_play_queue` | Replaces the saved cross-device play queue, or clears it with `track_ids: []` (supports `indexBasedQueue` with legacy fallback). |
| `delete_play_queue` | Clears the saved cross-device play queue (supports `indexBasedQueue` with legacy fallback; retained for `v1.x` compatibility). |
| `set_scrobble` | Submits a `now_playing` update or played scrobble for a track. |
| `start_scan` | Triggers a server-side library rescan (requires server admin role). |

See [CONFIG.md](CONFIG.md#locking-down-mcp-permissions) for examples of locking down MCP permissions.

## API Baseline

Based on the [OpenSubsonic API specification](https://opensubsonic.github.io/docs/api-reference/) (`v=1.16.1`, `f=json`, ID3 tag model) at [`opensubsonic/opensubsonic.github.io@c980eb64`](https://github.com/opensubsonic/opensubsonic.github.io/commit/c980eb6410982a6baecf1f2c22b2b4fc657e5e4f) (`2026-12-11`).
