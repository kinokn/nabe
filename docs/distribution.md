# Nabe 发行与分发

## 轻量便携包

1. 启用正式发行工作流前，在 GitHub 仓库的 **Settings → Releases** 启用发行不可变性，并为 `v*` 标签限制修改和删除。启用后发布的归档及关联标签由 GitHub 保护。[GitHub 发行设置](https://docs.github.com/en/code-security/how-tos/secure-your-supply-chain/establish-provenance-and-integrity/prevent-release-changes)
2. 从通过完整检查且完成下方实机验收的 `main` 提交创建带注释的版本标签，例如 `git tag -a v0.2.0 -m 'Nabe v0.2.0' <已验收提交>`，然后推送该标签。GitHub Actions 校验标签与提交，生成 Linux amd64 便携归档、单包 SHA256 和 GitHub Release Notes。
3. 如需本地复核，在指向标签且干净的工作区运行 `docker compose exec dev make release VERSION=0.2.0`。`dist/` 保留归档、各归档的 `.sha256` 文件。校验时使用与归档同名的侧车文件。

本地构建遇到同版本归档或校验文件会失败。发布工作流遇到现有同标签的 Release 或草稿会失败。上传中断时，维护者检查草稿和资产状态后处理。已发布版本如需修正应使用新版本标签。

版本含构建元数据时，归档文件名用 `_` 表示 SemVer 中的 `+`，使下载后的文件名与校验文件一致。标签和程序版本保留原始 SemVer。[GitHub 发行资产说明](https://docs.github.com/en/rest/releases/assets#upload-a-release-asset)

`docker compose exec dev make preview VERSION=0.0.0-local` 运行完整检查，在 `dist/preview/` 生成带 `-preview` 的归档。预览允许未提交的修改，同名预览会被替换。

构建目录里的便携包也可能被用户直接运行过。重新打包或清理时，若暂存目录含运行配置、链接或旧布局中的额外文件，脚本会停止。保留整个目录并核实内容后再处理。

## 包内文件与校验

发行包使用根目录的 [README](../README.md) 作为用户说明。根目录的 `LICENSE` 是 Nabe 的许可证，第三方声明和完整许可证文本在 `licenses/`。便携包保留配置样例及空运行子目录，媒体工具可通过 `nabe setup` 安装。

`metadata/BUILD-INFO` 记录程序版本、Git 提交（含脏工作区标记）、平台、Go 工具链、归档时间戳、打包模式及 `metadata/dependencies.lock` 的 SHA256。个人离线包另外记录实际随包的可执行工具哈希。

归档使用 Git 提交时间或传入的 `SOURCE_DATE_EPOCH`，统一归档所有者并固定排序。打包时将链接的模块与第三方声明核对。冒烟测试从最终归档解包，核对文件清单、版本和依赖锁，从不同工作目录以空 PATH 验证便携启动。模块版本变动时按实际链接依赖和上游许可证更新清单及全文。

## 个人完整包

依照 [开发与测试](development.md) 提供现有媒体工具，再运行 `docker compose exec dev make package-offline`。该命令验证三个工具，解压归档执行离线检查，在 `build/offline/` 输出目录和归档。该包用于个人使用。FFmpeg 的公开分发要求、上游来源和字体条款见 [第三方声明](../licenses/THIRD_PARTY_NOTICES.md)。

## 发布前实机验收

真实 NVENC、原生 Windows、WSL DrvFS 和 NAS 均待实机验收。替身进程、软件编码集成测试和交叉构建不能代替这些检查。

使用候选提交生成预览包。在支持的 Linux amd64 或 WSL2 机器上独立解包，使用可丢弃的视频与 XML 副本和专供验收的目录。

| 项目 | 操作与通过条件 |
| --- | --- |
| 依赖安装 | 检查空 `bin/` 时的扫描和待探测状态。在独立目录分别验证 `setup --download` 和手动安装指引，确认锁定哈希校验。 |
| 文件索引 | 在多个工作目录中使用多种真实视频容器及 XML，验证独立子树、路径搜索、编解码器及音视频流。重复启动时确认先显示缓存，且未变化的视频继续使用已有元数据。 |
| 文件系统与恢复 | 模拟目录不可读、挂载变化或 I/O 故障，确认异常目录保留缓存且其余目录继续扫描。恢复访问后刷新，核对新增和删除。移除目录后核对原文件仍在，且该目录中的文件不再参与选择和导出。 |
| 压制 | 在真实 NVIDIA GPU 上分别检查三种编码的默认和显式 CQ、Preset，验证音轨、弹幕、色彩与旋转，检查进度、取消、日志和历史。 |
| 发布 | 分别在 Linux、WSL DrvFS、NAS 和原生 Windows 可用环境中验证新建、编号、授权覆盖、外部文件变动和挂载中断。检查失败时旧目标及原片保留。 |
| 清理 | 使用可丢弃副本，在审阅后替换文件、变动挂载，验证受影响项跳过、独立项继续。核对 Windows 文件占用、DrvFS 和 NAS 权限错误，确认保留项、未选关联文件和目录仍在。 |
| 终端 | 核对宽窄窗口、中英文显示、目录选择及取消扫描。确认 F5 只在最终审阅列表启动，任务页切换分类与缩放不丢焦点，取消后能返回工作区核对成片。 |

记录候选提交、操作系统、工具版本、文件系统条件及结果。记录中仅使用可公开的路径和数据。
