# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.0.2](https://github.com/compressor-app/compressor-cli/compare/v1.0.1...v1.0.2) (2026-12-11)


### Bug Fixes

* name the MCP server for the MCP Registry and list each release there ([265b244](https://github.com/compressor-app/compressor-cli/commit/265b2447147e3d8e47281ff58233b4910e3e674b))

## [1.0.1](https://github.com/compressor-app/compressor-cli/compare/v1.0.0...v1.0.1) (2026-12-10)


### Bug Fixes

* never write two results to the same file ([5091e96](https://github.com/compressor-app/compressor-cli/commit/5091e960edb35ea45ffd49973d42a2e734661cda))

## [1.0.0](https://github.com/compressor-app/compressor-cli/compare/v0.1.0...v1.0.0) (2026-12-10)


### Features

* rewrite cmpsr in Go as a single binary ([f12dd74](https://github.com/compressor-app/compressor-cli/commit/f12dd7490a08fad75314bdc9b0fccf6991192ca7))

## [0.1.0] - 2026-12-07

### Added

- `cmpsr compress` (also plain `cmpsr <files>`): files, folders, URLs and standard input; conversion, resizing,
  storage connectors, asynchronous jobs and webhooks; results next to the source, in place, in another folder or
  on standard output.
- `cmpsr login` with a one-time code confirmed in the browser, `logout`, `account`, and profiles for several logins.
  Keys are kept in the macOS Keychain or the Linux keyring, with a private file as the fallback.
- `cmpsr watch`, `jobs`, `status`, `doctor`, `config`, `init`, `webhooks verify`, `open` and `completion`.
- `cmpsr mcp`: a Model Context Protocol server, so AI assistants can compress, convert and resize files with the
  account you are logged in to. `cmpsr mcp setup` shows how to add it to Claude, Cursor, VS Code, Windsurf and Codex.
- A Claude Code plugin (`/plugin marketplace add compressor-app/compressor-cli`) with the MCP server and a skill.
- Project defaults and presets in `.cmpsrrc.json`.
- `--json` output, plain output without a terminal, and distinct exit codes for scripts.
- A Docker image, `ghcr.io/compressor-app/cmpsr`, for `amd64` and `arm64`.
