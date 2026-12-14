# Nabe · 终端界面设计规范

适用范围：v0.2.0，Phase 4A–4D。

本文规定 Nabe 的界面布局、视觉表达和键盘交互，以可直接实现的等宽终端草图为参考。业务规则、安全约束以 [product-design.md](product-design.md) 为准；阶段范围以 [roadmap.md](roadmap.md) 为准；开发遵循 [AGENTS.md](../AGENTS.md)。本文不代替这些文档。

草图中的文件、数量、路径、编码和进度都是示例。英文用于展示终端单元格布局，不意味着取消中文界面。草图不是实际运行截图。

## 1. 产品的视觉方向

Nabe 是一个以文件为中心的日常批处理工具，不是系统监控仪表盘，也不是 FFmpeg 参数编辑器。参考 ReNamer 的筛选、选择、预览思路，以及下载管理器的任务分类方式。主界面始终围绕同一工作区组织，不设置 Browse / Encode / Cleanup 三套主界面。

目标是让用户打开后几秒内知道：现在筛选了什么、哪些文件可用、哪些已选择、当前文件是什么、下一步可以做什么。界面应安静、紧凑，长时间使用也不累。

- 优先将相关的短属性放在一行，如 `HEVC · 1920×1080 · 60 fps` 和 `8.42 GiB · 02:14:36`。
- 每一行都应有独立用途；不要为了表单对齐而把每个短属性拆成两行，也不要把大量不相关字段拼成一行。
- 文件列表、结果列表是主要空间使用者。设置仅显示摘要，编辑时展开；日志、完整路径、技术错误按需查看。
- 不为每个区域增加卡片或圆角盒子。主要区域用标题、单条分隔线、缩进与适度留白区分。
- 不重复展示同一个文件名、统计、标题或快捷键。相同信息只有在上下文不同、确实有助于理解时才重复。
- 不使用大 ASCII Logo、装饰性图标、渐变、多彩状态条或动画来填充空间。
- 任何高风险操作必须以文字明确说明对象与结果，不能只依赖颜色。

## 2. 全局布局与样式

### 2.1 页面骨架

普通页面共享以下结构，不需要因此建立通用页面框架：

```text
 Nabe v0.2.0 / Page                                      contextual summary
 Filter / settings summary (only when relevant)
 ──────────────────────────────────────────────────────────────────────────
 Main content (list, details, form or review)
 ...
 ──────────────────────────────────────────────────────────────────────────
 Status / selection / actionable message
 Primary keys
 Secondary keys (if required)
```

- 标题行只放品牌、版本和当前页面名，右侧放当前页面真正需要的简短摘要（可省略）。不同时重复一个大页面标题。
- Workspace 的 Filter 摘要位于独立的一行，不与 Nabe 标题争抢空间；其他页面也按需使用这一行。
- 内容区随终端高度增长，列表在内容区滚动，标题、底部状态和关键按键保持可见。
- 常态下不绘制整屏外框。双栏只使用一条细竖线；整屏分隔线最多用于顶部与底部或必要的小节。
- 弹出编辑页可以占用整个内容区，保留顶部导航与底部提示。不要在终端里堆叠多个居中浮窗和多重边框。
- 底部状态正常占一行，按键提示通常一至两行。重要错误可暂占第二状态行，不覆盖关键确认按钮。
- 以 100×28 为例，Workspace 的标题 1 行、Filter 1–2 行、分隔线 2 行、状态 1 行、按键 2 行，其余至少约 20 行供内容使用。不强制保留空行。

### 2.2 宽度与高度适配

以下是本规范的设计目标，不要求为每个尺寸建立独立页面。宽度单位为终端显示单元格，不是字节数或 Unicode rune 数。

| 尺寸 | 设计要求 |
| --- | --- |
| 120×35 及以上 | 双栏，完整摘要，较充分的列表空间 |
| 100×28 | 主要验收尺寸；双栏 Workspace，约 60:40 |
| 96×20 及以上 | 建议双栏起点；保证右侧至少约 36 列、左侧约 55 列 |
| 80×24 | 单栏列表/Detail 切换；表格可压缩为一行主信息加一行次信息 |
| 60×20 | 单栏，紧凑状态和快捷键；完整路径及设置在详情中查看 |
| 40×12 | 降级模式，保留可滚动内容、返回和关键操作，不强行并排 |
| 小于 40×12 | 简短提示扩大窗口；仍应能安全返回或退出，运行任务时不得误退出 |

双栏在空间不足时整体切换到单栏，而不是把两边挤成不可读的窄列。分栏比例约 60:40，长列表可略宽；不是必须精确到一个字符。

文本处理要求：

- 对中文、全角字符、组合字符、emoji、ANSI 样式按实际显示宽度处理。不要切断 ANSI 转义或 UTF-8 序列。
- 长路径优先中间省略或保留末尾，长文件名保留扩展名；详情提供完整路径的可滚动换行展示。
- 数量和大小等短字段可以紧凑，但不能把 `Keep both` 截成含义不明的字符串。
- Filter 摘要超宽时允许第二行，仍超宽则显示明确的 `+N conditions`，可通过 Filter 编辑器看到全部。不能无标识地隐藏启用的规则。
- 快捷键以完整的“键 + 动作”单元排列，宽度不足时整组移动或降低优先级；不把一个动作裁断。次要键放 Help，关键确认和返回始终可见。
- 调整终端尺寸不应重置选择、滚动焦点、编辑草稿或当前任务分类。滚动位置按新可视高度夹紧。

### 2.3 配色与视觉层级

保留现有 Catppuccin Mocha 默认主题和用户自定义主题能力。当前色值如下；实现必须通过已有主题语义取得颜色，而不是在页面硬编码十六进制值。

