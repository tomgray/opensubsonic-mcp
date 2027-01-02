# Configuration

`opensubsonic-mcp` is configured with environment variables for connection and authentication, and CLI flags for operational settings.

## Environment Variables

Connection, authentication, and default folder scope are configured via environment variables:

| Variable | Description |
| :--- | :--- |
| `OPENSUBSONIC_URL` | Required base URL (`http` or `https`; subpaths are preserved). Logs a warning for non-loopback `http://`. |
| `OPENSUBSONIC_USERNAME` | OpenSubsonic username (required with password auth; mutually exclusive with API key auth). |
| `OPENSUBSONIC_PASSWORD` | Password for username/password auth. Mutually exclusive with `OPENSUBSONIC_PASSWORD_FILE` and API key auth. |
| `OPENSUBSONIC_PASSWORD_FILE` | Path to a file containing the password (single trailing newline trimmed). Mutually exclusive with `OPENSUBSONIC_PASSWORD` and API key auth. |
| `OPENSUBSONIC_API_KEY` | API key for authentication. Mutually exclusive with `OPENSUBSONIC_API_KEY_FILE` and username/password auth. |
| `OPENSUBSONIC_API_KEY_FILE` | Path to a file containing the API key (single trailing newline trimmed). Mutually exclusive with `OPENSUBSONIC_API_KEY` and username/password auth. |
| `OPENSUBSONIC_MUSIC_FOLDER_ID` | Optional default music folder ID. |

## CLI Flags

Operational flags are CLI-only (not exposed as environment variables):

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--read-only` | `false` | Hide and disable all mutating tools (including `start_scan`). |
| `--log-level` | `info` | Log level (`debug`, `info`, `warn`, `error`). |
| `--log-format` | `text` | Log format on `stderr` (`text`, `json`). |
| `--max-pages` | `100` | Maximum pages fetched per scan. |
| `--scan-timeout` | `25s` | Timeout for multi-page `list_*` scans. |
| `--max-response-bytes` | `16777216` (`16 MiB`) | Maximum HTTP response size in bytes. |
| `--version` | — | Print version and exit. |
| `--help`, `-h` | — | Print help and exit. |

## Locking Down MCP Permissions

`opensubsonic-mcp` separates read tools (`get_*`, `list_*`) from write tools (`create_*`, `add_*`, `update_*`, `set_*`, `remove_*`, `delete_*`, `start_scan`) and declares MCP `ToolAnnotations` (`readOnlyHint`, `destructiveHint`, `openWorldHint`) on every tool.

### Strict Read-Only (`--read-only`)

Passing `--read-only` is the strongest and simplest lockdown when you never want mutations: it omits all 15 write tools (including `start_scan`) from `tools/list`, rejects calls to them, works identically in every MCP client, and avoids spending context tokens on unused write tool schemas.

```json
{
  "mcpServers": {
    "opensubsonic": {
      "command": "opensubsonic-mcp",
      "args": ["--read-only"]
    }
  }
}
```

See the [README Quick Start](README.md#quick-start) for full `env` configuration.

### Query Library and Manage Play Queue

A practical fine-grained profile is to **auto-allow all 18 read tools (`get_*`, `list_*`) plus the 3 play-queue write tools (`add_to_play_queue`, `remove_play_queue_tracks`, `set_play_queue`)** so the assistant can explore your library and manage your queue, while **prompting for approval (`ask`) on the remaining 12 write tools** (playlists, stars, ratings, `delete_play_queue`, `set_scrobble`, and `start_scan`). For a stricter setup, auto-allow only non-destructive `add_to_play_queue` and keep destructive `set_play_queue` (which replaces or clears the queue) and `remove_play_queue_tracks` on **Ask**.

All examples below assume the server is configured under the name `opensubsonic`.

#### [Claude Code](https://code.claude.com/docs/en/permissions)

Add the following to `~/.claude/settings.json` (user-wide) or `.claude/settings.json` (project). Claude Code supports tool-name globs after a literal `mcp__<server>__` prefix, and unmatched MCP tools prompt for approval in Manual mode (if you use `auto` mode and still want prompts for the remaining 12 write tools, add them to `"ask"`).

```json
{
  "permissions": {
    "allow": [
      "mcp__opensubsonic__get_*",
      "mcp__opensubsonic__list_*",
      "mcp__opensubsonic__add_to_play_queue",
      "mcp__opensubsonic__remove_play_queue_tracks",
      "mcp__opensubsonic__set_play_queue"
    ]
  }
}
```

#### [OpenAI Codex](https://developers.openai.com/codex/mcp)

Configure the server in `~/.codex/config.toml` (shared across Codex CLI, the IDE extension, and the ChatGPT desktop app) or `.codex/config.toml` (trusted projects). Setting `default_tools_approval_mode = "writes"` uses MCP `readOnlyHint` to auto-approve all 18 read tools while prompting on write tools, and the per-tool overrides auto-approve `add_to_play_queue`, `remove_play_queue_tracks`, and `set_play_queue`.

```toml
[mcp_servers.opensubsonic]
command = "opensubsonic-mcp"
default_tools_approval_mode = "writes"

