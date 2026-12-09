# Nabe

Nabe 是键盘操作的视频文件工具。v0.2.0 将多个工作目录呈现在同一棵只读文件树中。Nabe 递归发现视频和 XML，并用 SQLite 缓存文件属性与媒体元数据。Phase 2B 已实现输入筛选、文件关联及导出计划核心逻辑。实际压制、交互式导出和清理将在后续阶段接入。

## 快速开始

便携包面向 Linux amd64 和 WSL2。应用目录需要可写、可执行。

下载归档及对应的 `.sha256`，将下方示例中的文件名换成下载的归档名，在空目录中解包。已发布版本以各自归档中的说明为准。[GitHub Releases](https://github.com/kinokn/nabe/releases)

```sh
archive=nabe-v0.2.0-linux-amd64.tar.gz
sha256sum -c "$archive.sha256" && tar -xzf "$archive" && ./nabe/nabe
```

空工作区按 Enter 或 `d` 添加目录。也可在设置中添加或移除目录，再保存配置。移除只解除注册。下次启动时，各工作目录先显示缓存，再在后台扫描。可选的 ffprobe 用来读取视频容器、编码、时长及音视频流。缺少 ffprobe 时仍可浏览文件与基本属性。

## 操作

- 用方向键浏览文件，按 Enter 展开目录或查看文件详情，按 Tab 切换面板。
- 按 `/` 按路径搜索，按 `r` 刷新，按 `?` 查看快捷键。
- 按 `s` 打开设置，再选择媒体工具向导管理 ffprobe。也可用 `./nabe setup` 打开向导，或用 `./nabe --help` 查看命令行参数。

从 Phase 1 升级时，按 `conf/nabe.example.toml` 将 `working_dir` 替换为有序的 `working_dirs` 数组，原 SQLite v3 索引可继续使用。更旧的 SQLite 格式可在 `database_file` 指定新的索引路径。索引重建只读取媒体目录。配置文件的保存会重新排版，手写注释可能被移除。

[v0.2.0 Roadmap](docs/roadmap.md) · [开发与测试](docs/development.md) · [发行与分发](docs/distribution.md) · [第三方声明](licenses/THIRD_PARTY_NOTICES.md)
