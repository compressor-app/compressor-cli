# cmpsr

[![npm](https://img.shields.io/npm/v/@compressor-app/cli.svg)](https://www.npmjs.com/package/@compressor-app/cli) [![CI](https://github.com/compressor-app/compressor-cli/actions/workflows/ci.yml/badge.svg)](https://github.com/compressor-app/compressor-cli/actions/workflows/ci.yml) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

> **Try Compressor free.** Every account starts with 200 MB of compression and full API access. No credit card needed. [Create a free account](https://app.compressor.app/signup?utm_source=github&utm_medium=readme&utm_campaign=compressor-cli)

The command line for [Compressor](https://compressor.app). Compress, convert and resize images, video, audio and documents from your terminal.

[Overview and recipes](https://compressor.app/integrations/cli) · [Documentation](https://compressor.app/docs/api/cli) · [SDKs](https://compressor.app/docs/api/sdks) · [API keys](https://app.compressor.app) · [Help](https://compressor.app/help)

```
$ cmpsr images/ -r --format webp

✔ images/hero.png        2.41 MB → 312 kB   -87.1%  → images/hero.webp
✔ images/team/anna.jpg   1.12 MB → 148 kB   -86.8%  → images/team/anna.webp
– images/logo.svg        4.20 kB  already optimized
✔ images/team/ben.jpg    980 kB  → 131 kB   -86.6%  → images/team/ben.webp

4 files  ·  4.52 MB → 595 kB  ·  saved 3.92 MB (86.8%)  ·  3.4s
```

## Install

`cmpsr` is a single program with nothing to install beside it: no runtime, no libraries. It runs on macOS, Linux and Windows, on Intel and ARM.

```bash
# Homebrew (macOS and Linux)
brew install compressor-app/tap/cmpsr

# npm (any system with Node.js 18 or newer)
npm install -g @compressor-app/cli
```

Or download it: every [release](https://github.com/compressor-app/compressor-cli/releases/latest) has the program for each system, with checksums.

```bash
# Linux and macOS, straight from the release
curl -fsSL "https://github.com/compressor-app/compressor-cli/releases/latest/download/cmpsr-$(uname -s | tr A-Z a-z)-$(uname -m | sed 's/x86_64/x64/; s/aarch64/arm64/').tar.gz" | tar -xz cmpsr
sudo mv cmpsr /usr/local/bin/
```

On Windows, take `cmpsr-win32-x64.zip` from the release and put `cmpsr.exe` somewhere on your `PATH`, or use npm.

## Log in

```bash
cmpsr login
```

`cmpsr` shows a one-time code, copies it to your clipboard and opens the dashboard. Paste the code, confirm, and you are connected. An API key named after your computer is created for you and kept in the macOS Keychain or the Linux keyring (a file readable only by you where neither is available, as on Windows). `cmpsr logout` deletes the key again.

Other ways to authenticate:

| Command | When to use it |
|---|---|
| `COMPRESSOR_API_KEY=… cmpsr photo.jpg` | For CI. The variable wins over a saved login. |
| `cmpsr login --api-key <key>` | Save a key you already have. |
| `echo "$KEY" \| cmpsr login --with-key` | The same, without the key appearing in your shell history. |
| `cmpsr login --profile work` | Keep several logins; use one with `--profile work` or `CMPSR_PROFILE`. |

## Compress

```bash
cmpsr photo.jpg                          # writes photo.min.jpg
cmpsr *.png --format webp                # convert: a.png becomes a.webp
cmpsr images/ -r --in-place              # a folder and its subfolders, replacing originals
cmpsr images/ -r -d dist/images          # into another folder, same structure
cmpsr clip.mov -f mp4 --codec av1 -l ultra
cmpsr hero.png --resize 1600x900 --mode cover --gravity top
cmpsr https://example.com/big.png -o small.png
cat in.pdf | cmpsr --filename in.pdf > out.pdf
```

Originals are never touched unless you pass `--in-place` (add `--backup` to keep each one as `<name>.orig`). A result that is not smaller than its source is not saved, unless you asked for a conversion or resize, or pass `--keep-larger`.

### Where results go

| Option | Result |
|---|---|
| *(default)* | Next to the source, as `<name>.min.<ext>`. Change the suffix with `--suffix`. |
| `-o, --output <path>` | Exactly this file, or this folder when there are several inputs. `-o -` is standard output. |
| `-d, --out-dir <dir>` | This folder, keeping the structure of the inputs. |
| `-i, --in-place` | Replaces each source. A converted file takes the new extension. |
| `--stdout` | Standard output, for one input. |
| `--no-download` | Nothing is saved; the download URL is printed. |
| `-n, --skip-existing` | Skips inputs whose result is already there, before anything is uploaded. |

When two inputs would end up as the same file, such as `photo.png` and `photo.tiff` both converted to WebP, each result keeps the extension of its source (`photo.png.webp`, `photo.tiff.webp`), so no result replaces another.

### What to do with the files

| Option | What it does |
|---|---|
| `-l, --level <medium\|high\|ultra>` | How hard to compress. `high` is the default. |
| `-f, --format <format>` | Convert to `jpeg`, `png`, `webp`, `avif`, `mp4`, `webm`, `mp3`, `opus` or `pdf`. Repeat it for a folder of mixed files: `-f webp -f mp4`. |
| `--codec <h264\|av1\|vp8\|vp9>` | Video codec. |
| `--resize <WxH>`, `-w`, `-H` | Resize images and video. `1600x` sets only the width. |
| `--mode`, `--gravity`, `--background`, `--upscale` | How the frame is filled. |
| `--store <id> --store-bucket <name> …` | Write the result to your own storage through a storage connector. |
| `--async`, `--webhook <url>` | Queue the job and return at once. See [jobs](#jobs). |
| `--set image.resize.mode=cover` | Set any option of the [API](https://compressor.app/docs/api/getting-started) by its path. |
| `--options '{"image":{…}}'` or `--options @file.json` | Pass the API options as JSON. |

One set of flags covers every kind of file. Each flag is sent only to the kinds it applies to, so `cmpsr media/ -r -f webp -f mp4 --width 1280` converts the images to WebP and the videos to MP4 in one run.

### Which files

A folder contributes the files the API handles (images, video, audio, documents). Hidden files, `node_modules` and results of earlier runs are left out.

| Option | What it does |
|---|---|
| `-r, --recursive` | Go into subfolders. |
| `--include <glob>`, `--exclude <glob>` | Such as `"*.png"` or `"drafts/**"`. |
| `-t, --type <kind>` | Only `image`, `video`, `audio` or `document`. |
| `-a, --all`, `--hidden` | Take every file; include dotfiles. |
| `-c, --concurrency <n>` | Files in flight at once. The default is 4. |
| `--dry-run` | Show what would happen without sending anything. |
| `--fail-fast` | Stop at the first failure. |

## Watch a folder

```bash
cmpsr watch uploads/ -d optimized/
```

Compresses every file that appears in the folder, with the same options as `compress`. Stops with Ctrl+C.

## Jobs

```bash
cmpsr video.mov --async          # ● video.mov  queued  7f3c…
cmpsr jobs get 7f3c…             # status, sizes, download URL
cmpsr jobs wait 7f3c… -o out.mp4 # wait for it and save the result
cmpsr jobs download 7f3c…
```

## AI assistants (MCP)

`cmpsr` is also a [Model Context Protocol](https://modelcontextprotocol.io) server, so Claude, Cursor, VS Code, Codex and other assistants can compress, convert and resize files for you: "make the images in `public/` web-ready", "get this video under 10 MB".

```bash
cmpsr mcp setup
```

prints what to add for each assistant. For Claude Code it is one command:

```bash
claude mcp add compressor -- npx -y @compressor-app/cli mcp
```

Everywhere else it is this entry in the assistant's MCP configuration:

```json
{
  "mcpServers": {
    "compressor": { "command": "npx", "args": ["-y", "@compressor-app/cli", "mcp"] }
  }
}
```

Without Node.js, start the program itself: `"command": "cmpsr", "args": ["mcp"]`. `cmpsr mcp setup --binary` prints every snippet that way.

The assistant uses the account you are logged in to with `cmpsr login`. Where a login is not possible, add `"env": { "COMPRESSOR_API_KEY": "…" }` to the entry.

| Tool | What the assistant can do with it |
|---|---|
| `compress` | Compress, convert and resize files, folders and URLs, with the options of `cmpsr compress`. |
| `get_job` | Follow a job that was queued for a large file, and save its result. |
| `get_account` | See which account is connected and what is left of the quota. |

### Claude Code plugin and skill

For Claude Code there is also a plugin that adds the MCP server together with a skill, which teaches Claude how to use Compressor well: safe defaults, working towards a size limit, large videos.

```
/plugin marketplace add compressor-app/compressor-cli
/plugin install compressor@compressor
```

The skill alone is in [`plugin/skills/compress`](plugin/skills/compress/SKILL.md). It also works without the MCP server, by running `cmpsr` in a shell, and can be uploaded to the Claude apps as a skill.

The server runs on your computer and works with your local files. Files are uploaded to Compressor for processing, and each one counts against your quota like any other job. Originals are kept unless you ask the assistant to replace them.

## Project defaults and presets

`cmpsr init` creates a `.cmpsrrc.json`. `defaults` apply to every run inside the project; a preset is a named bundle of flags.

```json
{
  "defaults": { "level": "high" },
  "presets": {
    "web": { "format": ["webp", "mp4"], "width": 1920 },
    "thumbnail": { "format": ["webp"], "resize": "400x400", "mode": "cover" }
  }
}
```

```bash
cmpsr images/ -r --preset web
```

Flags you type win over a preset, and a preset wins over the defaults.

## Scripts and CI

- `--json` prints one JSON document on standard output: a `results` array and a `summary`.
- Results go to standard output; progress, notes and errors go to standard error.
- Without a terminal (a pipe, a CI log) there are no spinners, only one line per file. `--no-progress`, `--no-color` and `NO_COLOR` do the same by hand; `-q` prints errors only.
- Every job is sent with an idempotency key, so a retry after a network error never runs or bills a job twice.

| Exit code | Meaning |
|---|---|
| `0` | Everything succeeded. |
| `1` | At least one file failed. |
| `2` | The command was used incorrectly. |
| `3` | Not logged in, or the API key was rejected. |
| `130` | Interrupted. |

```yaml
# GitHub Actions
- run: npx @compressor-app/cli public/images -r --in-place
  env:
    COMPRESSOR_API_KEY: ${{ secrets.COMPRESSOR_API_KEY }}
```

For pull requests there is a ready-made action that compresses the images of a pull request and comments with the savings: [compressor-app/compress-action](https://github.com/compressor-app/compress-action).

## Docker

`cmpsr` also runs from a small container. Mount the folder to work on at `/work`:

```bash
docker run --rm -e COMPRESSOR_API_KEY -v "$PWD:/work" ghcr.io/compressor-app/cmpsr images/ -r --in-place
```

Everything after the image name is passed to `cmpsr`. On Linux, add `--user "$(id -u):$(id -g)"` so that the results belong to you and not to root. The image is built for `amd64` and `arm64`, with a tag for every version and `latest`.

## Everything else

| Command | What it does |
|---|---|
| `cmpsr account` | Who you are logged in as, your key and your quota. Also `cmpsr whoami`. |
| `cmpsr status` | Whether the API can be reached. |
| `cmpsr doctor` | Checks your login, connection and quota. |
| `cmpsr config` | Settings: `concurrency`, `suffix`, `level`, `out-dir`, `color`, `progress`. |
| `cmpsr webhooks verify` | Checks a `Compressor-Signature` header against a payload and your signing secret. |
| `cmpsr open [keys\|docs\|billing…]` | Opens the dashboard or the docs. |
| `cmpsr mcp` | The server for AI assistants; see [AI assistants](#ai-assistants-mcp). |
| `cmpsr completion <bash\|zsh\|fish>` | Shell completion: `eval "$(cmpsr completion zsh)"`. |

`cmpsr <command> --help` lists every option.

## Environment variables

| Variable | What it does |
|---|---|
| `COMPRESSOR_API_KEY` | API key. Wins over a saved login. |
| `COMPRESSOR_WEBHOOK_SECRET` | Default for `cmpsr webhooks verify --secret`. |
| `CMPSR_PROFILE` | The saved login to use. |
| `CMPSR_CONFIG_DIR` | Where settings are kept. Default `~/.config/cmpsr`. |
| `CMPSR_NO_KEYCHAIN` | Keep keys in a file instead of the system keychain. |
| `NO_COLOR`, `FORCE_COLOR` | Turn colour off or on. |

## Other ways to use Compressor

[Node.js](https://github.com/compressor-app/compressor-node) · [Python](https://github.com/compressor-app/compressor-python) · [PHP](https://github.com/compressor-app/compressor-php) · [HTTP API](https://compressor.app/docs/api/getting-started)

## Support

Questions and bug reports are welcome in this repository's issues, or through the [Help Center](https://compressor.app/help). When reporting a failed request, include the request ID that `cmpsr` prints under the error.

## Development

`cmpsr` is written in Go (`cmd/cmpsr`, `internal/cli`). Node.js is only used for the end-to-end tests and the npm package.

```bash
npm ci
npm run build       # bin/cmpsr for this computer
npm test            # go vet, go test, then the built binary end to end (build first)
npm run build:all   # every system: npm/bin/ for the npm package, dist/ for the release
```

The end-to-end tests run the binary against a stand-in API and drive its MCP server with the official MCP client. The npm package holds a small launcher (`npm/cmpsr.js`) and the binaries of every system.

## License

MIT