| 语义 | 默认颜色 | 用途 |
| --- | --- | --- |
| background | `#1E1E2E` | 页面背景 |
| surface | `#313244` | 当前光标行、少量编辑背景 |
| text | `#CDD6F4` | 正常正文、文件名 |
| secondary | `#A6ADC8` | 路径、大小、快捷键说明 |
| muted | `#6C7086` | 不匹配项、次要分隔信息；重要状态不可只用此色 |
| border | `#45475A` | 分隔线、进度条底色 |
| accent | `#CBA6F7` | Nabe 品牌、少量强调 |
| focus | `#89B4FA` | 当前面板标题、活动 Tab、编辑焦点 |
| success | `#A6E3A1` | 已完成、正常确认、选中标记 |
| warning | `#F9E2AF` | 等待、跳过、警告 |
| danger（可选新增语义） | `#F38BA8` | 失败、覆盖、永久删除；无此语义时用 warning + 明确文字 |

只在确实需要区分危险操作时才考虑新增一个 theme token，保留旧自定义主题的可用性，不为每个状态新增配色字段。

光标、焦点、勾选、匹配是四种不同状态：

| 状态 | 表达 |
| --- | --- |
| 当前光标 | `›` 或等效固定光标列 + surface 高亮，整行只高亮一次 |
| 面板焦点 | 当前面板标题使用 focus 色，非活动面板使用 secondary |
| 已勾选 | `[x]`，可用 success 色突出复选框，不必整行染绿 |
| 部分勾选 | `[-]` |
| 未勾选 | `[ ]` |
| 不可选择 | `[·]` 或 `[-不可用-]` 的紧凑等效表示，另有原因文字 |
| 不匹配 | 次要色，显示 `Excluded` 等原因；不能看起来与正常可选项相同 |
| 人工关联 | `*`，详情中说明 Manual |
| 跨目录引用 | `↗`，详情可查真实路径 |
| 解除自动关联 | `×`，详情中说明 Detached |

使用字符 `▸ / ▾` 表示折叠和展开。虚拟组通过缩进、无扩展名的组名及可选 `◇` 区分；不再堆叠多个装饰符号。符号必须配有 Help 说明，且在不支持相应 Unicode 的终端可采用简单 ASCII 等效表示。

### 2.4 数字、表格与文案

- 大小统一沿用 `B / KiB / MiB / GiB`；文件树可使用 `8.4 G` 这样的紧凑形式，但应统一缩写口径，详情和确认使用完整单位。
- 时长使用 `HH:MM:SS`（小时可超过 99）；未知显示 `—`，不要显示成 0。
- 编码使用用户熟悉的显示名称 `H.264 / HEVC / AV1`，内部值继续使用 ffprobe 规范，不为展示改变业务值。
- 文件修改时间默认 `YYYY-MM-DD HH:mm`，当地时间。日期筛选语法和单位在编辑时说明。
- 数值列右对齐，文本列左对齐。对齐应基于显示宽度。列表行不要用多列固定宽度牺牲文件名。
- 中文和英文使用既有 i18n 系统。键名、路径、编码、单位、模板变量不需要翻译；状态、按钮和错误解释应翻译。不要依赖英文字符数布置中文版。

## 3. 通用键盘交互

以现有按键为起点，以下为建议的统一键位。确需调整时，更新可见提示和 Help，不新增复杂键位配置系统。

| 键 | 通用含义 |
| --- | --- |
| `↑ ↓` / `j k` | 列表移动、详情滚动 |
| `← →` / `h l` | 树折叠/展开，或在明确的编辑控件中切换选项 |
| `Enter` | 进入、编辑当前项或执行明确标出的当前动作 |
| `Space` | 切换当前文件、目录或复选框的选择，不启动任务 |
| `Tab` | 切换当前页面的面板焦点；单栏时切换列表与详情 |
| `PgUp PgDn`、`Home End` | 分页、首末项 |
| `Esc` | 关闭当前编辑/返回上一层，未提交草稿按页面规则处理 |
| `/` | 进入当前支持搜索的列表的搜索输入 |
| `?` | 当前页面帮助 |
| `q` | 在 Workspace 退出应用；执行中不可直接退出 |

编辑文字时，字母快捷键必须让位给输入框。退出文字编辑后才恢复页面快捷键。当前焦点始终可辨认；隐藏的控件不能响应 Enter 或 Space。

Workspace 的现有快捷键 `d Add dir`、`x Remove dir`、`r Refresh`、`f Filter`、`v Show all`、`a Link`、`e Export`、`c Cleanup`、`s Settings` 保持。`x` 仅对真实工作目录根节点有效，不对文件、普通子目录或虚拟组执行。

选择和浏览分开：移动光标不勾选；展开/折叠不勾选；浏览详情时 Space 不应在没有明确提示的情况下改变左侧选择。返回上一层尽量恢复原光标和滚动位置。

等待保存、扫描或定稿时，用短状态说明正在做什么。不能连续触发同一确认操作。取消和退出行为必须遵循业务安全边界，不得为了响应键盘立即强杀任务。

## 4. Workspace（Phase 4A）

### 4.1 宽窗口设计稿

以 100–120 列终端为参考：

