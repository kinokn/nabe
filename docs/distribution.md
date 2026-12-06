# Nabe 发行与分发

Nabe 使用 MIT 许可证，版权记录见 `LICENSE`。公开仓库前，确认 Git 历史不包含不宜公开的信息。
现有个人配置使用被 Git 忽略的 `nabe.local.conf` 或 `.dev/conf/nabe.toml`。
公开示例仅使用通用值。若曾将密码或 Token 提交到 Git，应撤销或轮换。
从当前工作区删除文件无法删除旧提交中的内容。

## 轻量便携包

1. 在干净的 Linux amd64 Git 工作区指定版本，例如 `make release VERSION=0.1.0`。
2. 在 `dist/` 检查对应归档及 `SHA256SUMS`。展开后检查 `BUILD-INFO`、`THIRD_PARTY_NOTICES.md` 和 `licenses/`。`bin/` 应为空。
3. 在隔离目录试运行 `nabe setup --rescan` 和 `nabe setup --download`，确认下载取自上游。关掉网络复测 `nabe --check` 和 TUI。

`make preview` 生成带 `-preview` 文件名的验证用产物。预览包的 `BUILD-INFO` 记录 Git 提交和工作区状态，可用于验收尚未提交的修改。

归档使用 Git 提交时间或传入的 `SOURCE_DATE_EPOCH`，统一归档所有者并固定排序。
打包前将链接的模块与第三方声明核对，并通过空 PATH、不同工作目录的冒烟检查。
模块版本变动时依据 Go 包依赖和模块实际许可证更新清单与正文。

## 个人完整包

将现有工具放在 `bin/`，或设置 `NABE_DEPENDENCY_DIR` 指向工具目录。
`make package-offline` 会验证三个工具并执行离线冒烟检查，在 `build/offline/` 输出完整目录和归档。该包用于个人使用。
包含当前 GPL FFmpeg 的包在公开发行前需要备齐相应源码与分发材料。
许可证判定、具体上游来源和字体条款见 [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md)。

自动安装将已校验的一组工具放进 `bin/.nabe-tools.*`，验证完所有选中组件后统一切换使用路径。
成功切换后保留旧的工具目录，已运行的进程仍可访问先前的路径。
