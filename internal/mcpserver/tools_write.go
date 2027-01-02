package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tomgray/opensubsonic-mcp/internal/subsonic"
)

type createPlaylistInput struct {
	Name     string   `json:"name" jsonschema:"Playlist name (non-empty, non-whitespace)"`
	TrackIDs []string `json:"track_ids,omitempty" jsonschema:"Optional initial track IDs (max 500)"`
}

type addPlaylistTracksInput struct {
	PlaylistID string   `json:"playlist_id" jsonschema:"Target playlist ID"`
	TrackIDs   []string `json:"track_ids" jsonschema:"Track IDs to append (non-empty, max 500)"`
}

type updatePlaylistMetadataInput struct {
	PlaylistID string  `json:"playlist_id" jsonschema:"Target playlist ID"`
	Name       *string `json:"name,omitempty" jsonschema:"Optional new playlist name (non-empty, non-whitespace)"`
	Comment    *string `json:"comment,omitempty" jsonschema:"Optional new comment (empty string clears)"`
	Public     *bool   `json:"public,omitempty" jsonschema:"Optional playlist visibility"`
}

type trackIndexPair struct {
	Index   int    `json:"index" jsonschema:"0-based track index"`
	TrackID string `json:"track_id" jsonschema:"Expected track ID at index"`
}

type removePlaylistTracksInput struct {
	PlaylistID string           `json:"playlist_id" jsonschema:"Target playlist ID"`
	Pairs      []trackIndexPair `json:"pairs" jsonschema:"Non-empty {index, track_id} pairs to verify and remove (max 500)"`
}

type deletePlaylistInput struct {
	PlaylistID string `json:"playlist_id" jsonschema:"Target playlist ID"`
}

type starTargetsInput struct {
	TrackIDs  []string `json:"track_ids,omitempty" jsonschema:"Track IDs"`
	AlbumIDs  []string `json:"album_ids,omitempty" jsonschema:"Album IDs"`
	ArtistIDs []string `json:"artist_ids,omitempty" jsonschema:"Artist IDs"`
}

type setRatingInput struct {
	TargetType string `json:"target_type" jsonschema:"track, album, or artist"`
	TargetID   string `json:"target_id" jsonschema:"Target entity ID"`
	Rating     int    `json:"rating" jsonschema:"Rating from 1 to 5"`
}

type removeRatingInput struct {
	TargetType string `json:"target_type" jsonschema:"track, album, or artist"`
	TargetID   string `json:"target_id" jsonschema:"Target entity ID"`
}

type addToPlayQueueInput struct {
	TrackIDs []string `json:"track_ids,omitempty" jsonschema:"Ordered track IDs to add (max 500; mutually exclusive with album_ids)"`
	AlbumIDs []string `json:"album_ids,omitempty" jsonschema:"Ordered album IDs to resolve via getAlbum and add in album order (max 50 albums, max 500 resolved tracks; mutually exclusive with track_ids)"`
	Position string   `json:"position,omitempty" jsonschema:"Where to place added tracks: append (default, at end of queue) or next (immediately after current track, or index 0 if empty/no active track)"`
}

type removePlayQueueTracksInput struct {
	Pairs               []trackIndexPair `json:"pairs,omitempty" jsonschema:"Verified {index, track_id} pairs to remove (max 500; mutually exclusive with remove_before_current)"`
	RemoveBeforeCurrent bool             `json:"remove_before_current,omitempty" jsonschema:"Remove all tracks before the live current_index while keeping the active track and position_ms intact (mutually exclusive with pairs)"`
}

type setPlayQueueInput struct {
	TrackIDs       []string `json:"track_ids" jsonschema:"Ordered track IDs replacing the queue (max 500; pass [] to clear the queue)"`
	CurrentIndex   *int     `json:"current_index,omitempty" jsonschema:"Optional 0-based active track index"`
	CurrentTrackID *string  `json:"current_track_id,omitempty" jsonschema:"Optional active track ID (must exist in track_ids)"`
	PositionMS     *int64   `json:"position_ms,omitempty" jsonschema:"Optional playback position in milliseconds (>= 0; requires current_index or current_track_id)"`
}

type setScrobbleInput struct {
	TrackID  string  `json:"track_id" jsonschema:"Track ID"`
	Mode     string  `json:"mode" jsonschema:"now_playing or played"`
	PlayedAt *string `json:"played_at,omitempty" jsonschema:"Optional RFC 3339 timestamp for mode=played (forbidden on now_playing)"`
}

