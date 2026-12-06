# Nabe 使用指南

## 安装媒体工具

便携包的 `bin/` 初始为空。启动时 Nabe 检查本地的 FFmpeg、ffprobe 和 DanmakuFactory，已就绪可离线运行。依赖向导允许下载、管理搜索目录、查看手动安装命令或跳过。下载使用锁定的上游资产并验证完整性，支持系统环境的 HTTP 代理变量。

缺少 ffprobe 时，仍可浏览已有缓存与任务记录。新元数据和成片需要 ffprobe 检查。只有 DanmakuFactory 缺失时，可以压制无弹幕录像。按 `D` 重新打开向导，安装后按 `r` 复查。

```sh
./nabe setup --rescan
./nabe setup --download
./nabe setup --manual
./nabe --check
./nabe doctor
```

`setup --manual` 列出下载地址、SHA256、归档成员和安装命令。校验通过后仅解包清单中的文件。FFmpeg 和 ffprobe 共用一个归档，解包需要支持 xz 的 tar。随包依赖锁位于 `licenses/dependencies.lock`，仓库中对应 `third_party/dependencies.lock`。`--check` 初始化并检查应用目录、依赖、数据库及源和输出路径。`doctor` 还会做短试编码，用于检查驱动和 NVENC。

程序按显式单工具路径、旧版显式 `tool_dir`、应用 `bin/`、自定义搜索目录、系统 PATH 的顺序寻找兼容工具。`bin/` 内优先查找 Nabe 管理的版本。通过兼容性检查的其他版本也可使用。向导配置的搜索目录保存于 `conf/dependency-paths.toml`。

## 配置和选目录

运行时配置默认在应用根目录的 `conf/nabe.toml`。样例位于发行包的 `conf/nabe.example.toml`，仓库中对应 `configs/nabe.example.toml`。样例内记录字体、弹幕、等待时间和主题选项。

- `source_dir` 和 `output_dir` 分别设置录像根目录和成片根目录，两者必须互不包含。扫描根目录内的子目录时，输出保留相对层级。扫描外部目录时，输出按独立子目录放在 `output_dir/_nabe_roots/` 下。
- `overwrite_output` 默认为 `false`。遇到同名文件时保留原文件，新成片按 `录制 (1).mp4`、`录制 (2).mp4` 依次选择可用名称。设为 `true` 后，验证通过的新成片会替换同名成片。
- `scan_dir` 控制初始扫描位置。首次运行时可在选择器中浏览，也可以按 `p` 输入绝对路径，或以 `./nabe --root /path/to/recordings` 直接扫描。
- SQLite 放在本地磁盘，默认路径为 `data/nabe.db`。NAS 可用于录像和成片。挂载暂时离线时扫描保留上次缓存，重新挂载后按 `r` 刷新。
- 使用 `./nabe --help` 查看启动选项。配置路径和录像路径可使用应用根目录下的相对路径。`--app-root` 自身的相对路径以当前工作目录为准。

## 压制和清理

界面按 `?` 可查看当前的键盘帮助。按 `m` 切换压制与清理模式，空格选择，Enter 查看操作计划。压制模式按 `c` 切换编码器。已完成的录像也可以按 Enter 重新压制。确认界面会显示当前的保存方式，编号副本可以在成片列表中单独查看和清理。

进入清理计划后，分别勾选原片、XML 或成片，复核完整路径并输入 `DELETE` 确认。界面只显示已完成原片及其成片计入的节省空间。

压制失败时先查看批次日志。NVENC 出现在 FFmpeg 的编解码器清单中只说明编译时支持，实际运行需要驱动和 GPU 均通过试编码。弹幕字体异常时检查 `font_file` 和字体内部名称 `font_name`。

## 升级和迁移

升级前退出 Nabe，备份 `conf/`、`data/`、`fonts/` 和 `logs/`，把新发行包解压到独立目录。原地升级时替换可执行文件和随包文档、模板及版本文件，保留已安装媒体工具和本地状态。迁移应用目录后，复核配置中的绝对路径，原历史记录中的日志仍按保存的绝对路径打开。

按 `B` 重建当前扫描范围的缓存会保留任务历史。重置 SQLite 会同时清空缓存和历史。

用 `./nabe --import-config /path/to/old/nabe.conf` 导入旧配置，或用 `./nabe --config /path/to/old/nabe.conf` 暂时沿用旧格式。
