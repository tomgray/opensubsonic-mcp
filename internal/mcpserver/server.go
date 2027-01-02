package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/tomgray/opensubsonic-mcp/internal/subsonic"
)

const (
	maxBatchSize      = 500
	defaultServerInfo = "dev"
)

// Client defines the *subsonic.Client surface required by the MCP server.
type Client interface {
	QueryClient
	Capabilities(ctx context.Context) (subsonic.Capabilities, error)
	GetServerInfo(ctx context.Context) (*subsonic.ServerInfo, error)
	GetMusicFolders(ctx context.Context) ([]subsonic.MusicFolder, error)
	GetSong(ctx context.Context, id string) (*subsonic.Child, error)
	GetSimilarSongs(ctx context.Context, id string, count int) ([]subsonic.Child, error)
	GetSimilarSongs2(ctx context.Context, id string, count int) ([]subsonic.Child, error)
	GetArtistInfo2(ctx context.Context, p subsonic.ArtistInfo2Params) (*subsonic.ArtistInfo2, error)
	GetTopSongs(ctx context.Context, p subsonic.TopSongsParams) ([]subsonic.Child, error)
	GetSonicSimilarTracks(ctx context.Context, id string, count int) ([]subsonic.SonicMatch, error)
	FindSonicPath(ctx context.Context, p subsonic.SonicPathParams) ([]subsonic.SonicMatch, error)
	GetPlaylists(ctx context.Context) ([]subsonic.Playlist, error)
	GetPlaylist(ctx context.Context, id string) (*subsonic.Playlist, error)
	GetPlayQueue(ctx context.Context) (*subsonic.PlayQueue, error)
	GetPlayQueueByIndex(ctx context.Context) (*subsonic.PlayQueue, error)
	GetScanStatus(ctx context.Context) (*subsonic.ScanStatus, error)
	CreatePlaylist(ctx context.Context, name string, songIDs []string) (*subsonic.Playlist, error)
	UpdatePlaylist(ctx context.Context, p subsonic.UpdatePlaylistParams) error
	DeletePlaylist(ctx context.Context, id string) error
	Star(ctx context.Context, p subsonic.StarParams) error
	Unstar(ctx context.Context, p subsonic.StarParams) error
	SetRating(ctx context.Context, id string, rating int) error
	SavePlayQueue(ctx context.Context, p subsonic.SavePlayQueueParams) error
	SavePlayQueueByIndex(ctx context.Context, p subsonic.SavePlayQueueParams) error
	Scrobble(ctx context.Context, p subsonic.ScrobbleParams) error
	StartScan(ctx context.Context) (*subsonic.ScanStatus, error)
}

var _ Client = (*subsonic.Client)(nil)

// Options configures a Server.
type Options struct {
	Client               Client
	DefaultMusicFolderID string
	MaxPages             int
	ScanTimeout          time.Duration
	ReadOnly             bool
	Logger               *slog.Logger
	RNG                  *rand.Rand
	Now                  func() time.Time
	Version              string
}

// Server registers OpenSubsonic read and optional write tools on an *mcp.Server.
type Server struct {
	client      Client
	engine      *QueryEngine
	logger      *slog.Logger
	mcp         *mcp.Server
	playlistMu  sync.Mutex
	playQueueMu sync.Mutex
}

// New builds a Server and statically registers all enabled tools without calling upstream.
func New(opts Options) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	ver := opts.Version
	if ver == "" {
		ver = defaultServerInfo
	}
	s := &Server{
		client: opts.Client,
		engine: &QueryEngine{
			Client:               opts.Client,
			DefaultMusicFolderID: opts.DefaultMusicFolderID,
			MaxPages:             opts.MaxPages,
			ScanTimeout:          opts.ScanTimeout,
			RNG:                  opts.RNG,
			Now:                  opts.Now,
		},
		logger: logger,
		mcp: mcp.NewServer(&mcp.Implementation{
			Name:    "opensubsonic-mcp",
			Version: ver,
		}, nil),
	}
	s.registerReadTools()
	if !opts.ReadOnly {
		s.registerWriteTools()
	}
	return s
}

// MCPServer returns the underlying go-sdk *mcp.Server.
func (s *Server) MCPServer() *mcp.Server {
	return s.mcp
}

// Run serves MCP requests over the provided transport until EOF or ctx cancellation.
func (s *Server) Run(ctx context.Context, t mcp.Transport) error {
	return s.mcp.Run(ctx, t)
}

type emptyInput struct{}

type callMetrics struct {
	route         string
	upstreamCalls int
	pagesScanned  int
	itemsScanned  int
	itemsMatched  int
}

func (s *Server) logCall(tool string, start time.Time, m callMetrics, err error) {
	attrs := []any{
		"tool", tool,
		"route", m.route,
		"upstream_calls", m.upstreamCalls,
		"pages_scanned", m.pagesScanned,
		"items_scanned", m.itemsScanned,
		"items_matched", m.itemsMatched,
		"duration_ms", time.Since(start).Milliseconds(),
	}
	var apiErr *subsonic.APIError
	if errors.As(err, &apiErr) {
		attrs = append(attrs, "subsonic_error_code", apiErr.Code)
	}
	if err != nil {
		s.logger.Warn("tool call failed", attrs...)
		return
	}
	s.logger.Info("tool call completed", attrs...)
}

func annotations(ro, destr, idemp, open bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{
		ReadOnlyHint:    ro,
		DestructiveHint: &destr,
		IdempotentHint:  idemp,
		OpenWorldHint:   &open,
	}
}

func jsonResult(v any) (*mcp.CallToolResult, any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return errResult(fmt.Sprintf("failed to marshal response: %v", err))
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(b)}},
	}, nil, nil
}

func errResult(msg string) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}, nil, nil
}

func makeProgressFunc(ctx context.Context, req *mcp.CallToolRequest) ProgressFunc {
	if req == nil || req.Params == nil || req.Session == nil {
		return nil
	}
	token := req.Params.GetProgressToken()
	if token == nil {
		return nil
	}
	return func(itemsScanned int) {
		_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
			ProgressToken: token,
			Progress:      float64(itemsScanned),
		})
	}
}

func validateCollectionPage(limitPtr *int, offset int) (int, int, error) {
	limit := defaultLimit
	if limitPtr != nil {
		limit = *limitPtr
	}
	if limit <= 0 {
		return 0, 0, fmt.Errorf("limit must be > 0 (got %d)", limit)
	}
	if limit > maxWindow {
		return 0, 0, fmt.Errorf("limit must be <= %d (got %d)", maxWindow, limit)
	}
	if offset < 0 {
		return 0, 0, fmt.Errorf("offset must be >= 0 (got %d)", offset)
	}
	return limit, offset, nil
}

func validateIDSlice(name string, ids []string) error {
	for i, id := range ids {
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("%s[%d] must not be empty or whitespace", name, i)
		}
	}
	return nil
}

func validateBatchIDs(name string, ids []string, max int) error {
	if len(ids) > max {
		return fmt.Errorf("%s exceeds maximum batch size of %d (got %d); split into smaller calls", name, max, len(ids))
	}
	return validateIDSlice(name, ids)
}
