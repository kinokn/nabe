# Nabe 代码治理报告

审计基线为 `main` 的 `a70c75d`，覆盖当前生产代码、测试、配置、设计文档、构建与发行流程。沿命令行启动、TUI 设置保存、扫描入库、导出预览与定稿、依赖安装和归档发布追踪了调用关系。Docker 内的 lint、测试、race detector、Linux amd64 构建和 Windows amd64 交叉构建均通过。`go mod tidy -diff` 无差异。本轮未修改代码或配置，未实施重构，未进入 Phase 3。Windows 实机、GPU、真实挂载故障和发行上传未做验收。 [审计基线](https://github.com/kinokn/nabe/commit/a70c75d015439477c71065744cfb4cdd5e66ff08)

**进入 Phase 3 前，优先收敛导出目标快照、缩小配置保存的职责，并明确潜在 XML 关联何时成为任务输入。** 前两项可以独立治理。第三项需要确认弹幕选用语义，直接影响后续执行器需要复核哪些文件。扫描、缓存和文件系统中最复杂的几处机制各自保护不同的失败场景，适合简化表示和调用关系。

优先级按实施顺序划分。**P1** 建议在 Phase 3 接入前解决或明确契约，**P2** 适合独立治理，**P3** 随附近代码变更处理。

## 一、可以直接删除的复杂度

### 1. 删除无调用的 `Unchanged`，扫描直接复用 `ReadStamp` · P2

`scanner.fileStamp` 和 `filesystem.ReadStamp` 都依次检查规范路径、检查普通文件，再读取平台指纹。前者仅由扫描发现及探测前后调用。`filesystem.Unchanged` 没有调用者，且只比较文件身份、大小和修改时间，容易在接入执行器时被误用为完整文件指纹检查。

删除 `Unchanged` 和扫描里的 `fileStamp`，统一调用 `filesystem.ReadStamp`，并将它放到 `filesystem/file.go`。路径检查、普通文件检查和完整指纹全部保留。用现有的符号链接跳过、同大小同修改时间替换、探测期间修改和消失用例验证等价性。 [scanner/scan.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/scanner/scan.go#L163) · [scanner/index.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/scanner/index.go#L188) · [filesystem/output.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/filesystem/output.go#L186) · [filesystem/file.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/filesystem/file.go#L45)

### 2. 删除设置和目录选择器中未生效的滚动状态 · P3

两个对话框都持有 `top`，渲染时用它计算首行。设置从未写入它，目录选择器也只把它重置为零。实际行为始终由光标和可见行数决定。`pickerPage` 和 `settingsPage` 的计算也完全相同，下面还有一层直接返回 `treePage` 的 `modalPage`。

删除两个 `top` 字段，使用现有的 `windowTop(0, cursor, page)`，两个对话框共用一个页高计算。主文件树的 `m.top` 确实跨更新保存，应保留。验证长目录列表、翻页及进入子目录后光标复位，界面行为应保持一致。 [tui/settings.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/settings.go#L25) · [tui/settings.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/settings.go#L56) · [tui/settings.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/settings.go#L239) · [tui/view.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/view.go#L112) · [tui/model.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/model.go#L92)

### 3. 移除依赖检测命令的未用输入参数，并收敛重复的编码枚举 · P2

`deps.command` 的调用者全部传入 `nil` 输入，每次仍创建空 `bytes.Reader`。同时，依赖诊断与导出各定义了一套 AV1、HEVC、H.264，前者映射到 NVENC，后者用于设置和模板。接入执行器后，两套枚举都可能被当成目标编码的来源。

直接删去 `command` 的 `input` 参数和空 reader，保留超时、取消、工作目录、临时目录环境及输出上限。将三个**目标编码**及其有序列表归到同一处，例如 `media`。NVENC 名称映射继续由实际调用 FFmpeg 的代码负责，输入筛选继续接受合法的任意 ffprobe 编码名。现有的配置拒绝非法编码、模板渲染和依赖检测测试应保持原结果。真实 NVENC 能力仍由实机诊断验证。 [deps/check.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/deps/check.go#L174) · [deps/check.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/deps/check.go#L248) · [deps/codec.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/deps/codec.go#L3) · [export/paths.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/paths.go#L14) · [export/filter.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/filter.go#L24)

## 二、可以保持行为简化的实现

### 4. 让导出计划只保存一份目标观察 · P1

`OutputPath` 记录槽位、缺失父目录、存在性、指纹和挂载。计划将其中一部分复制到 `Target`，在 `plannedEntry` 里保留原值，又把标准目标观察存入 `Plan.observations`。定稿时，同一个标准目标先比较 `Target`，再用 `sameOutput` 比较原观察。执行器接入后如果只消费其中一份，很容易漏掉缺失父目录或挂载信息。

在现有 `Target` 中保留状态和一份完整观察，让审阅条目与任务从同一处取得证据。按选择查找预览项时直接读取该项的标准观察，去掉并行的 `observations` map 和 `plannedEntry` 的影子字段。无冲突创建时，标准目标和实际输出可引用同一观察。编号输出仍需保留两个观察，因为它们对应两个路径和两个复核目的。

```go
// 现状：同一次观察进入三处。
entry.standard = observed
entry.Standard = describeTarget(observed, err)
plan.observations[selection] = observed

// 建议：分类保留在目标上，完整观察也从这里取得。
entry.Standard = Target{State: targetState(observed, err), observed: observed}
if !sameTarget(previous.Standard, entry.Standard) {
    entry.Problem = "standard target changed since preview"
}
```

`sameTarget` 应比较状态及完整观察，继续核对路径、输入指纹、实际 XML 和选项。跨预览、定稿及后续执行保留各自的重新观察。重点跑过期覆盖确认、输出目录替换、缺失父目录与编号冲突、硬链接、大小写和拒绝访问用例。 [filesystem/output.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/filesystem/output.go#L16) · [export/plan.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/plan.go#L63) · [export/plan.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/plan.go#L100) · [export/plan.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/plan.go#L211) · [export/plan.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/plan.go#L327) · [export/plan_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/plan_test.go#L512)

### 5. 把配置保存收敛到当前实际可编辑的字段 · P1

生产保存入口只有 TUI 设置，它编辑 `working_dirs` 和 `language`。当前 `config.Save` 为整个配置做三方合并，维护四组按同一顺序排列的字段指针，还逐一合并编码、筛选与导出设置。跨字段合并能力主要由直接调用 `Save` 的测试使用。TUI 成功后加载的是自己的草稿，磁盘上实际合并出的可编辑字段可能与会话状态不同。

让保存入口明确接收工作目录与语言的改动。读取当前有效配置，只对本次改动做冲突判断，把改动应用到该配置，再验证最终值。返回实际保存的工作目录和语言供当前会话使用。数据库路径、工具覆盖和主题等启动期设置继续按各自的加载时机生效。这样可以删除字段指针对齐和面向整份配置的泛型合并，同时保留外部编辑。

```go
// 现状：TUI 提交整份草稿，并把草稿当作保存结果。
err := config.Save(path, before, draft)
return settingsSaved{next: draft, err: err}

// 建议：保存实际编辑的字段，返回这些字段的已保存值。
saved, err := config.SaveWorkspaceSettings(path, before, draft.WorkingDirs, draft.Language)
return settingsSaved{workspace: saved, err: err}
```

保留规范路径、目录重叠检查、新增目录校验、批次锁、原权限、同目录暂存、发布前指纹复核和原子替换。测试应证明同字段外部改动会拒绝保存，无关字段会保留，无效草稿不改文件，以及保存后工作区与磁盘一致。导出设置将来有真实写入口时，再定义该操作要保存的字段和冲突粒度。 [config/save.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/config/save.go#L15) · [config/save.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/config/save.go#L79) · [tui/settings.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/settings.go#L200) · [config/config_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/config/config_test.go#L124)

### 6. 删除潜在关联中可以即时重算的索引 · P2

`NewAssociations` 为每个视频生成一次标准成片名，把标准名存入反查分组，也另存 `outputNameBySource`。一次 `PossibleOutputs` 查询只需要对当前源文件渲染一次模板。这个索引专门省去一次纯字符串运算，却要在每次构建工作区关联时为所有视频写入一份额外状态。目前素材与成片的关联查询还没有生产调用者。

保留支撑跨工作区双向查询的名称分组，在 `PossibleOutputs` 里直接用已有模板渲染当前源文件，删除 `outputNameBySource`。输入名非法时继续返回空结果。保持编号解析、按路径排序、同身份排除和原始媒体信息。现有双向关联用例足以验证行为，包含名称恰好带编号、同名跨根及硬链接同身份的场景。 [export/associations.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/associations.go#L27) · [export/associations.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/associations.go#L80) · [export/associations_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/associations_test.go#L12)

### 7. 精简测试夹具及重复断言，保留不同的失败时点 · P2

- **扫描。** `newFixture` 默认写一个 shell 版 ffprobe，无工具的测试不会运行它，多个故障用例创建后立即覆盖它。让需要探测的测试显式准备替身，取消隐含的 `broken.*` 行为。把增量测试中的完整音视频字段断言集中到 `media.Probe` 的解析用例，扫描测试继续验证发现先于探测、快文件独立提交、未变化文件复用缓存。取消发现、取消探测、目录消失和媒体变化发生在不同阶段，各自保留。 [scanner/index_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/scanner/index_test.go#L23) · [scanner/index_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/scanner/index_test.go#L182) · [scanner/index_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/scanner/index_test.go#L305) · [media/probe_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/media/probe_test.go#L12)
- **配置与导出。** 配置层保留有代表性的未知字段、旧键、错误类型和规则校验转发用例。无效模板及 glob 的细分用例归到各自的验证入口。跨阶段的导出关联测试保留“实际编号路径能反查原片”的断言，注册状态及合法任务数量已由单独的注册测试覆盖。测试失败会更贴近负责该行为的模块。 [config/config_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/config/config_test.go#L66) · [export/paths_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/paths_test.go#L37) · [export/filter_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/filter_test.go#L52) · [export/plan_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/plan_test.go#L73) · [export/associations_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/associations_test.go#L67)
- **TUI 会话。** 增删目录测试先等旧扫描关闭，才重新注册同一路径，因此可以证明旧消息被拒绝，仍缺少两个扫描交接期间的验证。以后改动扫描会话时，把重加动作安排在旧 worker 仍可控地退出的窗口，断言新扫描在旧扫描退出之后才开始索引写入。用这一步替换当前的“先关完再重加”夹具。 [tui/model_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/model_test.go#L177) · [tui/backend.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/backend.go#L115)

## 三、调整产品要求后才能简化的实现

### 8. 先明确是否使用弹幕，再把 XML 纳入任务安全检查 · P1

当前计划自动采用唯一且已确认的同主体 XML。它一旦发生变化，视频也无法进入普通压制任务。于是展示层的“存在潜在关联”已经决定了任务的实际输入。路线图明确要求后续区分这两种语义。

建议把流程定成“发现候选 → 用户或当前压制配置决定使用 → 验证实际输入”。普通压制可以显示候选和歧义。启用弹幕时，才将选定 XML 的路径、指纹和身份放入任务，并在预览、定稿及执行前复核。这样实际使用的 XML 只有一个来源，未使用的候选变化也无需使普通压制失效。需要确认的是默认是否使用弹幕，以及启用后遇到不明确关联时提示怎样处理。

```go
// 现状：唯一、已确认的候选自动进入任务。
entry.Danmaku = reference(group.XML[0])

// 建议：先确定本任务使用的 XML，再验证该版本。
if selectedXML.Path != "" {
    entry.Danmaku, err = verifySelectedXML(selectedXML)
}
```

测试分别覆盖普通压制时候选变化、启用后 XML 在审阅后变化，以及歧义或未确认候选。目标覆盖与已选视频的保护继续适用，实际使用的 XML 仍纳入输入保护。 [export/plan.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/plan.go#L195) · [export/plan_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/plan_test.go#L331) · [export/plan_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/plan_test.go#L494) · [docs/roadmap.md](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/docs/roadmap.md#L39)

### 9. 要求输出模板以字面量 `.mp4` 结尾 · P2

目前模板允许变量贡献扩展名，例如 `{filename}` 只对已有 MP4 成立，`{name}4` 可借用主体末尾的 `.mp`。为此，编译阶段要用合成文件名试渲染、寻找最后一个与输入有关的变量、再渲染固定后缀，最终仍须逐文件判断扩展名。这些用例已写入测试，却给同一模板在混合素材中引入了条件性的可用与不可用。

将语法收敛到显式 `.mp4` 后缀，保留四种变量及可自定义的前缀。默认模板和常见自定义模板可继续使用，依赖输入补齐扩展名的模板需要调整。仍须检查每次替换后的文件名、保留设备名、路径分隔符、路径边界和目标文件系统限制。把现有两个特殊接受用例改成编译拒绝用例，保留 Unicode、输入含花括号和路径越界用例。 [export/paths.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/paths.go#L69) · [export/paths.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/paths.go#L143) · [export/paths_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/paths_test.go#L37) · [docs/product-design.md](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/docs/product-design.md#L15)

### 10. 用扫描阶段快照替代 TUI 的逐条发现刷新 · P2

现在 TUI 通过一层原始事件 channel 和一层界面事件 channel 传递更新。它用定时器合批，首个文件走特例，同时维护增量文件、增量目录和最终快照。成功时最终快照覆盖前面的增量，失败时要把尚未发送的部分发现附到错误消息上。大部分复杂度服务于“遍历过程实时长出树，失败时还能看见部分发现”。

若接受阶段级刷新，界面依次显示缓存、通过本轮初次复核的发现快照、最终结果。可以删除逐条发现桥接、首条特例、定时合批和失败时的增量拼接。长时间探测期间仍能浏览已发现文件，但媒体详情集中在结束时刷新。发现阶段失败时显示原缓存与错误。每个完成的探测结果仍可增量写进 SQLite，以便取消后复用。

快照交付要明确 map 的所有权。保留取消、同路径扫描交接、过期消息拒绝、退出等待和失败时的未确认状态。测试改以阶段可见性为契约，继续覆盖冷启动、离线回退、取消后复用、跨目录独立扫描和扫描中增删目录。 [scanner/index.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/scanner/index.go#L30) · [tui/backend.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/backend.go#L179) · [tui/backend.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/backend.go#L228) · [docs/architecture.md](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/docs/architecture.md#L24)

### 11. 让外部导出与工作目录注册各走自己的入口 · P2

默认勾选 `Add to workspace` 要求只读计划同时判断输出目录是否已被覆盖、能否注册、注册失败后能否继续导出。结果由 `Registration` 和另一组文件系统判断表达。当前 TUI 已有添加工作目录的入口，导出确认后自动注册尚无生产执行入口。

若接受导出后由用户在设置里添加目录，可以删掉该选项、`Registration` 及专门服务于它的覆盖判断。用户少了一次自动注册便利，外部导出路径仍可使用。实际注册继续拒绝重复、嵌套和可识别的挂载别名，实际导出继续检查可写性、父目录、挂载及占位。删除注册专属用例，保留输出位于工作区内外、缺失父目录以及全程只读的计划用例。 [export/paths.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/paths.go#L29) · [export/plan.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/plan.go#L357) · [filesystem/output.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/filesystem/output.go#L197) · [filesystem/path.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/filesystem/path.go#L15) · [docs/product-design.md](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/docs/product-design.md#L15)

### 12. 把工具向导收敛到查找、补装和诊断 · P2

向导有独立的重装选择页，也有手动安装命令展示页。前者只在所有工具就绪时出现，后者仍引导用户通过 `setup --manual` 获取可复制命令。两者增加了页面、键位、状态迁移和文案，对当前只读浏览的主要价值较低。

若接受向导只安装缺失组件，删除健康状态下的单组件重装页。保留下载确认和进度，手动安装页可缩为 CLI 入口指引，完整命令和哈希由 `setup --manual` 提供。用户会失去从 TUI 重装就绪组件以及直接阅读完整命令的能力。保留手动路径、诊断、取消、失败可重试和安装后重新检查。发行冒烟继续检查空 PATH 下的诊断与手动指引。 [tui/setup.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/setup.go#L198) · [tui/setup.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/setup.go#L321) · [app/dependencies.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/app/dependencies.go#L92) · [scripts/package.sh](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/scripts/package.sh#L135)

### 13. 等任务历史有读写入口后再确定表结构 · P2

SQLite 创建 `tasks` 表和索引，但当前只有测试通过裸 SQL 写入和读取它。该测试同时验证旧扫描写入被拒绝，以及清理索引时任务记录仍在。后半段约束了一套还未被生产代码使用的历史结构。

建议在下一次明确调整索引 schema 时，让新库只建立当前需要的索引表，再随真实历史读写确定任务字段。既有数据库及其中的表和记录应原样保留。若新 schema 需要新索引路径，应明确告知用户会重建缓存。当前可以保留 v3，避免为移除一段预留 DDL 单独付出重建成本。索引世代测试继续覆盖过期发现、过期探测和过期清理。 [store/store.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/store/store.go#L15) · [store/store.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/store/store.go#L48) · [store/store_test.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/store/store_test.go#L35)

### 14. 为本地发行保留单包校验，评估取消汇总表 · P3

打包已经为每个归档生成并验证独立 `.sha256`，GitHub 发行也使用该文件。本地流程另外扫描历史归档的侧车文件，重建 `SHA256SUMS`，增加了跨版本目录状态和一个发布步骤。已记录的快速开始流程使用单包校验。

若维护者不依赖总表做批量校验，可以停止在新构建中生成它，保留既有总表和归档。失去的是一次校验多个本地归档的便利。继续验证最终归档和对应哈希，保留版本与标签核对、正式归档禁止覆盖、批次锁和发行草稿检查。验收应覆盖同版本正式归档被拒绝及预览归档正常重建。 [scripts/package.sh](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/scripts/package.sh#L213) · [release.yml](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/.github/workflows/release.yml#L48) · [README.md](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/README.md#L9) · [docs/distribution.md](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/docs/distribution.md#L7)

## 四、值得保留的复杂度

| 实现 | 保留理由 |
| --- | --- |
| 扫描的发现、探测、最终清理分阶段提交 | 发现完成后可更新属性，单个探测完成即可持久化。只有整轮安全复核结束后才能把“没有观察到”用于清理旧索引。目录内容变化时复查索引相关条目，使 SQLite 日志等无关变化可以继续，同时保住挂载、目录身份或 I/O 异常下的旧缓存。 [scanner/index.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/scanner/index.go#L69) · [scanner/scan.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/scanner/scan.go#L93) |
| SQLite 修订号、指纹条件写入和 TUI 会话隔离 | 修订号挡住跨扫描实例的过期写入和清理，指纹把探测结果绑定到具体文件版本，TUI 会话则阻止退休 worker 更新界面。全局探测额度、子进程超时和退出等待各自约束资源与生命周期。 [store/index.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/store/index.go#L57) · [store/index.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/store/index.go#L94) · [tui/backend.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/backend.go#L115) · [media/probe.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/media/probe.go#L52) |
| 输出槽位、文件身份、父目录占位和分轮复核 | 这些证据分别识别同一目录项、硬链接别名、目标文件与目标目录的结构冲突，以及审阅期间的变化。活动目标和全部标准目标两组预留也有各自用途，前者判断显式跳过后剩余项的冲突，后者防止编号抢占标准路径。文件系统的保守大小写及 Unicode 折叠有直接调用和安全价值。 [export/conflicts.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/conflicts.go#L11) · [export/conflicts.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/export/conflicts.go#L52) · [filesystem/output.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/filesystem/output.go#L75) · [filesystem/output_linux.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/filesystem/output_linux.go#L11) · [filesystem/output_windows.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/filesystem/output_windows.go#L12) |
| 包含离线目录和挂载别名的工作目录重叠检查 | 词法路径、现存目录身份及 Linux bind mount 的底层相对路径能发现不同类型的重叠。离线目录仍须参与可完成的检查，并保留注册和缓存。 [filesystem/path.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/filesystem/path.go#L15) · [filesystem/platform_linux.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/filesystem/platform_linux.go#L77) |
| 依赖安装的完整性验证、暂存和原子激活 | HTTP 成功、归档大小和哈希、成员类型与哈希、可执行兼容性、批次锁和最后一次激活分别约束不同的失败。失败或取消时仍可使用原有工具。发行侧的归档独立冒烟和 staging 删除清单也有对应目的，分别验证用户实际收到的产物，并保护放入构建目录的运行文件。 [deps/install.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/deps/install.go#L71) · [deps/install.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/deps/install.go#L221) · [scripts/package.sh](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/scripts/package.sh#L15) · [scripts/package.sh](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/scripts/package.sh#L164) |
| 小而明确的模块边界 | `media.Probe` 封装外部进程与媒体解析，`Store.write` 统一事务提交及回滚，`moveCursor` 统一键位与边界，`safe` 清理终端显示中的控制字符。保留这些有独立职责的短函数。现有直接依赖均有用途，其中 `xz` 对应锁定的 FFmpeg 归档，`x/text` 用于目标名称的保守折叠。未发现可以独立删除的 Go 模块。 [media/probe.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/media/probe.go#L52) · [store/store.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/store/store.go#L117) · [tui/model.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/model.go#L279) · [tui/view.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/tui/view.go#L18) · [deps/install.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/deps/install.go#L227) · [filesystem/output.go](https://github.com/kinokn/nabe/blob/a70c75d015439477c71065744cfb4cdd5e66ff08/internal/filesystem/output.go#L219) |