```text
 Nabe v0.2.0 / Workspace
 Filter: .flv, .xml · Codec HEVC · Modified 30d                    [v] Show all
 ────────────────────────────────────────────────────────────────────────────────
 Files                                              │ Details
   ▾ [-] Workspace                                  │ a.flv
     ▾ [-] Recordings                               │ HEVC · 1920×1080 · 60 fps
       ▾ [x] 2026-12                                │ 8.42 GiB · 02:14:36
         ▾ [x] a                                    │ 2026-12-12 21:34 · Danmaku: Yes
 ›           [x] a.flv                     8.4 G    │
             [x] a.xml                      32 K    │ Potential output
         ▸ [x] b                                    │ a.av1.mp4 ↗
       ▸ [ ] 2026-11                                │ E:/Archive/2026-12/
     ▸ [ ] Archive                                  │ HEVC → AV1
                                                    │ 8.42 GiB → 2.31 GiB
                                                    │
                                                    │ D:/Recordings/2026-12/a.flv
 ────────────────────────────────────────────────────────────────────────────────
 36/128 matched · 4 selected · 12.54 GiB
 Space Select · f Filter · / Search · Tab Details · a Link
 e Export · c Cleanup · d Add dir · r Refresh · s Settings · ? Help
```

草图说明：

- 使用固定光标列、层级缩进、折叠符号、复选框、名称、右对齐大小。相同行之间不留空行。
- 真实目录、虚拟组、引用的选择语义一致。根节点可操作全部匹配且允许选择的实际文件。
- 组、目录可只显示名称，不默认显示复杂汇总；若额外显示数量/大小，必须按实际路径去重，且空间不足先省略汇总。
- 状态行以匹配数量与实际选中数量/大小为主。不再重复在树标题、页面标题和底栏各显示一次文件总数。
- 当前 Filter 下 `a.av1.mp4` 不匹配，树中默认隐藏，但仍可在 Detail 中看到潜在成片。该组可显示 `[x]`，因为全部**可选**成员已勾选，不意味着成片也被选中。
- 树中保留真实工作目录根节点及必要目录上下文。没有匹配文件的真实目录可保持空分支，方便直接管理目录；不能误导成还有可选文件。
- `x Remove dir` 只在工作目录根节点获得焦点时提示；`a Link` 只在实际可操作文件获得焦点时提示。未实现的 4D 入口可以显示为未接入，不伪装成可执行操作。
- 不以固定宽度右侧状态列挤压长文件名；文件名优先，大小和非关键标记次之。

### 4.2 Show all 与引用

```text
 Files · All files
   ▾ [-] Workspace
     ▾ [x] Recordings
       ▾ [x] a
 ›         [x] a.flv                  8.4 G
           [x] a.xml                   32 K
           [·] ↗ a.av1.mp4          Excluded
       ▾ [ ] b
           [ ] b.flv                  4.1 G
           [·] b.av1.mp4             Excluded
     ▾ [·] Archive
           [·] a.av1.mp4             Excluded
```

`v` 只改变显示范围，不改变 Filter 或勾选。跨目录引用和真实条目共享同一个实际文件的选择状态。可选时勾选一处，另一处立即同步；不匹配时两处都不可勾选。引用不会让任务、统计或删除清单重复。

分组、自动/人工关联、压制链及引用按既有产品规则处理。本节仅规定表现，不引入独立的虚拟目录管理、移动磁盘文件或新增自动选中行为。

### 4.3 窄窗口设计稿

```text
 Nabe / Workspace
 Filter: .flv, .xml · HEVC · +1 condition
 ───────────────────────────────────────────────
 Files
   ▾ [-] Workspace
     ▾ [x] Recordings
       ▾ [x] a
 ›         [x] a.flv                    8.4 G
           [x] a.xml                     32 K
       ▸ [ ] b
     ▸ [ ] Archive
 ───────────────────────────────────────────────
 36/128 matched · 4 selected · 12.54 GiB
 Space Select · f Filter · Tab Details
 e Export · c Cleanup · ? Help
```

Tab 或在文件上 Enter 打开完整 Detail。返回树时保持原光标。窄屏不能因省略快捷键而使用户无法发现主要功能；Help 列出其余键。

### 4.4 Detail

文件 Detail 的第一屏优先显示最常用信息。与当前文件相关的内容如下：

```text
 Details
 a.flv
 HEVC · 1920×1080 · 60 fps
 8.42 GiB · 02:14:36
 2026-12-12 21:34 · Danmaku: Yes

 Potential output
 a.av1.mp4
 E:/Archive/2026-12/
 HEVC → AV1
 8.42 GiB → 2.31 GiB

 Media
 FLV · 8950 kb/s
 Audio · AAC · 2 ch · 48000 Hz

 Path
 D:/Recordings/2026-12/a.flv
```

- `Danmaku: Yes/No` 即可，表示存在关联，不等同于已成功合成，也不表示已勾选；普通 Detail 不再展开完整 XML 列表。XML 自己的详情可查看关联视频。
- 潜在成片只展示文件名、必要路径和**实际属性差异**。同目录候选可省略重复目录路径；跨目录候选显示真实位置。
- Diff 优先显示编码和大小，再显示已知且确实变化的分辨率、帧率、时长、容器等已有属性。使用 `旧值 → 新值`，不加压缩百分比、变化条或 `Unchanged`。未知属性不猜测。
- 反向关联同样采用真实素材到成片的方向，标题使用 `Potential source`，不要把箭头反过来。
- 多候选逐项排列；有差异的每项可以多行，无已知差异则保留候选文件名与必要路径即可。
- 人工关联在候选名后标 `*` 或短文字。无法确认、探测失败等状态清楚展示，不把候选视为已验证成片。
- 组 Detail 展示组名、成员及必要状态，不制作一份额外的媒体对比报告。真实目录 Detail 展示路径和扫描错误。
- Detail 在宽窄窗口都可以独立滚动。不要为了保持列表高度而裁掉完整路径或错误且无查看方式。

### 4.5 Filter 摘要与编辑器