func (s *Server) registerWriteTools() {
	ratingTargetTypes := []string{"track", "album", "artist"}
	mcp.AddTool[createPlaylistInput, any](s.mcp, &mcp.Tool{
		Name:        "create_playlist",
		Description: "Creates a new playlist without modifying existing playlists.",
		Annotations: annotations(false, false, false, false),
	}, s.handleCreatePlaylist)

	mcp.AddTool[addPlaylistTracksInput, any](s.mcp, &mcp.Tool{
		Name:        "add_playlist_tracks",
		Description: "Appends tracks to an existing playlist in a single updatePlaylist call.",
		Annotations: annotations(false, false, false, false),
	}, s.handleAddPlaylistTracks)

	mcp.AddTool[updatePlaylistMetadataInput, any](s.mcp, &mcp.Tool{
		Name:        "update_playlist_metadata",
		Description: "Updates optional playlist metadata fields (omitted fields stay unchanged; comment:\"\" clears comment).",
		Annotations: annotations(false, false, true, false),
	}, s.handleUpdatePlaylistMetadata)

	mcp.AddTool[removePlaylistTracksInput, any](s.mcp, &mcp.Tool{
		Name:        "remove_playlist_tracks",
		Description: "Verifies {index, track_id} pairs against live getPlaylist and removes them descending in one call.",
		Annotations: annotations(false, true, false, false),
	}, s.handleRemovePlaylistTracks)

	mcp.AddTool[deletePlaylistInput, any](s.mcp, &mcp.Tool{
		Name:        "delete_playlist",
		Description: "Deletes a playlist by playlist_id.",
		Annotations: annotations(false, true, true, false),
	}, s.handleDeletePlaylist)

	mcp.AddTool[starTargetsInput, any](s.mcp, &mcp.Tool{
		Name:        "set_star",
		Description: "Stars tracks, albums, and/or artists (combined max 500 IDs).",
		Annotations: annotations(false, false, true, false),
	}, s.handleSetStar)

	mcp.AddTool[starTargetsInput, any](s.mcp, &mcp.Tool{
		Name:        "remove_star",
		Description: "Unstars tracks, albums, and/or artists (combined max 500 IDs).",
		Annotations: annotations(false, false, true, false),
	}, s.handleRemoveStar)

	mcp.AddTool[setRatingInput, any](s.mcp, &mcp.Tool{
		Name:        "set_rating",
		Description: "Sets a user rating (1..5) on a track, album, or artist.",
		InputSchema: schemaFor[setRatingInput](withStringEnum("target_type", ratingTargetTypes)),
		Annotations: annotations(false, false, true, false),
	}, s.handleSetRating)

	mcp.AddTool[removeRatingInput, any](s.mcp, &mcp.Tool{
		Name:        "remove_rating",
		Description: "Clears the user rating on a track, album, or artist.",
		InputSchema: schemaFor[removeRatingInput](withStringEnum("target_type", ratingTargetTypes)),
		Annotations: annotations(false, false, true, false),
	}, s.handleRemoveRating)

	mcp.AddTool[addToPlayQueueInput, any](s.mcp, &mcp.Tool{
		Name:        "add_to_play_queue",
		Description: "Appends tracks or albums to the saved cross-device play queue, or inserts them next after the active track (supports indexBasedQueue with legacy fallback).",
		InputSchema: schemaFor[addToPlayQueueInput](withStringEnum("position", []string{"append", "next"})),
		Annotations: annotations(false, false, false, false),
	}, s.handleAddToPlayQueue)

	mcp.AddTool[removePlayQueueTracksInput, any](s.mcp, &mcp.Tool{
		Name:        "remove_play_queue_tracks",
		Description: "Removes verified {index, track_id} pairs (refusing the active track) or trims tracks before the live current_index while keeping position_ms intact (supports indexBasedQueue with legacy fallback).",
		Annotations: annotations(false, true, false, false),
	}, s.handleRemovePlayQueueTracks)

	mcp.AddTool[setPlayQueueInput, any](s.mcp, &mcp.Tool{
		Name:        "set_play_queue",
		Description: "Replaces the saved cross-device play queue, or clears it when track_ids is [] (supports indexBasedQueue with legacy fallback).",
		Annotations: annotations(false, true, true, false),
	}, s.handleSetPlayQueue)

	mcp.AddTool[emptyInput, any](s.mcp, &mcp.Tool{
		Name:        "delete_play_queue",
		Description: "Clears the saved cross-device play queue (supports indexBasedQueue with legacy fallback).",
		Annotations: annotations(false, true, true, false),
	}, s.handleDeletePlayQueue)

	mcp.AddTool[setScrobbleInput, any](s.mcp, &mcp.Tool{
		Name:        "set_scrobble",
		Description: "Submits a now_playing update or played scrobble for a track.",
		InputSchema: schemaFor[setScrobbleInput](withStringEnum("mode", []string{"now_playing", "played"})),
		Annotations: annotations(false, true, false, true),
	}, s.handleSetScrobble)

	mcp.AddTool[emptyInput, any](s.mcp, &mcp.Tool{
		Name:        "start_scan",
		Description: "Triggers a server-side library rescan (requires admin role on the OpenSubsonic server).",
		Annotations: annotations(false, true, true, false),
	}, s.handleStartScan)
}

