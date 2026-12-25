[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8?logo=go&style=flat)](https://go.dev/)
[![Version](https://img.shields.io/badge/v0.7.0-7C3AED?style=flat)](https://github.com/Eurekaimer/yuri_scraper/releases)
[![CI](https://github.com/Eurekaimer/yuri_scraper/actions/workflows/ci.yml/badge.svg)](https://github.com/Eurekaimer/yuri_scraper/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-MITNC--1.0%20(No%20Claude)-orange?style=flat)](LICENSE)

# YuriScraper

> A local-first, multi-source ebook downloader with desktop GUI, TUI, and CLI.

The **YURI** desktop window ([MyGo](https://mygo.run/docs/getting-started)), Bubble Tea TUI, and scriptable CLI share one Go application service, local library, and streamed TXT/EPUB pipeline.

[中文文档](README_zh.md) · [Architecture](ARCHITECTURE.md)

## Preview

**YURI Desktop**

![YURI Desktop](docs/images/gui-desktop.png)

| YURI Narrow Layout | Terminal UI (TUI) |
| :---: | :---: |
| <img src="docs/images/gui-narrow.png" alt="YURI Narrow" width="260" /> | <img src="docs/images/tui-library.png" alt="YURI TUI" width="560" /> |

## Sources

| Source | Access | Support |
|---|---|---|
| 52shuku (`52书库`) | Public | Search, metadata, chapter download |
| Yamibo (`百合会`) | Account | Forum search, catalog/elevator detection, post download |

Credentials and cookies stay in memory and are never written to config, history, or logs. If Yamibo triggers a security check during sign-in or download, complete it in the isolated Chrome/Chromium/Edge window and keep the window open; blocked requests resume serially at reduced speed.

## Install

Download a release binary from [GitHub Releases](https://github.com/Eurekaimer/yuri_scraper/releases), or install from source (Go 1.27.3+, no `sudo`):

```bash
git clone https://github.com/Eurekaimer/yuri_scraper.git
cd yuri_scraper
go run ./cmd/yuri_scraper install    # builds ~/.local/bin/yuri-scraper
```

## Usage

### YURI Desktop

```bash
yuri-scraper gui                     # opens the YURI desktop window
yuri-scraper gui --no-open           # prints a private one-time local URL
```

- Linux requires GTK 4.14+ and WebKitGTK 6.0; Windows uses WebView2.
- Closing the window cancels the active job while preserving downloaded chapter checkpoints.
- To resume a partial book, sign in (for Yamibo) and click **回填失败章节** in the library panel.

### Terminal UI (TUI)

Run `yuri-scraper` with no arguments (or `yuri-scraper tui`).

| Keys | Action |
|---|---|
| `j/k`, arrows, `g g`/`G` | Move cursor |
| `/` or `i`, `Enter` | Search / start download |
| `s` / `b` / `t` | Switch to Sources / Library / Task |
| `a`/`d` or `1`–`5` | Adjust speed live during download |
| `r` / `x` / `!` / `?` | Retry / cancel / diagnostics / help |

### Command Line (CLI)

Data goes to stdout and logs to stderr, so `--json` is pipe-friendly.

```bash
yuri-scraper search --source 52shuku --json "书名"
yuri-scraper download --source 52shuku "https://www.52shuku.net/gl/1/abc.html"
yuri-scraper library list --json
yuri-scraper retry <ID>                                # backfill failed chapters from cache
yuri-scraper open <ID>                                 # open in default reader
yuri-scraper remove <ID> --yes                         # move to .trash
yuri-scraper repair novels/*.epub --in-place --json    # merge Page N & rebuild TOC
```

Exit codes: `0` success, `1` failure, `2` usage error, `3` partial download, `130` canceled.

## Configuration & Storage

```yaml
output_dir: novels
format: epub
concurrency: 8
rate_limit: 2.0
retry_count: 3
```

- Finished books are saved as `<output_dir>/<book>-<hash>.<ext>`.
- Successful chapters are atomically cached under `.cache/<book-hash>/`; failed chapters are recorded in `.failed.json` and retried automatically in slower backfill rounds (`retry_count`).
- Only one download runs at a time per output directory (`.library.lock`). See [ARCHITECTURE.md](ARCHITECTURE.md) for full details.

## Development

```bash
go test -short ./...
go vet ./...
make build
```

## Responsible Use

For personal reading organization only. Keep request rates conservative, respect site rules and copyright, and do not redistribute downloaded content.

## License

[MIT + NO CLAUDE License (MITNC-1.0)](LICENSE) (`LicenseRef-MITNC-1.0`) — permissive MIT-style rights for everyone except Anthropic, PBC and its affiliates/models (including Claude). Not OSI-approved open source.