主界面显示启用条件，不显示一排 Any。默认全部支持扩展名（含 XML）时可显示 `All files` 或省略扩展名条件；只选择部分时显示短列表。日期可以显示 `30d`；大小注明 MiB；有无成片用 `Output: Yes` 等短标签。

编辑器采用两栏优先：左侧紧凑表单，右侧实时匹配预览。不是每项打开一个独立页面。宽度不够时改为表单与预览切换。此为对现有 4A 编辑器的视觉改进，不改变规则的含义和保存机制。

```text
 Nabe / Filter                                           36 / 128 matched (draft)
 ────────────────────────────────────────────────────────────────────────────────
 Rules                                              │ Matching files
   Extension        .flv, .xml                     │ Recordings/2026-12/a.flv
   Include          Any                            │ Recordings/2026-12/a.xml
   Exclude          *.av1.*                        │ Recordings/2026-12/b.flv
 › Codec            HEVC                           │ Recordings/2026-12/b.xml
   Size (MiB)       Any                            │ Recordings/2026-12/c.flv
   Modified         30d                            │ ...
   Width (px)       Any                            │
   Height (px)      Any                            │
   Duration (s)     Any                            │
   Potential output Any                            │
   Danmaku          Any                            │
                                                    │
 ────────────────────────────────────────────────────────────────────────────────
 Codec: choose one or more video codecs; XML is not limited by codec.
 Enter Edit · Del Clear field · Tab Preview · s Save · Esc Cancel · ? Help
```

操作设计：

- 上下键浏览字段，Enter 编辑当前字段。单值枚举 Any / Yes / No 可以左右切换。
- 扩展名和编码是多选控件。Enter 后在同一内容区显示可见选项列表或紧凑的多列勾选表，不要求用户靠左右键循环二十种扩展名。常用项在前，所有已支持扩展名仍可访问；原有自定义合法编码文本输入能力保留。
- `.xml` 初始默认启用，之后尊重保存的 Filter。Any 与多选列表的关系需明确写在控件内。现有空列表代表 Any 时，不能画出“全部未选、结果却匹配全部”而无任何说明。可以通过明确 `Any (all)` 状态和编辑时展开实际有效选项来实现，不必引入第二套筛选规则。
- 大小、宽高、时长继续支持现有 `min..max`；日期继续支持 `YYYY-MM-DD..YYYY-MM-DD` 或 `7d`，可空单边。单位和语法在当前字段的状态行提示，非法输入就地显示错误。
- Include/Exclude 支持原有不区分大小写的文件名 glob 及多值输入。显示简短示例 `EP*,*.xml`。不增加通用表达式编辑器。
- 预览根据草稿更新匹配数量和列表，但不修改正式工作区的勾选。只在保存成功后应用规则，保留仍匹配的选择，取消不再匹配的选择，新出现的匹配项默认不勾选。
- 编辑器 Esc 放弃草稿；文字输入状态下 Esc 先撤销当前字段编辑。保存失败留在编辑器并展示原因。
- 清空字段 / 重置全部 Filter 可沿用既有 Del / Ctrl+R；这不是文件选择的 All/None 操作。
- 预览无需输出所有结果到一屏；可滚动。如果窗口太矮，先保留当前字段、验证错误及保存返回键，匹配数仍始终可见。

多选展开示例（布局可根据宽度换列）：

```text
 Extension                                                2 selected
 ─────────────────────────────────────────────────────────────
 › [x] .flv      [ ] .mp4      [ ] .mkv      [x] .xml
   [ ] .mov      [ ] .avi      [ ] .webm     [ ] .ts
   [ ] .m4v      [ ] .mpeg     [ ] .mpg      [ ] .m2ts
   ...
 ─────────────────────────────────────────────────────────────
 Space Toggle · ↑↓←→ Move · Enter Apply field · Esc Cancel field
```

该页面只是字段编辑状态，不引入多套 Filter、模板管理或复杂的控件框架。

### 4.6 人工关联

以当前实际文件为起点。`a` 打开关联选择界面，选择目标视频。保留可搜索全部工作区目标、解除与恢复自动的现有能力。操作前后明确说明关联方向，不使用容易让用户误以为移动磁盘文件的 `Move file` 文案。

```text
 Nabe / Association
 Associate XML with video
 File: D:/Recordings/a.xml
 Current: D:/Recordings/a.flv · Automatic
 ────────────────────────────────────────────────────────────
 / b
 ›   Recordings/b.flv                      HEVC · 8.1 G
     Recordings/b.mp4                      AV1  · 2.3 G
     Archive/b.mkv                         H.264 · 4 G
 ────────────────────────────────────────────────────────────
 Enter Assign · / Search · u Detach · r Restore auto · Esc Back
```

视频操作时标题改为 `Choose source for this output`，明确当前文件作为成片、所选目标作为素材。搜索匹配真实路径，不能仅显示同名文件而无法区分目录。空间足够时可附简短编码/大小帮助识别，不强制增加新的探测操作。

当前关联（自动、人工、已解除、目标暂不可用）必须可辨认。赋值后返回工作区，尽量将光标定位到修改的文件在新虚拟组中的条目。真实文件位置不变。相同文件的其他引用与勾选仍同步。

解除关联和恢复自动是不同动作；以明确短文案区分。不要求为每次修改再弹一个无意义的确认框。

### 4.7 工作目录选择、设置与帮助

沿用现有目录选择与依赖管理功能，视觉统一即可。

```text
 Nabe / Add working directory
 Path: D:/Recordings/
 ────────────────────────────────────────────────────────────
 › Select this directory
   ../  Parent directory
   2026-11/
   2026-12/
   Archive/
 ────────────────────────────────────────────────────────────
 Enter Open / Select · p Type path · Esc Back
```

