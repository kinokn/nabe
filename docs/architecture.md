# 从入口读 Nabe

命令行入口在 `cmd/nabe/`，其余路径相对 `internal/`。

| 要修改的行为 | 从这里开始 |
| --- | --- |
| 命令行、运行目录、配置 | `cmd/nabe/main.go`、`config/layout.go`、`config/config.go` |
| 按键、树与详情 | `tui/model.go` 分发消息，`tree.go` 组织可见行，`view.go` 渲染。文字和配色在 `i18n/`、`theme/` |
| 目录选择与保存 | `tui/settings.go` 编辑草稿，`config/save.go` 保存，`tui/scans.go` 同步工作区 |
| 找工具、装工具 | `deps/check.go`、`deps/install.go`。命令行和向导分别在 `cmd/nabe/dependencies.go`、`tui/setup.go` |
| 文件属性与探测 | `media/file.go` 定义候选与状态，`media/probe.go` 解析 ffprobe 输出 |
| 路径、指纹和挂载 | `filesystem/` 中的通用检查及 Linux、Windows 平台实现 |

## 一次刷新

主界面启动时并行检查工具和扫描各目录。若 ffprobe 稍后可用，空闲目录立即刷新，忙碌目录等本轮结束后再扫描。每个路径最多有一个扫描会话。移除再添加同一路径时，旧会话的消息不能更新新子树，旧会话结束后才能启动新扫描。

`scanner.Index.Refresh` 按以下顺序推进。

1. 从 `scanner/cache.go` 读取该目录上次的完整快照。文件以相对路径为键，加载时检查路径并还原绝对路径。确认状态永远不从缓存恢复。
2. 检查根目录与挂载，递归发现文件和空目录，跳过符号链接及非普通文件。大小、修改时间、身份和变更时间都相同才复用媒体信息。普通条目在遍历中消失可以跳过，目录读取失败则中止。
3. 交给界面一份独立的文件表，再逐个探测缺少媒体信息的视频。全工作区最多同时运行两个 ffprobe。探测前后核对指纹，变化时撤销确认，工具启动或探测失败记在对应文件上，下次重试。单个结果直接更新文件表，树节点通过相对路径读取详情。
4. 结束时复核根目录、遍历过的子目录身份和访问权限，以及挂载状态，再用一条 SQLite 语句替换快照。目录消失、被替换或变成链接时保留旧缓存。普通文件在扫描后仍可能变化，确认状态只说明曾观察到这个版本。

SQLite 按目录保存挂载标识和 JSON 文件表。非 UTF-8 路径仅供当次浏览，避免 JSON 转换造成键冲突。`scanner.Open` 检查路径并独占数据库，拒绝接管未知或旧版数据库。

## 导出模块

`export.NewWorkspace` 只为已注册目录内的文件建立路径索引，供关联、预览和定稿共用。工作区内容变化后须重建索引。筛选和关联只读内存。要理解冲突处理，从 `plan.go` 的两个入口读起。

- `Request.Preview` 使用索引描述输入，只观察标准目标的占位及已有文件的覆盖依据。
- `Request.Finalize` 核对预览对应的设置和选择，再复核输入、目标和写权限，按决定生成任务。两次调用各自建立文件系统观察，不能跨调用复用。`Entry.Conflicts` 只描述同一条目的 `Output`。保留两份成功后，任务记录无冲突的编号路径，原冲突留在预览中。

两者都先预留整批路径，再判断冲突。`conflicts.go` 处理三类冲突。目录身份加文件名能识别尚不存在的目标，文件身份能识别硬链接，缺失的父目录也要保留，防止另一项把它用作文件。`filesystem/output.go` 按目标文件系统的大小写和名称限制处理目录项。

定稿只为将执行的任务调用 `media.ProbeForExport`。目录扫描仍读取精简字段，旧快照不能代替流审阅。`Workspace.Danmaku` 使用同目录同主体的候选，`Decisions.XML` 用视频版本指定 XML 版本，零值表示明确关闭该项弹幕。`export/streams.go` 逐流生成同序映射，记录预期编码或舍弃原因。

