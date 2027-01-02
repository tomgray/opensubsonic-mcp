package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tomgray/opensubsonic-mcp/internal/mcpserver"
	"github.com/tomgray/opensubsonic-mcp/internal/subsonic"
	"github.com/tomgray/opensubsonic-mcp/internal/testfake"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

func (b *syncBuffer) logEntries(t *testing.T) []map[string]any {
	t.Helper()
	raw := strings.TrimSpace(b.String())
	if raw == "" {
		return nil
	}
	var out []map[string]any
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("invalid slog JSON line %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}

func int64Ptr(v int64) *int64 { return &v }

func fastSleep(ctx context.Context, _ time.Duration) error {
	return ctx.Err()
}

func startSession(t *testing.T, baseURL string, subOpts *subsonic.Options, srvOpts *mcpserver.Options, clientOpts *mcp.ClientOptions) (*mcp.ClientSession, *syncBuffer) {
	t.Helper()
	so := subsonic.Options{
		BaseURL:  baseURL,
		Username: "alice",
		Password: "s3cr3t-password",
		Sleep:    fastSleep,
	}
	if subOpts != nil {
		so = *subOpts
		if so.BaseURL == "" {
			so.BaseURL = baseURL
		}
		if so.Sleep == nil {
			so.Sleep = fastSleep
		}
	}
	client, err := subsonic.NewClient(so)
	if err != nil {
		t.Fatalf("subsonic.NewClient: %v", err)
	}

	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	mo := mcpserver.Options{
		Client: client,
		Logger: logger,
		RNG:    rand.New(rand.NewPCG(1, 2)),
	}
	if srvOpts != nil {
		mo = *srvOpts
		if mo.Client == nil {
			mo.Client = client
		}
		if mo.Logger == nil {
			mo.Logger = logger
		}
		if mo.RNG == nil {
			mo.RNG = rand.New(rand.NewPCG(1, 2))
		}
	}

	srv := mcpserver.New(mo)
	sTransport, cTransport := mcp.NewInMemoryTransports()

	ctx, cancel := context.WithCancel(context.Background())
	sSess, err := srv.MCPServer().Connect(ctx, sTransport, nil)
	if err != nil {
		cancel()
		t.Fatalf("server Connect: %v", err)
	}
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, clientOpts)
	cSess, err := c.Connect(ctx, cTransport, nil)
	if err != nil {
		cancel()
		_ = sSess.Close()
		t.Fatalf("client Connect: %v", err)
	}

	t.Cleanup(func() {
		cancel()
		_ = cSess.Close()
		_ = sSess.Close()
	})
	return cSess, logs
}

func callJSON(t *testing.T, ctx context.Context, sess *mcp.ClientSession, name string, args map[string]any) (map[string]any, *mcp.CallToolResult) {
	t.Helper()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%q) protocol error: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("CallTool(%q) returned IsError=true: %s", name, resultText(res))
	}
	txt := resultText(res)
	var out map[string]any
	if err := json.Unmarshal([]byte(txt), &out); err != nil {
		t.Fatalf("CallTool(%q) invalid JSON %q: %v", name, txt, err)
	}
	return out, res
}

func callExpectError(t *testing.T, ctx context.Context, sess *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error()
	}
	if !res.IsError {
		t.Fatalf("CallTool(%q) expected error, got success: %s", name, resultText(res))
	}
	return resultText(res)
}

func resultText(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func sampleFakeOpts() testfake.Options {
	return testfake.Options{
		FormPost:        true,
		IndexBasedQueue: true,
		Folders: []testfake.Folder{
			{ID: "1", Name: "Rock"},
			{ID: "2", Name: "Jazz"},
		},
		Genres: []testfake.Genre{
			{Value: "Rock", SongCount: 3, AlbumCount: 1},
			{Value: "Jazz", SongCount: 2, AlbumCount: 1},
		},
		Artists: []testfake.Artist{
			{ID: "ar-1", Name: "Alpha Band", SortName: "Alpha Band", AlbumCount: 1, UserRating: 4, Starred: "2026-01-01T00:00:00Z", FolderID: "1", Roles: []string{"artist"}},
			{ID: "ar-2", Name: "Beta Trio", SortName: "Beta Trio", AlbumCount: 1, UserRating: 5, FolderID: "2", Roles: []string{"artist", "composer"}},
		},
		Albums: []testfake.Album{
			{ID: "al-1", Name: "First Album", Artist: "Alpha Band", ArtistID: "ar-1", Year: 2020, Genres: []string{"Rock"}, SongCount: 3, Duration: 600, UserRating: 4, Starred: "2026-01-01T00:00:00Z", PlayCount: 5, Played: "2025-01-10T12:00:00Z", FolderID: "1"},
			{ID: "al-2", Name: "Second Album", Artist: "Beta Trio", ArtistID: "ar-2", Year: 2022, Genres: []string{"Jazz"}, SongCount: 2, Duration: 480, UserRating: 5, PlayCount: 2, Played: "2026-03-10T12:00:00Z", FolderID: "2"},
		},
		Songs: []testfake.Song{
			{ID: "t-1", Title: "One", Artist: "Alpha Band", ArtistID: "ar-1", Album: "First Album", AlbumID: "al-1", Track: 1, DiscNumber: 1, Year: 2020, Genres: []string{"Rock"}, Duration: 180, UserRating: 4, Starred: "2026-01-01T00:00:00Z", PlayCount: 3, Played: "2025-01-01T00:00:00Z", FolderID: "1", Suffix: "flac", BitRate: 1000},
			{ID: "t-2", Title: "Two", Artist: "Alpha Band", ArtistID: "ar-1", Album: "First Album", AlbumID: "al-1", Track: 2, DiscNumber: 1, Year: 2020, Genres: []string{"Rock"}, Duration: 200, UserRating: 2, PlayCount: 0, FolderID: "1", Suffix: "flac"},
			{ID: "t-3", Title: "Three", Artist: "Alpha Band", ArtistID: "ar-1", Album: "First Album", AlbumID: "al-1", Track: 3, DiscNumber: 1, Year: 2020, Genres: []string{"Rock"}, Duration: 220, UserRating: 5, PlayCount: 4, Played: "2025-06-01T00:00:00Z", FolderID: "1"},
			{ID: "t-4", Title: "Four", Artist: "Beta Trio", ArtistID: "ar-2", Album: "Second Album", AlbumID: "al-2", Track: 1, DiscNumber: 1, Year: 2022, Genres: []string{"Jazz"}, Duration: 240, Starred: "2026-02-01T00:00:00Z", PlayCount: 1, Played: "2026-03-01T00:00:00Z", FolderID: "2"},
			{ID: "t-5", Title: "Five", Artist: "Beta Trio", ArtistID: "ar-2", Album: "Second Album", AlbumID: "al-2", Track: 2, DiscNumber: 1, Year: 2022, Genres: []string{"Jazz"}, Duration: 240, UserRating: 4, PlayCount: 2, FolderID: "2"},
		},
		Playlists: []testfake.Playlist{
			{ID: "pl-1", Name: "Mix", Comment: "initial comment", Owner: "alice", Public: false, Readonly: false, Created: "2026-01-01T00:00:00Z", Changed: "2026-01-01T00:00:00Z", TrackIDs: []string{"t-1", "t-2", "t-1", "t-3"}},
			{ID: "pl-ro", Name: "Locked", Owner: "bob", Readonly: true, TrackIDs: []string{"t-1"}},
		},
		ScanStatus: testfake.ScanStatus{Scanning: false, Count: int64Ptr(5)},
	}
}

func TestToolsListZeroUpstreamCallsAndAnnotations(t *testing.T) {
	fake := testfake.New(sampleFakeOpts())
	defer fake.Close()

	sess, _ := startSession(t, fake.URL(), nil, nil, nil)
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if reqs := fake.Requests(); len(reqs) != 0 {
		t.Fatalf("ListTools must make zero upstream calls, got %d: %+v", len(reqs), reqs)
	}

	type ann struct{ ro, destr, idemp, open bool }
	want := map[string]ann{
		"get_server_info":          {true, false, true, false},
		"list_music_folders":       {true, false, true, false},
		"list_genres":              {true, false, true, false},
		"get_track":                {true, false, true, false},
		"list_tracks":              {true, false, true, false},
		"get_album":                {true, false, true, false},
		"list_albums":              {true, false, true, false},
		"get_artist":               {true, false, true, false},
		"list_artists":             {true, false, true, false},
		"get_playlist":             {true, false, true, false},
		"list_playlists":           {true, false, true, false},
		"get_play_queue":           {true, false, true, false},
		"get_scan_status":          {true, false, true, false},
		"get_similar_tracks":       {true, false, true, false},
		"get_artist_info":          {true, false, true, false},
		"get_top_tracks":           {true, false, true, false},
		"get_sonic_similar_tracks": {true, false, true, false},
		"get_sonic_path":           {true, false, true, false},
		"create_playlist":          {false, false, false, false},
		"add_playlist_tracks":      {false, false, false, false},
		"update_playlist_metadata": {false, false, true, false},
		"remove_playlist_tracks":   {false, true, false, false},
		"delete_playlist":          {false, true, true, false},
		"set_star":                 {false, false, true, false},
		"remove_star":              {false, false, true, false},
		"set_rating":               {false, false, true, false},
		"remove_rating":            {false, false, true, false},
		"add_to_play_queue":        {false, false, false, false},
		"remove_play_queue_tracks": {false, true, false, false},
		"set_play_queue":           {false, true, true, false},
		"delete_play_queue":        {false, true, true, false},
		"set_scrobble":             {false, true, false, true},
		"start_scan":               {false, true, true, false},
	}

	if len(res.Tools) != len(want) {
		t.Fatalf("got %d tools, want %d", len(res.Tools), len(want))
	}
	for _, tool := range res.Tools {
		exp, ok := want[tool.Name]
		if !ok {
			t.Fatalf("unexpected tool %q", tool.Name)
		}
		if tool.OutputSchema != nil {
			t.Fatalf("tool %q must omit OutputSchema, got %#v", tool.Name, tool.OutputSchema)
		}
		if tool.Annotations == nil {
			t.Fatalf("tool %q missing Annotations", tool.Name)
		}
		if tool.Annotations.DestructiveHint == nil {
			t.Fatalf("tool %q DestructiveHint must be non-nil", tool.Name)
		}
		if tool.Annotations.OpenWorldHint == nil {
			t.Fatalf("tool %q OpenWorldHint must be non-nil", tool.Name)
		}
		got := ann{
			ro:    tool.Annotations.ReadOnlyHint,
			destr: *tool.Annotations.DestructiveHint,
			idemp: tool.Annotations.IdempotentHint,
			open:  *tool.Annotations.OpenWorldHint,
		}
		if got != exp {
			t.Fatalf("tool %q annotations = %+v, want %+v", tool.Name, got, exp)
		}
	}
}

func TestCUJ1_CompoundTrackDiscoveryAndCreatePlaylist(t *testing.T) {
	opts := sampleFakeOpts()
	opts.ClampPageSize = 2
	fake := testfake.New(opts)
	defer fake.Close()

	sess, _ := startSession(t, fake.URL(), nil, nil, nil)
	ctx := context.Background()

	listOut, _ := callJSON(t, ctx, sess, "list_tracks", map[string]any{
		"min_rating_or_starred": 4,
		"played_before":         "2026-01-01",
		"sort_by":               "played_asc",
	})
	if listOut["route"] != "search3" {
		t.Fatalf("route = %v, want search3", listOut["route"])
	}
	items := listOut["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2: %v", len(items), items)
	}
	first := items[0].(map[string]any)
	second := items[1].(map[string]any)
	if first["id"] != "t-1" || second["id"] != "t-3" {
		t.Fatalf("ids = [%v, %v], want [t-1, t-3]", first["id"], second["id"])
	}
	// Slim default excludes full-only fields like suffix.
	if _, hasSuffix := first["suffix"]; hasSuffix {
		t.Fatalf("slim projection must omit suffix: %v", first)
	}

	// Verify explicit null played on unplayed track.
	unplayed, _ := callJSON(t, ctx, sess, "list_tracks", map[string]any{"played_state": "unplayed"})
	uItems := unplayed["items"].([]any)
	if len(uItems) != 1 {
		t.Fatalf("unplayed len = %d, want 1", len(uItems))
	}
	u0 := uItems[0].(map[string]any)
	val, exists := u0["played"]
	if !exists || val != nil {
		t.Fatalf("expected explicit played:null on unplayed track, exists=%v val=%v", exists, val)
	}

	created, _ := callJSON(t, ctx, sess, "create_playlist", map[string]any{
		"name":      "Old Favorites",
		"track_ids": []string{first["id"].(string), second["id"].(string)},
	})
	plID := created["playlist_id"].(string)
	if created["name"] != "Old Favorites" || int(created["track_count"].(float64)) != 2 {
		t.Fatalf("unexpected create_playlist result: %v", created)
	}

	gotPL, _ := callJSON(t, ctx, sess, "get_playlist", map[string]any{"playlist_id": plID})
	tracksEnv := gotPL["tracks"].(map[string]any)
	plItems := tracksEnv["items"].([]any)
	if len(plItems) != 2 {
		t.Fatalf("playlist tracks len = %d, want 2", len(plItems))
	}
	for i, raw := range plItems {
		m := raw.(map[string]any)
		if int(m["index"].(float64)) != i {
			t.Fatalf("track %d index = %v, want %d", i, m["index"], i)
		}
	}
}

func TestCUJ2_AlbumDiscoveryAndMissingPlayedWarnings(t *testing.T) {
	t.Run("all albums missing played emits warning without failing", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.OmitAlbumPlayed = true
		fake := testfake.New(opts)
		defer fake.Close()

		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		out, _ := callJSON(t, context.Background(), sess, "list_albums", map[string]any{
			"sort_by": "played_asc",
		})
		warnings, ok := out["warnings"].([]any)
		if !ok || len(warnings) == 0 {
			t.Fatalf("expected warnings when albums omit played, got %v", out["warnings"])
		}
		if !strings.Contains(warnings[0].(string), "list_tracks") {
			t.Fatalf("warning should mention list_tracks, got %q", warnings[0])
		}
	})

	t.Run("mixed played tracks honor include_null_played and warn", func(t *testing.T) {
		fake := testfake.New(sampleFakeOpts())
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		ctx := context.Background()

		// t-5 has play_count=2 and played=nil.
		excl, _ := callJSON(t, ctx, sess, "list_tracks", map[string]any{
			"played_state":  "played",
			"played_before": "2026-01-01",
		})
		exclIDs := collectIDs(excl["items"].([]any))
		if !slices.Equal(exclIDs, []string{"t-1", "t-3"}) {
			t.Fatalf("exclude null ids = %v, want [t-1 t-3]", exclIDs)
		}
		if w, ok := excl["warnings"].([]any); !ok || len(w) == 0 {
			t.Fatalf("expected missing_played warning, got %v", excl["warnings"])
		}

		incl, _ := callJSON(t, ctx, sess, "list_tracks", map[string]any{
			"played_state":        "played",
			"played_before":       "2026-01-01",
			"include_null_played": true,
		})
		inclIDs := collectIDs(incl["items"].([]any))
		if !slices.Equal(inclIDs, []string{"t-1", "t-3", "t-5"}) {
			t.Fatalf("include null ids = %v, want [t-1 t-3 t-5]", inclIDs)
		}
	})
}

