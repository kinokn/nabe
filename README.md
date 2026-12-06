# Nabe

Nabe 是一个用键盘操作的直播录像批量压制与清理工具。它扫描 FLV 和 MP4，用本地 SQLite 保存索引和任务历史，支持通过 NVIDIA NVENC 压制 AV1、H.265 和 H.264，并合成同名 XML 弹幕。

## 系统要求

- Linux amd64 或 WSL2，应用目录所在文件系统需要可写、可执行。
- 压制需要支持所选 NVENC 编码器的 NVIDIA GPU 与可用驱动。推荐的媒体工具需要 glibc。

## 快速开始

下载 Linux amd64 归档和对应的 `.sha256` 文件，将下方文件名替换为下载的归档名。在空目录中解包。[GitHub Releases](https://github.com/kinokn/nabe/releases)

```sh
archive=nabe-v0.1.0-linux-amd64.tar.gz
sha256sum -c "$archive.sha256" && tar -xzf "$archive" && ./nabe/nabe
```

首次启动会生成 `nabe/conf/nabe.toml`。按向导安装媒体工具，退出后编辑配置中的 `source_dir` 和 `output_dir`，再启动并选择要扫描的目录。用 `./nabe/nabe --lang zh` 启动中文界面，按 `?` 查看按键帮助。

## 媒体工具

便携包的 `bin/` 初始为空。向导可下载锁定的 FFmpeg、ffprobe 和 DanmakuFactory，配置搜索目录，显示手动安装命令，或跳过安装。下载时会校验归档和解出的工具，支持环境变量配置的 HTTP 代理。工具就绪后可离线使用。按 `D` 重新打开向导。

进入解包后的 `nabe/` 后，可使用以下命令。

| 命令 | 用途 |
| --- | --- |
| `./nabe setup --download` | 下载并安装缺失的工具。 |
| `./nabe setup --rescan` | 重新检查本地工具。 |
| `./nabe setup --manual` | 查看下载地址、SHA256 及安装命令。手动解包 FFmpeg 归档需要支持 xz 的 tar。 |
| `./nabe --check` | 初始化并检查运行目录、配置、依赖、数据库及录像和输出路径。 |
| `./nabe doctor` | 检查依赖并试编码，验证 GPU 和驱动的 NVENC 能力。 |

程序依次检查配置中的单工具路径、旧版 `tool_dir`、应用 `bin/`、向导保存的搜索目录及系统 PATH，可使用通过兼容性检查的其他版本。缺少 ffprobe 时仍可浏览已保存的索引和任务记录，成片验证、媒体探测和压制需要 ffprobe。缺少 DanmakuFactory 时仍可压制无弹幕录像。

## 配置和操作

- `source_dir` 和 `output_dir` 可设为同一目录，或设为互不包含的两个目录。同目录成片命名为 `<名称>.nabe.mp4`，编号副本命名为 `<名称>.nabe (N).mp4`。分离目录沿用 `<名称>.mp4` 和源相对目录结构。扫描外部目录时，成片归入 `output_dir/_nabe_roots/` 下的独立目录。
- `scan_dir` 设置启动时目录选择器的位置。启动时可按 `p` 输入绝对路径，或用 `./nabe --root /path/to/recordings` 直接扫描。NAS 断开时保留上次缓存，重新挂载后按 `r` 刷新。SQLite 请保存在本地磁盘。
- 按 `m` 切换压制与清理模式，空格选择，Enter 查看操作计划。压制模式按 `c` 切换编码器，已完成的录像也可重新压制。默认保留同名成片，新成片保存为 `录制 (1).mp4` 等编号文件。设定 `overwrite_output = true` 后，验证通过的新成片可替换已核对的同名成片。
- 清理时可分别选择原片、XML 和成片。核对计划中的完整路径后，输入 `DELETE` 确认。界面显示的节省空间按已完成的录像及其成片计算。
- 自定义弹幕字体可放在 `fonts/` 下，在 `font_file` 中填入路径，并在 `font_name` 中填入字体内部的家族名称。压制失败时可从任务队列打开日志。

发行包中的 `conf/nabe.example.toml` 说明各项设置。`./nabe --help` 列出启动选项。配置及录像的相对路径以应用根目录为准，`--app-root` 本身的相对路径以当前工作目录为准。

## 升级和迁移

退出 Nabe，备份 `conf/`、`data/`、`fonts/`、`logs/` 和已安装的 `bin/`，在独立目录解包新版本后迁移这些本地文件。复核配置中的绝对路径。历史记录中的日志仍按原先保存的绝对路径查找。

按 `B` 可重建当前范围的扫描缓存并保留任务历史。重置 SQLite 会同时清空缓存和历史。旧版配置可用 `./nabe --import-config /path/to/old/nabe.conf` 导入，或用 `./nabe --config /path/to/old/nabe.conf` 直接读取。

[Nabe 许可证](LICENSE) · [第三方声明和许可证](licenses/THIRD_PARTY_NOTICES.md)