`Select this directory` 和进入下一级目录在列表上区分；手动路径输入占独立一行。加载、路径不可用或保存失败明确提示。移除真实工作目录仅取消注册，不删除文件，提示统一用 `Remove dir (unregister)` 或中文等效词，不使用永久删除警告样式。

Settings 仅保留已有低频设置，例如语言、目录管理与依赖工具入口；不把常用 Filter 或 Export 草稿重新塞进去。Help 采用简短分组（导航、文件、操作、标记），可滚动，列出当前页面实际有效的按键。

### 4.8 扫描、空状态和错误

| 状态 | 表达 |
| --- | --- |
| 未注册目录 | 内容区 `No working directories`，一行提示 `d Add directory`；Enter 可沿用当前快捷入口 |
| 正在扫描 | 根目录行 `Scanning…`，状态行简短显示扫描状态；允许浏览已发现内容 |
| 缓存或离线 | 根目录显示 `Offline` / `Scan failed`，未确认文件不可选择，详情显示原因 |
| 筛选无结果 | `No matching files` 或统计 `0/N matched`，提示 `f Edit filter · v Show all`，保留真实目录上下文 |
| 等待探测、无法判断 | 若默认隐藏这些条目，状态或筛选预览中提供相应数量；Show all 可见具体状态 |
| 探测失败 | 在文件行用短标记，详情显示完整原因；不假装媒体属性已知 |
| 保存失败 | 留在当前编辑状态，清楚说明失败，不静默丢弃草稿 |

提示应贴近当前动作，而不是堆积在一处通用日志面板。扫描状态、用户操作反馈同时存在时，优先保留操作错误和关键反馈。

## 5. Export（Phase 4B）

### 5.1 操作路径与页面职责

```text
 Workspace ── e ──> Export ── Review ──> Review ── Confirm ──> Processing
      ^                ^                    │                        │
      └──── Esc ───────┘ <──── Edit ─────────┘ <──── Return after end ─┘
```

4B 实现到真实定稿和最终审阅，明确提示尚未开放执行，不保存设置、不注册目录。4C 接入启动及其副作用。

从 Workspace 复制已勾选文件，不要求重新选择。Export 是可编辑预览，Review 是最终执行计划与授权边界。两者共享本次草稿和列表表达，不必实现为两套完全独立的复杂界面。

Review 允许取消或恢复单个文件；此类调整以及其他影响实际任务的修改都使旧计划失效，必须重新定稿、重新审阅。需要改编码、输出路径等设置时可返回 Export，不必回 Workspace。只有大量改变最初的选择范围时才回 Workspace。返回不修改主界面的原选择。

### 5.2 导出预览主页面

```text
 Nabe / Export                                              4 videos · 3 XML
 Encoding: AV1 · MKV · CQ 28 · P5 · Audio Copy                    [g] Edit
 Output: E:/Archive · Preserve · {name}.{codec}                   [o] Edit
 ────────────────────────────────────────────────────────────────────────────────
 Input                           Output                          Action
   [x] a.flv                     a.av1.mkv                       Create
 › [x] b.flv                     b.av1.mkv                       Skip
   [x] c.mkv                     c.av1 (1).mkv                   Keep both
   [ ] d.flv                     d.av1.mkv                       Excluded
 ────────────────────────────────────────────────────────────────────────────────
 b.flv · destination already exists
 XML: b.xml (selected) · Enter to inspect action and streams
 ────────────────────────────────────────────────────────────────────────────────
 2 ready · 1 conflict skipped · 1 excluded · 1 XML unused
 Space Toggle · Enter Details · v Conflicts only · b Batch conflicts · x XML
 g Encoding · o Output · e Review · Esc Workspace · ? Help
```

说明：

- 编码与输出配置平时各占一行；过长的输出目录或模板可以折行一次，剩余空间优先给任务列表。没有全局 Danmaku 开关。
- 列表以每个视频输入为主行。右侧预览标准或预计编号后的文件名、操作状态。完整输入和输出路径通过单项详情查看。较窄时一条记录使用两行：`[x] a.flv  Create`、`→ a.av1.mkv`。
- 当前项可在列表下方或详情面板内提供短错误摘要，二者择一，不同时占用空间。
- 用户取消的文件标记 Excluded / Not selected，仍留在草稿中，区别于冲突 Skip。预览时可能出现 Error 或 Needs choice；实际执行任务数以最终定稿为准。
- `Space` 只操作当前单项，不提供 All、None、Keep XML 等批量选择按钮。批量冲突处理是单独功能，不改变初始选择范围。
- `v` 切换仅显示冲突项；它是视图筛选，不改变草稿或操作决定。存在未解决弹幕、探测或其他问题时，在普通列表标出并提供可查看的原因。
- 未绑定到任何待执行视频的 XML 不创建独立任务。在预览中通过简短 `Unused XML` 摘要及可查看的列表说明，不能悄悄伪装为已合成。
- 更改任务设置或选择后自动更新预览，`r` 手动刷新。更新时显示 `Updating preview…`，Esc 取消检查并保留本次编辑。预览取消或失败后，按 `r` 重试，按 Esc 放弃草稿，期间不展示旧结果，也不能定稿。取消定稿则直接返回原预览。
- 刷新按输入路径保持光标。当前冲突消失时移至下一项，没有下一项则移至末项。普通列表、冲突列表和 XML 列表各保留滚动位置。切换到空冲突列表再返回仍停在原文件。单项调整或窗口换行后，尽量保持当前操作、XML 候选或流的焦点。

### 5.3 编码、输出设置

保持简单的行内表单：

