# Nabe

Nabe 是一个用键盘操作的直播录像批量压制与清理工具。

- 扫描 FLV 和 MP4，使用本地 SQLite 缓存录像索引和任务历史。
- 用 NVIDIA NVENC 批量压制录像，支持 AV1、H.265 和 H.264，可合成同名 XML 弹幕。
- 分别选择原片、XML 和成片进行清理，并在删除前确认具体路径。

## 系统要求

- Linux amd64 或 WSL2，应用目录所在文件系统需要可写、可执行。
- 压制需要支持所选 NVENC 编码器的 NVIDIA GPU 与可用驱动。推荐的媒体工具需要 glibc。

## 快速开始

下载 Linux amd64 归档和对应的 `.sha256` 文件，将下方文件名替换为下载的归档名。[GitHub Releases](https://github.com/kinokn/nabe/releases)

```sh
archive=nabe-v0.1.0-linux-amd64.tar.gz
sha256sum -c "$archive.sha256" && tar -xzf "$archive" && ./nabe/nabe
```

首次启动按提示安装媒体工具，编辑 `nabe/conf/nabe.toml` 中的 `source_dir` 和 `output_dir`。重新启动后选择扫描目录，按 `?` 查看按键帮助。

[使用指南](docs/usage.md) · [发行与分发](docs/distribution.md) · [第三方声明](THIRD_PARTY_NOTICES.md)