## 从确认到成片

调用方用加载的 `cfg.Settings`、工作区、筛选器和选择构造 `export.Request`。依次调用 `Preview()`、`Finalize(ctx, preview, decisions, ffprobe)`。从 `plan.Review()` 读取独立副本。用户确认后调用 `encoder.Run(ctx, manager, plan.Confirm(), progress)`。同一计划的副本共用一次执行授权，重试须重新定稿并确认。

1. `encoder/batch.go` 取得批次锁，按实际需求检查工具，使用 `deps.Hardware` 测试一次选定的 NVENC 编码器。依次处理各任务，进度从 FFmpeg 的 `-progress` 读取。未知时长时不报告比例和 ETA。
2. `encoder/task.go` 核对输入和选定 XML 的指纹、路径和挂载，重新探测并比对审阅内容。检查整批输入及目标别名，包括跳过的输入。缺失父目录按层创建，后续任务只认本批次创建的目录身份。实际需要弹幕时，在专属临时目录运行 DanmakuFactory。ASS 和字体目录使用固定相对路径，滤镜语法中不插入用户路径。
3. `encoder/video.go` 明确映射流，视频编码选项只作用于实际视频。显式 CQ 采用 VBR。[FFmpeg 8.1 的 NVENC 实现](https://github.com/FFmpeg/FFmpeg/blob/release/8.1/libavcodec/nvenc.c#L1158-L1169) 在 CQ 模式清零平均码率及 VBV 缓冲区，只保留指定的最大码率限制。因此不设置最大码率，也不需要额外传入 `-b:v 0`。
4. 临时成片位于目标目录。Linux 将已打开的文件描述符交给 FFmpeg 的 `fd` 协议，Windows 在写入过程中保持文件句柄。用 ffprobe 和 `media.Info.CheckOutput` 验证成片。源时长未知时用 FFmpeg 最后报告的输出时间核对封装时长，无法据此证明源文件完整。
5. `filesystem/publish.go` 在发布前复核目标和已验证的临时版本。新建使用 Linux 无覆盖重命名或硬链接，Windows 使用 MoveFile。WSL DrvFS 在两种 Linux 原语均不受支持时，通过 Windows 的无覆盖移动发布。覆盖使用同目录操作系统重命名。最后一次检查与移动之间仍有竞争窗口，批次锁不能约束外部进程。进入发布后按实际移动结果记录取消竞争。
6. 每个开始执行的任务在 `logs/` 留下命令和工具诊断，结束时独占新建一份 `data/history/*.json`。历史写入错误单独返回，不回滚成片。扫描库仍用 schema 4，数据库识别与旧版拒绝规则不变。调用方对 `Batch.Refresh` 返回的已注册目录复用 `scanner.Index.Refresh`，包括取消前已发布的结果。外部目录由后续界面按用户选择注册。

产品规则见[工作区与导出](product-design.md)。

## 保存与安装

主配置加载时记录内容摘要。工作目录变更须取得批次锁。保存时重新验证草稿和新增目录，核对原路径及内容，保留权限并用同目录暂存文件替换。保存前允许相同内容的替换，暂存完成后还要复核本次读取的文件指纹。最后一次核对与替换之间仍有竞争窗口。

工具向导的搜索路径单独存于 `conf/dependency-paths.toml`。修改搜索路径和自动安装共用批次锁。GitHub 资产 API 返回 403、404、429 或成功响应只有 JSON 元数据时，安装器会改用清单中的 DanmakuFactory 发布页下载地址。该地址的内容可能随发布标签变化，两条路径都必须通过 `third_party/dependencies.lock` 指定的大小、归档和成员哈希校验。工具兼容性检查通过后才一次切换 `bin/.nabe-dependencies.json`，失败不替换旧工具。