func (s *Server) handleCreatePlaylist(ctx context.Context, _ *mcp.CallToolRequest, in createPlaylistInput) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	if strings.TrimSpace(in.Name) == "" {
		return errResult("name must not be empty or whitespace")
	}
	if err := validateBatchIDs("track_ids", in.TrackIDs, maxBatchSize); err != nil {
		return errResult(err.Error())
	}
	m := callMetrics{route: "createPlaylist", upstreamCalls: 1}
	pl, err := s.client.CreatePlaylist(ctx, in.Name, in.TrackIDs)
	s.logCall("create_playlist", start, m, err)
	if err != nil {
		return errResult(err.Error())
	}
	if pl == nil || strings.TrimSpace(pl.ID) == "" {
		return errResult("upstream createPlaylist response omitted playlist.id")
	}
	trackCount := pl.SongCount
	if trackCount == 0 && len(pl.Entry) > 0 {
		trackCount = len(pl.Entry)
	}
	return jsonResult(map[string]any{
		"playlist_id": pl.ID,
		"name":        pl.Name,
		"track_count": trackCount,
	})
}

func (s *Server) handleAddPlaylistTracks(ctx context.Context, _ *mcp.CallToolRequest, in addPlaylistTracksInput) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	if strings.TrimSpace(in.PlaylistID) == "" {
		return errResult("playlist_id must not be empty or whitespace")
	}
	if len(in.TrackIDs) == 0 {
		return errResult("track_ids must not be empty")
	}
	if err := validateBatchIDs("track_ids", in.TrackIDs, maxBatchSize); err != nil {
		return errResult(err.Error())
	}

	s.playlistMu.Lock()
	defer s.playlistMu.Unlock()

	m := callMetrics{route: "updatePlaylist", upstreamCalls: 1}
	err := s.client.UpdatePlaylist(ctx, subsonic.UpdatePlaylistParams{
		PlaylistID:   in.PlaylistID,
		SongIDsToAdd: in.TrackIDs,
	})
	s.logCall("add_playlist_tracks", start, m, err)
	if err != nil {
		return errResult(err.Error())
	}
	return jsonResult(map[string]any{
		"playlist_id": in.PlaylistID,
		"added_count": len(in.TrackIDs),
	})
}

func (s *Server) handleUpdatePlaylistMetadata(ctx context.Context, _ *mcp.CallToolRequest, in updatePlaylistMetadataInput) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	if strings.TrimSpace(in.PlaylistID) == "" {
		return errResult("playlist_id must not be empty or whitespace")
	}
	if in.Name == nil && in.Comment == nil && in.Public == nil {
		return errResult("at least one of name, comment, or public must be provided")
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return errResult("name must not be empty or whitespace")
	}

	s.playlistMu.Lock()
	defer s.playlistMu.Unlock()

	m := callMetrics{route: "updatePlaylist", upstreamCalls: 1}
	err := s.client.UpdatePlaylist(ctx, subsonic.UpdatePlaylistParams{
		PlaylistID: in.PlaylistID,
		Name:       in.Name,
		Comment:    in.Comment,
		Public:     in.Public,
	})
	s.logCall("update_playlist_metadata", start, m, err)
	if err != nil {
		return errResult(err.Error())
	}
	return jsonResult(map[string]any{
		"ok":          true,
		"playlist_id": in.PlaylistID,
	})
}

func validateTrackIndexPairs(pairs []trackIndexPair) (map[int]struct{}, error) {
	if len(pairs) > maxBatchSize {
		return nil, fmt.Errorf("pairs exceeds maximum batch size of %d (got %d); split into smaller calls", maxBatchSize, len(pairs))
	}
	seen := make(map[int]struct{}, len(pairs))
	for i, pair := range pairs {
		if pair.Index < 0 {
			return nil, fmt.Errorf("pairs[%d].index must be >= 0 (got %d)", i, pair.Index)
		}
		if strings.TrimSpace(pair.TrackID) == "" {
			return nil, fmt.Errorf("pairs[%d].track_id must not be empty or whitespace", i)
		}
		if _, dup := seen[pair.Index]; dup {
			return nil, fmt.Errorf("duplicate index %d in pairs", pair.Index)
		}
		seen[pair.Index] = struct{}{}
	}
	return seen, nil
}