[mcp_servers.opensubsonic.tools.add_to_play_queue]
approval_mode = "approve"

[mcp_servers.opensubsonic.tools.remove_play_queue_tracks]
approval_mode = "approve"

[mcp_servers.opensubsonic.tools.set_play_queue]
approval_mode = "approve"
```

#### [Google Antigravity](https://antigravity.google/docs/permissions)

Add these rules to `~/.gemini/antigravity-cli/settings.json` (Antigravity CLI), or under **Settings > Permissions > Allow** in the Antigravity App. Unconfigured MCP tools default to **Ask** under both **Request Review** and **Auto** presets. Because Antigravity `mcp(...)` rules match exact `mcp(server/tool)` names or `mcp(server/*)` (not `get_*` prefixes), list the 18 read tools and 3 play-queue write tools explicitly:

```json
{
  "permissions": {
    "allow": [
      "mcp(opensubsonic/get_server_info)",
      "mcp(opensubsonic/list_music_folders)",
      "mcp(opensubsonic/list_genres)",
      "mcp(opensubsonic/get_track)",
      "mcp(opensubsonic/list_tracks)",
      "mcp(opensubsonic/get_album)",
      "mcp(opensubsonic/list_albums)",
      "mcp(opensubsonic/get_artist)",
      "mcp(opensubsonic/list_artists)",
      "mcp(opensubsonic/get_playlist)",
      "mcp(opensubsonic/list_playlists)",
      "mcp(opensubsonic/get_play_queue)",
      "mcp(opensubsonic/get_scan_status)",
      "mcp(opensubsonic/get_similar_tracks)",
      "mcp(opensubsonic/get_artist_info)",
      "mcp(opensubsonic/get_top_tracks)",
      "mcp(opensubsonic/get_sonic_similar_tracks)",
      "mcp(opensubsonic/get_sonic_path)",
      "mcp(opensubsonic/add_to_play_queue)",
      "mcp(opensubsonic/remove_play_queue_tracks)",
      "mcp(opensubsonic/set_play_queue)"
    ]
  }
}
```

#### [Grok Build (formerly Cursor)](https://docs.grok.com/build/agents-window/reference/permissions)

Add the following to `~/.cursor/permissions.json` (user-wide) or `<workspace>/.cursor/permissions.json` (project), and set Run Mode to **Allowlist** under **Settings > Agents > Approvals & Execution**. `mcpAllowlist` accepts `server:tool` patterns with `*` globs, and unlisted tools prompt for approval in **Allowlist** mode.

```json
{
  "mcpAllowlist": [
    "opensubsonic:get_*",
    "opensubsonic:list_*",
    "opensubsonic:add_to_play_queue",
    "opensubsonic:remove_play_queue_tracks",
    "opensubsonic:set_play_queue"
  ]
}
```

The Grok Build Terminal UI (`grok`) uses `[permission]` in `~/.grok/config.toml` instead (with `MCPTool(opensubsonic__get_*)`, `MCPTool(opensubsonic__list_*)`, `MCPTool(opensubsonic__add_to_play_queue)`, `MCPTool(opensubsonic__remove_play_queue_tracks)`, and `MCPTool(opensubsonic__set_play_queue)`).

#### [Claude Desktop](https://modelcontextprotocol.io/docs/develop/connect-local-servers)

User-level `claude_desktop_config.json` does not support per-tool `allow`/`ask`/`deny` arrays. To match this profile, configure `opensubsonic-mcp` without `--read-only` and select **Always allow** for the read tools and `add_to_play_queue`, `remove_play_queue_tracks`, and `set_play_queue` when prompted (or in the connector's tool settings UI), leaving the remaining write tools on **Ask**. For strict read-only access with zero write prompts, pass `"args": ["--read-only"]` in `claude_desktop_config.json`.

### Blocking Tools Outright

To switch specific write tools from prompting (`ask`) to hard-blocking or hiding them:

- **Claude Code:** Add rules to `"permissions.deny"` in `settings.json` (for example `"mcp__opensubsonic__delete_*"`, `"mcp__opensubsonic__remove_playlist_tracks"`, `"mcp__opensubsonic__set_scrobble"`, `"mcp__opensubsonic__start_scan"`). Because evaluation order is **`deny` > `ask` > `allow`**, do **not** deny `mcp__opensubsonic__set_*`, `mcp__opensubsonic__add_*`, or `mcp__opensubsonic__remove_*` while allowing the play-queue write tools — `deny` always wins and will block them too (deny specific tools such as `set_star`, `set_rating`, `set_scrobble`, `add_playlist_tracks`, and `remove_playlist_tracks` individually instead). If blocking *all* writes via client globs instead of `--read-only`, cover every write prefix: `create_*`, `add_*`, `update_*`, `set_*`, `remove_*`, `delete_*`, and `start_scan`.
- **OpenAI Codex:** Add `disabled_tools = [...]` (or an allowlist via `enabled_tools = [...]`) under `[mcp_servers.opensubsonic]` in `config.toml` to hide tools completely.
- **Google Antigravity:** Add `mcp(opensubsonic/<tool>)` to `"permissions.deny"` in `settings.json`, or list tools in `disabledTools` (or `enabledTools`) in `~/.gemini/config/mcp_config.json` to hide them.
- **Claude Desktop:** Disable individual tools in the connector's tool settings UI, or use `--read-only` to hide all write tools.

## Manual JSON Configuration

For clients without a CLI command or agent-assisted setup (such as Claude Desktop), add an `opensubsonic` entry to your client's MCP config file:

| Client | macOS | Linux | Windows |
| :--- | :--- | :--- | :--- |
| **[Google Antigravity](https://antigravity.google/docs/mcp)** | `~/.gemini/config/mcp_config.json` | `~/.gemini/config/mcp_config.json` | `%USERPROFILE%\.gemini\config\mcp_config.json` |
| **[Cursor](https://cursor.com/docs/context/mcp)** | `~/.cursor/mcp.json` | `~/.cursor/mcp.json` | `%USERPROFILE%\.cursor\mcp.json` |
| **[Claude Desktop](https://modelcontextprotocol.io/docs/develop/connect-local-servers)** | `~/Library/Application Support/Claude/claude_desktop_config.json` | `~/.config/Claude/claude_desktop_config.json` | `%APPDATA%\Claude\claude_desktop_config.json` |
| **[VS Code](https://code.visualstudio.com/docs/copilot/customization/mcp-servers)** (Copilot) | `~/.copilot/mcp-config.json` | `~/.copilot/mcp-config.json` | `%APPDATA%\copilot\mcp-config.json` |

*(Cursor also supports a project-level `.cursor/mcp.json`.)*

Read-only setup (recommended default — remove `"args": ["--read-only"]` to enable write tools):

```json
{
  "mcpServers": {
    "opensubsonic": {
      "command": "opensubsonic-mcp",
      "args": ["--read-only"],
      "env": {
        "OPENSUBSONIC_URL": "https://music.example.com",
        "OPENSUBSONIC_USERNAME": "alice",
        "OPENSUBSONIC_PASSWORD": "your-password"
      }
    }
  }
}
```

Loading the password from a file instead of inline credentials:

```json
{
  "mcpServers": {
    "opensubsonic": {
      "command": "opensubsonic-mcp",
      "args": ["--read-only"],
      "env": {
        "OPENSUBSONIC_URL": "https://music.example.com",
        "OPENSUBSONIC_USERNAME": "alice",
        "OPENSUBSONIC_PASSWORD_FILE": "/path/to/password"
      }
    }
  }
}
```