func TestCUJ3_PreWriteVerifiedRemovePlaylistTracks(t *testing.T) {
	fake := testfake.New(sampleFakeOpts())
	defer fake.Close()
	sess, _ := startSession(t, fake.URL(), nil, nil, nil)
	ctx := context.Background()

	// Rejections must happen before calling updatePlaylist.
	cases := []struct {
		name string
		args map[string]any
	}{
		{"empty pairs", map[string]any{"playlist_id": "pl-1", "pairs": []any{}}},
		{"mismatch track_id", map[string]any{"playlist_id": "pl-1", "pairs": []map[string]any{{"index": 0, "track_id": "t-2"}}}},
		{"out of bounds", map[string]any{"playlist_id": "pl-1", "pairs": []map[string]any{{"index": 9, "track_id": "t-1"}}}},
		{"negative index", map[string]any{"playlist_id": "pl-1", "pairs": []map[string]any{{"index": -1, "track_id": "t-1"}}}},
		{"duplicate index", map[string]any{"playlist_id": "pl-1", "pairs": []map[string]any{{"index": 0, "track_id": "t-1"}, {"index": 0, "track_id": "t-1"}}}},
		{"readonly playlist", map[string]any{"playlist_id": "pl-ro", "pairs": []map[string]any{{"index": 0, "track_id": "t-1"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake.ResetRequests()
			callExpectError(t, ctx, sess, "remove_playlist_tracks", tc.args)
			for _, req := range fake.Requests() {
				if strings.HasSuffix(req.Path, "/updatePlaylist") {
					t.Fatalf("updatePlaylist must not be called on %s", tc.name)
				}
			}
		})
	}

	// Valid removal sends descending indices in a single updatePlaylist call.
	// pl-1 is [t-1, t-2, t-1, t-3]; remove index 0 (t-1) and index 2 (t-1) passed ascending.
	fake.ResetRequests()
	out, _ := callJSON(t, ctx, sess, "remove_playlist_tracks", map[string]any{
		"playlist_id": "pl-1",
		"pairs": []map[string]any{
			{"index": 0, "track_id": "t-1"},
			{"index": 2, "track_id": "t-1"},
		},
	})
	if int(out["removed_count"].(float64)) != 2 || out["playlist_id"] != "pl-1" {
		t.Fatalf("unexpected result: %v", out)
	}
	var updateReqs []testfake.RecordedRequest
	for _, req := range fake.Requests() {
		if strings.HasSuffix(req.Path, "/updatePlaylist") {
			updateReqs = append(updateReqs, req)
		}
	}
	if len(updateReqs) != 1 {
		t.Fatalf("expected 1 updatePlaylist call, got %d", len(updateReqs))
	}
	if got := updateReqs[0].Form["songIndexToRemove"]; !slices.Equal(got, []string{"2", "0"}) {
		t.Fatalf("songIndexToRemove = %v, want [2 0] descending", got)
	}
	pls := fake.SnapshotPlaylists()
	if !slices.Equal(pls[0].TrackIDs, []string{"t-2", "t-3"}) {
		t.Fatalf("remaining tracks = %v, want [t-2 t-3]", pls[0].TrackIDs)
	}
}

func TestCUJ4_OfflineStartupReadOnlyAndStartScanPermission(t *testing.T) {
	t.Run("offline server still lists tools with zero calls", func(t *testing.T) {
		sess, _ := startSession(t, "http://127.0.0.1:1", nil, nil, nil)
		res, err := sess.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		if len(res.Tools) != 33 {
			t.Fatalf("got %d tools, want 33", len(res.Tools))
		}
	})

	t.Run("read-only omits mutating tools and rejects calls", func(t *testing.T) {
		fake := testfake.New(sampleFakeOpts())
		defer fake.Close()

		sess, _ := startSession(t, fake.URL(), nil, &mcpserver.Options{ReadOnly: true}, nil)
		res, err := sess.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		if len(res.Tools) != 18 {
			t.Fatalf("read-only got %d tools, want 18", len(res.Tools))
		}
		for _, tool := range res.Tools {
			if !tool.Annotations.ReadOnlyHint {
				t.Fatalf("non-readonly tool %q exposed under --read-only", tool.Name)
			}
		}
		callExpectError(t, context.Background(), sess, "create_playlist", map[string]any{"name": "nope"})
		callExpectError(t, context.Background(), sess, "add_to_play_queue", map[string]any{"track_ids": []string{"t-1"}})
		callExpectError(t, context.Background(), sess, "remove_play_queue_tracks", map[string]any{"remove_before_current": true})
		callExpectError(t, context.Background(), sess, "start_scan", map[string]any{})
	})

	t.Run("start_scan Error 50 logs subsonic_error_code and succeeds when allowed", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.AllowStartScan = false
		fake := testfake.New(opts)
		defer fake.Close()

		sess, logs := startSession(t, fake.URL(), nil, nil, nil)
		msg := callExpectError(t, context.Background(), sess, "start_scan", map[string]any{})
		if !strings.Contains(msg, "permission denied (50)") {
			t.Fatalf("start_scan err = %q, want permission denied (50)", msg)
		}
		entries := logs.logEntries(t)
		if len(entries) == 0 {
			t.Fatalf("expected slog entry for start_scan")
		}
		last := entries[len(entries)-1]
		if int(last["subsonic_error_code"].(float64)) != 50 {
			t.Fatalf("subsonic_error_code = %v, want 50", last["subsonic_error_code"])
		}

		opts.AllowStartScan = true
		fake2 := testfake.New(opts)
		defer fake2.Close()
		sess2, _ := startSession(t, fake2.URL(), nil, nil, nil)
		out, _ := callJSON(t, context.Background(), sess2, "start_scan", map[string]any{})
		if out["ok"] != true || out["scanning"] != true || int(out["count"].(float64)) != 5 {
			t.Fatalf("unexpected start_scan result: %v", out)
		}
	})
}

func TestCUJ5_PlayQueueIndexBasedAndLegacy(t *testing.T) {
	t.Run("indexBasedQueue preserves duplicate index", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.IndexBasedQueue = true
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		ctx := context.Background()

		setOut, _ := callJSON(t, ctx, sess, "set_play_queue", map[string]any{
			"track_ids":     []string{"t-1", "t-2", "t-1"},
			"current_index": 2,
			"position_ms":   15000,
		})
		if int(setOut["queued_count"].(float64)) != 3 || int(setOut["effective_current_index"].(float64)) != 2 || setOut["effective_current_track_id"] != "t-1" {
			t.Fatalf("unexpected set_play_queue result: %v", setOut)
		}
		if _, hasNote := setOut["fallback_note"]; hasNote {
			t.Fatalf("indexBasedQueue must not set fallback_note: %v", setOut)
		}

		getOut, _ := callJSON(t, ctx, sess, "get_play_queue", map[string]any{})
		if int(getOut["current_index"].(float64)) != 2 || getOut["current_track_id"] != "t-1" || int64(getOut["position_ms"].(float64)) != 15000 {
			t.Fatalf("unexpected get_play_queue header: %v", getOut)
		}
		tracks := getOut["tracks"].(map[string]any)
		if tracks["route"] != "getPlayQueueByIndex" || int(tracks["total"].(float64)) != 3 {
			t.Fatalf("unexpected tracks envelope: %v", tracks)
		}

		// Delete succeeds with id omitted.
		delOut, _ := callJSON(t, ctx, sess, "delete_play_queue", map[string]any{})
		if delOut["ok"] != true {
			t.Fatalf("unexpected delete_play_queue result: %v", delOut)
		}
		if fake.SnapshotPlayQueue() != nil {
			t.Fatalf("expected queue cleared")
		}
	})

	t.Run("legacy savePlayQueue collapses duplicate current_index and reports fallback_note", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.IndexBasedQueue = false
		opts.RejectEmptySavePlayQueue = true
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		ctx := context.Background()

		setOut, _ := callJSON(t, ctx, sess, "set_play_queue", map[string]any{
			"track_ids":     []string{"t-1", "t-2", "t-1"},
			"current_index": 2,
		})
		if int(setOut["effective_current_index"].(float64)) != 0 || setOut["effective_current_track_id"] != "t-1" {
			t.Fatalf("expected collapse to index 0, got %v", setOut)
		}
		if note, _ := setOut["fallback_note"].(string); note == "" {
			t.Fatalf("expected fallback_note, got %v", setOut)
		}

		getOut, _ := callJSON(t, ctx, sess, "get_play_queue", map[string]any{})
		tracks := getOut["tracks"].(map[string]any)
		if tracks["route"] != "getPlayQueue" || int(getOut["current_index"].(float64)) != 0 {
			t.Fatalf("unexpected legacy get_play_queue: %v", getOut)
		}

		// RejectEmptySavePlayQueue returns uniform Error 10.
		errMsg := callExpectError(t, ctx, sess, "delete_play_queue", map[string]any{})
		if !strings.Contains(errMsg, "missing required parameter (10)") {
			t.Fatalf("delete_play_queue err = %q, want uniform Error 10", errMsg)
		}
	})

	t.Run("legacy missing current maps current_index to null", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.IndexBasedQueue = false
		opts.LegacyPlayQueueCurrentMissing = true
		opts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1"}, Current: "missing-track-id", Username: "alice"}
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)

		out, _ := callJSON(t, context.Background(), sess, "get_play_queue", map[string]any{})
		v, ok := out["current_index"]
		if !ok || v != nil {
			t.Fatalf("expected current_index: null, ok=%v val=%v", ok, v)
		}
	})

	for _, mode := range []string{"error70", "omit"} {
		t.Run("empty queue mode "+mode, func(t *testing.T) {
			opts := sampleFakeOpts()
			opts.EmptyPlayQueueMode = mode
			fake := testfake.New(opts)
			defer fake.Close()
			sess, _ := startSession(t, fake.URL(), nil, nil, nil)

			out, _ := callJSON(t, context.Background(), sess, "get_play_queue", map[string]any{})
			for _, key := range []string{"current_index", "current_track_id", "position_ms", "username", "changed"} {
				if v, ok := out[key]; !ok || v != nil {
					t.Fatalf("empty queue %s: ok=%v val=%v, want null", key, ok, v)
				}
			}
			tracks := out["tracks"].(map[string]any)
			if int(tracks["returned"].(float64)) != 0 || int(tracks["total"].(float64)) != 0 || tracks["has_more"] != false || int(tracks["scanned_count"].(float64)) != 0 {
				t.Fatalf("unexpected empty tracks envelope: %v", tracks)
			}
		})
	}

	t.Run("set_play_queue validation errors, empty clear, and omitted targets", func(t *testing.T) {
		fake := testfake.New(sampleFakeOpts())
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		ctx := context.Background()

		bad := []map[string]any{
			{},
			{"track_ids": nil},
			{"track_ids": []string{}, "current_index": 0},
			{"track_ids": []string{}, "current_track_id": "t-1"},
			{"track_ids": []string{}, "position_ms": 100},
			{"track_ids": []string{"t-1"}, "current_index": -1},
			{"track_ids": []string{"t-1"}, "current_index": 1},
			{"track_ids": []string{"t-1"}, "current_track_id": "nope"},
			{"track_ids": []string{"t-1"}, "current_index": 0, "current_track_id": "t-1"},
			{"track_ids": []string{"t-1"}, "current_index": 0, "position_ms": -5},
			{"track_ids": []string{"t-1"}, "position_ms": 100},
		}
		for i, args := range bad {
			fake.ResetRequests()
			callExpectError(t, ctx, sess, "set_play_queue", args)
			if reqs := fake.Requests(); len(reqs) != 0 {
				t.Fatalf("case %d made %d upstream requests on validation error, want 0", i, len(reqs))
			}
		}

		fake.ResetRequests()
		out, _ := callJSON(t, ctx, sess, "set_play_queue", map[string]any{"track_ids": []string{"t-1", "t-2"}})
		if int(out["queued_count"].(float64)) != 2 {
			t.Fatalf("unexpected result: %v", out)
		}
		reqs := fake.Requests()
		last := reqs[len(reqs)-1]
		if last.Form.Has("current") || last.Form.Has("currentIndex") || last.Form.Has("position") {
			t.Fatalf("expected current/currentIndex/position omitted, got %v", last.Form)
		}

		// Explicit empty track_ids clears an existing queue (indexed).
		clearOut, _ := callJSON(t, ctx, sess, "set_play_queue", map[string]any{"track_ids": []string{}})
		if len(clearOut) != 1 || int(clearOut["queued_count"].(float64)) != 0 {
			t.Fatalf("unexpected clear result: %v", clearOut)
		}
		if fake.SnapshotPlayQueue() != nil {
			t.Fatalf("expected queue cleared by set_play_queue([])")
		}
		last = fake.Requests()[len(fake.Requests())-1]
		if last.Form.Has("id") || last.Form.Has("currentIndex") || last.Form.Has("position") {
			t.Fatalf("expected empty savePlayQueueByIndex params, got %v", last.Form)
		}

		// Legacy empty clear succeeds when supported and surfaces Error 10 when rejected.
		legOpts := sampleFakeOpts()
		legOpts.IndexBasedQueue = false
		legOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1"}, Current: "t-1", Username: "alice"}
		legFake := testfake.New(legOpts)
		defer legFake.Close()
		legSess, _ := startSession(t, legFake.URL(), nil, nil, nil)
		legOut, _ := callJSON(t, ctx, legSess, "set_play_queue", map[string]any{"track_ids": []string{}})
		if len(legOut) != 1 || int(legOut["queued_count"].(float64)) != 0 {
			t.Fatalf("unexpected legacy clear result: %v", legOut)
		}
		if legFake.SnapshotPlayQueue() != nil {
			t.Fatalf("expected legacy queue cleared by set_play_queue([])")
		}

		legOpts.RejectEmptySavePlayQueue = true
		legRejectFake := testfake.New(legOpts)
		defer legRejectFake.Close()
		legRejectSess, _ := startSession(t, legRejectFake.URL(), nil, nil, nil)
		errMsg := callExpectError(t, ctx, legRejectSess, "set_play_queue", map[string]any{"track_ids": []string{}})
		if !strings.Contains(errMsg, "missing required parameter (10)") {
			t.Fatalf("legacy set_play_queue([]) err = %q, want uniform Error 10", errMsg)
		}
	})
}