func (s *Server) handleRemovePlaylistTracks(ctx context.Context, _ *mcp.CallToolRequest, in removePlaylistTracksInput) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	if strings.TrimSpace(in.PlaylistID) == "" {
		return errResult("playlist_id must not be empty or whitespace")
	}
	if len(in.Pairs) == 0 {
		return errResult("pairs must not be empty")
	}
	if _, err := validateTrackIndexPairs(in.Pairs); err != nil {
		return errResult(err.Error())
	}

	s.playlistMu.Lock()
	defer s.playlistMu.Unlock()

	m := callMetrics{route: "getPlaylist+updatePlaylist", upstreamCalls: 1, pagesScanned: 1}
	var callErr error
	defer func() { s.logCall("remove_playlist_tracks", start, m, callErr) }()

	var pl *subsonic.Playlist
	pl, callErr = s.client.GetPlaylist(ctx, in.PlaylistID)
	if callErr != nil {
		return errResult(callErr.Error())
	}
	if pl == nil {
		callErr = fmt.Errorf("playlist not found")
		return errResult(callErr.Error())
	}
	m.itemsScanned = len(pl.Entry)
	if pl.Readonly {
		callErr = fmt.Errorf("permission denied: playlist %q is readonly", in.PlaylistID)
		return errResult(callErr.Error())
	}

	indices := make([]int, 0, len(in.Pairs))
	for _, pair := range in.Pairs {
		if pair.Index >= len(pl.Entry) {
			callErr = fmt.Errorf("index %d out of bounds for playlist length %d", pair.Index, len(pl.Entry))
			return errResult(callErr.Error())
		}
		if actual := pl.Entry[pair.Index].ID; actual != pair.TrackID {
			callErr = fmt.Errorf("track mismatch at index %d: expected %q, found %q", pair.Index, pair.TrackID, actual)
			return errResult(callErr.Error())
		}
		indices = append(indices, pair.Index)
	}
	slices.SortFunc(indices, func(a, b int) int { return b - a })

	m.upstreamCalls = 2
	m.itemsMatched = len(indices)
	callErr = s.client.UpdatePlaylist(ctx, subsonic.UpdatePlaylistParams{
		PlaylistID:          in.PlaylistID,
		SongIndicesToRemove: indices,
	})
	if callErr != nil {
		return errResult(callErr.Error())
	}
	return jsonResult(map[string]any{
		"playlist_id":   in.PlaylistID,
		"removed_count": len(indices),
	})
}

func (s *Server) handleDeletePlaylist(ctx context.Context, _ *mcp.CallToolRequest, in deletePlaylistInput) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	if strings.TrimSpace(in.PlaylistID) == "" {
		return errResult("playlist_id must not be empty or whitespace")
	}

	s.playlistMu.Lock()
	defer s.playlistMu.Unlock()

	m := callMetrics{route: "deletePlaylist", upstreamCalls: 1}
	err := s.client.DeletePlaylist(ctx, in.PlaylistID)
	s.logCall("delete_playlist", start, m, err)
	if err != nil {
		return errResult(err.Error())
	}
	return jsonResult(map[string]any{
		"ok":          true,
		"playlist_id": in.PlaylistID,
	})
}

func (s *Server) handleSetStar(ctx context.Context, _ *mcp.CallToolRequest, in starTargetsInput) (*mcp.CallToolResult, any, error) {
	return s.handleStarOp(ctx, "set_star", "star", in, s.client.Star)
}

func (s *Server) handleRemoveStar(ctx context.Context, _ *mcp.CallToolRequest, in starTargetsInput) (*mcp.CallToolResult, any, error) {
	return s.handleStarOp(ctx, "remove_star", "unstar", in, s.client.Unstar)
}

func (s *Server) handleStarOp(ctx context.Context, tool, route string, in starTargetsInput, fn func(context.Context, subsonic.StarParams) error) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	total := len(in.TrackIDs) + len(in.AlbumIDs) + len(in.ArtistIDs)
	if total == 0 {
		return errResult("at least one of track_ids, album_ids, or artist_ids must be non-empty")
	}
	if total > maxBatchSize {
		return errResult(fmt.Sprintf("combined target IDs exceed maximum batch size of %d (got %d); split into smaller calls", maxBatchSize, total))
	}
	if err := validateIDSlice("track_ids", in.TrackIDs); err != nil {
		return errResult(err.Error())
	}
	if err := validateIDSlice("album_ids", in.AlbumIDs); err != nil {
		return errResult(err.Error())
	}
	if err := validateIDSlice("artist_ids", in.ArtistIDs); err != nil {
		return errResult(err.Error())
	}
	m := callMetrics{route: route, upstreamCalls: 1}
	err := fn(ctx, subsonic.StarParams{
		IDs:       in.TrackIDs,
		AlbumIDs:  in.AlbumIDs,
		ArtistIDs: in.ArtistIDs,
	})
	s.logCall(tool, start, m, err)
	if err != nil {
		return errResult(err.Error())
	}
	return jsonResult(map[string]any{"ok": true})
}

