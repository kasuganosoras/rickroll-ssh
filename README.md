# Rickroll SSH

English | [简体中文](README.zh.md)

A fake SSH server written in Go.

Log in with any account from `config.yaml` (defaults: `root` / `Aa123456` and `deploy` / `Deploy@2024`) and you land on something that looks like a production Ubuntu box: a believable MOTD, a zsh-style prompt, and nothing else. Whatever command you type, the server plays a color terminal animation of **Rick Astley - Never Gonna Give You Up**, with the same timing and pacing as the source video.

> This is not a real shell. Commands are never executed; they only start the joke.

![Fake zsh and terminal character art](docs/preview.png)

## Features

- Pure-Go SSH server with password auth and **any SSH public key**
- **Any number of accounts and passwords**, plus an optional "any username + any password" mode
- Prompt and window title show the real login name, e.g. `deploy@prod-db-01:~$`
- Fake Ubuntu MOTD with load average, memory, pending updates, and last login
- zsh-style prompt: `root@prod-db-01:~#`
- Every command is intercepted and triggers the animation, except disconnect commands
- `exit` / `logout` / `quit` / `poweroff` / `halt` / `reboot` / `shutdown` close the connection immediately
- 5 resolution tiers (60×34 → 160×90), auto-selected for the terminal size and switched live on resize
- Embedded LRC lyrics synced to the video timeline, with the current line highlighted and the next line previewed
- Optional external LRC file, loaded once at startup
- Rendered with `▀` half-block characters: small terminals are downsampled, large ones get the higher-resolution embedded frames
- xterm-256 color, 12.5 fps, **3:33.04** total, matching the source video
- Press `q` or `Ctrl+C` to skip playback and return to the fake shell
- Auto-scales down when the window is too small and never upscales beyond 160×90
- `./rickroll convert input.mp4` turns any video into a character-art asset
- Records visitor IPs, connection duration, and playback counts for authenticated sessions that actually played something; inspect with `./rickroll view`
- Per-IP connection cap, per-connection session cap, and idle timeout to keep the prank from becoming a bandwidth sink
- File logging with configurable interval-based rotation and retention
- Generates and persists an Ed25519 SSH host key on first start
- Animation frames are embedded in the binary: no ffmpeg, video file, or network access at runtime

## Quick start

Requirements: Go 1.24+. ffmpeg is only needed when regenerating the animation.

```bash
# Build
make            # or: go build -o rickroll ./cmd/rickroll

# Start (listens on 0.0.0.0:2222 by default)
./rickroll
```

In another terminal:

```bash
ssh -p 2222 root@127.0.0.1
# Password: Aa123456
# Or try deploy / Deploy@2024
```

Then type any command:

```text
root@prod-db-01:~# whoami
```

And there he is.

## Configuration

Settings live in [`config.yaml`](config.yaml); restart the process after editing:

```yaml
server:
  listen: "0.0.0.0:2222"
  host_key: "data/host_key"
  ssh_banner: "SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu13.5"
  handshake_timeout_seconds: 30
  max_connections: 64
  # Concurrent connections allowed from one client IP (0 = unlimited).
  max_connections_per_ip: 8
  # SSH session channels allowed on one connection (0 = unlimited).
  max_sessions_per_connection: 4
  # Close authenticated clients that send no input and are not watching a
  # playback (0 = disabled).
  idle_timeout_seconds: 600

auth:
  # Any number of accounts; usernames must be unique, passwords must not be empty.
  accounts:
    - username: "root"
      password: "Aa123456"
    - username: "deploy"
      password: "Deploy@2024"
  # Accept any username with any password. Keep this false on any real host.
  accept_any_account: false
  # Accept any SSH public key, but only for the usernames listed above
  # (unless accept_any_account is enabled).
  accept_any_key: true
  max_attempts: 6

  # Legacy single-account form; only used when `accounts` is omitted.
  # username: "root"
  # password: "Aa123456"

shell:
  hostname: "prod-db-01"
  os: "Ubuntu 24.04.2 LTS"
  kernel: "6.8.0-60-generic"
  last_login_from: "10.10.14.37"

playback:
  speed: 1.0   # 1.0 matches the source video; usually leave this alone
  # External LRC lyrics file; empty uses the embedded copy.
  # A configured file is loaded once at startup, so restart after editing it.
  lyrics_file: ""
  # lyrics_file: "internal/player/lyrics.lrc"

stats:
  # Only connections that authenticated and started at least one playback are
  # recorded. Set to an empty string to disable.
  file: "data/visitors.jsonl"

logging:
  # Log file; empty logs only to stderr.
  file: "data/rickroll.log"
  # Rotate on this interval (Go duration). "0" or "" disables rotation.
  rotate: "24h"
  # Rotated files to retain; 0 keeps all of them.
  keep: 7
  # Mirror logs to stderr (captured by journald).
  stderr: true
```

