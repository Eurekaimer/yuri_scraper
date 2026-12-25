[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8?logo=go&style=flat)](https://go.dev/)
[![Version](https://img.shields.io/badge/v0.7.0-7C3AED?style=flat)](https://github.com/Eurekaimer/yuri_scraper/releases)
[![CI](https://github.com/Eurekaimer/yuri_scraper/actions/workflows/ci.yml/badge.svg)](https://github.com/Eurekaimer/yuri_scraper/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-MITNC--1.0%20(No%20Claude)-orange?style=flat)](LICENSE)

# YuriScraper

> 本地优先、多来源的电子书下载器，提供桌面窗口、终端界面与命令行。

**YURI** 桌面窗口（基于 [MyGo](https://mygo.run/docs/getting-started)）、Bubble Tea 终端界面和命令行共用同一套 Go 应用服务、本地书库与流式 TXT/EPUB 导出管线。

[English](README.md) · [架构说明](ARCHITECTURE.md)

## 界面预览

**YURI 桌面窗口**

![YURI 桌面窗口](docs/images/gui-desktop.png)

| YURI 窄屏布局 | 终端界面（TUI） |
| :---: | :---: |
| <img src="docs/images/gui-narrow.png" alt="YURI 窄屏布局" width="260" /> | <img src="docs/images/tui-library.png" alt="YURI 终端界面" width="560" /> |

## 内容来源

| 来源 | 访问方式 | 支持情况 |
|---|---|---|
| 52书库（`52shuku`） | 公开访问 | 搜索、元数据、章节下载 |
| 百合会（`yamibo`） | 账号密码 | 论坛搜索、目录/电梯识别、楼层正文下载 |

账号密码与会话 Cookie 仅存于内存，不写入配置、历史或日志。登录或下载中途触发安全验证时，程序会暂停并在独立的 Chrome / Chromium / Edge 窗口中等待人工验证；完成后请保持窗口打开，受阻页面将自动降速串行恢复。

## 安装

从 [GitHub Releases](https://github.com/Eurekaimer/yuri_scraper/releases) 下载单文件程序，或从源码安装用户级命令（需要 Go 1.27.3+，无需 `sudo`）：

```bash
git clone https://github.com/Eurekaimer/yuri_scraper.git
cd yuri_scraper
go run ./cmd/yuri_scraper install    # 构建 ~/.local/bin/yuri-scraper
```

## 使用方式

### YURI 桌面窗口

```bash
yuri-scraper gui                     # 打开 YURI 桌面窗口
yuri-scraper gui --no-open           # 打印仅供本机使用的私有链接（勿分享）
```

- Linux 需 GTK 4.14+ 与 WebKitGTK 6.0，Windows 使用 WebView2。
- 关闭窗口会取消当前任务，但已下载章节缓存会保留。
- 恢复部分下载的书籍：在原书库下登录百合会后，点击书库中的 **回填失败章节**。

### 终端界面（TUI）

不带参数直接运行 `yuri-scraper`（或 `yuri-scraper tui`）。

| 键位 | 说明 |
|---|---|
| `j/k`、方向键、`g g`/`G` | 移动光标 |
| `/` 或 `i`、`Enter` | 搜索 / 开始下载 |
| `s` / `b` / `t` | 切换书源 / 书库 / 任务页 |
| `a`/`d` 或 `1`–`5` | 下载中实时调速 |
| `r` / `x` / `!` / `?` | 重试 / 取消 / 诊断日志 / 帮助 |

### 命令行（CLI）

数据输出到 stdout，进度与诊断信息输出到 stderr，支持 `--json` 管道处理。

```bash
yuri-scraper search --source 52shuku --json "书名"
yuri-scraper download --source 52shuku "https://www.52shuku.net/gl/1/abc.html"
yuri-scraper library list --json
yuri-scraper retry <ID>                                # 从缓存回填失败章节
yuri-scraper open <ID>                                 # 用默认阅读器打开
yuri-scraper remove <ID> --yes                         # 移入 .trash
yuri-scraper repair novels/*.epub --in-place --json    # 合并续页并重建目录
```

退出码：`0` 成功，`1` 失败，`2` 参数错误，`3` 部分下载，`130` 用户中止。

## 配置与存储

```yaml
output_dir: novels
format: epub
concurrency: 8
rate_limit: 2.0
retry_count: 3
```

- 成品保存为 `<output_dir>/<书名>-<hash>.<ext>`，同名书不会互相覆盖。
- 已成功章节原子缓存在 `.cache/<book-hash>/`；失败项记录在 `.failed.json`，并按 `retry_count` 自动降速回填。
- 同一书库目录同一时间仅允许一个写入者（`.library.lock`）。更多细节见 [ARCHITECTURE.md](ARCHITECTURE.md)。

## 开发

```bash
go test -short ./...
go vet ./...
make build
```

## 使用边界

仅用于个人阅读整理。请使用保守速率，遵守网站规则与版权要求，不要绕过访问限制或传播下载内容。

## 协议

[MIT + NO CLAUDE License (MITNC-1.0)](LICENSE)（`LicenseRef-MITNC-1.0`）—— 除 Anthropic, PBC 及其关联实体/模型（含 Claude）外，按 MIT 风格自由许可使用。不属于 OSI 认证的开源协议。