func validateTarget(targetType, targetID string) error {
	switch targetType {
	case "track", "album", "artist":
	default:
		return fmt.Errorf("invalid target_type %q (must be track, album, or artist)", targetType)
	}
	if strings.TrimSpace(targetID) == "" {
		return fmt.Errorf("target_id must not be empty or whitespace")
	}
	return nil
}

func (s *Server) handleSetRating(ctx context.Context, _ *mcp.CallToolRequest, in setRatingInput) (*mcp.CallToolResult, any, error) {
	if in.Rating < 1 || in.Rating > 5 {
		return errResult(fmt.Sprintf("rating must be between 1 and 5 (got %d); use remove_rating to clear", in.Rating))
	}
	return s.handleRating(ctx, "set_rating", in.TargetType, in.TargetID, in.Rating)
}

func (s *Server) handleRemoveRating(ctx context.Context, _ *mcp.CallToolRequest, in removeRatingInput) (*mcp.CallToolResult, any, error) {
	return s.handleRating(ctx, "remove_rating", in.TargetType, in.TargetID, 0)
}

func (s *Server) handleRating(ctx context.Context, tool, targetType, targetID string, rating int) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	if err := validateTarget(targetType, targetID); err != nil {
		return errResult(err.Error())
	}
	err := s.client.SetRating(ctx, targetID, rating)
	s.logCall(tool, start, callMetrics{route: "setRating", upstreamCalls: 1}, err)
	if err != nil {
		return errResult(err.Error())
	}
	return jsonResult(map[string]any{"ok": true})
}

func playQueueEndpoints(indexBased bool) (getEp, saveEp string) {
	if indexBased {
		return "getPlayQueueByIndex", "savePlayQueueByIndex"
	}
	return "getPlayQueue", "savePlayQueue"
}

type livePlayQueue struct {
	entries    []string
	currentIdx *int
	position   *int64
}

func (s *Server) fetchLivePlayQueue(ctx context.Context, caps subsonic.Capabilities) (livePlayQueue, error) {
	var (
		pq  *subsonic.PlayQueue
		err error
	)
	if caps.IndexBasedQueue {
		pq, err = s.client.GetPlayQueueByIndex(ctx)
	} else {
		pq, err = s.client.GetPlayQueue(ctx)
	}
	var apiErr *subsonic.APIError
	if errors.As(err, &apiErr) && apiErr.Code == 70 {
		return livePlayQueue{}, nil
	}
	if err != nil {
		return livePlayQueue{}, err
	}
	if pq == nil {
		return livePlayQueue{}, nil
	}
	entries := make([]string, len(pq.Entry))
	for i, e := range pq.Entry {
		entries[i] = e.ID
	}
	var currentIdx *int
	if caps.IndexBasedQueue {
		if pq.CurrentIndex != nil && *pq.CurrentIndex >= 0 && *pq.CurrentIndex < len(entries) {
			idx := *pq.CurrentIndex
			currentIdx = &idx
		}
	} else if pq.Current != nil {
		if idx := slices.Index(entries, *pq.Current); idx >= 0 {
			currentIdx = &idx
		}
	}
	var pos *int64
	if currentIdx != nil && pq.Position != nil {
		p := *pq.Position
		pos = &p
	}
	return livePlayQueue{
		entries:    entries,
		currentIdx: currentIdx,
		position:   pos,
	}, nil
}

func (s *Server) savePlayQueueState(ctx context.Context, caps subsonic.Capabilities, ids []string, currentIdx *int, pos *int64) (map[string]any, error) {
	res := map[string]any{"queued_count": len(ids)}
	if len(ids) == 0 {
		if caps.IndexBasedQueue {
			return res, s.client.SavePlayQueueByIndex(ctx, subsonic.SavePlayQueueParams{})
		}
		return res, s.client.SavePlayQueue(ctx, subsonic.SavePlayQueueParams{})
	}
	if caps.IndexBasedQueue {
		if currentIdx != nil {
			res["effective_current_index"] = *currentIdx
			res["effective_current_track_id"] = ids[*currentIdx]
		}
		return res, s.client.SavePlayQueueByIndex(ctx, subsonic.SavePlayQueueParams{
			IDs:          ids,
			CurrentIndex: currentIdx,
			Position:     pos,
		})
	}
	var targetID *string
	if currentIdx != nil {
		id := ids[*currentIdx]
		first := slices.Index(ids, id)
		targetID = &id
		res["effective_current_index"] = first
		res["effective_current_track_id"] = id
		if first != *currentIdx {
			res["fallback_note"] = fmt.Sprintf("server lacks indexBasedQueue; duplicate track_id %q collapsed from index %d to first occurrence at index %d", id, *currentIdx, first)
		}
	}
	return res, s.client.SavePlayQueue(ctx, subsonic.SavePlayQueueParams{
		IDs:      ids,
		Current:  targetID,
		Position: pos,
	})
}