```text
 Nabe / Export / Encoding
 ─────────────────────────────────────────────────────────────
 › Codec       ‹ AV1 ›
   Container   ‹ MKV ›
   CQ            28
   Preset      ‹ P5 ›
   Audio       ‹ Copy ›

   AV1 · MKV · CQ 28 · P5 · Audio Copy
 ─────────────────────────────────────────────────────────────
 ↑↓ Move · ←→ Change · Enter Edit · s Apply · Esc Cancel
```

编码字段范围沿用现有配置。CQ 的 `0` 应呈现为 `Default`，AV1 和 H.264/HEVC 范围以现有业务验证为准。Preset 支持 Default、P1–P7。切换编码使当前参数非法时明确提示，不静默改成另一个值。弹幕字体和样式配置保留，但不塞入常用编码表单；直接通过 TOML 编辑，不增加全局启用开关。

```text
 Nabe / Export / Output
 ─────────────────────────────────────────────────────────────
 › Location       ‹ Directory ›
   Directory      E:/Archive/
   Structure      ‹ Preserve ›
   Name           {name}.{codec}
   Register dir   [x] Add to workspace

   Example: a.flv → E:/Archive/2026-12/a.av1.mkv
 ─────────────────────────────────────────────────────────────
 ↑↓ Move · ←→ Change · Enter Edit · s Apply · Esc Cancel
```

- Location 支持 Beside input / Directory；选 Beside input 时隐藏或禁用不适用的目录和结构控件。
- Directory 可复用目录选择和路径输入，不另做路径浏览框架。
- Name 预览使用实际模板变量和当前容器。末尾扩展名由产品规则追加，避免文案暗示会自动修改模板内的后缀。
- 外部目录默认勾选注册到工作区；已注册时不重复提示。注册失败仍可按产品规则只导出，明确告知结果。
- 设置编辑只修改本次草稿。这里的 Apply 不保存全局配置；Esc 不应用该编辑页的未提交调整。

### 5.4 单项详情、弹幕和冲突

```text
 Nabe / Export / Item
 Input   D:/Recordings/b.flv
 Output  E:/Archive/2026-12/b.av1.mkv
 ─────────────────────────────────────────────────────────────
 › Action        ‹ Skip ›
   Conflict      Existing regular file
   Existing      AV1 · 2.31 GiB

 XML             (selectable candidates from the initial selection)
   (●) b.xml     Auto / selected
   ( ) other.xml Not selected
   ( ) Video only

 Streams
   #0 Video      HEVC → AV1
   #1 Audio      AAC · Copy
   #2 Subtitle   ASS · Copy
   #3 Attachment TTF · Copy
 ─────────────────────────────────────────────────────────────
 ↑↓ Move · Enter Edit · Space Toggle where applicable · Esc Back
```

这是一个单项详情的组合示意。只展示当前实际存在的候选、流和合法操作。多个候选的情况使用明确选择；不会因为 XML 存在就推断它应该用于哪个视频。未在 Workspace 原选择内的 XML 不得在此新增。Tab 跳到下一个可编辑项。Review 的单项详情只读，修改决定按 Esc 回到 Export。

- 一个唯一、有效且无歧义的已选关联 XML 可自动采用。取消该 XML 后显示 Video only；如果用户在草稿中取消一个 XML，它对本次草稿的全部相关任务均不再可用。若只需某一视频不合成，使用该视频的单项弹幕决定，不改变其他任务。
- 多个候选或归属歧义时，明确展示候选真实路径、相关视频及所需决定。可指定一个有效 XML 或选择本项不合成。未解决的任务明确列为跳过，不影响其他可执行任务。
- 流列表以 `#index Type · codec · action` 的紧凑格式表达。默认保留，不主动展开技术元数据。仅允许业务规则支持的附加流舍弃，主视频和音频策略不伪装成随意可删的复选框。
- 输出冲突的合法选项包括 Skip、Overwrite、Keep both；无冲突时默认 Create。不允许覆盖的项目不能选择覆盖，应说明原因。Overwrite 使用醒目的短状态。
- 批量冲突处理可以是一行选项或简短弹出页，仅作用于适用的冲突项，显示影响数量。不覆盖不合法项；调整后重新预览。

### 5.5 最终审阅

```text
 Nabe / Review                                       Final plan · 100 videos
 AV1 · MKV · CQ 28 · P5 · Audio Copy
 E:/Archive/ · Preserve
 ────────────────────────────────────────────────────────────────────────────────
 Ready 95  (92 new · 2 keep both · 1 overwrite)        Skipped 5
 1 existing file will be overwritten.

 Input                 Actual output                    Decision / note
   [x] a.flv           a.av1.mkv                        Create · XML
 › [x] b.flv           b.av1 (1).mkv                    Keep both
   [x] c.flv           c.av1.mkv                        Overwrite
   [x] d.mkv           —                                Skip · XML ambiguity
   [x] e.flv           —                                Skip · Probe failed
   ...
 ────────────────────────────────────────────────────────────────────────────────
 Config changed: HEVC → AV1 · MP4 → MKV
 [ ] Save settings as default
 [x] Add output directory to workspace
 ────────────────────────────────────────────────────────────────────────────────
 Space Toggle item · Tab Options · Esc Edit
 F5 Start 95 tasks · ? Help
```