func TestAllReadToolsAndPagination(t *testing.T) {
	opts := sampleFakeOpts()
	opts.GonicEmptyTimestamps = true
	opts.ClampPageSize = 2
	// Add > 500 tracks to a playlist to prove collection tools allow offset > 500.
	plTracks := make([]string, 505)
	for i := range plTracks {
		plTracks[i] = "t-1"
	}
	opts.Playlists = append(opts.Playlists, testfake.Playlist{ID: "pl-big", Name: "Big", TrackIDs: plTracks})

	fake := testfake.New(opts)
	defer fake.Close()
	sess, _ := startSession(t, fake.URL(), nil, &mcpserver.Options{DefaultMusicFolderID: "1"}, nil)
	ctx := context.Background()

	// get_server_info
	info, _ := callJSON(t, ctx, sess, "get_server_info", map[string]any{})
	if info["open_subsonic"] != true || info["type"] != "testfake" {
		t.Fatalf("unexpected server_info: %v", info)
	}
	if len(info["extensions"].([]any)) != 2 {
		t.Fatalf("expected 2 extensions, got %v", info["extensions"])
	}

	// list_music_folders & list_genres & get_scan_status
	folders, _ := callJSON(t, ctx, sess, "list_music_folders", map[string]any{})
	if len(folders["folders"].([]any)) != 2 {
		t.Fatalf("folders = %v", folders)
	}
	genres, _ := callJSON(t, ctx, sess, "list_genres", map[string]any{})
	if len(genres["genres"].([]any)) != 2 {
		t.Fatalf("genres = %v", genres)
	}
	scan, _ := callJSON(t, ctx, sess, "get_scan_status", map[string]any{})
	if scan["scanning"] != false || int(scan["count"].(float64)) != 5 {
		t.Fatalf("scan = %v", scan)
	}

	// get_track (full default, custom fields, empty fields rejected)
	tr, _ := callJSON(t, ctx, sess, "get_track", map[string]any{"track_id": "t-1"})
	if tr["suffix"] != "flac" || tr["id"] != "t-1" {
		t.Fatalf("get_track full default = %v", tr)
	}
	trCustom, _ := callJSON(t, ctx, sess, "get_track", map[string]any{"track_id": "t-2", "fields": []string{"title", "played"}})
	if trCustom["id"] != "t-2" || trCustom["played"] != nil {
		t.Fatalf("get_track custom Gonic null = %v", trCustom)
	}
	if _, ok := trCustom["suffix"]; ok {
		t.Fatalf("custom fields leaked suffix: %v", trCustom)
	}
	callExpectError(t, ctx, sess, "get_track", map[string]any{"track_id": "t-1", "fields": []string{}})

	// get_album & get_artist
	al, _ := callJSON(t, ctx, sess, "get_album", map[string]any{"album_id": "al-1", "track_fields": []string{"title"}})
	if al["id"] != "al-1" || len(al["tracks"].([]any)) != 3 {
		t.Fatalf("get_album = %v", al)
	}
	ar, _ := callJSON(t, ctx, sess, "get_artist", map[string]any{"artist_id": "ar-1", "album_fields": []string{"name"}})
	if ar["id"] != "ar-1" || len(ar["albums"].([]any)) != 1 {
		t.Fatalf("get_artist = %v", ar)
	}

	// OPENSUBSONIC_MUSIC_FOLDER_ID default applies on search3, cleared by "", ignored on ID-scoped, error on explicit ID-scoped.
	defTracks, _ := callJSON(t, ctx, sess, "list_tracks", map[string]any{})
	if int(defTracks["total"].(float64)) != 3 {
		t.Fatalf("default folder=1 expected 3 tracks, got %v", defTracks)
	}
	allTracks, _ := callJSON(t, ctx, sess, "list_tracks", map[string]any{"music_folder_id": ""})
	if int(allTracks["total"].(float64)) != 5 {
		t.Fatalf("cleared folder expected 5 tracks, got %v", allTracks)
	}
	idScopedOK, _ := callJSON(t, ctx, sess, "list_tracks", map[string]any{"album_id": "al-2"})
	if int(idScopedOK["total"].(float64)) != 2 {
		t.Fatalf("ID-scoped with env default ignored expected 2 tracks, got %v", idScopedOK)
	}
	callExpectError(t, ctx, sess, "list_tracks", map[string]any{"album_id": "al-2", "music_folder_id": "1"})

	// Multi-page random returns has_more: false and total.
	randOut, _ := callJSON(t, ctx, sess, "list_tracks", map[string]any{
		"music_folder_id": "",
		"min_rating":      2,
		"sort_by":         "random",
		"limit":           2,
	})
	if randOut["has_more"] != false || randOut["total"] == nil {
		t.Fatalf("multi-page random expected has_more=false and total, got %v", randOut)
	}

	// list_artists starred + search3
	arStar, _ := callJSON(t, ctx, sess, "list_artists", map[string]any{"starred": true})
	if arStar["route"] != "getStarred2" || int(arStar["total"].(float64)) != 1 {
		t.Fatalf("list_artists starred = %v", arStar)
	}
	arAll, _ := callJSON(t, ctx, sess, "list_artists", map[string]any{"music_folder_id": ""})
	if arAll["route"] != "search3" || int(arAll["total"].(float64)) != 2 {
		t.Fatalf("list_artists search3 = %v", arAll)
	}

	// list_playlists local slice pagination
	pls, _ := callJSON(t, ctx, sess, "list_playlists", map[string]any{"limit": 2, "offset": 0})
	if pls["route"] != "getPlaylists" || int(pls["total"].(float64)) != 3 || pls["has_more"] != true {
		t.Fatalf("list_playlists = %v", pls)
	}

	// get_playlist allows offset > 500
	bigPL, _ := callJSON(t, ctx, sess, "get_playlist", map[string]any{"playlist_id": "pl-big", "limit": 10, "offset": 502})
	bigTracks := bigPL["tracks"].(map[string]any)
	if int(bigTracks["returned"].(float64)) != 3 || bigTracks["has_more"] != false {
		t.Fatalf("big playlist offset=502 = %v", bigTracks)
	}
	firstBig := bigTracks["items"].([]any)[0].(map[string]any)
	if int(firstBig["index"].(float64)) != 502 {
		t.Fatalf("expected global index 502, got %v", firstBig["index"])
	}
}

func TestWriteToolsValidationBatchCapsAndErrors(t *testing.T) {
	fake := testfake.New(sampleFakeOpts())
	defer fake.Close()
	sess, _ := startSession(t, fake.URL(), nil, nil, nil)
	ctx := context.Background()

	ids501 := make([]string, 501)
	pairs501 := make([]map[string]any, 501)
	for i := range ids501 {
		ids501[i] = "t-1"
		pairs501[i] = map[string]any{"index": i, "track_id": "t-1"}
	}
	ids200 := make([]string, 200)
	ids101 := make([]string, 101)
	for i := range ids200 {
		ids200[i] = "t-1"
	}
	for i := range ids101 {
		ids101[i] = "ar-1"
	}

	// Batch caps (including combined sum for set_star/remove_star).
	callExpectError(t, ctx, sess, "create_playlist", map[string]any{"name": "too big", "track_ids": ids501})
	callExpectError(t, ctx, sess, "add_playlist_tracks", map[string]any{"playlist_id": "pl-1", "track_ids": ids501})
	callExpectError(t, ctx, sess, "remove_playlist_tracks", map[string]any{"playlist_id": "pl-1", "pairs": pairs501})
	callExpectError(t, ctx, sess, "set_play_queue", map[string]any{"track_ids": ids501})
	callExpectError(t, ctx, sess, "set_star", map[string]any{"track_ids": ids200, "album_ids": ids200, "artist_ids": ids101})
	callExpectError(t, ctx, sess, "remove_star", map[string]any{"track_ids": ids200, "album_ids": ids200, "artist_ids": ids101})

	// create_playlist: whitespace name, playlist_id rejected, untrimmed name preserved, omitted id error.
	callExpectError(t, ctx, sess, "create_playlist", map[string]any{"name": "   "})
	callExpectError(t, ctx, sess, "create_playlist", map[string]any{"name": "bad", "playlist_id": "pl-1"})
	cp, _ := callJSON(t, ctx, sess, "create_playlist", map[string]any{"name": "  Keep Spaces  "})
	if cp["name"] != "  Keep Spaces  " {
		t.Fatalf("expected untrimmed name preserved, got %q", cp["name"])
	}
	noIDOpts := sampleFakeOpts()
	noIDOpts.OmitCreatePlaylistID = true
	fakeNoID := testfake.New(noIDOpts)
	defer fakeNoID.Close()
	sessNoID, _ := startSession(t, fakeNoID.URL(), nil, nil, nil)
	callExpectError(t, ctx, sessNoID, "create_playlist", map[string]any{"name": "missing id"})

	// add_playlist_tracks validation + Error 50.
	callExpectError(t, ctx, sess, "add_playlist_tracks", map[string]any{"playlist_id": "pl-1", "track_ids": []string{}})
	callExpectError(t, ctx, sess, "add_playlist_tracks", map[string]any{"playlist_id": "pl-1", "track_ids": []string{"  "}})
	err50 := callExpectError(t, ctx, sess, "add_playlist_tracks", map[string]any{"playlist_id": "pl-ro", "track_ids": []string{"t-2"}})
	if !strings.Contains(err50, "permission denied (50)") {
		t.Fatalf("add_playlist_tracks err = %q, want Error 50", err50)
	}
	added, _ := callJSON(t, ctx, sess, "add_playlist_tracks", map[string]any{"playlist_id": "pl-1", "track_ids": []string{"t-4"}})
	if int(added["added_count"].(float64)) != 1 {
		t.Fatalf("added = %v", added)
	}

	// update_playlist_metadata: all-omitted, whitespace name, comment="" clears while omit preserves, Error 50.
	callExpectError(t, ctx, sess, "update_playlist_metadata", map[string]any{"playlist_id": "pl-1"})
	callExpectError(t, ctx, sess, "update_playlist_metadata", map[string]any{"playlist_id": "pl-1", "name": "   "})
	err50Upd := callExpectError(t, ctx, sess, "update_playlist_metadata", map[string]any{"playlist_id": "pl-ro", "public": true})
	if !strings.Contains(err50Upd, "permission denied (50)") {
		t.Fatalf("update_playlist_metadata err = %q, want Error 50", err50Upd)
	}
	callJSON(t, ctx, sess, "update_playlist_metadata", map[string]any{"playlist_id": "pl-1", "name": "Renamed"})
	if pls := fake.SnapshotPlaylists(); pls[0].Comment != "initial comment" || pls[0].Name != "Renamed" {
		t.Fatalf("omit comment should preserve comment, got %+v", pls[0])
	}
	callJSON(t, ctx, sess, "update_playlist_metadata", map[string]any{"playlist_id": "pl-1", "comment": ""})
	if pls := fake.SnapshotPlaylists(); pls[0].Comment != "" {
		t.Fatalf("comment:\"\" should clear comment, got %q", pls[0].Comment)
	}

	// delete_playlist: Error 50 on readonly, succeeds on writable.
	err50Del := callExpectError(t, ctx, sess, "delete_playlist", map[string]any{"playlist_id": "pl-ro"})
	if !strings.Contains(err50Del, "permission denied (50)") {
		t.Fatalf("delete_playlist err = %q, want Error 50", err50Del)
	}
	callJSON(t, ctx, sess, "delete_playlist", map[string]any{"playlist_id": cp["playlist_id"]})

	// set_star / remove_star.
	callExpectError(t, ctx, sess, "set_star", map[string]any{})
	callExpectError(t, ctx, sess, "remove_star", map[string]any{})
	callJSON(t, ctx, sess, "set_star", map[string]any{"track_ids": []string{"t-2"}, "album_ids": []string{"al-2"}, "artist_ids": []string{"ar-2"}})
	trStars, alStars, arStars := fake.SnapshotStars()
	if !slices.Contains(trStars, "t-2") || !slices.Contains(alStars, "al-2") || !slices.Contains(arStars, "ar-2") {
		t.Fatalf("unexpected stars: tr=%v al=%v ar=%v", trStars, alStars, arStars)
	}
	callJSON(t, ctx, sess, "remove_star", map[string]any{"track_ids": []string{"t-2"}})
	trStars, _, _ = fake.SnapshotStars()
	if slices.Contains(trStars, "t-2") {
		t.Fatalf("t-2 should be unstarred")
	}

	// set_rating / remove_rating.
	callExpectError(t, ctx, sess, "set_rating", map[string]any{"target_type": "track", "target_id": "t-2", "rating": 0})
	callExpectError(t, ctx, sess, "set_rating", map[string]any{"target_type": "track", "target_id": "t-2", "rating": 6})
	callExpectError(t, ctx, sess, "set_rating", map[string]any{"target_type": "podcast", "target_id": "t-2", "rating": 3})
	callJSON(t, ctx, sess, "set_rating", map[string]any{"target_type": "track", "target_id": "t-2", "rating": 5})
	if r := fake.SnapshotRatings()["t-2"]; r != 5 {
		t.Fatalf("rating t-2 = %d, want 5", r)
	}
	callJSON(t, ctx, sess, "remove_rating", map[string]any{"target_type": "track", "target_id": "t-2"})
	if r := fake.SnapshotRatings()["t-2"]; r != 0 {
		t.Fatalf("rating t-2 after remove = %d, want 0", r)
	}

	// set_scrobble.
	callExpectError(t, ctx, sess, "set_scrobble", map[string]any{"track_id": "t-1", "mode": "now_playing", "played_at": "2026-01-01T00:00:00Z"})
	callExpectError(t, ctx, sess, "set_scrobble", map[string]any{"track_id": "t-1", "mode": "played", "played_at": "1969-12-31T23:59:59Z"})
	callExpectError(t, ctx, sess, "set_scrobble", map[string]any{"track_id": "t-1", "mode": "invalid"})
	callJSON(t, ctx, sess, "set_scrobble", map[string]any{"track_id": "t-1", "mode": "now_playing"})
	callJSON(t, ctx, sess, "set_scrobble", map[string]any{"track_id": "t-1", "mode": "played"})
	future := time.Date(2030, 5, 6, 7, 8, 9, 500_000_000, time.UTC)
	callJSON(t, ctx, sess, "set_scrobble", map[string]any{"track_id": "t-2", "mode": "played", "played_at": future.Format(time.RFC3339Nano)})
	scrobbles := fake.SnapshotScrobbles()
	if len(scrobbles) != 3 {
		t.Fatalf("expected 3 scrobbles, got %+v", scrobbles)
	}
	if scrobbles[0].Submission || scrobbles[0].Time != nil {
		t.Fatalf("now_playing scrobble = %+v", scrobbles[0])
	}
	if !scrobbles[1].Submission || scrobbles[1].Time != nil {
		t.Fatalf("played without time = %+v", scrobbles[1])
	}
	if !scrobbles[2].Submission || scrobbles[2].Time == nil || *scrobbles[2].Time != future.UnixMilli() {
		t.Fatalf("played with future time = %+v, want %d", scrobbles[2], future.UnixMilli())
	}
}