func (s *Server) handleAddToPlayQueue(ctx context.Context, _ *mcp.CallToolRequest, in addToPlayQueueInput) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	pos := in.Position
	if pos == "" {
		pos = "append"
	}
	if pos != "append" && pos != "next" {
		return errResult(fmt.Sprintf("invalid position %q (must be append or next)", in.Position))
	}
	hasTracks := len(in.TrackIDs) > 0
	hasAlbums := len(in.AlbumIDs) > 0
	if hasTracks && hasAlbums {
		return errResult("specify either track_ids or album_ids, not both")
	}
	if !hasTracks && !hasAlbums {
		return errResult("specify non-empty track_ids or album_ids")
	}
	if hasTracks {
		if err := validateBatchIDs("track_ids", in.TrackIDs, maxBatchSize); err != nil {
			return errResult(err.Error())
		}
	} else {
		const maxPlayQueueAlbums = 50
		if err := validateBatchIDs("album_ids", in.AlbumIDs, maxPlayQueueAlbums); err != nil {
			return errResult(err.Error())
		}
	}

	var (
		m       callMetrics
		callErr error
	)
	defer func() { s.logCall("add_to_play_queue", start, m, callErr) }()

	var toAdd []string
	if hasTracks {
		toAdd = in.TrackIDs
	} else {
		// Resolve album_ids before acquiring playQueueMu to keep the read-modify-write window short.
		m.route = "getAlbum"
		cache := make(map[string][]string, len(in.AlbumIDs))
		for _, albumID := range in.AlbumIDs {
			ids, ok := cache[albumID]
			if !ok {
				var al *subsonic.AlbumID3
				m.upstreamCalls++
				m.pagesScanned++
				al, callErr = s.client.GetAlbum(ctx, albumID)
				if callErr != nil {
					return errResult(callErr.Error())
				}
				if al == nil {
					callErr = fmt.Errorf("album %q not found", albumID)
					return errResult(callErr.Error())
				}
				if len(al.Song) == 0 {
					callErr = fmt.Errorf("album %q has no tracks", albumID)
					return errResult(callErr.Error())
				}
				ids = make([]string, len(al.Song))
				for i, sg := range al.Song {
					ids[i] = sg.ID
				}
				m.itemsScanned += len(ids)
				cache[albumID] = ids
			}
			if len(toAdd)+len(ids) > maxBatchSize {
				callErr = fmt.Errorf("resolved tracks from album_ids exceed maximum batch size of %d (got %d); split into smaller calls", maxBatchSize, len(toAdd)+len(ids))
				return errResult(callErr.Error())
			}
			toAdd = append(toAdd, ids...)
		}
	}

	s.playQueueMu.Lock()
	defer s.playQueueMu.Unlock()

	caps, err := s.client.Capabilities(ctx)
	if err != nil {
		callErr = err
		m.upstreamCalls++
		if hasAlbums {
			m.route = "getAlbum+getOpenSubsonicExtensions"
		} else {
			m.route = "getOpenSubsonicExtensions"
		}
		return errResult(callErr.Error())
	}

	getEp, saveEp := playQueueEndpoints(caps.IndexBasedQueue)
	if hasAlbums {
		m.route = "getAlbum+" + getEp + "+" + saveEp
	} else {
		m.route = getEp + "+" + saveEp
	}

	m.upstreamCalls++
	m.pagesScanned++
	live, err := s.fetchLivePlayQueue(ctx, caps)
	if err != nil {
		callErr = err
		return errResult(callErr.Error())
	}
	m.itemsScanned += len(live.entries)

	insertedAt := 0
	newCurrentIdx := live.currentIdx
	switch {
	case len(live.entries) == 0:
		zero := 0
		newCurrentIdx = &zero
	case pos == "append":
		insertedAt = len(live.entries)
	case live.currentIdx != nil:
		insertedAt = *live.currentIdx + 1
	}
	newIDs := slices.Insert(live.entries, insertedAt, toAdd...)

	m.upstreamCalls++
	m.itemsMatched = len(toAdd)
	res, err := s.savePlayQueueState(ctx, caps, newIDs, newCurrentIdx, live.position)
	if err != nil {
		callErr = err
		return errResult(callErr.Error())
	}
	res["added_count"] = len(toAdd)
	res["inserted_at_index"] = insertedAt
	return jsonResult(res)
}