### Account rules

- When `auth.accounts` is non-empty it is the only source of accounts. Every username in the list can log in with its password, and with any public key when `accept_any_key` is enabled.
- Removing `accounts` and keeping only the legacy `username` / `password` fields gives you single-account mode; old config files keep working unchanged.
- With `accept_any_account: true` the server stops checking passwords entirely: any username and any password reach the fake shell. Great for a "come one, come all" prank, **never for anything resembling a real host**.
- The prompt uses the username the client actually sent, e.g. `alice@prod-db-01:~$`; `root` gets `#`, everyone else gets `$`.

The listen address can also be overridden on the command line:

```bash
./rickroll -listen 127.0.0.1:2222
./rickroll -config /path/to/config.yaml
```

Other flags:

```bash
./rickroll help
./rickroll -version
./rickroll -debug
```

## Controls

| Input | Effect |
| --- | --- |
| Any non-empty command + Enter | Start the Rick Roll |
| `exit` / `logout` / `quit` / `poweroff` / `halt` / `reboot` / `shutdown` | Disconnect immediately |
| `q` / `Ctrl+C` during playback | Skip playback and return to the prompt |
| `Ctrl+C` at the prompt | Cancel the current input |
| `Ctrl+D` (empty line) | Log out |
| `Ctrl+L` / `Ctrl+U` / `Ctrl+W` | Clear screen / line / previous word |
| Arrow keys | Ignored (the fake shell does not move the cursor) |

## Limits, idle timeout, and logs

These settings keep a public deployment from turning into a bandwidth sink:

| Setting | Default | Behaviour |
| --- | --- | --- |
| `server.max_connections` | 64 | Total concurrent SSH transports |
| `server.max_connections_per_ip` | 8 | Concurrent transports from one client IP; extra connections are dropped before the SSH handshake. `0` disables the cap |
| `server.max_sessions_per_connection` | 4 | Session channels on one transport (a client can otherwise open many and play several animations at once). `0` disables the cap |
| `server.idle_timeout_seconds` | 600 | Closes authenticated connections with no input and no active playback. Any keypress, channel request, or running playback resets the timer. `0` disables it |

Logging is configured separately:

```yaml
logging:
  file: "data/rickroll.log"
  rotate: "24h"
  keep: 7
  stderr: true
```

- `file` receives every log line; leave it empty to log only to stderr.
- `rotate` accepts a Go duration (`30m`, `6h`, `24h`). Rotated files are named `rickroll-20261202-221500.log`; `0` or `""` keeps a single file.
- `keep` is the number of rotated files to retain; `0` keeps all of them.
- `stderr` mirrors output to standard error, which systemd captures in the journal.
- Rotation is checked when a line is written, so a completely silent server keeps its current file until the next log entry.
- Configuration errors that happen before the logger is built still go to stderr.

## Converting a video to character art

The `convert` subcommand turns any video into the character-art asset the server uses (`.rkf.gz`):