func TestAddToPlayQueue(t *testing.T) {
	t.Run("validation errors make zero upstream calls", func(t *testing.T) {
		fake := testfake.New(sampleFakeOpts())
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		ctx := context.Background()

		ids501 := make([]string, 501)
		for i := range ids501 {
			ids501[i] = "t-1"
		}
		albums51 := make([]string, 51)
		for i := range albums51 {
			albums51[i] = "al-1"
		}

		cases := []struct {
			name string
			args map[string]any
		}{
			{"neither set", map[string]any{}},
			{"both set", map[string]any{"track_ids": []string{"t-1"}, "album_ids": []string{"al-1"}}},
			{"empty track_ids", map[string]any{"track_ids": []string{}}},
			{"empty album_ids", map[string]any{"album_ids": []string{}}},
			{"blank track_id", map[string]any{"track_ids": []string{"  "}}},
			{"blank album_id", map[string]any{"album_ids": []string{"  "}}},
			{"track_ids over 500", map[string]any{"track_ids": ids501}},
			{"album_ids over 50", map[string]any{"album_ids": albums51}},
			{"invalid position", map[string]any{"track_ids": []string{"t-1"}, "position": "prepend"}},
			{"empty string position", map[string]any{"track_ids": []string{"t-1"}, "position": ""}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fake.ResetRequests()
				callExpectError(t, ctx, sess, "add_to_play_queue", tc.args)
				if reqs := fake.Requests(); len(reqs) != 0 {
					t.Fatalf("expected 0 upstream calls, got %d: %+v", len(reqs), reqs)
				}
			})
		}
	})

	t.Run("album_ids resolution, caching, and fail-fast errors", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.Albums = append(opts.Albums, testfake.Album{ID: "al-empty", Name: "Empty", Artist: "Alpha Band", ArtistID: "ar-1"})
		// Add a large album (260 tracks) so passing it twice exceeds 500 resolved tracks.
		opts.Albums = append(opts.Albums, testfake.Album{ID: "al-big", Name: "Big", Artist: "Alpha Band", ArtistID: "ar-1", SongCount: 260})
		for i := 0; i < 260; i++ {
			opts.Songs = append(opts.Songs, testfake.Song{
				ID:      fmt.Sprintf("tb-%d", i),
				Title:   fmt.Sprintf("Big %d", i),
				AlbumID: "al-big",
			})
		}
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		ctx := context.Background()

		// Multiple albums + duplicate album_id deduplicates getAlbum HTTP call while expanding twice in order.
		fake.ResetRequests()
		out, _ := callJSON(t, ctx, sess, "add_to_play_queue", map[string]any{
			"album_ids": []string{"al-2", "al-1", "al-2"},
		})
		if int(out["added_count"].(float64)) != 7 || int(out["queued_count"].(float64)) != 7 || int(out["inserted_at_index"].(float64)) != 0 {
			t.Fatalf("unexpected album add output: %v", out)
		}
		if int(out["effective_current_index"].(float64)) != 0 || out["effective_current_track_id"] != "t-4" {
			t.Fatalf("expected active track t-4 at index 0, got %v", out)
		}
		wantOrder := []string{"t-4", "t-5", "t-1", "t-2", "t-3", "t-4", "t-5"}
		if got := fake.SnapshotPlayQueue().TrackIDs; !slices.Equal(got, wantOrder) {
			t.Fatalf("queue = %v, want %v", got, wantOrder)
		}
		getAlbumCalls := 0
		for _, req := range fake.Requests() {
			if strings.HasSuffix(req.Path, "/getAlbum") {
				getAlbumCalls++
			}
		}
		if getAlbumCalls != 2 {
			t.Fatalf("expected 2 getAlbum calls (deduped al-2), got %d", getAlbumCalls)
		}

		// Missing album, empty album, and >500 resolved tracks all fail fast with zero savePlayQueueByIndex calls.
		for _, tc := range []struct {
			name   string
			albums []string
			want   string
		}{
			{"missing album", []string{"al-1", "al-missing"}, "not found (70)"},
			{"empty album", []string{"al-empty"}, "no tracks"},
			{"over 500 resolved tracks", []string{"al-big", "al-big"}, "500"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fake.ResetRequests()
				msg := callExpectError(t, ctx, sess, "add_to_play_queue", map[string]any{"album_ids": tc.albums})
				if !strings.Contains(msg, tc.want) {
					t.Fatalf("err = %q, want substring %q", msg, tc.want)
				}
				for _, req := range fake.Requests() {
					if strings.HasSuffix(req.Path, "/savePlayQueueByIndex") {
						t.Fatalf("savePlayQueueByIndex must not be called on %s", tc.name)
					}
				}
			})
		}
	})

	t.Run("queue state matrix on indexed and legacy servers", func(t *testing.T) {
		ctx := context.Background()

		// Empty queue (error70 and omit) on both append and next sets current_index=0 and omits position.
		for _, mode := range []string{"error70", "omit"} {
			for _, pos := range []string{"append", "next"} {
				t.Run("empty "+mode+" "+pos, func(t *testing.T) {
					opts := sampleFakeOpts()
					opts.EmptyPlayQueueMode = mode
					fake := testfake.New(opts)
					defer fake.Close()
					sess, _ := startSession(t, fake.URL(), nil, nil, nil)

					out, _ := callJSON(t, ctx, sess, "add_to_play_queue", map[string]any{
						"track_ids": []string{"t-2", "t-3"},
						"position":  pos,
					})
					if int(out["inserted_at_index"].(float64)) != 0 || int(out["effective_current_index"].(float64)) != 0 || out["effective_current_track_id"] != "t-2" {
						t.Fatalf("unexpected result: %v", out)
					}
					pq := fake.SnapshotPlayQueue()
					if pq.Position != nil || pq.CurrentIndex == nil || *pq.CurrentIndex != 0 {
						t.Fatalf("expected currentIndex=0 and nil position, got %+v", pq)
					}
				})
			}
		}

		// Non-empty queue append & next preserving active track and position (indexed).
		idx := 1
		posMS := int64(42000)
		opts := sampleFakeOpts()
		opts.IndexBasedQueue = true
		opts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2", "t-3"}, CurrentIndex: &idx, Position: &posMS, Username: "alice"}
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)

		appOut, _ := callJSON(t, ctx, sess, "add_to_play_queue", map[string]any{"track_ids": []string{"t-4"}})
		if int(appOut["inserted_at_index"].(float64)) != 3 || int(appOut["queued_count"].(float64)) != 4 || int(appOut["effective_current_index"].(float64)) != 1 {
			t.Fatalf("append out = %v", appOut)
		}
		pq := fake.SnapshotPlayQueue()
		if !slices.Equal(pq.TrackIDs, []string{"t-1", "t-2", "t-3", "t-4"}) || pq.Position == nil || *pq.Position != 42000 || *pq.CurrentIndex != 1 {
			t.Fatalf("after append pq = %+v", pq)
		}

		nextOut, _ := callJSON(t, ctx, sess, "add_to_play_queue", map[string]any{"track_ids": []string{"t-5"}, "position": "next"})
		if int(nextOut["inserted_at_index"].(float64)) != 2 || int(nextOut["queued_count"].(float64)) != 5 || int(nextOut["effective_current_index"].(float64)) != 1 {
			t.Fatalf("next out = %v", nextOut)
		}
		pq = fake.SnapshotPlayQueue()
		if !slices.Equal(pq.TrackIDs, []string{"t-1", "t-2", "t-5", "t-3", "t-4"}) || *pq.Position != 42000 || *pq.CurrentIndex != 1 {
			t.Fatalf("after next pq = %+v", pq)
		}

		// Non-empty queue with no active track: append keeps unset, next inserts at index 0 leaving unset.
		noCurOpts := sampleFakeOpts()
		noCurOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2"}, Username: "alice"}
		noCurFake := testfake.New(noCurOpts)
		defer noCurFake.Close()
		noCurSess, _ := startSession(t, noCurFake.URL(), nil, nil, nil)

		noCurApp, _ := callJSON(t, ctx, noCurSess, "add_to_play_queue", map[string]any{"track_ids": []string{"t-3"}})
		if _, has := noCurApp["effective_current_index"]; has {
			t.Fatalf("expected no effective_current_index: %v", noCurApp)
		}
		noCurNext, _ := callJSON(t, ctx, noCurSess, "add_to_play_queue", map[string]any{"track_ids": []string{"t-4"}, "position": "next"})
		if int(noCurNext["inserted_at_index"].(float64)) != 0 {
			t.Fatalf("expected insert at 0 when no active track: %v", noCurNext)
		}
		if _, has := noCurNext["effective_current_index"]; has {
			t.Fatalf("expected no effective_current_index on next without active track: %v", noCurNext)
		}
		if got := noCurFake.SnapshotPlayQueue().TrackIDs; !slices.Equal(got, []string{"t-4", "t-1", "t-2", "t-3"}) {
			t.Fatalf("noCur queue = %v", got)
		}

		// Legacy server: append/next preserve current/position, duplicate current emits fallback_note,
		// and LegacyPlayQueueCurrentMissing inserts at 0 leaving current unset.
		legOpts := sampleFakeOpts()
		legOpts.IndexBasedQueue = false
		legPos := int64(9000)
		legOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2"}, Current: "t-2", Position: &legPos, Username: "alice"}
		legFake := testfake.New(legOpts)
		defer legFake.Close()
		legSess, _ := startSession(t, legFake.URL(), nil, nil, nil)

		legNext, _ := callJSON(t, ctx, legSess, "add_to_play_queue", map[string]any{"track_ids": []string{"t-3"}, "position": "next"})
		if int(legNext["inserted_at_index"].(float64)) != 2 || legNext["effective_current_track_id"] != "t-2" || int(legNext["effective_current_index"].(float64)) != 1 {
			t.Fatalf("legacy next = %v", legNext)
		}
		if legPQ := legFake.SnapshotPlayQueue(); !slices.Equal(legPQ.TrackIDs, []string{"t-1", "t-2", "t-3"}) || legPQ.Current != "t-2" || legPQ.Position == nil || *legPQ.Position != 9000 {
			t.Fatalf("legacy pq = %+v", legPQ)
		}

		// Insert a duplicate of active track "t-2" at index 0 when current is missing -> inserts at 0 unset.
		missOpts := sampleFakeOpts()
		missOpts.IndexBasedQueue = false
		missOpts.LegacyPlayQueueCurrentMissing = true
		missOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2"}, Current: "missing", Username: "alice"}
		missFake := testfake.New(missOpts)
		defer missFake.Close()
		missSess, _ := startSession(t, missFake.URL(), nil, nil, nil)

		missOut, _ := callJSON(t, ctx, missSess, "add_to_play_queue", map[string]any{"track_ids": []string{"t-4"}, "position": "next"})
		if int(missOut["inserted_at_index"].(float64)) != 0 {
			t.Fatalf("legacy missing current next = %v", missOut)
		}
		if missPQ := missFake.SnapshotPlayQueue(); !slices.Equal(missPQ.TrackIDs, []string{"t-4", "t-1", "t-2"}) || missPQ.Current != "" {
			t.Fatalf("legacy missing current pq = %+v", missPQ)
		}

		// Resulting total queue length may exceed 500 tracks.
		largeExisting := make([]string, 495)
		for i := range largeExisting {
			largeExisting[i] = "t-1"
		}
		bigOpts := sampleFakeOpts()
		bigOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: largeExisting, Username: "alice"}
		bigFake := testfake.New(bigOpts)
		defer bigFake.Close()
		bigSess, _ := startSession(t, bigFake.URL(), nil, nil, nil)

		addTen := []string{"t-2", "t-2", "t-2", "t-2", "t-2", "t-3", "t-3", "t-3", "t-3", "t-3"}
		bigOut, _ := callJSON(t, ctx, bigSess, "add_to_play_queue", map[string]any{"track_ids": addTen})
		if int(bigOut["queued_count"].(float64)) != 505 || int(bigOut["inserted_at_index"].(float64)) != 495 {
			t.Fatalf("expected 505 total queued tracks, got %v", bigOut)
		}
	})

	t.Run("playQueueMu serializes concurrent writes without blocking get_play_queue", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1"}, Username: "alice"}
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)

		inFirstSave := make(chan struct{})
		releaseFirst := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseFirst) }) }
		defer release()

		var saveCalls atomic.Int32
		fake.SetHook(func(endpoint string, _ *http.Request) {
			if endpoint == "savePlayQueueByIndex" {
				if saveCalls.Add(1) == 1 {
					close(inFirstSave)
					<-releaseFirst
				}
			}
		})

		ctx := context.Background()
		errCh := make(chan error, 2)
		go func() {
			_, err := sess.CallTool(ctx, &mcp.CallToolParams{
				Name:      "add_to_play_queue",
				Arguments: map[string]any{"track_ids": []string{"t-2"}},
			})
			errCh <- err
		}()
		<-inFirstSave

		go func() {
			_, err := sess.CallTool(ctx, &mcp.CallToolParams{
				Name:      "add_to_play_queue",
				Arguments: map[string]any{"track_ids": []string{"t-3"}},
			})
			errCh <- err
		}()

		// get_play_queue must not block on playQueueMu while add_to_play_queue holds it.
		gotPQ, _ := callJSON(t, ctx, sess, "get_play_queue", map[string]any{})
		if gotPQ["tracks"] == nil {
			t.Fatalf("get_play_queue returned %v", gotPQ)
		}
		if saveCalls.Load() != 1 {
			t.Fatalf("concurrent add_to_play_queue bypassed playQueueMu: saveCalls=%d", saveCalls.Load())
		}

		release()
		for i := 0; i < 2; i++ {
			if err := <-errCh; err != nil {
				t.Fatalf("concurrent add_to_play_queue error: %v", err)
			}
		}
		finalIDs := fake.SnapshotPlayQueue().TrackIDs
		if len(finalIDs) != 3 || !slices.Contains(finalIDs, "t-1") || !slices.Contains(finalIDs, "t-2") || !slices.Contains(finalIDs, "t-3") {
			t.Fatalf("expected all 3 tracks preserved across concurrent adds, got %v", finalIDs)
		}
	})
}