func (s *Server) handleRemovePlayQueueTracks(ctx context.Context, _ *mcp.CallToolRequest, in removePlayQueueTracksInput) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	hasPairs := len(in.Pairs) > 0
	if hasPairs && in.RemoveBeforeCurrent {
		return errResult("specify either pairs or remove_before_current, not both")
	}
	if !hasPairs && !in.RemoveBeforeCurrent {
		return errResult("specify non-empty pairs or remove_before_current=true")
	}
	var seen map[int]struct{}
	if hasPairs {
		var err error
		seen, err = validateTrackIndexPairs(in.Pairs)
		if err != nil {
			return errResult(err.Error())
		}
	}

	s.playQueueMu.Lock()
	defer s.playQueueMu.Unlock()

	caps, err := s.client.Capabilities(ctx)
	if err != nil {
		s.logCall("remove_play_queue_tracks", start, callMetrics{route: "getOpenSubsonicExtensions", upstreamCalls: 1}, err)
		return errResult(err.Error())
	}

	getEp, saveEp := playQueueEndpoints(caps.IndexBasedQueue)
	m := callMetrics{route: getEp + "+" + saveEp, upstreamCalls: 1, pagesScanned: 1}
	var callErr error
	defer func() { s.logCall("remove_play_queue_tracks", start, m, callErr) }()

	live, err := s.fetchLivePlayQueue(ctx, caps)
	if err != nil {
		callErr = err
		return errResult(callErr.Error())
	}
	m.itemsScanned = len(live.entries)

	var (
		remaining     []string
		removedCount  int
		newCurrentIdx *int
		newPos        *int64
	)
	if in.RemoveBeforeCurrent {
		if len(live.entries) == 0 || live.currentIdx == nil {
			callErr = fmt.Errorf("play queue has no active track to trim before")
			return errResult(callErr.Error())
		}
		if *live.currentIdx == 0 {
			m.route = getEp
			return jsonResult(map[string]any{
				"removed_count":              0,
				"queued_count":               len(live.entries),
				"effective_current_index":    0,
				"effective_current_track_id": live.entries[0],
			})
		}
		removedCount = *live.currentIdx
		remaining = live.entries[*live.currentIdx:]
		zero := 0
		newCurrentIdx = &zero
		newPos = live.position
	} else {
		for _, pair := range in.Pairs {
			if pair.Index >= len(live.entries) {
				callErr = fmt.Errorf("index %d out of bounds for play queue length %d", pair.Index, len(live.entries))
				return errResult(callErr.Error())
			}
			if actual := live.entries[pair.Index]; actual != pair.TrackID {
				callErr = fmt.Errorf("track mismatch at index %d: expected %q, found %q", pair.Index, pair.TrackID, actual)
				return errResult(callErr.Error())
			}
			if live.currentIdx != nil && pair.Index == *live.currentIdx {
				callErr = fmt.Errorf("cannot remove currently active track at index %d (%q); use set_play_queue to replace or clear the queue", pair.Index, pair.TrackID)
				return errResult(callErr.Error())
			}
		}
		remaining = make([]string, 0, len(live.entries)-len(seen))
		removedBefore := 0
		for i, id := range live.entries {
			if _, drop := seen[i]; drop {
				if live.currentIdx != nil && i < *live.currentIdx {
					removedBefore++
				}
				continue
			}
			remaining = append(remaining, id)
		}
		removedCount = len(seen)
		if live.currentIdx != nil {
			adj := *live.currentIdx - removedBefore
			newCurrentIdx = &adj
			newPos = live.position
		}
	}

	m.upstreamCalls = 2
	m.itemsMatched = removedCount
	res, err := s.savePlayQueueState(ctx, caps, remaining, newCurrentIdx, newPos)
	if err != nil {
		callErr = err
		return errResult(callErr.Error())
	}
	res["removed_count"] = removedCount
	return jsonResult(res)
}

