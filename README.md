# Nabe

Nabe 是用于直播录像批量压制的 Go 终端应用。它扫描 FLV 和 MP4，识别已完成的成片，通过 ffprobe 显示视频信息，用 DanmakuFactory 将同名 XML 转成 ASS，再用 FFmpeg NVENC 输出 AV1 MP4。缺少弹幕的录像仍可转码。SQLite 保存扫描索引、元数据缓存和任务历史。

## 系统要求

- Linux amd64 或 WSL2 的 Linux amd64 环境，运行目录放在本地可写、可执行的文件系统上。
- 支持 AV1 NVENC 的 NVIDIA GPU 和可用的 NVIDIA 驱动。WSL2 通过 Windows 主机驱动访问 GPU。
- 推荐的 Linux 媒体工具需要 glibc 运行库。压制弹幕可以使用系统字体，也可在 `fonts/` 配置自定义字体。
- 从源码开发需要 Go 1.24（仓库使用 Go 1.24.13）、GNU Make、Bash、Git 和 GNU coreutils。发布还使用 GNU tar、gzip 和 flock。

公开发行包保留空的 `bin/`。Nabe 启动时只检查本地工具，已就绪可离线使用。自动安装和运行无需 Go、Docker、root 或修改 PATH。Nabe 通过独立进程调用 FFmpeg、ffprobe 和 DanmakuFactory。

## 从发行包启动

```sh
sha256sum -c SHA256SUMS --ignore-missing
tar -xzf nabe-v0.1.0-linux-amd64.tar.gz
./nabe/nabe
```

依赖缺失或不兼容时先进入 **Dependency Setup**。可确认下载锁定的上游资产，添加、编辑或删除搜索目录，查看手动安装命令，或明确跳过。下载完成、校验通过并启用后才进入主界面。按 Esc 取消下载，失败时可重试或切换安装方式。自动下载采用系统环境中的 `HTTPS_PROXY`、`HTTP_PROXY` 和 `NO_PROXY`（支持小写形式）。

跳过后可继续扫描、查看已有缓存与任务记录及管理文件。缺少 ffprobe 时无法读取新视频元数据或验证新成片，缺少 FFmpeg 或 ffprobe 时无法压制。只缺少 DanmakuFactory 时，仍可压制没有弹幕的录像。右下角的黄色提示持续显示，按 **D** 可重新打开依赖设置。安装完成或按 **r** 重新检查后，具备所需依赖的功能立即恢复。扫描或压制中可以查看状态，等待任务结束后再更换依赖。

首次运行会在可执行文件所在目录创建 `conf/nabe.toml` 和 `data/nabe.db`，也会准备缺失的运行目录。编辑 `conf/nabe.toml` 中的 `source_dir` 和 `output_dir`，重启后在目录选择器中按 Enter 扫描。默认源目录为应用根目录下的 `input`，也可以手动创建该目录进行本地试用。程序会在写入成片时创建缺失的输出目录。

```sh
/path/to/nabe/nabe --version
/path/to/nabe/nabe --check
/path/to/nabe/nabe doctor
/path/to/nabe/nabe setup
/path/to/nabe/nabe setup --download
/path/to/nabe/nabe setup --rescan
/path/to/nabe/nabe setup --manual
/path/to/nabe/nabe --root /mnt/recordings/room --lang zh
/path/to/nabe/nabe --app-root /path/to/runtime --config conf/alternate.toml
```

`doctor` 检查本地环境和兼容性，并执行一次短 AV1 NVENC 编码检查驱动和 GPU。兼容的 FFmpeg 可以通过本地检查，即使机器当前无法运行 NVENC。`setup --download` 明确授权下载缺失组件并直接执行，`setup --rescan` 只做本地检查，两者会以非零状态报告仍缺的依赖。`--check` 还验证数据库和源、输出目录，无需终端或 GPU。命令中的 `--app-root` 相对路径以当前工作目录为基准。配置文件、配置内路径和 `--root` 接受绝对路径，也可使用相对于应用根目录的路径。启动时使用 `--root` 直接扫描。界面内可通过启动时的目录选择器浏览，也可按 p 直接输入绝对路径。

### 手动安装

