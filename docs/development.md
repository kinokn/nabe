# Nabe 开发与测试

启动一次开发容器，后续命令复用同一个容器。默认使用 UID/GID 1000。如当前用户不同，在启动前导出 `NABE_UID` 和 `NABE_GID`。

```sh
export NABE_UID="$(id -u)" NABE_GID="$(id -g)"
docker compose up -d dev
docker compose exec dev make help
```

仓库挂载在容器的 `/workspace`。Compose 固定 Go 1.24.13，并将工具缓存和临时目录指向 `.tmp/`。可以用 `docker compose exec dev bash` 进入容器。非交互环境使用 `exec -T`，结束开发时用 `docker compose stop dev`。

| 命令 | 用途 |
| --- | --- |
| `docker compose exec dev make dev` | 在终端启动 TUI，状态保存在 `.dev/`。可用 `ARGS='--lang zh'` 传参。 |
| `docker compose exec dev make deps` | 验证开发用媒体工具。使用仓库 `bin/` 或通过 `docker compose exec -e NABE_DEPENDENCY_DIR=… dev` 指定容器内目录。 |
| `docker compose exec dev make fmt` | 格式化 Go 源码。 |
| `docker compose exec dev make check build` | 检查格式、Shell 语法及 Git 路径，运行 go vet、覆盖率与 race detector，构建 Linux 二进制。 |
| `docker compose exec dev make build GOOS=windows GOARCH=amd64` | Windows amd64 交叉构建。 |
| `docker compose exec dev make smoke-test` | 组装并独立试运行轻量目录。归档验证入口见 [发行与分发](distribution.md)。 |

`make test` 可单独运行 Go 测试。`make coverage` 生成 `build/coverage.out` 和函数级报告 `build/coverage.txt`。`make race` 启用原生 Linux amd64 CGO，生产二进制仍使用 `CGO_ENABLED=0`。

## 合成媒体验证

默认测试使用合成探测结果与替身进程。可在容器内指定锁定工具所在目录及一份公开的测试字体，运行真实封装、探测和弹幕测试。以下示例使用 Go 字体，下载只进入工作区内的模块缓存。

```sh
docker compose exec dev go mod download golang.org/x/image@v0.24.0
docker compose exec -e NABE_TEST_TOOLS=/workspace/.dev/bin \
  -e NABE_TEST_FONT=/workspace/.tmp/docker/mod/golang.org/x/image@v0.24.0/font/gofont/ttfs/Go-Regular.ttf \
  dev go test -count=1 -v ./internal/encoder -run TestRealMedia
```

测试进程用 libx264 替代硬件编码，生产代码只使用 NVENC。真实 GPU 和文件系统验收见[发行与分发](distribution.md)。

## 定位问题

- 单独复现某个行为时，在容器里运行 `go test -v -count=1 ./internal/scanner -run TestFailedScanKeepsLastUsableCache`。检查扫描交接可用 `go test -race -count=10 ./internal/tui -run TestRemoveAndReaddWhileScanning`。
- 用 `make dev ARGS='--check'` 验证开发目录的配置、主题、工作目录和 SQLite。若索引被占用，先退出使用同一索引的实例。
- 媒体信息缺失时，用 `make dev ARGS='setup --rescan'` 查看候选路径和兼容性。缺少任一工具会返回非零状态。只有 ffprobe 影响当前的媒体探测。容器内的工具和设备可见性取决于挂载及运行环境。

CI 在 Linux 上运行 `make preview VERSION=0.0.0-ci`，覆盖完整检查、构建和归档冒烟测试，再交叉构建 Windows amd64。实机项目和发布步骤见[发行与分发](distribution.md)。

[架构](architecture.md) · [开发约束](../AGENTS.md) · [路线图](roadmap.md)
