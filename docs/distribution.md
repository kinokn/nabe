# Nabe 发行与分发

Nabe 使用 MIT 许可证，版权记录见 `LICENSE`。公开仓库前，确认 Git 历史不包含不宜公开的信息。
现有个人配置使用被 Git 忽略的 `nabe.local.conf` 或 `.dev/conf/nabe.toml`。
公开示例仅使用通用值。若曾将密码或 Token 提交到 Git，应撤销或轮换。
从当前工作区删除文件无法删除旧提交中的内容。

## 轻量便携包

1. 在 GitHub 仓库的 **Settings → Releases** 启用发行不可变性。为 `main` 要求 PR 和 `Linux checks` 通过，并为 `v*` 标签限制修改和删除。启用后发布的归档及关联标签由 GitHub 保护。[GitHub 发行设置](https://docs.github.com/en/code-security/how-tos/secure-your-supply-chain/establish-provenance-and-integrity/prevent-release-changes)
2. 从通过 CI 且完成下方实机验收的 `main` 提交创建带注释的版本标签，例如 `git tag -a v0.1.0 -m 'Nabe v0.1.0' <已验收提交>`，然后推送该标签。GitHub Actions 校验标签与提交，生成 Linux amd64 便携归档、单包 SHA256 和 GitHub Release Notes。
3. 如需本地复核，在指向标签且干净的工作区运行 `bash scripts/docker.sh make release VERSION=0.1.0`。`dist/` 同时保留单包 SHA256 及总表 `SHA256SUMS`。GitHub Release 附带单包 SHA256。下载后用 `sha256sum -c nabe-v0.1.0-linux-amd64.tar.gz.sha256` 校验。

本地构建遇到同版本归档或校验文件会失败。发布工作流遇到现有同标签的 Release 或草稿会失败。上传中断时，维护者检查草稿和资产状态后处理。已发布版本如需修正应使用新版本标签。

版本含构建元数据时，归档文件名用 `_` 表示 SemVer 中的 `+`，使下载后的文件名与校验文件一致。标签和程序版本保留原始 SemVer。[GitHub 发行资产说明](https://docs.github.com/en/rest/releases/assets#upload-a-release-asset)

`make preview` 生成带 `-preview` 文件名的验证用产物。预览包的 `BUILD-INFO` 记录 Git 提交和工作区状态，可用于验收尚未提交的修改。

归档使用 Git 提交时间或传入的 `SOURCE_DATE_EPOCH`，统一归档所有者并固定排序。
打包时将链接的模块与第三方声明核对，再解压最终归档核对完整文件清单，从不同工作目录以空 PATH 执行冒烟检查。便携包的 `bin/` 为空。发布流程附带许可证、依赖锁和构建信息。
模块版本变动时依据 Go 包依赖和模块实际许可证更新清单与正文。

## 个人完整包

将现有工具放在仓库 `bin/`，或设置 `NABE_DEPENDENCY_DIR` 指向容器内的工具目录。
`bash scripts/docker.sh make package-offline` 会验证三个工具，解压归档执行离线冒烟检查，在 `build/offline/` 输出完整目录和归档。该包用于个人使用。
包含当前 GPL FFmpeg 的包在公开发行前需要备齐相应源码与分发材料。
许可证判定、具体上游来源和字体条款见 [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md)。

自动安装将已校验的一组工具放进 `bin/.nabe-tools.*`，验证完所有选中组件后统一切换使用路径。
成功切换后保留旧的工具目录，已运行的进程仍可访问先前的路径。

## 发布前实机验收

使用候选提交生成预览包。在支持的 Linux amd64 或 WSL2 机器上独立解包，使用可丢弃的录像与 XML 副本、合法本地字体，以及专供验收的 NAS 目录。

| 项目 | 操作与通过条件 |
| --- | --- |
| 依赖安装 | 检查空 `bin/` 的缺失提示及手动安装指引。在独立目录分别验证 `setup --download` 和 `setup --manual` 指引的手动安装，确认锁定哈希校验。断网后 `--check` 和 TUI 仍能使用已安装工具。 |
| NVENC 与成片 | 用 `doctor` 检查驱动及试编码。执行当前支持的编码配置，确认无 XML 输入能出片，检查实际成片的编解码器、分辨率并播放复核。取消或模拟失败后确认原片和已有成片可用。 |
| 弹幕和终端 | 用带已知弹幕的录像压制，检查 DanmakuFactory、libass 字体和成片渲染。检查目标终端中的键盘操作、宽窄窗口和英中文显示。 |
| NAS 与恢复 | 扫描后暂时断开测试挂载并刷新，确认缓存保留且对失联文件的操作受阻。重挂后刷新，检查原片与输出路径映射。在测试副本上验证任务中断恢复及显式选择删除。 |

记录候选提交、系统和 GPU 驱动、依赖锁、NAS 协议及各项结果。记录中仅使用可公开的路径和数据。