运行 `./nabe/nabe setup --manual` 获取当前平台的下载地址、SHA256、归档成员、目标目录和完整命令。命令使用 curl、sha256sum 和支持归档格式的 tar（FFmpeg 归档需要 xz）。在下载目录执行，校验成功后仅解压清单列出的工具。按向导中的 **r** 或运行 `nabe setup --rescan` 验证结果。FFmpeg 和 ffprobe 使用同一个归档。Linux amd64 的推荐版本及来源以 [依赖锁定清单](third_party/dependencies.lock) 为准，包内副本位于 `licenses/dependencies.lock`。

发现顺序为显式单工具路径、旧版显式 `tool_dir`、应用 `bin/`（先查 Nabe 管理的版本，再查手动放入的文件）、自定义搜索路径、系统 PATH。遇到不可用的候选会继续检查后续路径。版本不同但通过本地兼容性检查的工具可以使用。若要让手动安装的文件优先于已管理的副本，可配置对应的显式工具路径。向导管理的搜索路径保存在 `conf/dependency-paths.toml`。

## 配置

| 配置项 | 含义 |
| --- | --- |
| `source_dir` / `output_dir` | 录像根目录和成片根目录，两者必须互不包含 |
| `scan_dir` | 初始扫描目录，默认为 `source_dir` |
| `ffmpeg_path` / `ffprobe_path` / `danmaku_factory_path` | 可选的显式工具路径 |
| `tool_dir` | 兼容旧配置的工具目录。指定非默认目录时按显式目录处理 |
| `database_file` | SQLite 路径，默认为 `data/nabe.db`，应放在本地磁盘 |
| `font_file` / `font_name` | 可选的字体文件及弹幕字体族名 |
| `font_size` / `font_reference_height` | 参考高度下的像素字号，运行时按视频高度缩放 |
| `opacity` / `display_area` / `scroll_area` | 弹幕不透明度（0–255）、显示范围和滚动范围（0–1） |
| `outline` / `shadow` / `scroll_seconds` | 描边、阴影和滚动秒数 |
| `minimum_age` | 录像及 XML 修改后可处理前的等待秒数，默认 86400 |
| `language` / `theme_file` | `en` 或 `zh` 和可选的 JSON 配色覆盖，例如 `{"focus":"#94E2D5"}` |

配置示例在发行包的 `conf/nabe.example.toml`，源码中对应 `configs/nabe.example.toml`。当前扫描目录位于 `source_dir` 内时，输出保留相对目录。扫描外部目录时，成片写入 `output_dir/_nabe_roots/` 下的独立子目录。只有同名的规范 `<name>.mp4` 计作有效成片。

## 常用操作

| 按键 | 操作 |
| --- | --- |
| ↑/↓、j/k；←/→、h/l | 移动；折叠、展开或返回上级 |
| 空格 / Enter / a | 选择录像或目录 / 确认压制或查看任务日志 / 打开文件操作 |
| Tab / Shift+Tab | 切换面板 |
| /、1 / 2 / 3 | 搜索；显示全部、已完成、待处理 |
| d / r / B | 选择扫描目录 / 刷新 / 重建当前目录缓存 |
| H / R | 查看任务历史 / 批次结束后重试失败项 |
| D | 打开依赖设置 |
| L / ? / q | 切换语言 / 帮助 / 退出 |

完成的录像可以重新压制，新成片通过验证后才会替换旧成片。文件操作可分别选择删除原片、XML 或成片，需要核对路径并输入 `DELETE` 确认。统计中的节省空间按已完成的原片和成片计算。

## 开发与发布

项目入口在 `cmd/nabe/`。现有 TUI、扫描、元数据和任务流程集中在 `internal/app/`，配置、SQLite、主题和翻译分别位于 `internal/config/`、`internal/store/`、`internal/theme/` 和 `internal/i18n/`。同包测试放在对应的 `*_test.go`。模板在 `configs/`，构建脚本在 `scripts/`，第三方记录及说明在 `third_party/` 和 `licenses/`。构建写入 `build/`，发布写入 `dist/`，本地开发运行写入 `.dev/`。

