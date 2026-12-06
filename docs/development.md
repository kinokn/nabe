# Nabe 开发与测试

启动一次开发容器，后续命令复用同一个容器。默认使用 UID/GID 1000。如当前用户不同，在启动前导出 `NABE_UID` 和 `NABE_GID`。

```sh
export NABE_UID="$(id -u)" NABE_GID="$(id -g)"
docker compose up -d dev
docker compose exec dev make help
```

用 `docker compose exec dev bash` 进入容器后可直接运行 `make test`、`make check build` 或 `make dev`。整棵工作区都在挂载内，已有的 `.dev/`、`build/` 与 `.tmp/` 可继续使用。

镜像固定到 Go 1.24.13，包含 GNU Make、GCC 和打包工具。工作区在容器内挂载为 `/workspace`，Go 缓存和工具临时文件位于 `.tmp/`。非交互环境使用 `docker compose exec -T dev`。结束开发时可用 `docker compose stop dev`。

| 命令 | 用途 |
| --- | --- |
| `docker compose exec dev make dev` | 在终端启动 TUI，状态保存在 `.dev/`。可用 `ARGS='--lang zh'` 传参。 |
| `docker compose exec dev make deps` | 验证开发用媒体工具。使用仓库 `bin/` 或通过 `docker compose exec -e NABE_DEPENDENCY_DIR=… dev` 指定容器内目录。 |
| `docker compose exec dev make fmt` | 格式化 Go 源码。 |
| `docker compose exec dev make check build` | 检查格式、Shell 语法及 Git 路径，运行 go vet、覆盖率与 race detector，构建 Linux 二进制。 |
| `docker compose exec dev make build GOOS=windows GOARCH=amd64` | Windows amd64 交叉构建。 |
| `docker compose exec dev make smoke-test` | 组装并独立试运行轻量目录。归档验证入口见 [发行与分发](distribution.md)。 |

`make test` 可单独运行 Go 测试。`make coverage` 生成 `build/coverage.out` 和函数级报告 `build/coverage.txt`。`make race` 启用原生 Linux amd64 CGO，生产二进制仍使用 `CGO_ENABLED=0`。

| 测试 | 负责验证 |
| --- | --- |
| 单元 | 配置、路径边界、翻译键、主题和模型状态。 |
| 集成 | 使用临时目录、SQLite 和替身工具验证扫描、缓存、成片发布、删除、任务恢复和依赖完整性。独立扫描入口可用 `docker compose exec dev go test ./internal/scanner` 验证。 |
| TUI | 验证按键、选择、布局边界和固定尺寸、语言下的 Golden 文本。 |
| 发行包 | 从最终归档解包，核对内容并执行独立环境的冒烟测试。 |
| 实机 | 在适用环境验证实际 GPU、弹幕、终端和文件系统故障恢复，见 [发行与分发](distribution.md)。 |

Golden 比较去除 ANSI 序列及行尾空格后的可见文本。仅在有意改变界面时更新并审查 `internal/tui/testdata/golden/` 的差异。

```sh
docker compose exec dev env NABE_UPDATE_GOLDEN=1 go test ./internal/tui -run '^TestViewGolden$' -count=1
```

[架构](architecture.md) · [开发约束](../AGENTS.md) · [后续计划](refactor-plan.md)