func TestRemovePlayQueueTracks(t *testing.T) {
	t.Run("validation errors make zero upstream calls", func(t *testing.T) {
		fake := testfake.New(sampleFakeOpts())
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		ctx := context.Background()

		pairs501 := make([]map[string]any, 501)
		for i := range pairs501 {
			pairs501[i] = map[string]any{"index": i, "track_id": "t-1"}
		}

		cases := []struct {
			name string
			args map[string]any
		}{
			{"neither set", map[string]any{}},
			{"both set", map[string]any{"pairs": []map[string]any{{"index": 0, "track_id": "t-1"}}, "remove_before_current": true}},
			{"empty pairs", map[string]any{"pairs": []any{}}},
			{"negative index", map[string]any{"pairs": []map[string]any{{"index": -1, "track_id": "t-1"}}}},
			{"blank track_id", map[string]any{"pairs": []map[string]any{{"index": 0, "track_id": "  "}}}},
			{"duplicate index", map[string]any{"pairs": []map[string]any{{"index": 0, "track_id": "t-1"}, {"index": 0, "track_id": "t-1"}}}},
			{"pairs over 500", map[string]any{"pairs": pairs501}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fake.ResetRequests()
				callExpectError(t, ctx, sess, "remove_play_queue_tracks", tc.args)
				if reqs := fake.Requests(); len(reqs) != 0 {
					t.Fatalf("expected 0 upstream calls, got %d: %+v", len(reqs), reqs)
				}
			})
		}
	})

	t.Run("pre-write verification rejects mismatch, bounds, and active track", func(t *testing.T) {
		idx := 1
		posMS := int64(30000)
		opts := sampleFakeOpts()
		opts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2", "t-3"}, CurrentIndex: &idx, Position: &posMS, Username: "alice"}
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		ctx := context.Background()

		for _, tc := range []struct {
			name string
			args map[string]any
			want string
		}{
			{"out of bounds", map[string]any{"pairs": []map[string]any{{"index": 3, "track_id": "t-1"}}}, "out of bounds"},
			{"track mismatch", map[string]any{"pairs": []map[string]any{{"index": 0, "track_id": "t-2"}}}, `expected "t-2", found "t-1"`},
			{"active track rejected", map[string]any{"pairs": []map[string]any{{"index": 1, "track_id": "t-2"}}}, "currently active"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fake.ResetRequests()
				msg := callExpectError(t, ctx, sess, "remove_play_queue_tracks", tc.args)
				if !strings.Contains(msg, tc.want) {
					t.Fatalf("err = %q, want substring %q", msg, tc.want)
				}
				for _, req := range fake.Requests() {
					if strings.HasSuffix(req.Path, "/savePlayQueueByIndex") {
						t.Fatalf("savePlayQueueByIndex must not be called on %s", tc.name)
					}
				}
			})
		}

		// Legacy duplicate tracks: active first occurrence rejected, non-active duplicate succeeds.
		legOpts := sampleFakeOpts()
		legOpts.IndexBasedQueue = false
		legPos := int64(12000)
		legOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2", "t-1"}, Current: "t-1", Position: &legPos, Username: "alice"}
		legFake := testfake.New(legOpts)
		defer legFake.Close()
		legSess, _ := startSession(t, legFake.URL(), nil, nil, nil)

		legFake.ResetRequests()
		msg := callExpectError(t, ctx, legSess, "remove_play_queue_tracks", map[string]any{
			"pairs": []map[string]any{{"index": 0, "track_id": "t-1"}},
		})
		if !strings.Contains(msg, "currently active") {
			t.Fatalf("expected active track rejection on legacy index 0, got %q", msg)
		}
		for _, req := range legFake.Requests() {
			if strings.HasSuffix(req.Path, "/savePlayQueue") {
				t.Fatalf("savePlayQueue must not be called on active track rejection")
			}
		}

		okOut, _ := callJSON(t, ctx, legSess, "remove_play_queue_tracks", map[string]any{
			"pairs": []map[string]any{{"index": 2, "track_id": "t-1"}},
		})
		if int(okOut["removed_count"].(float64)) != 1 || int(okOut["queued_count"].(float64)) != 2 || int(okOut["effective_current_index"].(float64)) != 0 {
			t.Fatalf("legacy duplicate removal out = %v", okOut)
		}
		if pq := legFake.SnapshotPlayQueue(); !slices.Equal(pq.TrackIDs, []string{"t-1", "t-2"}) || pq.Current != "t-1" || pq.Position == nil || *pq.Position != 12000 {
			t.Fatalf("legacy pq after removal = %+v", pq)
		}
	})

	t.Run("remove_before_current on indexed and legacy servers", func(t *testing.T) {
		ctx := context.Background()

		// Empty queue fails fast.
		emptyFake := testfake.New(sampleFakeOpts())
		defer emptyFake.Close()
		emptySess, _ := startSession(t, emptyFake.URL(), nil, nil, nil)
		callExpectError(t, ctx, emptySess, "remove_play_queue_tracks", map[string]any{"remove_before_current": true})

		// Non-empty queue with no active track fails fast.
		noCurOpts := sampleFakeOpts()
		noCurOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2"}, Username: "alice"}
		noCurFake := testfake.New(noCurOpts)
		defer noCurFake.Close()
		noCurSess, _ := startSession(t, noCurFake.URL(), nil, nil, nil)
		callExpectError(t, ctx, noCurSess, "remove_play_queue_tracks", map[string]any{"remove_before_current": true})

		// current_index == 0 is a 0-write no-op.
		zero := 0
		zeroOpts := sampleFakeOpts()
		zeroOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2"}, CurrentIndex: &zero, Username: "alice"}
		zeroFake := testfake.New(zeroOpts)
		defer zeroFake.Close()
		zeroSess, _ := startSession(t, zeroFake.URL(), nil, nil, nil)
		callJSON(t, ctx, zeroSess, "get_server_info", map[string]any{})
		zeroFake.ResetRequests()
		noopOut, _ := callJSON(t, ctx, zeroSess, "remove_play_queue_tracks", map[string]any{"remove_before_current": true})
		if int(noopOut["removed_count"].(float64)) != 0 || int(noopOut["queued_count"].(float64)) != 2 || int(noopOut["effective_current_index"].(float64)) != 0 || noopOut["effective_current_track_id"] != "t-1" {
			t.Fatalf("noop out = %v", noopOut)
		}
		for _, req := range zeroFake.Requests() {
			if strings.HasSuffix(req.Path, "/savePlayQueueByIndex") {
				t.Fatalf("savePlayQueueByIndex must not be called on 0-write no-op")
			}
		}

		// current_index > 0 trims before current and preserves position_ms (indexed).
		idx := 2
		posMS := int64(55000)
		idxOpts := sampleFakeOpts()
		idxOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2", "t-3", "t-4"}, CurrentIndex: &idx, Position: &posMS, Username: "alice"}
		idxFake := testfake.New(idxOpts)
		defer idxFake.Close()
		idxSess, _ := startSession(t, idxFake.URL(), nil, nil, nil)
		trimOut, _ := callJSON(t, ctx, idxSess, "remove_play_queue_tracks", map[string]any{"remove_before_current": true})
		if int(trimOut["removed_count"].(float64)) != 2 || int(trimOut["queued_count"].(float64)) != 2 || int(trimOut["effective_current_index"].(float64)) != 0 || trimOut["effective_current_track_id"] != "t-3" {
			t.Fatalf("trim out = %v", trimOut)
		}
		if pq := idxFake.SnapshotPlayQueue(); !slices.Equal(pq.TrackIDs, []string{"t-3", "t-4"}) || *pq.CurrentIndex != 0 || pq.Position == nil || *pq.Position != 55000 {
			t.Fatalf("after trim pq = %+v", pq)
		}

		// Legacy trim before current preserves current and position_ms.
		legPos := int64(77000)
		legOpts := sampleFakeOpts()
		legOpts.IndexBasedQueue = false
		legOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2", "t-3"}, Current: "t-3", Position: &legPos, Username: "alice"}
		legFake := testfake.New(legOpts)
		defer legFake.Close()
		legSess, _ := startSession(t, legFake.URL(), nil, nil, nil)
		legOut, _ := callJSON(t, ctx, legSess, "remove_play_queue_tracks", map[string]any{"remove_before_current": true})
		if int(legOut["removed_count"].(float64)) != 2 || int(legOut["queued_count"].(float64)) != 1 || int(legOut["effective_current_index"].(float64)) != 0 || legOut["effective_current_track_id"] != "t-3" {
			t.Fatalf("legacy trim out = %v", legOut)
		}
		if pq := legFake.SnapshotPlayQueue(); !slices.Equal(pq.TrackIDs, []string{"t-3"}) || pq.Current != "t-3" || pq.Position == nil || *pq.Position != 77000 {
			t.Fatalf("legacy after trim pq = %+v", pq)
		}
	})

	t.Run("pairs adjust current_index and clear queue when all non-active tracks removed", func(t *testing.T) {
		ctx := context.Background()

		// Remove before and after active track (index 2 -> index 1), preserving position_ms.
		idx := 2
		posMS := int64(19000)
		opts := sampleFakeOpts()
		opts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2", "t-3", "t-4", "t-5"}, CurrentIndex: &idx, Position: &posMS, Username: "alice"}
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)

		out, _ := callJSON(t, ctx, sess, "remove_play_queue_tracks", map[string]any{
			"pairs": []map[string]any{
				{"index": 0, "track_id": "t-1"},
				{"index": 4, "track_id": "t-5"},
			},
		})
		if int(out["removed_count"].(float64)) != 2 || int(out["queued_count"].(float64)) != 3 || int(out["effective_current_index"].(float64)) != 1 || out["effective_current_track_id"] != "t-3" {
			t.Fatalf("adjust out = %v", out)
		}
		if pq := fake.SnapshotPlayQueue(); !slices.Equal(pq.TrackIDs, []string{"t-2", "t-3", "t-4"}) || *pq.CurrentIndex != 1 || pq.Position == nil || *pq.Position != 19000 {
			t.Fatalf("after adjust pq = %+v", pq)
		}

		// Removing all tracks when current_index is null clears the queue (queued_count: 0).
		noCurOpts := sampleFakeOpts()
		noCurOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1", "t-2"}, Username: "alice"}
		noCurFake := testfake.New(noCurOpts)
		defer noCurFake.Close()
		noCurSess, _ := startSession(t, noCurFake.URL(), nil, nil, nil)

		clrOut, _ := callJSON(t, ctx, noCurSess, "remove_play_queue_tracks", map[string]any{
			"pairs": []map[string]any{
				{"index": 0, "track_id": "t-1"},
				{"index": 1, "track_id": "t-2"},
			},
		})
		if int(clrOut["removed_count"].(float64)) != 2 || int(clrOut["queued_count"].(float64)) != 0 {
			t.Fatalf("clear out = %v", clrOut)
		}
		if _, has := clrOut["effective_current_index"]; has {
			t.Fatalf("cleared queue must omit effective_current_index: %v", clrOut)
		}
		if noCurFake.SnapshotPlayQueue() != nil {
			t.Fatalf("expected queue cleared")
		}

		// Legacy RejectEmptySavePlayQueue surfaces uniform Error 10.
		legOpts := sampleFakeOpts()
		legOpts.IndexBasedQueue = false
		legOpts.RejectEmptySavePlayQueue = true
		legOpts.PlayQueue = &testfake.PlayQueue{TrackIDs: []string{"t-1"}, Username: "alice"}
		legFake := testfake.New(legOpts)
		defer legFake.Close()
		legSess, _ := startSession(t, legFake.URL(), nil, nil, nil)

		errMsg := callExpectError(t, ctx, legSess, "remove_play_queue_tracks", map[string]any{
			"pairs": []map[string]any{{"index": 0, "track_id": "t-1"}},
		})
		if !strings.Contains(errMsg, "missing required parameter (10)") {
			t.Fatalf("legacy full removal err = %q, want uniform Error 10", errMsg)
		}
	})
}

func TestPlaylistMutexSerialization(t *testing.T) {
	fake := testfake.New(sampleFakeOpts())
	defer fake.Close()
	sess, _ := startSession(t, fake.URL(), nil, nil, nil)

	inRemoveGet := make(chan struct{})
	releaseRemove := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseRemove) }) }
	defer release()

	updateEntered := make(chan struct{})
	var pausedFirstGet atomic.Bool
	fake.SetHook(func(endpoint string, _ *http.Request) {
		switch endpoint {
		case "getPlaylist":
			if pausedFirstGet.CompareAndSwap(false, true) {
				close(inRemoveGet)
				<-releaseRemove
			}
		case "updatePlaylist":
			select {
			case <-updateEntered:
			default:
				close(updateEntered)
			}
		}
	})

	ctx := context.Background()
	errCh := make(chan error, 2)
	go func() {
		_, err := sess.CallTool(ctx, &mcp.CallToolParams{
			Name: "remove_playlist_tracks",
			Arguments: map[string]any{
				"playlist_id": "pl-1",
				"pairs":       []map[string]any{{"index": 0, "track_id": "t-1"}},
			},
		})
		errCh <- err
	}()

	<-inRemoveGet

	// Concurrent update_playlist_metadata must block on playlistMu.
	go func() {
		_, err := sess.CallTool(ctx, &mcp.CallToolParams{
			Name:      "update_playlist_metadata",
			Arguments: map[string]any{"playlist_id": "pl-1", "name": "Blocked"},
		})
		errCh <- err
	}()

	// Concurrent get_playlist must NOT block on playlistMu.
	gotPL, _ := callJSON(t, ctx, sess, "get_playlist", map[string]any{"playlist_id": "pl-1"})
	if gotPL["id"] != "pl-1" {
		t.Fatalf("get_playlist returned %v", gotPL)
	}
	select {
	case <-updateEntered:
		t.Fatalf("update_playlist_metadata bypassed playlistMu while remove_playlist_tracks held it")
	default:
	}

	release()
	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent tool error: %v", err)
		}
	}
}

