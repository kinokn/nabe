# Nabe 架构

`cmd/nabe/main.go` 将命令行参数和注入的构建信息交给 `internal/app`。`internal/app/run.go` 解析路径、初始化配置、检查本地依赖并打开 SQLite，再启动 Bubble Tea。依赖缺失时先显示向导，可跳过安装进入目录选择器。应用根目录由可执行文件或 `--app-root` 决定。默认路径和 TOML 模板由 `internal/config` 与 `configs` 管理。开发和发行版运行目录使用相同的布局。

| 模块 | 职责 |
| --- | --- |
| `internal/app/model.go`、`view.go`、`tree.go` | TUI 状态、布局、筛选、文件树、选择和统计 |
| `internal/deps`、`internal/app/setup.go` | 清单、发现及兼容性验证、安装事务与依赖向导 |
| `internal/app/scan.go`、`index.go` | 源录像、XML 与输出匹配，挂载指纹、缓存协调和按需元数据 |
| `internal/app/transcode.go`、`history.go` | 批次和任务、ffprobe、DanmakuFactory、FFmpeg、进度与历史 |
| `internal/app/actions.go`、`cleanup.go` | 生成并确认删除计划，复核挂载和文件身份后删除所选文件 |
| `internal/store` | SQLite 索引、事务和任务记录 |
| `internal/config`、`internal/theme`、`internal/i18n` | 路径与设置、配色、英中消息 |

`internal/app` 负责流程编排，调用 `config` 解析路径、`store` 读写 SQLite、`deps` 管理外部工具。索引与处理流程通过子进程调用媒体工具，向 Bubble Tea 模型发送结果。

## 依赖安装

自动安装把选中的工具下载并验证到新的 `bin/.nabe-tools.*` 目录，全部通过后统一切换使用路径。切换后保留旧的工具目录供已运行的进程继续访问。

## 扫描与缓存

进入扫描目录后，索引先用 SQLite 上一份快照构建树并恢复最近任务。后台读取源文件及对应的输出目录。相对路径、文件大小和修改时间用于识别变动。未变化的成片复用验证结果。详情面板按需运行 ffprobe，视频变化时旧元数据失效。

一次成功扫描以事务更新指定子树，校验缓存修订号和挂载指纹。扫描、探测或挂载检查失败时保留原快照。实时扫描通过前，缓存结果仅供查看。缺少 ffprobe 时仍更新文件索引，未验证的成片等待工具恢复后补查。重建缓存会重新验证当前范围并刷新元数据，任务历史保持可用。

SQLite 使用 `PRAGMA user_version` 表示 schema 版本。当前版本为 1。新数据库在事务中建表并设置版本，高于当前支持版本的数据库会报错。录像、XML 和成片始终以文件系统为准。

## 转码任务

1. 界面收集选择并确认操作，应用运行目录内的批次锁防止并行批次和删除操作冲突。
2. 任务入库并用 FFmpeg 试编码数帧验证所选 NVENC 编码器。批次及任务分别写入 `logs/job.*/`。
3. 对每个任务复核录像、XML 和目标路径，用 ffprobe 获取视频参数。有非空的同名 XML 时由 DanmakuFactory 生成 ASS，FFmpeg 通过 libass 压制。各任务的 ASS 和 Linux 字体符号链接放在批次目录 `tmp/job.*/` 下。
4. 成片先写到目标目录中的临时文件，验证编码格式和分辨率，核对源录像和 XML 未变化之后才发布。同名时默认选用编号副本，开启覆盖后才替换已核对的旧成片。Linux 优先使用不覆盖的重命名。挂载不支持时，Nabe 在批次锁内确认目标名可用后执行同目录重命名。其他进程直接写入共享目录时可以与这两步发生竞态。
5. 保存用时、参数、成片大小、状态和错误。批次正常退出或在界面中确认取消后，清理该批次自己的临时目录，日志留在 `logs/`。进程被强制结束时可能遗留临时文件。下次打开数据库并取得批次锁后，可将遗留活动任务标为中断。排查临时目录前应确认批次已结束，保留 `tmp/batch.lock`、字体原文件和任务历史。

平台文件保留 Linux 和 Windows 的编译分支。便携发行打包当前只针对 Linux amd64。