func (s *Server) handleSetPlayQueue(ctx context.Context, _ *mcp.CallToolRequest, in setPlayQueueInput) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	if in.TrackIDs == nil {
		return errResult("track_ids must be provided (pass [] to clear the queue)")
	}
	if err := validateBatchIDs("track_ids", in.TrackIDs, maxBatchSize); err != nil {
		return errResult(err.Error())
	}
	if in.CurrentIndex != nil && in.CurrentTrackID != nil {
		return errResult("specify at most one of current_index or current_track_id")
	}
	if len(in.TrackIDs) == 0 && (in.CurrentIndex != nil || in.CurrentTrackID != nil || in.PositionMS != nil) {
		return errResult("current_index, current_track_id, and position_ms are not allowed when track_ids is empty")
	}
	if in.PositionMS != nil {
		if *in.PositionMS < 0 {
			return errResult(fmt.Sprintf("position_ms must be >= 0 (got %d)", *in.PositionMS))
		}
		if in.CurrentIndex == nil && in.CurrentTrackID == nil {
			return errResult("position_ms requires current_index or current_track_id")
		}
	}

	var targetIdx *int
	if in.CurrentIndex != nil {
		idx := *in.CurrentIndex
		if idx < 0 || idx >= len(in.TrackIDs) {
			return errResult(fmt.Sprintf("current_index %d out of bounds for track_ids length %d", idx, len(in.TrackIDs)))
		}
		targetIdx = &idx
	} else if in.CurrentTrackID != nil {
		idx := slices.Index(in.TrackIDs, *in.CurrentTrackID)
		if idx < 0 {
			return errResult(fmt.Sprintf("current_track_id %q not found in track_ids", *in.CurrentTrackID))
		}
		targetIdx = &idx
	}

	s.playQueueMu.Lock()
	defer s.playQueueMu.Unlock()

	caps, err := s.client.Capabilities(ctx)
	if err != nil {
		s.logCall("set_play_queue", start, callMetrics{route: "getOpenSubsonicExtensions", upstreamCalls: 1}, err)
		return errResult(err.Error())
	}

	_, route := playQueueEndpoints(caps.IndexBasedQueue)
	res, err := s.savePlayQueueState(ctx, caps, in.TrackIDs, targetIdx, in.PositionMS)
	s.logCall("set_play_queue", start, callMetrics{route: route, upstreamCalls: 1}, err)
	if err != nil {
		return errResult(err.Error())
	}
	return jsonResult(res)
}

func (s *Server) handleDeletePlayQueue(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	s.playQueueMu.Lock()
	defer s.playQueueMu.Unlock()

	caps, err := s.client.Capabilities(ctx)
	if err != nil {
		s.logCall("delete_play_queue", start, callMetrics{route: "getOpenSubsonicExtensions", upstreamCalls: 1}, err)
		return errResult(err.Error())
	}
	_, route := playQueueEndpoints(caps.IndexBasedQueue)
	_, err = s.savePlayQueueState(ctx, caps, nil, nil, nil)
	s.logCall("delete_play_queue", start, callMetrics{route: route, upstreamCalls: 1}, err)
	if err != nil {
		return errResult(err.Error())
	}
	return jsonResult(map[string]any{"ok": true})
}

func (s *Server) handleSetScrobble(ctx context.Context, _ *mcp.CallToolRequest, in setScrobbleInput) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	if strings.TrimSpace(in.TrackID) == "" {
		return errResult("track_id must not be empty or whitespace")
	}
	var submission bool
	switch in.Mode {
	case "now_playing":
		if in.PlayedAt != nil {
			return errResult("played_at is not allowed when mode=\"now_playing\"")
		}
		submission = false
	case "played":
		submission = true
	default:
		return errResult(fmt.Sprintf("invalid mode %q (must be now_playing or played)", in.Mode))
	}

	var timeMS *int64
	if in.PlayedAt != nil {
		ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*in.PlayedAt))
		if err != nil {
			return errResult(fmt.Sprintf("invalid played_at RFC 3339 timestamp: %v", err))
		}
		if ts.Before(time.Unix(0, 0)) {
			return errResult("played_at must not be before 1970-01-01T00:00:00Z")
		}
		ms := ts.UnixMilli()
		timeMS = &ms
	}

	m := callMetrics{route: "scrobble", upstreamCalls: 1}
	err := s.client.Scrobble(ctx, subsonic.ScrobbleParams{
		ID:         in.TrackID,
		Submission: submission,
		Time:       timeMS,
	})
	s.logCall("set_scrobble", start, m, err)
	if err != nil {
		return errResult(err.Error())
	}
	return jsonResult(map[string]any{"ok": true})
}

func (s *Server) handleStartScan(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
	start := time.Now()
	m := callMetrics{route: "startScan", upstreamCalls: 1}
	st, err := s.client.StartScan(ctx)
	s.logCall("start_scan", start, m, err)
	if err != nil {
		return errResult(err.Error())
	}
	out := map[string]any{"ok": true, "scanning": false}
	if st != nil {
		out["scanning"] = st.Scanning
		if st.Count != nil {
			out["count"] = *st.Count
		}
	}
	return jsonResult(out)
}