func TestTransportSecurityErrorsAndTelemetry(t *testing.T) {
	t.Run("apiKey unsupported fails fast with zero authenticated calls", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.APIKeyAuthentication = false
		fake := testfake.New(opts)
		defer fake.Close()

		sess, _ := startSession(t, fake.URL(), &subsonic.Options{APIKey: "test-api-key"}, nil, nil)
		msg := callExpectError(t, context.Background(), sess, "get_scan_status", map[string]any{})
		if !strings.Contains(msg, "apiKeyAuthentication") {
			t.Fatalf("err = %q, want apiKeyAuthentication message", msg)
		}
		if reqs := fake.Requests(); len(reqs) != 1 || !strings.HasSuffix(reqs[0].Path, "/getOpenSubsonicExtensions") {
			t.Fatalf("expected only unauthenticated probe, got %+v", reqs)
		}
	})

	t.Run("apiKey supported omits u and formPost uses POST body", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.APIKeyAuthentication = true
		opts.FormPost = true
		fake := testfake.New(opts)
		defer fake.Close()

		sess, logs := startSession(t, fake.URL(), &subsonic.Options{APIKey: "test-api-key"}, nil, nil)
		callJSON(t, context.Background(), sess, "get_scan_status", map[string]any{})
		reqs := fake.Requests()
		last := reqs[len(reqs)-1]
		if last.Method != http.MethodPost || last.RawQuery != "" || last.Form.Get("apiKey") != "test-api-key" || last.Form.Has("u") {
			t.Fatalf("unexpected POST apiKey req: method=%s query=%q form=%v", last.Method, last.RawQuery, last.Form)
		}
		entries := logs.logEntries(t)
		rec := entries[len(entries)-1]
		for _, k := range []string{"tool", "route", "upstream_calls", "pages_scanned", "items_scanned", "items_matched", "duration_ms"} {
			if _, ok := rec[k]; !ok {
				t.Fatalf("slog entry missing %q: %v", k, rec)
			}
		}
		if _, hasCode := rec["subsonic_error_code"]; hasCode {
			t.Fatalf("successful call must omit subsonic_error_code: %v", rec)
		}
	})

	t.Run("non-formPost GET exceeding 2048 bytes fails fast", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.FormPost = false
		fake := testfake.New(opts)
		defer fake.Close()

		longIDs := make([]string, 80)
		for i := range longIDs {
			longIDs[i] = fmt.Sprintf("12345678-1234-1234-1234-%012d", i)
		}
		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		msg := callExpectError(t, context.Background(), sess, "add_playlist_tracks", map[string]any{"playlist_id": "pl-1", "track_ids": longIDs})
		if !strings.Contains(msg, "2048") {
			t.Fatalf("err = %q, want 2048-byte limit error", msg)
		}
	})

	t.Run("redirect rejected without leaking Location", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.EndpointHTTPStatus = map[string][]int{"getScanStatus": {http.StatusFound}}
		opts.RedirectLocation = "https://secret-location.internal/token"
		fake := testfake.New(opts)
		defer fake.Close()

		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		msg := callExpectError(t, context.Background(), sess, "get_scan_status", map[string]any{})
		if !strings.Contains(msg, "OPENSUBSONIC_URL") || strings.Contains(msg, "secret-location.internal") {
			t.Fatalf("redirect err = %q", msg)
		}
	})

	t.Run("max-response-bytes truncation error", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.OversizedEndpoint = "getScanStatus"
		opts.OversizedBytes = 1024
		fake := testfake.New(opts)
		defer fake.Close()

		sess, _ := startSession(t, fake.URL(), &subsonic.Options{Username: "alice", Password: "s3cr3t-password", MaxResponseBytes: 512}, nil, nil)
		msg := callExpectError(t, context.Background(), sess, "get_scan_status", map[string]any{})
		if !strings.Contains(msg, "max-response-bytes") {
			t.Fatalf("err = %q, want max-response-bytes", msg)
		}
	})

	t.Run("probe failure classes", func(t *testing.T) {
		cases := []struct {
			name string
			opts testfake.Options
		}{
			{"401 proxy auth", testfake.Options{ProbeStatus: http.StatusUnauthorized}},
			{"404 not found", testfake.Options{ProbeStatus: http.StatusNotFound}},
			{"200 non-JSON", testfake.Options{ProbeBody: "<html>nope</html>"}},
			{"status failed", testfake.Options{ProbeSubsonicError: &testfake.SubsonicError{Code: 43, Message: "conflict"}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fake := testfake.New(tc.opts)
				defer fake.Close()
				sess, _ := startSession(t, fake.URL(), nil, nil, nil)
				callExpectError(t, context.Background(), sess, "get_scan_status", map[string]any{})
			})
		}
	})

	t.Run("secret redaction and indeterminate write non-retry", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.EchoSecretInError = true
		fake := testfake.New(opts)
		defer fake.Close()

		sess, logs := startSession(t, fake.URL(), nil, nil, nil)
		msg := callExpectError(t, context.Background(), sess, "add_playlist_tracks", map[string]any{"playlist_id": "pl-ro", "track_ids": []string{"t-1"}})
		if strings.Contains(msg, "s3cr3t-password") || strings.Contains(logs.String(), "s3cr3t-password") {
			t.Fatalf("secret leaked in error=%q or logs=%q", msg, logs.String())
		}

		for _, code := range []int{http.StatusBadGateway, http.StatusGatewayTimeout} {
			wOpts := sampleFakeOpts()
			wOpts.EndpointHTTPStatus = map[string][]int{"createPlaylist": {code, http.StatusOK}}
			wf := testfake.New(wOpts)
			defer wf.Close()
			ws, _ := startSession(t, wf.URL(), nil, nil, nil)
			wMsg := callExpectError(t, context.Background(), ws, "create_playlist", map[string]any{"name": "maybe"})
			if !strings.Contains(wMsg, "indeterminate") {
				t.Fatalf("HTTP %d write err = %q, want indeterminate", code, wMsg)
			}
			count := 0
			for _, req := range wf.Requests() {
				if strings.HasSuffix(req.Path, "/createPlaylist") {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("HTTP %d write retried: got %d createPlaylist requests, want 1", code, count)
			}
		}
	})
}

func TestProgressNotificationsAndCancellation(t *testing.T) {
	t.Run("progress notifications throttled and carry items_scanned without total", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.ClampPageSize = 2
		fake := testfake.New(opts)
		defer fake.Close()

		var (
			pmu    sync.Mutex
			events []*mcp.ProgressNotificationParams
		)
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		var nmu sync.Mutex
		nowFn := func() time.Time {
			nmu.Lock()
			defer nmu.Unlock()
			now = now.Add(300 * time.Millisecond)
			return now
		}

		sess, _ := startSession(t, fake.URL(), nil, &mcpserver.Options{Now: nowFn}, &mcp.ClientOptions{
			ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
				pmu.Lock()
				events = append(events, req.Params)
				pmu.Unlock()
			},
		})

		params := &mcp.CallToolParams{
			Name:      "list_tracks",
			Arguments: map[string]any{},
		}
		params.SetProgressToken("tok-1")
		if _, err := sess.CallTool(context.Background(), params); err != nil {
			t.Fatalf("CallTool: %v", err)
		}

		pmu.Lock()
		defer pmu.Unlock()
		if len(events) == 0 {
			t.Fatalf("expected progress notifications")
		}
		var prev float64
		for _, ev := range events {
			if ev.ProgressToken != "tok-1" {
				t.Fatalf("token = %v, want tok-1", ev.ProgressToken)
			}
			if ev.Total != 0 {
				t.Fatalf("Total must be omitted (0), got %v", ev.Total)
			}
			if ev.Progress < prev {
				t.Fatalf("progress went backwards: %v -> %v", prev, ev.Progress)
			}
			prev = ev.Progress
		}
	})

	t.Run("cancellation propagates to in-flight upstream request", func(t *testing.T) {
		opts := sampleFakeOpts()
		opts.ClampPageSize = 1
		fake := testfake.New(opts)
		defer fake.Close()

		paused := make(chan struct{})
		canceled := make(chan struct{})
		var countMu sync.Mutex
		searchCalls := 0
		fake.SetHook(func(endpoint string, r *http.Request) {
			if endpoint != "search3" {
				return
			}
			countMu.Lock()
			searchCalls++
			n := searchCalls
			countMu.Unlock()
			if n == 2 {
				close(paused)
				<-r.Context().Done()
				close(canceled)
			}
		})

		sess, _ := startSession(t, fake.URL(), nil, nil, nil)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "list_tracks", Arguments: map[string]any{}})
			done <- err
		}()

		<-paused
		cancel()

		select {
		case <-canceled:
		case <-time.After(3 * time.Second):
			t.Fatalf("upstream request context was not cancelled")
		}
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("CallTool err = %v, want context.Canceled", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("CallTool did not return after cancellation")
		}
	})
}

func TestSubprocessStdioFraming(t *testing.T) {
	fake := testfake.New(sampleFakeOpts())
	defer fake.Close()

	bin := filepath.Join(t.TempDir(), "opensubsonic-mcp")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/opensubsonic-mcp")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}

	cmd := exec.Command(bin, "--log-format=json")
	cmd.Env = append(os.Environ(),
		"OPENSUBSONIC_URL="+fake.URL(),
		"OPENSUBSONIC_USERNAME=alice",
		"OPENSUBSONIC_PASSWORD=s3cr3t-password",
	)
	var stderr syncBuffer
	cmd.Stderr = &stderr

	client := mcp.NewClient(&mcp.Implementation{Name: "stdio-test", Version: "1.0.0"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sess, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("Connect stdio: %v; stderr=%s", err, stderr.String())
	}
	defer func() { _ = sess.Close() }()

	tools, err := sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools.Tools) != 33 {
		t.Fatalf("got %d tools over stdio, want 33", len(tools.Tools))
	}

	info, _ := callJSON(t, ctx, sess, "get_server_info", map[string]any{})
	if info["open_subsonic"] != true {
		t.Fatalf("unexpected get_server_info: %v", info)
	}
	if !strings.Contains(stderr.String(), `"tool":"get_server_info"`) {
		t.Fatalf("expected slog telemetry on stderr, got: %s", stderr.String())
	}
}