- 顶部摘要与实际执行计划一致。跳过、手动排除、失败定稿等状态可区分，避免总数不能核对。
- 审阅可查看每项实际输入输出完整路径、实际 XML、每条流的处理决定和跳过原因；不必强迫用户逐条确认正常项。
- `Space` 可取消或恢复单个原选文件。`x` 打开与 Export 共用的 XML 列表，含未使用项，Enter 查看路径和关联，Space 取消或恢复；不加入 All/None/Keep XML 批量按钮。被取消项保留并标灰。
- 修改后立即撤销旧计划，允许连续调整，按 `e` 统一重新定稿后再审阅。不因一次按键既修改又执行。
- 全局设置变更时显示简短 diff 和 `Save settings as default`（默认不勾选）；无变更时不显示该行。勾选后在明确确认启动时保存，不依赖编码结果。
- 外部输出目录注册选项仅适用时出现，沿用草稿中的注册偏好。切换注册或保存默认设置都不改变媒体计划，不重新探测。注册偏好也计入设置差异，全部恢复默认时撤销保存勾选。
- 有少数跳过项时允许执行其他任务，但必须显示数量和原因；零可执行任务时禁用 Start。
- 用户必须明确知道 Start 的含义。列表焦点中 Enter 只打开详情；4C 接通独立的 F5 Start 键完成最终确认，防止浏览列表时意外启动。

## 6. Processing（Phase 4C）

执行期间页面独占，不允许返回 Workspace 或进行其他操作。不提供暂停、后台压制、并行、队列重排或运行时参数编辑。

### 6.1 任务页面设计稿

```text
 Nabe / Processing                                   AV1 · MKV · CQ 28 · P5
 Batch    32 / 95 finished  ━━━━━━━━━━━───────────────────  33.7%
 Elapsed  01:24:36
 ────────────────────────────────────────────────────────────────────────────────
 Current  33/95 · Encoding
 1212.flv → 1212.av1.mkv
          ━━━━━━━━━━━━━━━━━━━────────────────────────────  64.0%
 01:25:12 / 02:13:08 · 2.4× · 144 fps · ETA 00:08:42
 ────────────────────────────────────────────────────────────────────────────────
 [1 Waiting 63]       2 Completed 31       3 Failed 1
   Input                                              Status
 › 1212.flv                                           Encoding · 64%
   1213.flv                                           Waiting
   1214.mkv                                           Waiting
   1215.flv                                           Waiting
   ...
 ────────────────────────────────────────────────────────────────────────────────
 1–3 Tabs · ↑↓ Move · Enter Details · l Log · c Cancel · ? Help
```

- 顶部批次进度按已结束任务数量计算，不把失败任务伪装为成功，也不把单个视频的百分比混入批次完成数量。
- 当前任务固定在顶部，即使浏览 Completed / Failed 仍可见。状态可为准备、弹幕转换、编码、验证、发布等实际阶段。只有 Encoding 且有可信分母时才显示视频百分比。
- 速度、FPS、已处理时长、ETA 只展示实际可得的可靠数据。无可靠数据时用 `—` 或省略，不显示伪造的 0% 或倒计时。不要求批次 ETA。
- 进度条单行、细、无外框。文字百分比必须保留，以便颜色不可见时理解。
- Queue 默认 Waiting，包含当前执行任务及后续未开始任务。当前只有一个执行任务，不另设 Encoding 标签页。
- 切换标签页只改变浏览分类，不改变任务。任务移出当前列表时尽量保留正在浏览的实际任务；若该项消失，将光标移动到相邻项，不强制跳回 Waiting。
- 队列滚动区域随窗口增长。窄窗口可缩短进度条、拆分当前文件路径为两行，但保留三个分类、当前阶段与取消入口。

### 6.2 Completed / Failed

```text
 1 Waiting 63       [2 Completed 31]       3 Failed 1
   Input                                 Output size
 › 1208.flv                              2.31 GiB
   1210.flv                              1.21 GiB
   1211.mkv                              3.42 GiB
```

Completed 的大小必须是实际已发布成片大小，Enter 可查看真实路径和压制前后 Diff，使用与 Workspace 相同的视觉表达，不新增压缩百分比或质量评分。

```text
 1 Waiting 63        2 Completed 31       [3 Failed 1]
   Input                                 Reason
 › 1209.flv                              FFmpeg failed
```

Failed 行内显示短错误原因，详情展示完整错误及日志路径；日志按需打开，可滚动，不占主页面空间。不要把 FFmpeg 原始输出持续刷入任务队列。

### 6.3 取消与最终状态

按 `c Cancel` 进入明确确认，简短说明停止当前和后续任务、保留已发布文件。确认后显示 `Cancelling…`，等待执行器结束和临时资源处理，不允许重复启动或直接退出进程。`q` / Ctrl+C / Esc 不得绕过执行器的安全取消流程。

执行结束复用任务页面，不另建重复结果页：

```text
 Nabe / Processing                                   Batch cancelled
 Ended 33/95 · Completed 31 · Failed 1 · Cancelled 1 · Not started 62
 Elapsed 01:25:04
 ────────────────────────────────────────────────────────────────────────────────
 [1 Waiting 63]       2 Completed 31       3 Failed 1
   1212.flv                                          Cancelled
   1213.flv                                          Not started
   1214.mkv                                          Not started
   ...
 ────────────────────────────────────────────────────────────────────────────────
 1–3 Tabs · Enter Details · l Log · e Return to workspace
```

取消后 Waiting 可继续显示未成功执行的 Cancelled / Not started，标题或摘要明确说明其含义，不算 Failed。批次已结束时，不再展示运行中的进度和取消键。返回 Workspace 刷新受影响目录，并尽量保留仍有效的 Filter、光标和选择。

## 7. Cleanup（Phase 4D）

Cleanup 不是另一套文件管理器。直接从 Workspace 的原选择构建可编辑的删除清单。无原片/成片/XML 分类开关，无自动关联扩展，无额外的 All/None/Keep XML 按钮。

