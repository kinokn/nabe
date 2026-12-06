# Nabe third-party notices

Nabe's application code is offered under the MIT terms in [LICENSE](../LICENSE).

## External media tools

| Component | Verified upstream asset and license | Invocation |
| --- | --- | --- |
| FFmpeg and ffprobe | `n8.1.4-3-gdda796fddf-20261205`, Linux amd64 GPL static build. Both executables match the published archive byte for byte and report GPL-3.0-or-later with `--enable-gpl --enable-version3`. [Build release](https://github.com/FFmpeg-Builds/FFmpeg-Builds/releases/tag/autobuild-2026-12-05-12-43) · [FFmpeg license guidance](https://ffmpeg.org/legal.html) · [GPL text](FFmpeg-GPL-3.0.txt) | Separate executables |
| DanmakuFactory | `1.70 CLI`, upstream Linux amd64 asset 471245242, automated build from commit `1c575c6cda49d32457fd3d7436c722c8999c0633`. The executable matches the previously used local tool byte for byte. MIT license at the exact source commit. [Upstream artifact](https://api.github.com/repos/hihkm/DanmakuFactory/releases/assets/471245242) · [Source and license](https://raw.githubusercontent.com/hihkm/DanmakuFactory/1c575c6cda49d32457fd3d7436c722c8999c0633/LICENSE) · [MIT text](DanmakuFactory-MIT.txt) | Separate executable |

The release has an empty `bin/` directory. Setup fetches external tools directly
from upstream and verifies the archives and extracted files against
`third_party/dependencies.lock` in the source tree. The package includes a copy
at `metadata/dependencies.lock`. The DanmakuFactory asset-ID URL identifies the
specific upload. The upstream browser download is a fallback for API limits
and must pass the same pinned hash.

The Nabe executable embeds a synthetic single-frame HEVC/FLV fixture used to
test decoder compatibility. See `internal/deps/hevc-flv.bin` in the source tree.

`make package-offline` is for personal use. Public distribution of an FFmpeg
bundle requires the exact corresponding source for the supplied build,
including applicable patches, build and installation scripts, and covered
libraries, as well as the applicable notices and a GPL-compliant distribution
method. The verified upstream build archive and full accompanying source
materials are different deliverables. [GPL version 3, section 6](https://www.gnu.org/licenses/gpl-3.0.html#section6)

If a personal bundle uses different compatible builds, `metadata/BUILD-INFO` records
the actual executable hashes. The external license rows above cover the
assets in the lock.

No fonts ship in either package. Proprietary fonts such as Microsoft YaHei
are supplied locally by their licensed users. Any future Maple Mono CN bundle
must preserve the exact release's copyright and SIL Open Font License text
and follow its reserved-font-name terms. [Maple Mono OFL](https://github.com/subframe7536/maple-font/blob/variable/OFL.txt)

## Linked Go code

The inventory covers Go 1.24.13 builds of Nabe for Linux amd64 and the Windows
amd64 cross-build. It comes from `CGO_ENABLED=0 go list -deps` and is checked
against the Linux binary's module information during packaging. The Go
standard library uses BSD-3-Clause terms with Go's patent grant. Copyright
notices, upstream license text, Go runtime terms and bundled SQLite, musl and
netdb materials appear in [Go-dependencies.txt](Go-dependencies.txt).

Windows is cross-build-only. The pinned `go-localereader` README declares MIT,
and the tagged module lacks a license file. Upstream includes the MIT text on
its current branch. Confirm the notice for the pinned code before distributing
a Windows build. [Tagged module](https://pkg.go.dev/github.com/mattn/go-localereader@v0.0.1) · [Upstream license](https://github.com/mattn/go-localereader/blob/master/LICENSE)

| Go module | Version | License | Linked on |
| --- | --- | --- | --- |
| `github.com/atotto/clipboard` | `v0.1.4` | BSD-3-Clause | Linux, Windows |
| `github.com/aymanbagabas/go-osc52/v2` | `v2.0.1` | MIT | Linux, Windows |
| `github.com/charmbracelet/bubbles` | `v0.21.1` | MIT | Linux, Windows |
| `github.com/charmbracelet/bubbletea` | `v1.3.10` | MIT | Linux, Windows |
| `github.com/charmbracelet/colorprofile` | `v0.4.1` | MIT | Linux, Windows |
| `github.com/charmbracelet/lipgloss` | `v1.1.0` | MIT | Linux, Windows |
| `github.com/charmbracelet/x/ansi` | `v0.11.5` | MIT | Linux, Windows |
| `github.com/charmbracelet/x/cellbuf` | `v0.0.15` | MIT | Linux, Windows |
| `github.com/charmbracelet/x/term` | `v0.2.2` | MIT | Linux, Windows |
| `github.com/clipperhouse/displaywidth` | `v0.9.0` | MIT | Linux, Windows |
| `github.com/clipperhouse/stringish` | `v0.1.1` | MIT | Linux, Windows |
| `github.com/clipperhouse/uax29/v2` | `v2.5.0` | MIT | Linux, Windows |
| `github.com/dustin/go-humanize` | `v1.0.1` | MIT | Linux, Windows |
| `github.com/erikgeiser/coninput` | `v0.0.0-20211004153227-1c3628e74d0f` | MIT | Windows |
| `github.com/google/uuid` | `v1.6.0` | BSD-3-Clause | Linux |
| `github.com/lucasb-eyer/go-colorful` | `v1.3.0` | MIT | Linux, Windows |
| `github.com/mattn/go-isatty` | `v0.0.20` | MIT | Linux, Windows |
| `github.com/mattn/go-localereader` | `v0.0.1` | MIT declared in tagged README, license text absent from the tag | Windows |
| `github.com/mattn/go-runewidth` | `v0.0.19` | MIT | Linux, Windows |
| `github.com/muesli/ansi` | `v0.0.0-20230316100256-276c6243b2f6` | MIT | Linux, Windows |
| `github.com/muesli/cancelreader` | `v0.2.2` | MIT | Linux, Windows |
| `github.com/muesli/termenv` | `v0.16.0` | MIT | Linux, Windows |
| `github.com/ncruces/go-strftime` | `v0.1.9` | MIT | Windows |
| `github.com/pelletier/go-toml/v2` | `v2.2.4` | MIT | Linux, Windows |
| `github.com/remyoudompheng/bigfft` | `v0.0.0-20230129092748-24d4a6f8daec` | BSD-3-Clause | Linux, Windows |
| `github.com/rivo/uniseg` | `v0.4.7` | MIT | Linux, Windows |
| `github.com/ulikunitz/xz` | `v0.5.18` | BSD-3-Clause | Linux, Windows |
| `github.com/xo/terminfo` | `v0.0.0-20220910002029-abceb7e1c41e` | MIT | Linux, Windows |
| `golang.org/x/exp` | `v0.0.0-20250620022241-b7579e27df2b` | BSD-3-Clause | Linux, Windows |
| `golang.org/x/sys` | `v0.38.0` | BSD-3-Clause | Linux, Windows |
| `golang.org/x/text` | `v0.3.8` | BSD-3-Clause | Windows |
| `modernc.org/libc` | `v1.66.10` | BSD-3-Clause, plus bundled musl and netdb notices | Linux, Windows |
| `modernc.org/mathutil` | `v1.7.1` | BSD-3-Clause | Linux, Windows |
| `modernc.org/memory` | `v1.11.0` | BSD-3-Clause, including Go and mmap notices | Linux, Windows |
| `modernc.org/sqlite` | `v1.39.1` | BSD-3-Clause and SQLite public domain dedication | Linux, Windows |