```bash
# Produce input.rkf.gz at 100 columns with the aspect ratio taken from the video
./rickroll convert input.mp4

# Explicit size and frame rate, plus a first-frame preview
./rickroll convert input.mp4 -width 120 -fps 15 -preview

# Replace one tier using the same rickroll.mp4 (drop-in when timing matches)
./rickroll convert rickroll.mp4 -width 100 -height 56 \
  -out internal/player/assets/rickroll-100x56.rkf.gz
make build
```

Flags:

| Flag | Description |
| --- | --- |
| `-out <path>` | Output path; `-` writes to stdout (default `<input>.rkf.gz`) |
| `-width <cols>` | Art width in columns; 0 means auto (default 100) |
| `-height <pixels>` | Pixel height, two pixels per row; odd values round up, 0 derives it from the video aspect ratio |
| `-fps <rate>` | Output frame rate (default 12.5) |
| `-quiet` | Hide progress output |
| `-preview` | Print the first frame in the terminal when done |

Notes:

- Requires `ffmpeg`. Reading the video dimensions requires `ffprobe`; when it is unavailable the tool assumes 16:9.
- The output format is identical to the embedded assets: a 24-byte header followed by one xterm-256 palette index per pixel, gzip-compressed.
- When replacing assets in the repo, every tier must share the same frame count and duration or the player refuses to load them. To swap the whole video, regenerate all tiers with `make asset`.
- `-preview` prints real character art, so the terminal must support UTF-8 and 256 colors.

## Resolution tiers

Five tiers are embedded. The player picks the largest one that fits the current terminal completely:

| Tier | Terminal needs at least | Typical use |
| --- | --- | --- |
| 60×34 | 60×17 | Small windows, split panes |
| 78×44 | 78×22 | Classic 80×24 |
| 100×56 | 100×28 | Medium windows |
| 120×68 | 120×34 | Wide terminals |
| 160×90 | 160×45 | Large screens, fullscreen |

Terminals smaller than the smallest tier get the 60×34 art scaled down proportionally; terminals larger than the biggest tier keep 160×90 centered instead of pointlessly upscaling. Resizing the window mid-playback re-selects the tier on the next frame.

The 160×90 tier in a 160×45 terminal:

![160×90 tier](docs/preview-large.png)

## Lyrics

The default lyrics are embedded from [`internal/player/lyrics.lrc`](internal/player/lyrics.lrc). To change them without rebuilding, point the config at an external file:

```yaml
playback:
  lyrics_file: "lyrics.lrc"
```

- The file is read once at startup; restart the service after editing it.
- An empty `lyrics_file` uses the embedded copy; relative paths resolve against the process working directory.
- Files are capped at 4 MiB to avoid accidentally loading something else. A missing or malformed file fails startup so problems surface early.

The format is standard LRC:

```text
[00:19.73]We're no strangers to love
[00:23.66]You know the rules and so do I
[00:35.88]
```

- The current line is bold white; the next line is previewed dimmed.
- Timestamp-only lines clear the display (instrumental breaks).
- Lyrics are looked up on the **source video timeline**, so setting `playback.speed` to 2.0 speeds them up in sync instead of drifting.
- The player reserves 2 rows below the art when possible, and otherwise overlays the bottom 2 rows instead of dropping to a lower resolution tier.
- Changing the embedded file requires `make build`; with an external file, restarting the service is enough and no video asset needs regenerating.

## Visitor stats

Only connections that **successfully authenticated and started at least one Rickroll playback** are recorded. Failed password/key attempts and quick `exit` connections are not counted.

Each record contains:

- `ip`: visitor IP (without the ephemeral port)
- `user`: the authenticated username
- `started` / `ended`: connection start and end times
- `duration_ms`: total SSH connection duration
- `playbacks`: how many times playback was triggered during the connection

The stats file defaults to `data/visitors.jsonl` (change `stats.file`, or set it to an empty string to disable). On a server, log in over your real management SSH and run:

