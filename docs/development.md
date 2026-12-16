# Nabe 开发与测试

## 本地开发

备齐 [README 中的开发依赖](../README.md#开发依赖)后，在仓库根目录运行 `make check build`。

| 命令 | 用途 |
| --- | --- |
| `make dev` | 在终端启动 TUI，状态保存在 `.dev/`。可用 `ARGS='--lang zh'` 传参。 |
| `make deps` | 验证开发用媒体工具。使用仓库 `bin/` 或通过 `NABE_DEPENDENCY_DIR` 指定目录。 |
| `make fmt` | 格式化 Go 源码。 |
| `make check build` | 检查格式、Shell 语法及 Git 路径，运行 go vet、覆盖率与竞态检测，构建 Linux 二进制。 |
| `make build GOOS=windows GOARCH=amd64` | Windows amd64 交叉构建。 |
| `make smoke-test` | 组装并独立试运行轻量目录。归档验证入口见 [发行与分发](distribution.md)。 |

`make test` 可单独运行 Go 测试。`make coverage` 生成 `build/coverage.out` 和函数级报告 `build/coverage.txt`。`make race` 启用原生 Linux amd64 CGO，生产二进制仍使用 `CGO_ENABLED=0`。

Make 将临时目录设为 `.tmp/tooling/`，本地 Go 缓存默认放在 `.tmp/local/`。如需直接运行 `go test` 等命令，先在仓库根目录设置相同的环境。

```sh
export TMPDIR="$PWD/.tmp/tooling" TMP="$PWD/.tmp/tooling" TEMP="$PWD/.tmp/tooling"
export GOCACHE="$PWD/.tmp/local/build" GOMODCACHE="$PWD/.tmp/local/mod"
mkdir -p "$TMPDIR"
```

## 合成媒体验证

默认测试使用合成探测结果与替身进程。要用真实工具验证封装、探测和弹幕合成，请先按上文设置临时目录与缓存，再指定媒体工具目录和测试字体。以下示例使用 `.dev/bin/` 中的工具和 Go 字体。

```sh
go mod download golang.org/x/image@v0.24.0
NABE_TEST_TOOLS="$PWD/.dev/bin" \
NABE_TEST_FONT="$GOMODCACHE/golang.org/x/image@v0.24.0/font/gofont/ttfs/Go-Regular.ttf" \
  go test -count=1 -v ./internal/encoder -run TestRealMedia
```

测试进程用 libx264 替代硬件编码，生产代码只使用 NVENC。真实 GPU 和文件系统验收见[发行与分发](distribution.md)。

## 定位问题

- 单独复现某个行为时，运行 `go test -v -count=1 ./internal/scanner -run TestFailedScanKeepsLastUsableCache`。检查扫描交接可用 `go test -race -count=10 ./internal/tui -run TestRemoveAndReaddWhileScanning`。
- 用 `make dev ARGS='--check'` 验证开发目录的配置、主题、工作目录和 SQLite。若索引被占用，先退出使用同一索引的实例。
- 媒体信息缺失时，用 `make dev ARGS='setup --rescan'` 查看候选路径和兼容性。缺少任一工具会返回非零状态。只有 ffprobe 影响当前的媒体探测。

CI 和发行工作流在 Ubuntu 上使用 `go.mod` 的 `toolchain` 指定的 Go 版本。CI 先运行 `make preview VERSION=0.0.0-ci`，覆盖完整检查、构建和归档冒烟测试，再交叉构建 Windows amd64。实机项目和发布步骤见[发行与分发](distribution.md)。

[架构](architecture.md) · [开发约束](../AGENTS.md) · [路线图](roadmap.md)
