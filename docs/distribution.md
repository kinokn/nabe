# Nabe 发行与分发

## 轻量便携包

1. 启用正式发行工作流前，在 GitHub 仓库的 **Settings → Releases** 启用发行不可变性，并为 `v*` 标签限制修改和删除。启用后发布的归档及关联标签由 GitHub 保护。[GitHub 发行设置](https://docs.github.com/en/code-security/how-tos/secure-your-supply-chain/establish-provenance-and-integrity/prevent-release-changes)
2. 从通过完整检查且完成下方实机验收的 `main` 提交创建带注释的版本标签，例如 `git tag -a v0.1.0 -m 'Nabe v0.1.0' <已验收提交>`，然后推送该标签。GitHub Actions 校验标签与提交，生成 Linux amd64 便携归档、单包 SHA256 和 GitHub Release Notes。
3. 如需本地复核，在指向标签且干净的工作区运行 `docker compose exec dev make release VERSION=0.1.0`。`dist/` 保留归档、各归档的 `.sha256` 文件和总表 `SHA256SUMS`。

本地构建遇到同版本归档或校验文件会失败。发布工作流遇到现有同标签的 Release 或草稿会失败。上传中断时，维护者检查草稿和资产状态后处理。已发布版本如需修正应使用新版本标签。

版本含构建元数据时，归档文件名用 `_` 表示 SemVer 中的 `+`，使下载后的文件名与校验文件一致。标签和程序版本保留原始 SemVer。[GitHub 发行资产说明](https://docs.github.com/en/rest/releases/assets#upload-a-release-asset)

`docker compose exec dev make preview VERSION=0.0.0-local` 运行完整检查，在 `dist/preview/` 生成带 `-preview` 的归档。预览可用于验收尚未提交的修改。

## 包内文件与校验

发行包使用根目录的 [README](../README.md) 作为用户说明。根目录的 `LICENSE` 是 Nabe 的许可证，第三方声明和完整许可证文本在 `licenses/`。便携包保留配置样例及空运行子目录，媒体工具可在首次启动时安装。

`metadata/BUILD-INFO` 记录程序版本、Git 提交（含脏工作区标记）、平台、Go 工具链、归档时间戳、打包模式及 `metadata/dependencies.lock` 的 SHA256。个人离线包另外记录实际随包的可执行工具哈希。

归档使用 Git 提交时间或传入的 `SOURCE_DATE_EPOCH`，统一归档所有者并固定排序。打包时将链接的模块与第三方声明核对。冒烟测试从最终归档解包，核对文件清单、版本和依赖锁，从不同工作目录以空 PATH 验证便携启动。模块版本变动时按实际链接依赖和上游许可证更新清单及全文。

## 个人完整包

依照 [开发与测试](development.md) 提供现有媒体工具，再运行 `docker compose exec dev make package-offline`。该命令验证三个工具，解压归档执行离线检查，在 `build/offline/` 输出目录和归档。该包用于个人使用。FFmpeg 的公开分发要求、上游来源和字体条款见 [第三方声明](../licenses/THIRD_PARTY_NOTICES.md)。

## 发布前实机验收

使用候选提交生成预览包。在支持的 Linux amd64 或 WSL2 机器上独立解包，使用可丢弃的录像与 XML 副本、合法字体，以及专供验收的文件系统目录。

| 项目 | 操作与通过条件 |
| --- | --- |
| 依赖安装 | 检查空 `bin/` 的缺失提示及手动安装指引。在独立目录分别验证 `setup --download` 和 `setup --manual` 指引的手动安装，确认锁定哈希校验。断网后 `--check` 和 TUI 仍能使用已安装工具。 |
| NVENC 与成片 | 用 `doctor` 检查驱动及试编码。执行当前支持的编码配置，确认无 XML 输入能出片，检查实际成片的编解码器、分辨率并播放复核。取消或模拟失败后确认原片和已有成片可用。 |
| 弹幕和终端 | 用带已知弹幕的录像压制，检查 DanmakuFactory、libass 字体和成片渲染。检查目标终端中的键盘操作、宽窄窗口和英中文显示。 |
| 文件系统与恢复 | 扫描后模拟目录不可读、挂载变化或 I/O 故障，确认缓存得以保留且文件操作受阻。恢复访问后刷新，检查原片与成片路径。在测试副本上验证任务中断恢复及显式选择删除。在 WSL 的 DrvFS 网络盘上验证含中文文件名的成片发布和编号副本，核对现有成片内容。 |

记录候选提交、系统和 GPU 驱动、依赖锁、文件系统测试条件及结果。记录中仅使用可公开的路径和数据。