```bash
cd /data/project/rickroll
./rickroll view
```

Common flags:

```bash
./rickroll view -limit 50
./rickroll view -config /data/project/rickroll/config.yaml
```

Output includes successful Rickrolled connections, unique IPs, unique accounts, total and average connection time, playback count, recent visitors (with account names), and a per-IP breakdown.

## Terminal requirements

- Any terminal with UTF-8, ANSI 256 colors, and `▀` (Upper Half Block) support
- `80×24` or larger recommended; smaller terminals still play, downsampled
- Audio is not transmitted over SSH; this is a pure character-art rendition

## Regenerating the animation

The repo already ships all 5 tiers (`internal/player/assets/rickroll-<width>x<height>.rkf.gz`), so a plain build works. To regenerate everything from `rickroll.mp4`:

```bash
make asset
```

To produce a single tier, or convert a different video, use [`./rickroll convert`](#converting-a-video-to-character-art):

```bash
./rickroll convert rickroll.mp4 -width 120 -height 68 -fps 12.5 \
  -out internal/player/assets/rickroll-120x68.rkf.gz
```

It produces exactly the same output as the developer tool:

```bash
go run ./tools/genasset -video rickroll.mp4 -width 120 -height 68 \
  -fps-num 25 -fps-den 2 \
  -out internal/player/assets/rickroll-120x68.rkf.gz
```

The generator can also read from stdin: `... | go run ./tools/genasset -in - ...`.

How generation works:

1. ffmpeg scales the video to the target tier (e.g. 60×34 or 160×90) and extracts rgb24 frames at 12.5 fps
2. The Go tool quantizes every pixel to the xterm-256 palette
3. A 24-byte header (size, frame rate, frame count, duration) is written, gzip-compressed, and embedded with `go:embed`

Current assets: every tier is 2663 frames at 12.5 fps, 213.04 seconds long; all five tiers total roughly 21.3 MiB compressed in the binary (about 85 MiB decoded at runtime).

## Project layout

```text
cmd/rickroll/          entry point, server, view / convert subcommands
internal/config/       YAML config loading and validation (multi-account, any-account mode)
internal/video/        .rkf frame format, ffmpeg decoding, RGB → palette encoding
internal/player/       ANSI rendering, lyrics, timeline, terminal scaling, playback control
internal/player/assets/embedded multi-resolution character-art assets
internal/player/lyrics.lrc  embedded LRC lyrics (override with playback.lyrics_file)
internal/logging/      logger setup and interval-based log rotation
internal/stats/        visitor record persistence (JSONL) and reading
internal/sshserver/    SSH auth, PTY, fake zsh, command interception
tools/genasset/        mp4/rgb24 → 256-color frame asset generator
```

## Tests

```bash
make test
make vet
```

Coverage includes configuration (multi-account, duplicate usernames, any-account mode, external lyrics path, limits, log rotation), the frame format, RGB → palette encoding, `convert` flags and output, LRC parsing and timeline, external lyrics loading, lyric rendering, resolution selection/scaling, per-IP and per-session limits, idle timeouts, time-based log rotation and retention, any-public-key auth, exec requests, disconnect commands, visitor stats, and the full SSH password/key login → PTY → fake shell → command → playback → resize-driven tier switch → `q` back to the prompt → `exit` / `Ctrl+D` flow.

## Caveats

- It listens on `0.0.0.0:2222` by default, the default passwords are public, and any SSH public key is accepted; with `accept_any_account` enabled, literally any username/password works. **Do not treat it as a real SSH service, and do not forget this once it is exposed to the internet.**
- It executes nothing, is not a honeypot, and collects no credentials — but playback consumes connection bandwidth, so add firewalling/rate limits before a public deployment.
- `rickroll.mp4` is only used to generate assets; it is never read at runtime.
- Please use this project only for jokes among friends and local demos, and respect the copyright terms of the video material.

## License

[MIT](LICENSE)