开发可沿用仓库 `bin/`，或设置 `NABE_DEPENDENCY_DIR` 指向已有工具目录。首次启动也可在 `.dev/` 中用向导安装。构建使用 `CGO_ENABLED=0`，Linux amd64 是默认构建目标和唯一发行目标。Windows amd64 可交叉编译用于开发验证。

```sh
make dev
make check
make preview VERSION=0.1.0
make release VERSION=0.1.0
```

| 命令 | 用途 |
| --- | --- |
| `make deps` | 用共享检查验证本地开发工具 |
| `make dev` | 编译并在 `.dev/` 启动，可用 `ARGS='--lang zh'` 传参 |
| `make check` | 检查格式、运行 go vet 和测试 |
| `make build` | 构建到 `build/bin/` |
| `make package` / `make smoke-test` | 组装和验证空 `bin/` 的便携目录 |
| `make package-offline` | 从本地工具目录组装个人完整目录及归档，写入 `build/offline/` |
| `make preview VERSION=0.1.0` | 生成可包含未提交代码的本地预览包，写入 `dist/preview/` |
| `make release VERSION=0.1.0` | 从干净 Git 工作区构建、验证并打包，写入 `dist/` |
| `make clean` | 清理构建文件和未使用的暂存包 |

正式包使用明确的 SemVer，包含 Git 提交、目标平台、Go 工具链、依赖锁哈希、
归档时间和 SHA256。工作区有改动的预览包使用 `-dirty` 标记。包中仅放入程序、
文档、模板、许可证和空的运行目录。个人完整包的公开分发要求见
[第三方声明](THIRD_PARTY_NOTICES.md) 和 [分发说明](docs/distribution.md)。

### 旧版开发环境迁移

已有 `.dev/conf/nabe.toml` 时，`make dev` 直接沿用。首次准备时，它会寻找仓库根目录下的 `nabe.local.conf` 或旧版 `nabe.conf`。旧配置的相对路径和变量按原文件的位置解析。默认旧数据库 `bin/nabe.sqlite3` 会快照到 `.dev/data/nabe.db`，明确指定的数据库路径继续沿用。已有目标数据库优先保留。字体继续使用配置中的原文件。

可以手动导入旧配置：

```sh
/path/to/nabe/nabe --import-config /path/to/old/nabe.conf
```

若需暂时直接使用旧格式，可运行 `nabe --config /path/to/old/nabe.conf`。保留旧任务日志的原路径可继续从历史记录打开它们。项目根目录里的旧私人配置应以已忽略的 `nabe.local.conf` 存放。

## 数据和安全升级

`conf/` 保存个人配置，`data/` 保存本地 SQLite，`fonts/` 保存用户字体，`logs/` 保存批次与任务日志，`tmp/` 保存处理中间文件。扫描缓存是录像文件系统的索引。按 B 重建当前目录缓存会保留任务历史。

升级时先退出 Nabe，将新发行包解压到一个独立位置，备份旧应用的运行数据。原地升级时，从新包替换 `nabe`、随包文档、模板和版本文件。保留原有的 `bin/` 和本地设置。SQLite schema 由应用启动时按版本处理。要迁往新目录，退出后复制 `conf/`、`data/`、`fonts/` 和历史日志，检查配置中所有绝对路径。任务历史中的日志路径是绝对路径，保留原路径可继续打开旧日志。重置数据库会同时清空缓存和任务历史，建议先备份。

## 常见问题

- **NAS 暂时无法访问**：检查挂载及 `source_dir`、`output_dir`。扫描失败时界面保留上次缓存，重新挂载后按 r 刷新。
- **FFmpeg 列出 NVENC 但任务失败**：编译支持与驱动和 GPU 能否初始化是两个检查。压制前 Nabe 会尝试实编码几帧，错误在批次日志里可见。
- **弹幕字体不匹配**：在 `fonts/` 放置字体文件，并将 `font_file` 和 `font_name` 指向该文件和其内部字体族名。
- **数据库打不开**：确认运行根目录及数据库所在文件系统可写、支持本地 SQLite 文件锁。NAS 上只放录像及成片。
- **无法直接执行二进制**：检查挂载的执行权限、Linux amd64 架构和 glibc。WSL 使用 Linux 文件系统中的独立运行目录。

实现与数据流见源码仓库的 `docs/architecture.md`。
