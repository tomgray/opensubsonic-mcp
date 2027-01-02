# opensubsonic-mcp

Connect your AI assistant directly to your self-hosted music library.

`opensubsonic-mcp` is a Model Context Protocol (MCP) server for any [OpenSubsonic](https://opensubsonic.github.io/docs/api-reference/)-compatible music server — such as Navidrome, Gonic, LMS, or Ampache. Give your agent purpose-built tools to explore your library, run smart library queries, and safely manage playlists and playback state.

## What You Can Do

Turn your music collection into a conversation — ask for exactly what you're in the mood for:

- *"Build a playlist of 5-star or starred tracks I haven't listened to in six months."*
- *"Find a rock album I really like that I haven't played recently, then queue it up."*
- *"Create a Sunday morning jazz playlist from my library and check what's already in my play queue."*
- *"Remove any tracks I've rated 2 stars or lower from my 'Road Trip' playlist."*

## Features

- **Smart library queries** — filter and sort tracks, albums, and artists by rating, starred status, play count, last-played date, genre, or year in a single call, returning only the fields the agent needs.
- **Similarity & artist discovery** — fetch similar tracks, artist bios and similar artists, artist top tracks, and (when supported) sonic similarity matches and paths.
- **Playlist management** — browse playlists, create new ones, append tracks, edit metadata, and remove tracks with index verification so edits never drop the wrong song.
- **Play queue, ratings & stars** — inspect, append/play-next (including whole albums), trim, replace, or clear your play queue, star or rate tracks, albums, and artists, and record scrobbles.
- **Library visibility & scans** — list music folders and genres, check server info and scan status, or trigger a library rescan.
- **Fine-grained permission controls** — reads, creates, updates, deletions, and scans are separate tools, with `--read-only` to disable mutations entirely.

## Installation

### macOS (Homebrew)

```bash
brew tap tomgray/opensubsonic-mcp https://github.com/tomgray/opensubsonic-mcp.git
brew install opensubsonic-mcp
```

### Linux (`.deb` / `.rpm`)

Download the matching package for your architecture (`amd64`/`arm64` for `.deb`, `x86_64`/`aarch64` for `.rpm`) from the [Releases](https://github.com/tomgray/opensubsonic-mcp/releases) page:

```bash
# Debian / Ubuntu
sudo apt install ./opensubsonic-mcp_*.deb

# Fedora / RHEL / openSUSE
sudo dnf install ./opensubsonic-mcp-*.rpm
```

### Prebuilt Binary Archives

Download the archive for your platform from the [Releases](https://github.com/tomgray/opensubsonic-mcp/releases) page (`opensubsonic-mcp_*_darwin_all.zip` for Intel and Apple Silicon macOS, `opensubsonic-mcp_*_windows_amd64.zip` / `opensubsonic-mcp_*_windows_arm64.zip` for Windows, or `opensubsonic-mcp_*_linux_amd64.tar.gz` / `opensubsonic-mcp_*_linux_arm64.tar.gz` for Linux), verify it against `checksums.txt`, extract it, and place `opensubsonic-mcp` (or `opensubsonic-mcp.exe`) on your `PATH`.

> Note: Direct macOS and Windows `.zip` downloads are unsigned. On macOS, if Gatekeeper blocks execution, remove the quarantine attribute with `xattr -d com.apple.quarantine /path/to/opensubsonic-mcp`. On Windows, SmartScreen may warn on first run.

### Nix

```bash
nix run github:tomgray/opensubsonic-mcp
# or install into your profile:
nix profile install github:tomgray/opensubsonic-mcp
```

## Quick Start

After installing `opensubsonic-mcp`, configure it as a `stdio` MCP server in your agent harness. The examples below pass `--read-only` by default so your assistant can explore your library without modifying playlists, ratings, stars, or your play queue — remove `--read-only` when you want write access.

### Ask Your Agent

Paste this prompt into your AI assistant (such as Google Antigravity, Claude Code, Codex, Cursor, or VS Code Copilot) with your server URL and credentials:

```text
Configure opensubsonic-mcp as a local stdio MCP server named "opensubsonic" with the --read-only flag and these environment variables:
- OPENSUBSONIC_URL=https://music.example.com
- OPENSUBSONIC_USERNAME=alice
- OPENSUBSONIC_PASSWORD=your-password
```

### Or Add via CLI

#### [Claude Code](https://code.claude.com/docs/en/mcp)

```bash
claude mcp add \
  --env OPENSUBSONIC_URL=https://music.example.com \
  --env OPENSUBSONIC_USERNAME=alice \
  --env OPENSUBSONIC_PASSWORD=your-password \
  --transport stdio opensubsonic -- opensubsonic-mcp --read-only
```

#### [Google Antigravity](https://antigravity.google/docs/mcp)

```bash
agy mcp add \
  --env OPENSUBSONIC_URL=https://music.example.com \
  --env OPENSUBSONIC_USERNAME=alice \
  --env OPENSUBSONIC_PASSWORD=your-password \
  opensubsonic -- opensubsonic-mcp --read-only
```

#### [Codex CLI](https://developers.openai.com/codex/mcp)

```bash
codex mcp add \
  --env OPENSUBSONIC_URL=https://music.example.com \
  --env OPENSUBSONIC_USERNAME=alice \
  --env OPENSUBSONIC_PASSWORD=your-password \
  opensubsonic -- opensubsonic-mcp --read-only
```

> Tip: To avoid putting secrets in chat or shell history, use `OPENSUBSONIC_PASSWORD_FILE=/path/to/password` (or `OPENSUBSONIC_API_KEY_FILE`) instead of `OPENSUBSONIC_PASSWORD`. You can also authenticate with `OPENSUBSONIC_API_KEY` instead of a username and password.

See [CONFIG.md](CONFIG.md) for all environment variables, CLI flags, [examples of locking down MCP permissions](CONFIG.md#locking-down-mcp-permissions), and [manual JSON configuration](CONFIG.md#manual-json-configuration) (for clients like Claude Desktop).

### Verify Your Setup

Reload your MCP servers or start a new session if your client requires it, then ask your assistant to call `get_server_info` (for example: *"Check my OpenSubsonic server info"*). It runs a live ping and extension probe to confirm your URL, credentials, and server version.

## Tools

`opensubsonic-mcp` exposes 33 MCP tools (18 read-only, 15 write). Pass `--read-only` to hide and disable all write tools. See [TOOLS.md](TOOLS.md) for the full list.

## Development

`opensubsonic-mcp` is written in Go and packaged with Nix Flakes. See [DEVELOPMENT.md](DEVELOPMENT.md) for build, dev shell, formatting, and test instructions, and [docs/designs/opensubsonic-mcp.md](docs/designs/opensubsonic-mcp.md) for the full design.

## License

Licensed under the [Apache License, Version 2.0](LICENSE).

[![Listed on mcpservers.org](https://mcpservers.org/badge.svg)](https://mcpservers.org/servers/tomgray/opensubsonic-mcp)
[![M8ven Score](https://m8ven.ai/badge/mcp/tomgray-opensubsonic-mcp-fpktvc?v=8eddd368fb755b495aa830a802d5f757)](https://m8ven.ai/mcp/tomgray-opensubsonic-mcp-fpktvc?s=readme)