func TestDiscoveryAndSonicSimilarityTools(t *testing.T) {
	discoveryOpts := func() testfake.Options {
		opts := sampleFakeOpts()
		opts.TopSongsByArtistID = true
		opts.SonicSimilarity = true
		opts.SimilarSongs = map[string][]string{
			"ar-1": {"t-4", "t-1", "t-3"},
			"t-1":  {"t-5", "t-2"},
			"al-1": {"t-4"},
		}
		opts.TopSongs = map[string][]string{
			"ar-1":       {"t-3", "t-1"},
			"Alpha Band": {"t-3", "t-2"},
		}
		opts.ArtistInfos = map[string]testfake.ArtistInfo{
			"ar-1": {
				Biography:        `<a href="https://last.fm">Read more</a> Alpha bio`,
				MusicBrainzID:    "mbid-ar-1",
				LastFMURL:        "https://last.fm/music/Alpha",
				SmallImageURL:    "https://img.example/s.jpg",
				MediumImageURL:   "https://img.example/m.jpg",
				LargeImageURL:    "https://img.example/l.jpg",
				SimilarArtistIDs: []string{"ar-2"},
				NotPresentSimilar: []testfake.Artist{
					{ID: "-1", Name: "Ghost Band"},
				},
			},
			"ar-2": {
				MusicBrainzID: "mbid-only",
			},
		}
		opts.SonicSimilar = map[string][]testfake.SonicMatch{
			"t-1": {
				{TrackID: "t-3", Similarity: 0.95},
				{TrackID: "t-4", Similarity: 0.0},
				{TrackID: "t-5", Similarity: -1},
			},
		}
		opts.SonicPaths = map[string][]testfake.SonicMatch{
			"t-1->t-4": {
				{TrackID: "t-1", Similarity: 1.0},
				{TrackID: "t-2", Similarity: 0.7},
				{TrackID: "t-4", Similarity: 0.3},
			},
			"t-1->t-1": {
				{TrackID: "t-1", Similarity: 1.0},
			},
		}
		return opts
	}

	t.Run("get_similar_tracks routing, projection, bounds, empty warning, and errors", func(t *testing.T) {
		opts := discoveryOpts()
		opts.OmitEmptyDiscoveryPayloads = true
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, &mcpserver.Options{DefaultMusicFolderID: "1", ReadOnly: true}, nil)
		ctx := context.Background()

		// artist_id -> getSimilarSongs2 (preserves order, ignores DefaultMusicFolderID="1" so t-4 from folder 2 appears).
		byArtist, _ := callJSON(t, ctx, sess, "get_similar_tracks", map[string]any{"artist_id": "ar-1"})
		if byArtist["route"] != "getSimilarSongs2" || int(byArtist["returned"].(float64)) != 3 {
			t.Fatalf("artist route = %v", byArtist)
		}
		if got := collectIDs(byArtist["items"].([]any)); !slices.Equal(got, []string{"t-4", "t-1", "t-3"}) {
			t.Fatalf("order = %v, want [t-4 t-1 t-3]", got)
		}
		if _, hasSuffix := byArtist["items"].([]any)[0].(map[string]any)["suffix"]; hasSuffix {
			t.Fatalf("slim default must omit suffix")
		}

		// track_id -> getSimilarSongs with explicit count and custom fields.
		byTrack, _ := callJSON(t, ctx, sess, "get_similar_tracks", map[string]any{
			"track_id": "t-1",
			"count":    1,
			"fields":   []string{"title"},
		})
		if byTrack["route"] != "getSimilarSongs" || int(byTrack["returned"].(float64)) != 1 {
			t.Fatalf("track route = %v", byTrack)
		}
		t0 := byTrack["items"].([]any)[0].(map[string]any)
		if t0["id"] != "t-5" || t0["title"] != "Five" || len(t0) != 2 {
			t.Fatalf("projected track = %v", t0)
		}

		// album_id -> getSimilarSongs.
		byAlbum, _ := callJSON(t, ctx, sess, "get_similar_tracks", map[string]any{"album_id": "al-1"})
		if byAlbum["route"] != "getSimilarSongs" || !slices.Equal(collectIDs(byAlbum["items"].([]any)), []string{"t-4"}) {
			t.Fatalf("album route = %v", byAlbum)
		}

		// Empty omitted payload normalizes to items:[] with warning.
		empty, _ := callJSON(t, ctx, sess, "get_similar_tracks", map[string]any{"artist_id": "ar-2"})
		if empty["items"] == nil || len(empty["items"].([]any)) != 0 || int(empty["returned"].(float64)) != 0 {
			t.Fatalf("expected empty items, got %v", empty)
		}
		if w, ok := empty["warnings"].([]any); !ok || len(w) == 0 {
			t.Fatalf("expected empty warning, got %v", empty["warnings"])
		}

		// Error 70.
		if msg := callExpectError(t, ctx, sess, "get_similar_tracks", map[string]any{"artist_id": "missing"}); !strings.Contains(msg, "not found (70)") {
			t.Fatalf("expected Error 70, got %q", msg)
		}

		// Validation errors.
		for _, bad := range []map[string]any{
			{},
			{"track_id": "t-1", "album_id": "al-1"},
			{"track_id": "   "},
			{"artist_id": "ar-1", "count": 0},
			{"artist_id": "ar-1", "count": 501},
		} {
			callExpectError(t, ctx, sess, "get_similar_tracks", bad)
		}
	})

	t.Run("get_artist_info raw bio, no image URLs, artist_fields, include_not_present, count=0, and warnings", func(t *testing.T) {
		opts := discoveryOpts()
		opts.OmitEmptyDiscoveryPayloads = true
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, &mcpserver.Options{DefaultMusicFolderID: "1", ReadOnly: true}, nil)
		ctx := context.Background()

		out, _ := callJSON(t, ctx, sess, "get_artist_info", map[string]any{
			"artist_id":           "ar-1",
			"include_not_present": true,
			"artist_fields":       []string{"name", "roles"},
		})
		if out["artist_id"] != "ar-1" || out["route"] != "getArtistInfo2" || out["music_brainz_id"] != "mbid-ar-1" || out["last_fm_url"] != "https://last.fm/music/Alpha" {
			t.Fatalf("unexpected get_artist_info: %v", out)
		}
		if out["biography"] != `<a href="https://last.fm">Read more</a> Alpha bio` {
			t.Fatalf("biography must remain raw, got %q", out["biography"])
		}
		for _, k := range []string{"small_image_url", "medium_image_url", "large_image_url"} {
			if _, exists := out[k]; exists {
				t.Fatalf("unexpected image URL field %q in %v", k, out)
			}
		}
		sim := out["similar_artists"].([]any)
		if len(sim) != 2 {
			t.Fatalf("similar_artists len = %d, want 2: %v", len(sim), sim)
		}
		lib := sim[0].(map[string]any)
		ext := sim[1].(map[string]any)
		if lib["id"] != "ar-2" || lib["in_library"] != true {
			t.Fatalf("library similar artist = %v", lib)
		}
		if _, hasRoles := lib["roles"]; !hasRoles {
			t.Fatalf("artist_fields should include roles: %v", lib)
		}
		if ext["id"] != "" || ext["name"] != "Ghost Band" || ext["in_library"] != false {
			t.Fatalf("non-library similar artist = %v", ext)
		}

		// count=0 must be sent explicitly on the wire and return similar_artists:[].
		fake.ResetRequests()
		bioOnly, _ := callJSON(t, ctx, sess, "get_artist_info", map[string]any{"artist_id": "ar-1", "count": 0})
		if bioOnly["similar_artists"] == nil || len(bioOnly["similar_artists"].([]any)) != 0 {
			t.Fatalf("count=0 should return empty similar_artists, got %v", bioOnly)
		}
		lastReq := fake.Requests()[len(fake.Requests())-1]
		if gotCount := lastReq.Form.Get("count"); gotCount != "0" {
			t.Fatalf("wire count = %q, want \"0\" (form=%v)", gotCount, lastReq.Form)
		}

		// Empty bio + similar_artists emits warning even when music_brainz_id is non-empty.
		mbidOnly, _ := callJSON(t, ctx, sess, "get_artist_info", map[string]any{"artist_id": "ar-2"})
		if mbidOnly["music_brainz_id"] != "mbid-only" {
			t.Fatalf("expected music_brainz_id preserved, got %v", mbidOnly)
		}
		if w, ok := mbidOnly["warnings"].([]any); !ok || len(w) == 0 {
			t.Fatalf("expected warning when bio and similar_artists are empty, got %v", mbidOnly)
		}

		// Omitted HTTP 200 payload normalizes cleanly with warning.
		delete(opts.ArtistInfos, "ar-2")
		fakeOmit := testfake.New(opts)
		defer fakeOmit.Close()
		sessOmit, _ := startSession(t, fakeOmit.URL(), nil, nil, nil)
		omitted, _ := callJSON(t, ctx, sessOmit, "get_artist_info", map[string]any{"artist_id": "ar-2"})
		if omitted["biography"] != "" || len(omitted["similar_artists"].([]any)) != 0 {
			t.Fatalf("expected empty normalized artist_info, got %v", omitted)
		}
		if w, ok := omitted["warnings"].([]any); !ok || len(w) == 0 {
			t.Fatalf("expected warning on omitted artistInfo2, got %v", omitted)
		}

		// Error 70 and validation errors.
		if msg := callExpectError(t, ctx, sess, "get_artist_info", map[string]any{"artist_id": "missing"}); !strings.Contains(msg, "not found (70)") {
			t.Fatalf("expected Error 70, got %q", msg)
		}
		for _, bad := range []map[string]any{
			{"artist_id": "   "},
			{"artist_id": "ar-1", "count": -1},
			{"artist_id": "ar-1", "count": 501},
		} {
			callExpectError(t, ctx, sess, "get_artist_info", bad)
		}
	})

	t.Run("get_top_tracks capability routing and fallback", func(t *testing.T) {
		// With topSongsByArtistId=true -> single getTopSongs call with id param.
		opts := discoveryOpts()
		opts.OmitEmptyDiscoveryPayloads = true
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, &mcpserver.Options{ReadOnly: true}, nil)
		ctx := context.Background()

		// Direct artist name (trimmed).
		byName, _ := callJSON(t, ctx, sess, "get_top_tracks", map[string]any{"artist": "  Alpha Band  "})
		if byName["route"] != "getTopSongs" || !slices.Equal(collectIDs(byName["items"].([]any)), []string{"t-3", "t-2"}) {
			t.Fatalf("by artist name = %v", byName)
		}

		// artist_id with capability -> single getTopSongs with id.
		fake.ResetRequests()
		byID, _ := callJSON(t, ctx, sess, "get_top_tracks", map[string]any{"artist_id": "ar-1"})
		if byID["route"] != "getTopSongs" || !slices.Equal(collectIDs(byID["items"].([]any)), []string{"t-3", "t-1"}) {
			t.Fatalf("by artist_id (cap=true) = %v", byID)
		}
		reqs := fake.Requests()
		if len(reqs) != 1 || reqs[0].Form.Get("id") != "ar-1" {
			t.Fatalf("expected 1 getTopSongs(id=ar-1) call, got %+v", reqs)
		}

		// Empty omitted payload emits warning mentioning list_tracks.
		empty, _ := callJSON(t, ctx, sess, "get_top_tracks", map[string]any{"artist_id": "ar-2"})
		if w, ok := empty["warnings"].([]any); !ok || len(w) == 0 || !strings.Contains(w[0].(string), "list_tracks") {
			t.Fatalf("expected warning mentioning list_tracks, got %v", empty)
		}

		// Validation errors.
		for _, bad := range []map[string]any{
			{},
			{"artist_id": "ar-1", "artist": "Alpha Band"},
			{"artist_id": "  "},
			{"artist": "  "},
			{"artist": "Alpha Band", "count": 0},
			{"artist": "Alpha Band", "count": 501},
		} {
			callExpectError(t, ctx, sess, "get_top_tracks", bad)
		}

		// Error 70.
		if msg := callExpectError(t, ctx, sess, "get_top_tracks", map[string]any{"artist_id": "missing"}); !strings.Contains(msg, "not found (70)") {
			t.Fatalf("expected Error 70, got %q", msg)
		}

		// Without topSongsByArtistId -> getArtist+getTopSongs (2 calls, artist param).
		fbOpts := discoveryOpts()
		fbOpts.TopSongsByArtistID = false
		fakeFB := testfake.New(fbOpts)
		defer fakeFB.Close()
		sessFB, _ := startSession(t, fakeFB.URL(), nil, &mcpserver.Options{ReadOnly: true}, nil)

		// Prime capability cache via get_server_info so request count reflects only fallback calls.
		callJSON(t, ctx, sessFB, "get_server_info", map[string]any{})
		fakeFB.ResetRequests()

		fbOut, _ := callJSON(t, ctx, sessFB, "get_top_tracks", map[string]any{"artist_id": "ar-1"})
		if fbOut["route"] != "getArtist+getTopSongs" || !slices.Equal(collectIDs(fbOut["items"].([]any)), []string{"t-3", "t-2"}) {
			t.Fatalf("fallback output = %v", fbOut)
		}
		fbReqs := fakeFB.Requests()
		if len(fbReqs) != 2 || !strings.HasSuffix(fbReqs[0].Path, "/getArtist") || !strings.HasSuffix(fbReqs[1].Path, "/getTopSongs") || fbReqs[1].Form.Get("artist") != "Alpha Band" {
			t.Fatalf("unexpected fallback requests: %+v", fbReqs)
		}
	})

	t.Run("sonic similarity gating, scoring, passthrough, defaults, and empty warnings", func(t *testing.T) {
		ctx := context.Background()

		// Unadvertised sonicSimilarity fails fast with zero endpoint calls.
		noSonic := testfake.New(sampleFakeOpts())
		defer noSonic.Close()
		sessNoSonic, _ := startSession(t, noSonic.URL(), nil, &mcpserver.Options{ReadOnly: true}, nil)
		for _, tc := range []struct {
			tool string
			args map[string]any
		}{
			{"get_sonic_similar_tracks", map[string]any{"track_id": "t-1"}},
			{"get_sonic_path", map[string]any{"start_track_id": "t-1", "end_track_id": "t-4"}},
		} {
			msg := callExpectError(t, ctx, sessNoSonic, tc.tool, tc.args)
			if !strings.Contains(msg, "sonicSimilarity") || !strings.Contains(msg, "get_similar_tracks") {
				t.Fatalf("%s err = %q, want sonicSimilarity unsupported message", tc.tool, msg)
			}
		}
		for _, req := range noSonic.Requests() {
			if strings.Contains(req.Path, "Sonic") {
				t.Fatalf("unexpected sonic endpoint call when unadvertised: %s", req.Path)
			}
		}

		// Advertised sonicSimilarity=true.
		opts := discoveryOpts()
		opts.OmitEmptyDiscoveryPayloads = true
		fake := testfake.New(opts)
		defer fake.Close()
		sess, _ := startSession(t, fake.URL(), nil, &mcpserver.Options{ReadOnly: true}, nil)

		// get_sonic_similar_tracks default count=10, flat Track + similarity (0.0 preserved, -1 -> null).
		fake.ResetRequests()
		sim, _ := callJSON(t, ctx, sess, "get_sonic_similar_tracks", map[string]any{"track_id": "t-1", "fields": []string{"title"}})
		if sim["route"] != "getSonicSimilarTracks" || int(sim["returned"].(float64)) != 3 {
			t.Fatalf("sonic similar = %v", sim)
		}
		lastSimReq := fake.Requests()[len(fake.Requests())-1]
		if lastSimReq.Form.Get("count") != "10" {
			t.Fatalf("default count for get_sonic_similar_tracks = %q, want 10", lastSimReq.Form.Get("count"))
		}
		sItems := sim["items"].([]any)
		if sItems[0].(map[string]any)["similarity"] != 0.95 {
			t.Fatalf("item 0 similarity = %#v, want 0.95", sItems[0].(map[string]any)["similarity"])
		}
		if sItems[1].(map[string]any)["similarity"] != float64(0) {
			t.Fatalf("item 1 similarity = %#v, want numeric 0", sItems[1].(map[string]any)["similarity"])
		}
		if val, exists := sItems[2].(map[string]any)["similarity"]; !exists || val != nil {
			t.Fatalf("item 2 similarity = (%#v, exists=%v), want explicit null", val, exists)
		}

		// get_sonic_path default count=25, order preserved, same-track passthrough.
		fake.ResetRequests()
		pathOut, _ := callJSON(t, ctx, sess, "get_sonic_path", map[string]any{"start_track_id": "t-1", "end_track_id": "t-4"})
		if pathOut["route"] != "findSonicPath" || !slices.Equal(collectIDs(pathOut["items"].([]any)), []string{"t-1", "t-2", "t-4"}) {
			t.Fatalf("sonic path = %v", pathOut)
		}
		lastPathReq := fake.Requests()[len(fake.Requests())-1]
		if lastPathReq.Form.Get("count") != "25" {
			t.Fatalf("default count for get_sonic_path = %q, want 25", lastPathReq.Form.Get("count"))
		}
		samePath, _ := callJSON(t, ctx, sess, "get_sonic_path", map[string]any{"start_track_id": "t-1", "end_track_id": "t-1"})
		if !slices.Equal(collectIDs(samePath["items"].([]any)), []string{"t-1"}) {
			t.Fatalf("same-track sonic path = %v", samePath)
		}

		// Empty omitted payloads emit warnings.
		emptySim, _ := callJSON(t, ctx, sess, "get_sonic_similar_tracks", map[string]any{"track_id": "t-2"})
		if w, ok := emptySim["warnings"].([]any); !ok || len(w) == 0 {
			t.Fatalf("expected empty sonic similar warning, got %v", emptySim)
		}
		emptyPath, _ := callJSON(t, ctx, sess, "get_sonic_path", map[string]any{"start_track_id": "t-2", "end_track_id": "t-5"})
		if w, ok := emptyPath["warnings"].([]any); !ok || len(w) == 0 {
			t.Fatalf("expected empty sonic path warning, got %v", emptyPath)
		}

		// Validation errors.
		for _, bad := range []struct {
			tool string
			args map[string]any
		}{
			{"get_sonic_similar_tracks", map[string]any{"track_id": "  "}},
			{"get_sonic_similar_tracks", map[string]any{"track_id": "t-1", "count": 0}},
			{"get_sonic_similar_tracks", map[string]any{"track_id": "t-1", "count": 501}},
			{"get_sonic_path", map[string]any{"start_track_id": "  ", "end_track_id": "t-4"}},
			{"get_sonic_path", map[string]any{"start_track_id": "t-1", "end_track_id": "  "}},
			{"get_sonic_path", map[string]any{"start_track_id": "t-1", "end_track_id": "t-4", "count": 0}},
			{"get_sonic_path", map[string]any{"start_track_id": "t-1", "end_track_id": "t-4", "count": 501}},
		} {
			callExpectError(t, ctx, sess, bad.tool, bad.args)
		}
	})
}