### 7.1 删除审阅

```text
 Nabe / Cleanup
 Permanently delete 3 files · 2 videos · 1 XML · 12.54 GiB
 ────────────────────────────────────────────────────────────────────────────────
 D:/Recordings/2026-12/
   [x] a.flv                                      8.42 GiB       Delete
 › [ ] a.xml                                       32 KiB       Keep
   [x] b.flv                                      4.12 GiB       Delete
   (●) b.xml                                       24 KiB       Delete
 ────────────────────────────────────────────────────────────────────────────────
 Files will not be moved to the recycle bin.
 Space Toggle item · Enter Inspect · Esc Workspace
 Delete Review permanent deletion
```

- 按真实磁盘目录组织清单而非虚拟组，目录标题使用可查看的实际路径。同一实际路径只列一次，避免跨目录引用造成重复删除。
- 允许取消或恢复单个原选文件，Keep 项保留在列表中。统计即时更新，仅计入 Delete 项。
- 不提供审阅页批量选择、目录递归操作或加入新文件。大量调整返回 Workspace，原选择不因本次微调改变。
- 没有 Delete 项时禁用确认。发生变化或未确认的文件按业务规则显示不可操作原因。
- 删除候选不以成片存在、压制历史或媒体 diff 作为安全证明；不以绿色表示某个原片“可以安全删除”。

### 7.2 永久删除确认

```text
 Nabe / Confirm deletion
 ─────────────────────────────────────────────────────────────
 Permanently delete 3 files (2 videos · 1 XML) · 12.54 GiB
 This cannot be undone. Files will not go to the recycle bin.

 Type DELETE to confirm: [              ]
 ─────────────────────────────────────────────────────────────
 Enter Delete permanently · Esc Back to review
```

确认时冻结本次清单，必要时可返回查看完整清单。只有匹配明确确认文字时才允许删除，不能以默认 Enter 直接确认。取消或修改清单后重新确认。确认页不再允许浏览时误触删除；执行前复核实际文件按产品约束进行。删除过程不允许返回 Workspace 执行其他操作。

### 7.3 删除结果

```text
 Nabe / Cleanup / Result
 Deleted 2 · Skipped 1 · Failed 0
 Removed 12.54 GiB of selected file sizes
 ────────────────────────────────────────────────────────────────────────────────
 ✓ D:/Recordings/2026-12/a.flv
 ✓ D:/Recordings/2026-12/b.flv
 ! D:/Recordings/2026-12/b.xml        Skipped · File changed
 ────────────────────────────────────────────────────────────────────────────────
 ↑↓ Move · Enter Details · e Return to workspace
```

大小摘要只表示成功删除的文件大小之和，不声称一定释放了同等磁盘空间（例如硬链接或文件系统压缩）。错误或变化项明确报告原因。没有自动删除空目录或关联文件。返回后按现有约束刷新目录，保留有效工作区状态。

## 8. 低频工具界面

依赖安装、搜索路径、设置、帮助等继续复用既有业务流程。本规范只要求外观、状态和导航一致，不需要在 4A 重做依赖安装向导。

```text
 Nabe / Dependency setup
 ─────────────────────────────────────────────────────────────
 FFmpeg             Ready
 ffprobe            Ready
 DanmakuFactory     Missing

 › Download missing tools
   Add search path & retry
   Manual installation
   Done
 ─────────────────────────────────────────────────────────────
 ↑↓ Move · Enter Select · v Details · r Rescan · Esc Back
```

安装确认、校验、进度和错误应继续真实表达现有流程。工具版本、完整路径、诊断输出可按需查看。下载时不虚构进度，不修改已有下载备用路径、完整性校验或安全行为。

## 9. 视觉验收

| 场景 | 验收重点 |
| --- | --- |
| Workspace，100×28 和 120×35 | 列表/详情约 60:40；标题与 Filter 分开；底部简洁；没有重复框线 |
| Workspace，80×24 和 60×20 | 单栏切换正常；复选框、路径、状态及主要操作可读 |
| 中文与英文 | 中文不挤坏布局；数字列对齐；快捷键和状态不被截成半个词 |
| 长路径、深目录、长中文文件名 | 文件名尽可能完整，保留扩展名，Detail 能查完整路径 |
| 多条启用的 Filter | 摘要有层级，第二行或 +N 提示，不静默隐藏规则 |
| Filter 编辑 | 选项易浏览，XML 默认状态明确，Any 表达正确；实时匹配数可见 |
| 虚拟组、跨目录引用、人工关联 | 标记清楚，不用重复统计；关联方向与真实路径易识别 |
| 扫描中、离线、未探测、探测失败 | 状态准确，错误可查看，不能暗示未确认文件可操作 |
| 操作焦点、文本编辑、Esc | 光标与勾选不混淆，输入文字不误触快捷键，返回不丢状态 |
| Export 与 Review | 预计编号与实际路径可辨，覆盖和跳过原因清楚，取消与恢复能使旧计划失效，Tab 可滚动核对配置差异 |
| 终端缩放 | 不溢出、不出现意外额外滚动；活动项和关键操作保持可访问 |

验收建议：用合成工作区建立包含长中文名、同名视频和 XML、编号成片、跨目录引用、人工关联、未知媒体属性和离线缓存的示例。保存或提供上述尺寸的实际终端截图/文本渲染供人工评审；不要用静态设计稿冒充运行截图。自动测试能验证宽度、高度、关键文案和状态变化，但不能代替实际视觉体验。

Windows Terminal 与 WSL2 的实际字体、字符宽度、配色及键盘体验仍需用户实机验收。无法访问真实终端时，应报告未验证项，而不是声称已经通过。
