# Nabe

Nabe 是一个键盘操作的直播录像批量压制与清理工具。它使用 SQLite 缓存 FLV、MP4 和同名 XML 的索引，支持 NVIDIA NVENC 的 AV1、H.265 和 H.264 压制，可选合成弹幕。

## 快速开始

便携包适用于 Linux amd64 和 WSL2。应用目录需要可写、可执行。压制需要支持所选 NVENC 编码器的 NVIDIA GPU 与驱动。

下载归档及对应的 `.sha256`，将示例中的文件名换成下载的归档名，在空目录中解包。[GitHub Releases](https://github.com/kinokn/nabe/releases)

```sh
archive=nabe-v0.1.0-linux-amd64.tar.gz
sha256sum -c "$archive.sha256" && tar -xzf "$archive" && ./nabe/nabe
```

首次启动时可安装媒体工具或跳过安装，然后选择 Source 和可选的 Output。Output 留空时，成片保存在原片旁，使用 `.nabe.mp4` 后缀。独立 Output 保留 Source 的相对目录。以后启动会直接显示主界面，在后台扫描两个根目录。

## 操作

- 按 `1` 进入 Encode，按 `2` 进入 Cleanup。用空格勾选、Enter 审阅。Cleanup 可展开录像并分别勾选原片、XML 和成片，删除确认默认聚焦取消。
- 按 `s` 修改编码器、画质、弹幕、语言或管理媒体工具。按 `d` 修改媒体目录，按 `r` 刷新，按 `?` 查看快捷键。已完成的录像用 `e` 勾选重压。
- 压制通过成片校验后才发布，并保留原片。同名成片默认保存为编号副本。弹幕字体、覆盖策略和其他高级设置见发行包内的 `conf/nabe.example.toml`。

工具向导提供自动下载、手动安装和额外搜索路径。命令行可用 `./nabe --help` 查看参数，用 `./nabe doctor` 检查媒体工具与 GPU。升级前备份本地配置、数据库、字体、日志和已安装工具，然后在独立目录解包新版本。

[产品设计](docs/product-design.md) · [开发与测试](docs/development.md) · [发行与分发](docs/distribution.md) · [第三方声明](licenses/THIRD_PARTY_NOTICES.md)