func collectIDs(items []any) []string {
	out := make([]string, 0, len(items))
	for _, raw := range items {
		out = append(out, raw.(map[string]any)["id"].(string))
	}
	return out
}

func TestToolInputSchemas(t *testing.T) {
	fake := testfake.New(sampleFakeOpts())
	defer fake.Close()

	sess, _ := startSession(t, fake.URL(), nil, nil, nil)
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if reqs := fake.Requests(); len(reqs) != 0 {
		t.Fatalf("ListTools made %d upstream calls, want 0", len(reqs))
	}

	byName := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		byName[tool.Name] = tool
	}

	sortedStrings := func(in []string) []string {
		out := slices.Clone(in)
		slices.Sort(out)
		return out
	}
	toStringSlice := func(t *testing.T, raw any, label string) []string {
		t.Helper()
		arr, ok := raw.([]any)
		if !ok {
			t.Fatalf("%s: expected []any, got %T (%#v)", label, raw, raw)
		}
		out := make([]string, len(arr))
		for i, v := range arr {
			s, ok := v.(string)
			if !ok {
				t.Fatalf("%s[%d]: expected string, got %T (%#v)", label, i, v, v)
			}
			out[i] = s
		}
		return out
	}
	getProp := func(t *testing.T, toolName, propName string) map[string]any {
		t.Helper()
		tool, ok := byName[toolName]
		if !ok {
			t.Fatalf("missing tool %q", toolName)
		}
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Fatalf("tool %q InputSchema type = %T, want map[string]any", toolName, tool.InputSchema)
		}
		props, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Fatalf("tool %q missing properties", toolName)
		}
		prop, ok := props[propName].(map[string]any)
		if !ok {
			t.Fatalf("tool %q missing property %q", toolName, propName)
		}
		return prop
	}

	trackSorted := sortedStrings(mcpserver.TrackFullFields)
	albumSorted := sortedStrings(mcpserver.AlbumFullFields)
	artistSorted := sortedStrings(mcpserver.ArtistFullFields)

	trackAdditional := "album_id, artist_id, track_number, disc_number, starred_at, created, bpm, comment, sort_name, music_brainz_id, display_artist, bit_rate, suffix"
	trackDefault := strings.Join(mcpserver.TrackSlimFields, ", ")
	albumAdditional := "artist_id, starred_at, created, music_brainz_id, display_artist, is_compilation"
	albumDefault := strings.Join(mcpserver.AlbumSlimFields, ", ")
	artistAdditional := "starred_at, sort_name, music_brainz_id, roles"
	artistDefault := strings.Join(mcpserver.ArtistSlimFields, ", ")

	fieldCases := []struct {
		tool     string
		prop     string
		wantEnum []string
		wantDesc string
	}{
		{
			tool:     "get_track",
			prop:     "fields",
			wantEnum: trackSorted,
			wantDesc: "Selectable track fields (id always included; omit for full default): " + strings.Join(mcpserver.TrackFullFields, ", ") + ".",
		},
		{
			tool:     "list_tracks",
			prop:     "fields",
			wantEnum: trackSorted,
			wantDesc: "Selectable track fields (id always included; omit for slim default). Default: " + trackDefault + ". Additional: " + trackAdditional + ".",
		},
		{
			tool:     "get_album",
			prop:     "track_fields",
			wantEnum: trackSorted,
			wantDesc: "Selectable track fields (id always included; omit for slim default). Default: " + trackDefault + ". Additional: " + trackAdditional + ".",
		},
		{
			tool:     "list_albums",
			prop:     "fields",
			wantEnum: albumSorted,
			wantDesc: "Selectable album fields (id always included; omit for slim default). Default: " + albumDefault + ". Additional: " + albumAdditional + ".",
		},
		{
			tool:     "get_artist",
			prop:     "album_fields",
			wantEnum: albumSorted,
			wantDesc: "Selectable album fields (id always included; omit for slim default). Default: " + albumDefault + ". Additional: " + albumAdditional + ".",
		},
		{
			tool:     "list_artists",
			prop:     "fields",
			wantEnum: artistSorted,
			wantDesc: "Selectable artist fields (id always included; omit for slim default). Default: " + artistDefault + ". Additional: " + artistAdditional + ".",
		},
		{
			tool:     "get_playlist",
			prop:     "track_fields",
			wantEnum: trackSorted,
			wantDesc: "Selectable track fields (id and index always included; omit for slim default). Default: " + trackDefault + ". Additional: " + trackAdditional + ".",
		},
		{
			tool:     "get_play_queue",
			prop:     "track_fields",
			wantEnum: trackSorted,
			wantDesc: "Selectable track fields (id and index always included; omit for slim default). Default: " + trackDefault + ". Additional: " + trackAdditional + ".",
		},
	}

	for _, tc := range fieldCases {
		t.Run(tc.tool+"."+tc.prop, func(t *testing.T) {
			prop := getProp(t, tc.tool, tc.prop)
			if got := prop["minItems"]; got != float64(1) {
				t.Fatalf("minItems = %#v, want 1", got)
			}
			if u, exists := prop["uniqueItems"]; exists && u != false {
				t.Fatalf("uniqueItems must be absent or false, got %#v", u)
			}
			if types := toStringSlice(t, prop["type"], "type"); !slices.Equal(types, []string{"null", "array"}) {
				t.Fatalf("type = %v, want [null array]", types)
			}
			items, ok := prop["items"].(map[string]any)
			if !ok {
				t.Fatalf("items missing or wrong type: %#v", prop["items"])
			}
			if gotEnum := toStringSlice(t, items["enum"], "items.enum"); !slices.Equal(gotEnum, tc.wantEnum) {
				t.Fatalf("items.enum = %v, want %v", gotEnum, tc.wantEnum)
			}
			if gotDesc := prop["description"]; gotDesc != tc.wantDesc {
				t.Fatalf("description =\n  got:  %q\n  want: %q", gotDesc, tc.wantDesc)
			}
		})
	}

	enumCases := []struct {
		tool     string
		prop     string
		wantEnum []string
	}{
		{
			tool:     "list_tracks",
			prop:     "sort_by",
			wantEnum: []string{"played_asc", "played_desc", "play_count_asc", "play_count_desc", "rating_desc", "rating_asc", "starred_at_desc", "year_desc", "year_asc", "title_asc", "random"},
		},
		{
			tool:     "list_albums",
			prop:     "sort_by",
			wantEnum: []string{"played_asc", "played_desc", "play_count_asc", "play_count_desc", "rating_desc", "rating_asc", "starred_at_desc", "year_desc", "year_asc", "name_asc", "random"},
		},
		{
			tool:     "list_artists",
			prop:     "sort_by",
			wantEnum: []string{"name_asc", "album_count_desc", "rating_desc", "starred_at_desc", "random"},
		},
		{
			tool:     "list_tracks",
			prop:     "played_state",
			wantEnum: []string{"any", "played", "unplayed"},
		},
		{
			tool:     "list_albums",
			prop:     "played_state",
			wantEnum: []string{"any", "played", "unplayed"},
		},
		{
			tool:     "set_rating",
			prop:     "target_type",
			wantEnum: []string{"track", "album", "artist"},
		},
		{
			tool:     "remove_rating",
			prop:     "target_type",
			wantEnum: []string{"track", "album", "artist"},
		},
		{
			tool:     "set_scrobble",
			prop:     "mode",
			wantEnum: []string{"now_playing", "played"},
		},
		{
			tool:     "add_to_play_queue",
			prop:     "position",
			wantEnum: []string{"append", "next"},
		},
	}

	for _, tc := range enumCases {
		t.Run(tc.tool+"."+tc.prop, func(t *testing.T) {
			prop := getProp(t, tc.tool, tc.prop)
			if gotEnum := toStringSlice(t, prop["enum"], "enum"); !slices.Equal(gotEnum, tc.wantEnum) {
				t.Fatalf("enum = %v, want %v", gotEnum, tc.wantEnum)
			}
		})
	}
}

func TestSchemaValidationRuntimeBehavior(t *testing.T) {
	fake := testfake.New(sampleFakeOpts())
	defer fake.Close()

	sess, _ := startSession(t, fake.URL(), nil, nil, nil)
	ctx := context.Background()

	callToolErr := func(t *testing.T, name string, args map[string]any) string {
		t.Helper()
		fake.ResetRequests()
		res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("CallTool(%q) returned protocol error, want CallToolResult{IsError: true}: %v", name, err)
		}
		if !res.IsError {
			t.Fatalf("CallTool(%q) expected IsError=true, got success: %s", name, resultText(res))
		}
		if reqs := fake.Requests(); len(reqs) != 0 {
			t.Fatalf("CallTool(%q) made %d upstream requests on schema rejection, want 0", name, len(reqs))
		}
		return resultText(res)
	}

	// Unknown field "user_rating" and empty [] rejected upfront on all 8 tools with valid enum names.
	fieldTools := []struct {
		name      string
		prop      string
		baseArgs  map[string]any
		wantValid string
	}{
		{"get_track", "fields", map[string]any{"track_id": "t-1"}, "rating"},
		{"list_tracks", "fields", map[string]any{}, "rating"},
		{"get_album", "track_fields", map[string]any{"album_id": "al-1"}, "rating"},
		{"list_albums", "fields", map[string]any{}, "track_count"},
		{"get_artist", "album_fields", map[string]any{"artist_id": "ar-1"}, "track_count"},
		{"list_artists", "fields", map[string]any{}, "album_count"},
		{"get_playlist", "track_fields", map[string]any{"playlist_id": "pl-1"}, "rating"},
		{"get_play_queue", "track_fields", map[string]any{}, "rating"},
	}

	for _, tc := range fieldTools {
		t.Run(tc.name+" unknown field", func(t *testing.T) {
			args := maps.Clone(tc.baseArgs)
			args[tc.prop] = []string{"user_rating"}
			msg := callToolErr(t, tc.name, args)
			if !strings.Contains(msg, "user_rating") || !strings.Contains(msg, tc.wantValid) {
				t.Fatalf("error = %q, want mention of user_rating and %q", msg, tc.wantValid)
			}
		})
		t.Run(tc.name+" empty fields", func(t *testing.T) {
			args := maps.Clone(tc.baseArgs)
			args[tc.prop] = []string{}
			callToolErr(t, tc.name, args)
		})
	}

	// Null and omitted fields succeed with defaults.
	t.Run("null and omitted fields use defaults", func(t *testing.T) {
		omitted, _ := callJSON(t, ctx, sess, "get_track", map[string]any{"track_id": "t-1"})
		nulled, _ := callJSON(t, ctx, sess, "get_track", map[string]any{"track_id": "t-1", "fields": nil})
		if omitted["suffix"] != "flac" || nulled["suffix"] != "flac" {
			t.Fatalf("expected full default track on omitted/null fields: omitted=%v nulled=%v", omitted, nulled)
		}
		listNull, _ := callJSON(t, ctx, sess, "list_tracks", map[string]any{"fields": nil, "limit": 1})
		first := listNull["items"].([]any)[0].(map[string]any)
		if _, hasSuffix := first["suffix"]; hasSuffix {
			t.Fatalf("expected slim default on list_tracks fields=null: %v", first)
		}
	})

	// Duplicate field names are accepted and silently deduplicated.
	t.Run("duplicate fields accepted and deduplicated", func(t *testing.T) {
		tr, _ := callJSON(t, ctx, sess, "get_track", map[string]any{"track_id": "t-1", "fields": []string{"title", "title"}})
		if tr["id"] != "t-1" || tr["title"] != "One" || len(tr) != 2 {
			t.Fatalf("expected deduplicated {id, title}, got %v", tr)
		}
	})

	// Explicit "" rejected on optional enum params; omitting them succeeds.
	t.Run("explicit empty string rejected on sort_by and played_state", func(t *testing.T) {
		for _, tc := range []struct {
			tool string
			prop string
		}{
			{"list_tracks", "sort_by"},
			{"list_tracks", "played_state"},
			{"list_albums", "sort_by"},
			{"list_albums", "played_state"},
			{"list_artists", "sort_by"},
		} {
			msg := callToolErr(t, tc.tool, map[string]any{tc.prop: ""})
			if !strings.Contains(msg, "enum") {
				t.Fatalf("%s.%s=\"\" error = %q, want enum rejection", tc.tool, tc.prop, msg)
			}
		}
		callJSON(t, ctx, sess, "list_tracks", map[string]any{})
		callJSON(t, ctx, sess, "list_albums", map[string]any{})
		callJSON(t, ctx, sess, "list_artists", map[string]any{})
	})

	// Invalid enum values on write tools rejected upfront listing allowed values.
	t.Run("write tool enum rejections list allowed values", func(t *testing.T) {
		for _, tc := range []struct {
			tool string
			args map[string]any
			want string
		}{
			{"set_rating", map[string]any{"target_type": "podcast", "target_id": "t-1", "rating": 3}, "track"},
			{"remove_rating", map[string]any{"target_type": "podcast", "target_id": "t-1"}, "album"},
			{"set_scrobble", map[string]any{"track_id": "t-1", "mode": "invalid"}, "now_playing"},
			{"add_to_play_queue", map[string]any{"track_ids": []string{"t-1"}, "position": "invalid"}, "append"},
		} {
			msg := callToolErr(t, tc.tool, tc.args)
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("%s error = %q, want mention of %q", tc.tool, msg, tc.want)
			}
		}
	})
}
