# 过滤引擎与缓存指南

本文档说明 `codex-interpose` 响应过滤引擎的拦截边界、配置语法、内置策略、自定义扩展、旁路缓存与回归验证方法。

## 拦截边界与设计原则

代理位于 Codex Core（或 MockCore）与 Code Mode Host 之间，按协议中的 `session_id` 隔离状态，在会话结束时释放关联表：

- **调用关联**：`SubscribeToToolCalls` 提供实际工具名（含可选 `namespace`），`CompleteToolCall` 通过同一会话内的 `invocation_id` 回查对应工具。一次执行可触发多个工具，`Wait` 与 `Terminate` 通过 `cell_id` 继承原执行的源码与工具集合。由于 `CellClosed` 可能早于最终返回到达，代理会等到非 yielded 结果才清理该次执行记录。
- **双阶段职责**：
  - `raw`：进入 V8 JS 运行时之前的工具原始返回。过滤引擎在此阶段仅支持透传（`pass`）或显式缓存（`cache`），不修改 JSON 结构或进程状态，确保脚本逻辑不受影响。
  - `outcome`：`Execute` / `Wait` / `Terminate` 返回给模型的文本块列表。白名单、失败诊断和显式指令按整次结果匹配。自动模式逐块识别内容并在块内按段处理；图片、音频、未知内容项与额外 Protobuf 字段保持原样，`error_text` 不参与改写。
- **能力边界**：仅处理 Host 实际送达的字节，Host 上游已经截断或丢弃的内容无法从 `outcome` 缓存恢复；不会重试命令、取消轮询、合并真实调用、跳过图像或改写 JS 代码。
- **整次放行语义**：同一个 cell 内的 JS 可以自由重组多项工具结果，无法可靠地把每个输出块归属到单一来源，因此白名单只要命中任一关联工具，即放行整次结果。注意重建 Host 后，同一聊天可能获得新的 `session_id`。

## 构建与规则校验

[default.json](internal/filter/default.json) 和 [default.d](internal/filter/default.d/) 在构建时嵌入程序。进程初始化时统一校验并编译 RE2，所有请求共享只读路由表。修改后需要重新构建并重启。运行时不读取外部规则目录。

```powershell
go run ./cmd/codex-interpose interpose-rules --check internal/filter/default.json
go test ./...
```

`--check` 只校验指定文件及同名 .d 目录。正式代理通过 `CODEX_INTERPOSE_RULES` 选择 `builtin`（默认）或 `off`（仅观测）。`interpose-host` 和 `interpose-replay` 可传 `--rules builtin|off` 和 `--cache-dir`，回放默认使用内置策略。旧文件路径会在独立命令中报错，shim 记录警告并透传。`CODEX_INTERPOSE_DISABLE=1` 可停用整个代理。

## 规则结构、白名单与路由

规则文件为严格 JSON（不允许未知字段），顶层结构如下：

| 字段 | 类型 | 说明与约束 |
| --- | --- | --- |
| `version` | `int` | 必填，当前固定为 `1` |
| `limit_bytes` | `int` | 可选，默认 `24000`，须 `>= 512`（仅在路由启用 `limit` 策略时生效） |
| `shared_chars` | `int` | 可选，默认 `14`，取值范围 `[10, 1024]`（`shared` 策略的公共子串最小长度） |
| `allowlist` | `condition[]` | 白名单条件数组，优先于 `routes` 求值，命中任一项即直接透传 |
| `routes` | `route[]` | 路由规则数组，自上而下选择第一条满足条件和 `require_change` 的规则；名称不可重复 |

未命中任何路由、缺少 `session_id` 或未知 RPC 均默认透传。内置白名单默认放行 `apply_patch`、`view_image`，以及源码中包含独占一行 `// interpose:pass` 或 `# interpose:pass`（适用于 PowerShell / `functions.exec_command`）注释的执行（可在需要核对原始输出或读取缓存时临时使用）。

### 匹配条件（`condition`）

同一条件对象内的非空字段需**全部满足**；数组字段中任一模式匹配即成立，空数组表示不限制。

| 字段 | 匹配方式 |
| --- | --- |
| `stage` | `"raw"` 或 `"outcome"` |
| `tools`、`rpc`、`sessions`、`state` | 区分大小写的 Go `path.Match` 通配模式数组；工具有 namespace 时格式为 `namespace.name` |
| `source`、`text` | Go RE2 正则表达式，分别匹配执行的 JS 源码和任一原始文本块 |
| `min_bytes`、`max_bytes` | UTF-8 文本总字节数范围（含边界），`0` 表示不限制 |
| `failed` | 布尔值，匹配工具失败、非零退出、MCP 错误、脚本异常、终止或 `missing_cell` 等累积失败信号 |

### 路由动作与缓存约束

每条路由的 `action` 支持四种动作：

- `auto` 在 outcome 上按块和子段组合内置策略，自行计算是否需要恢复提示，不接受 `filters`、`require_change` 或缓存标志。
- `pass`：直接放行，不允许配置 `filters` 或缓存标志。
- `cache`：将原文写入旁路缓存后原样放行，不允许配置 `filters` 或缓存标志。
- `filter`：仅可用于 `outcome` 阶段，按 `filters` 数组顺序执行策略。支持两种互斥的缓存模式：
  - `"cache": true`：无论是否改写，返回前均提交缓存。
  - `"cache_on_change": true`：仅在实际改写时提交缓存。

可选字段 `require_change` 是 `filters` 中的策略名数组。非空时，至少一项指定策略须实际改写，并且最终输出与输入不同，才采用这条路由。若启用 `cache_on_change`，指定策略合计节省的字符数还须超过缓存提示长度，避免把 `envelope`、`shared` 在后续路由也能取得的收益算给专用策略。条件不满足时丢弃这次尝试的改动、缓存计划与步骤记录，从原文继续匹配后续路由。不能与 `cache: true` 同用。处理出错时仍透传原文，错误不会被后续路由掩盖。

自定义 `filter` 链仍按整次结果判定 `require_change`。默认 `auto` 在同一结果中可独立处理搜索命中、文件列表、差异和测试等内容。

配置校验强制要求：

- 使用 `catalog`、`repeat`、`inline_data` 或下表标明须缓存的策略的路由，必须启用 `cache` 或 `cache_on_change` 之一。
- 使用 `limit` 策略的路由，必须设置 `"cache": true`，且 `limit` 必须位于 `filters` 末尾。
- 返回改写结果前会先落盘所需文件；若写盘失败、策略发生 panic 或输出异常，自动回退为原始文本并在 trace 的 `hook.error` 中记录原因。

### 显式选择输出格式

指令须独占 Execute 执行源码的一行，支持 `// interpose:<模式>` 和 `# interpose:<模式>`，作用于整个 cell 的所有返回文本块。匹配时直接检查源码，不解析 JS 字符串。单行字符串内的转义换行 `\n` 不会形成指令行，多行模板字符串中独占一行的指令也会生效。显式过滤路由先执行 `envelope`，白名单、raw、失败诊断仍优先。若有多个注释，采用规则文件中排在最前的路由。

| 源码注释 | 后续策略 | 缓存 |
| --- | --- | --- |
| `// interpose:minify` | `minify_json` | 关 |
| `// interpose:json` | `base64_elide` → `minify_json` → `toon` | 改写时 |
| `// interpose:lockfile` | `lockfile` | 改写时 |
| `// interpose:web` | `web_md` → `md_slim` | 改写时 |
| `// interpose:unnumber` | `strip_line_numbers` | 改写时 |
| `// interpose:rle` | `rle` | 改写时 |
| `// interpose:cap` | `ansi` → `progress` → `dedup` → `inline_data` → `base64_elide` → `cap` → `shared` | 改写时 |
| `// interpose:truncate` | `truncate` | 改写时 |
| `// interpose:shape` | `shape` | 改写时 |
| `// interpose:files` | `file_group` | 关 |
| `// interpose:tests` | `ansi` → `test_summary` → `shared` | 改写时 |
| `// interpose:build` | `ansi` → `progress` → `build_noise` → `shared` | 改写时 |
| `// interpose:logs` | `ansi` → `log_group` → `dedup` → `shared` | 改写时 |
| `// interpose:lint` | `ansi` → `lint_group` | 关 |
| `// interpose:diff` | `diff_context` | 改写时 |

显式选择 `json` 时，嵌入数据可能被省略，表格与原文缓存提示也会改变格式。需要可解析的 JSON 时使用 `minify`，需要字节级原文时使用 `pass`。

### 默认内置路由

| 路由名 | 匹配场景 | 处理行为 | 缓存 |
| --- | --- | --- | --- |
| `raw` | `stage == "raw"` | 透传，保留 JS 所需的完整工具返回 | 关 |
| `diagnostics` | `failed == true` | 保留失败上下文，仅执行 `ansi` 与 `mojibake` | 关 |
| `auto` | 其余 outcome | 每个文本块解包后识别格式，按子段执行策略 | 仅有损策略的净收益足够时 |

自动模式的入口在 [auto.go](internal/filter/auto.go)，格式识别在 [content.go](internal/filter/strategy/content.go)。`hook.route` 是便于检索的代表性标签，如 `search`、`file-list`、`test-runs`、`shell` 或 `context`。同一结果的全部命中见 `hook.steps`，按首次命中顺序列出，每个策略合计各段的字节变化。自动模式下 `hits` 统计实际改写的次数，`note` 只描述首次改写。`step.before/after` 按策略合计收益依次推算，不能还原各段的执行时间线。最后追加的缓存提示计入 `hook.after`。

- 每块独立解包。复合调用缺少 Shell 工具名时，要求六位小写十六进制 `chunk_id`、数字类型的耗时和原始 token 数，以及原有的字段白名单、退出码或运行中会话检查。
- 完整 JSON 块达到 128 B 时尝试紧凑化和表格化。混合输出按行边界解码完整对象或数组，保留前后文字。自动 TOON 保留标量值、类型与首行字段顺序，后续行按首行对齐。需要机器可解析的 JSON 请指定 `minify`。
- 逐行识别连续路径、搜索命中、PowerShell 格式化属性和目录表、编译诊断、测试成功行、构建进度、重复日志和连续行号重复段（`rle`）。按 hunk 计数保护 diff 增删行，识别完整或截断的 HTML 文档/片段、带前置元信息或 frontmatter 的 Markdown 与 Markdown 围栏。工具目录保留来源校验，锁文件按内容格式自动识别。超过 8 MiB 的块不进入分段扫描。
- 普通文本片段执行重绘、去重、乱码修复、内联数据、哈希和公共片段处理。专用格式和代码围栏隔离，避免跨段折叠。多个有损策略共用恢复提示。引擎在有损改写生效后再算一次禁用有损策略的结果，只有带提示的 UTF-8 字节数和 Unicode 码点数都严格小于原文及无缓存结果才写盘。否则保留无缓存结果。乱码修复警告可能使短输出增长。
- 默认仍不自动调用 `cap`、`truncate`、`shape` 和行号剥离。需要按字节保留原文时使用 `// interpose:pass`。

## 内置策略参考

新增策略参考 RTK `b5247339` 的 `engine/src/methods` 和 `src/cmds`，按本项目的文本块接口用 Go 实现。沿用现有的 `ansi`、原文缓存和字数保护。没有引入命令重写、二次执行、模型路由或历史消息改写。需要依赖真实命令参数、专用机器输出或额外文件的 CLI 包装器不在代理中执行。

普通终端文本按先识别专用格式、最后处理公共片段的次序编排。搜索命中、文件名、版本清单、表格、网页和代码预览不追加 `shared`，以便复用原始内容。

| 策略 ID | 核心作用 | 关键边界与保守保护 |
| --- | --- | --- |
| `envelope` | 解包可完整识别的成功 Shell、MCP 文本和 `Promise.allSettled` fulfilled 批次 | 运行中保留 `session_id`，空输出保留状态；遇到未知字段、混合媒体或 `rejected` 项时阻止解包 |
| `ansi` | 清理真实 ESC（`\x1b`）引入的 SGR 样式序列 | 保留非样式 CSI 序列与字面转义文本 |
| `mojibake` | 保守反解少数明显的 UTF-8 误读并附带提示；将 `�` 与 `锟斤拷` 标注为字符丢失 | 不推测混合片段原字，保护转义对照样本 |
| `catalog` | 自动模式从 256 B 起识别直接的 `text(ALL_TOOLS)`、`JSON.stringify(ALL_TOOLS, ...)` 或 `ALL_TOOLS.map(t => JSON.stringify(t))` JSONL 导出（允许一行短标题）并压缩为名称列表 | 仅接受由 `name`、`description` 组成且名称唯一的非空目录；需要详细描述时可按名查询或使用白名单 |
| `repeat` | 对 `>= 1,024 B` 的行内重复段逐字节验证周期（周期上限 `256 B`），折叠为重复单元、次数、原长度与行尾 | 自动模式按普通文本段识别，须缓存 |
| `inline_data` | 校验内嵌 base64 data URI 编码，折叠为类型、大小与缓存切片提示 | 仅做编码合法性校验，不验证媒体是否可解码 |
| `hash` | 在单个文本块内保留长十六进制串的首次完整值，后续相同值缩略为前 10 位 + 后 4 位 | 仅处理 32 / 40 / 64 / 96 / 128 位十六进制串，跳过纯数字、孤立值及缩写冲突 |
| `shared` | 在同一文本块内逐行对照未改写的前一行与后一行，折叠长度 `>= shared_chars`（默认 14）的共同子串 | 允许多个不对齐共同子串；跳过行长超 `8,192 B` 的窗口；窗口含长十六进制串或 `hash` 缩写时跳过，其他窗口继续处理 |
| `progress` | 折叠 Shell 同行回车重绘，保留最后一个非空帧 | 保留 CRLF，须缓存，提示抵消收益时回退 |
| `dedup` | 连续至少两行完全相同时保留一行并标出总次数 `[xN]` | 跳过空白行、缩进不同的行和无收益的短串 |
| `grep_group` | 按连续文件名分组 `path:行号:内容`，支持 Windows 盘符 | 保持出现顺序、空匹配、列号与缩进，自动模式还可按目录分组，保留同路径的 rg 上下文行及分隔符 |
| `ps_list` / `ps_table` | 收紧 PowerShell 属性冒号前及目录表元数据的对齐空格 | 仅自动模式，保留属性值与文件名内部空格 |
| `minify_json` | 对完整对象或数组仅清除 JSON 语法空白 | 保留键顺序、重复键、数字原文和字符串转义 |
| `toon` | 等列的扁平对象数组转为 TOON 表格，按首行列顺序输出 | 至少两行，键为简单标识符，无重复键，须短于紧凑 JSON，自动模式无缓存 |
| `base64_elide` | 折叠至少 256 字符的标准或 URL 安全 Base64，支持 60–128 列、列宽为 4 的倍数的折行。无填充短尾行只在紧邻 PEM 结束标记时合并，标明解码字节数 | 严格解码，排除纯数字、十六进制与缺少大小写或数字的串，自动模式也处理 JSON，仅匹配完整字符串值或其 data URI 载荷，须缓存 |
| `lockfile` | 将 npm v1–3、Cargo、uv、Poetry、pnpm 的 `packages` 段、Yarn v1 和 `go.sum` 锁文件整理为排序去重的 `name@version` 清单 | 省略依赖边、源和校验值，Cargo、uv、Poetry 须通过完整 TOML 解析，尾部有非法文本或未提取到版本时跳过，须缓存 |
| `web_md` | 将网页 HTML 转为简化 Markdown，保留正文、链接、图片地址和预格式代码 | 遇到未闭合的 `<script>` 或 `<style>` 时放弃转换，否则跳过脚本、样式和页面头部，不执行 JS，不请求资源，须缓存 |
| `md_slim` | 清理网页 Markdown 的常见 CI 徽章、HTML 注释以及超过两行的连续空白 | 自动模式要求该步输入至少 512 B，显式 `web` 不限；移除已不用的徽章定义，保留普通图片、链接、围栏与缩进代码，须缓存 |
| `strip_line_numbers` | 移除连续文件行号并保留首尾行号 | 至少五行，分隔符统一为制表符、箭头或竖线，保留原缩进，须缓存 |
| `rle` | 对带连续行号的相同内容标注重复总数和行号区间 | 保留缩进差异，普通文本回退到 `dedup`，须缓存 |
| `cap` | 按文本块保留长终端输出的前 50 行、后 200 行 | 超过 300 行才裁中间，每行最多保留 2000 字符并标明省略量，跳过源码与 JSON，须缓存 |
| `truncate` | 文件预览保留前 150 行，随后优先保留导入和声明，逐段标注省略量 | 超过 300 行时最多保留 299 行正文，每行最多 500 字符，允许源码，跳过 JSON、围栏和 diff，须缓存 |
| `shape` | 按内容选择 JSON 样例、缩进提纲、前 20 后 8 行或前 400 后 200 字符预览 | 仅显式选择，单块 1 KiB–8 MiB，连续编号注明省略区间，须缓存 |
| `file_group` | 连续同目录路径仅显示一次目录前缀，逐行列出文件名 | 支持 Windows 和 Unix，保留顺序和重复项，遇到行号匹配则跳过 |
| `test_summary` | 折叠连续三条以上的测试成功行，区分用例和 Go 包 | 保留跳过、失败、未知行和运行器汇总，须缓存 |
| `build_noise` | 压缩连续的编译、检查、依赖下载、目录切换等进度行 | 仅处理识别出的格式，保留首尾和诊断，须缓存 |
| `log_group` | 聚合仅时间戳不同的连续同级日志，保留首尾时间和中间条数 | 保留不同的 ID、数值、路径与堆栈顺序，须缓存 |
| `lint_group` | 连续相同的 lint / 编译诊断共用消息并列出每个文件位置 | 保留严重级别、规则号、行列及其他文本，仅处理成功路由，无缓存 |
| `diff_context` | 预览统一 diff，连续超过六行的未改动上下文只保留两端各两行 | 校验区块行数，保留文件头、区块头和全部增删行，预览不能直接应用，须缓存 |
| `limit` | 汇总全部文本块，按 UTF-8 边界保留开头约 2/3 与末尾约 1/3，并预留省略提示与缓存路径预算 | 字节数不等价于模型 token 数；默认路由未启用，须显式配置 |

**结构化与代码保护**：`progress`、`dedup`、`ansi`、`inline_data`、`repeat`、`hash`、`shared`、`mojibake` 共同跳过可识别的源码文件、代码围栏、diff、完整 JSON 对象或数组、带标题的 JSON 以及 JSONL。启发式识别无法覆盖所有边界情况，如需核对精确原始文本，请在源码中加入独占一行的 `// interpose:pass`（或 PowerShell 中的 `# interpose:pass`）。

### 按需启用总字节预算（`limit`）

默认路由不含 `limit`，仅调低顶层 `limit_bytes` 不会触发裁剪。如需对特定任务施加总字节上限，可在 `diagnostics` 之后、`auto` 之前插入类似路由（预算作用于整次结果的所有文本块）：

```json
{
  "name": "budget",
  "when": {
    "stage": "outcome",
    "source": "(?m)^// interpose:budget$",
    "min_bytes": 24001
  },
  "action": "filter",
  "cache": true,
  "filters": ["envelope", "ansi", "limit"]
}
```

若只需对单个文本块按条件处理而非裁剪同一 cell 的全部文本块，应在逐块策略内部判断。

## 自定义策略扩展

基础策略用单个单词命名，如 `hash.go`。Go 扩展策略采用多词名称，如 `inline_data.go`。两类使用同一个注册表。第三类为 JSON + RE2 正则扩展。

### 正则扩展

在主规则文件旁建立同名 `.d` 目录（例如 `scratch/rules.json` 对应 `scratch/rules.d/`，参见 [examples/custom.json](examples/custom.json) 与 [examples/custom.d/shorten_summary.json](examples/custom.d/shorten_summary.json)）：

1. 每个 `.json` 文件定义一项策略，去掉 `.json` 后缀的文件名即为策略 ID（不得与内置策略重名）。
2. 文件仅包含 `pattern` 与 `replace` 两个字段（使用 Go RE2 捕获组语法，`replace` 长度不超过 `4,096` 字节；单块匹配超过 `4,096` 次时跳过本次替换）：

   ```json
   {
     "pattern": "(?m)^\\[debug\\] (.*)$",
     "replace": "D $1"
   }
   ```

3. 在目标路由的 `filters` 数组中按顺序引用该策略 ID（未被路由引用的文件不会生效），然后运行 `interpose-rules --check` 校验。

### Go 策略

如需任意自定义计算，可在 [internal/filter/strategy/](internal/filter/strategy/) 下新增一个 `.go` 文件并重新编译，无需修改代理、路由分发或注册表代码：

```go
package strategy

import "strings"

func init() {
    register("drop_banner", plain(func(_ Meta, s string) (string, string) {
        return strings.TrimPrefix(s, "Build service ready\n"), ""
    }))
}
```

- `registerCached(id, fn)` 注册须缓存的策略，同时启用 `NeverWorse`。
- `plain`：自动跳过源码与 JSON，仅对普通文本逐块处理。
- `each`：对所有文本块逐块处理。
- `Func`：直接接收并处理全部文本块切片。

自定义策略必须是并发安全的，且不应重排文本块顺序或在跨会话之间保留可变共享状态。

## 旁路缓存与可视化观测

### 缓存路径与文件布局

- **目录位置**：默认位于 `<trace 路径>.cache`（可通过 `CODEX_INTERPOSE_CACHE_DIR` 或 `--cache-dir` 覆盖）；`interpose-replay` 未指定 trace 时位于 `<tape 路径>.cache`。
- **目录布局**为 `<cache_dir>/YYYY-MM-DD/<会话 SHA-256 前 8 位>/<内容 SHA-256 前 16 位>.txt|json`。使用本机日期，同日同会话复用相同内容。`trajectory.jsonl` 与文件同目录，只记录缓存命中，剔除预览、解码结果和原始帧。Trace 追加写，Tape 每次录制新建或截断。三者共用 [JSONL 写入层](internal/persist/journal.go)。
- `RetentionDays` 位于 [rules.go](internal/filter/rules.go)，默认 0，禁用扫描与清理。仅支持当前 8/16 位布局，旧布局不再读取或自动清理，历史 Trace 中的旧缓存链接可能失效。改为 3 后启动过滤引擎会保留今天和前两个本地日历日，清理更早日期下符合命名规则的缓存与索引，保留其他文件、Trace、Tape。
- `hook.cache` 是文件清单。每项含相对路径 `ref` 和 `bytes`，策略接管时还会记录 `strategy` 和可选的 `metadata`。Trace 路径不变，旧单路径字段不参与分块读取。

### 策略管理缓存

在启用缓存的路由里，策略可调用 `m.Cache(parts, render)`。每个 `strategy.Part` 指定 `Content`、`JSON` 和 `Metadata`。纯函数 `render` 按声明顺序取得预定的绝对路径，返回给 Agent 的提示。可以多次提交，提示统一追加在最后一个改写块。所有文件成功关闭后才发送提示。写入中途失败会透传原文，已发布的内容对象可能留待复用。

只要有生效的策略提交分块，整条链就不再另存原文，编排时需确保其他步骤省略的信息也能恢复。无人接管时，引擎保存单块文本或多块 JSON 数组。[catalog.go](internal/filter/strategy/catalog.go) 每八个工具存一组描述，提示列出每组的首尾名称，已知用法可跳过。

### Never Worse 与 Recall

`cache_on_change` 路由统一检查带缓存提示的最终字符数，即使只有解包或 `shared` 改写也生效。`NeverWorse(fn)` 可为单步增加保护。`catalog`、`repeat`、`inline_data`、`limit`、`dedup`、通过 `registerCached` 注册的扩展和正则替换比较 Unicode 码点数。单步变长撤销该步，最终结果连同提示比原文长则整次回退并记录 `hook.rollback`。字节预算和 Trace 字节统计仍使用 UTF-8 字节数。乱码修复无须单独启用此保护。

```powershell
python scripts/recall.py scratch/filter-demo.jsonl --window 20
```

不传路径时读取默认 Trace。每个实际改写的 outcome 中，每个发生改变的策略计一次触发。检查同一进程和会话后续 20 次 Execute 的源码预览，匹配缓存文件名、去除放行注释后的相同脚本，或目录压缩后的 `ALL_TOOLS.find/filter`。同一信号归到最近匹配项，每次触发最多命中一次。策略分块归给其所有者，整份缓存和重复执行归给该结果中的各改写策略。`rate` 为命中次数除以触发次数。

这是请求意图的近似统计。重复轮询可能误报，路径动态拼接、预览截断和观察窗口不足可能漏报。它不能证明文件已成功读取，也不能单独判断某次压缩是否过度。

### 按字节区间读取原文

当过滤结果附带缓存路径提示且确需核对原文时，可使用辅助脚本按需读取目标区间：

```powershell
python scripts/read_slice.py <文件路径> <起始字节> [字节数]
```

默认读取 `2,048 B`，单次上限 `4,096 B`。若切点落在多字节 UTF-8 字符中间，脚本会自动忽略残缺字符（可重叠 3 字节读取）；多块 `.json` 缓存的偏移按 JSON 文件字节计算。

### 实时工作台与安全提示

```powershell
.\scripts\observe.ps1 -File scratch\filter-demo.jsonl -Open
```

若使用了自定义缓存目录，传入 `-CacheDir <路径>`。工作台支持按会话、方向、RPC、路由或关键字筛选；选中任意返回帧后，可通过“查看同次执行”回溯来源脚本，并在详情面板查看路由、策略链、字节变化、耗时与前后对比预览。初始 SSE 最多回看末尾 `8 MiB`，页面保留最近 `1,000` 帧；按需读取旁路缓存时单次上限 `1 MiB`（磁盘文件保留所选块的完整内容）。

> **安全与隐私提示**：常规 trace 与旁路缓存彼此独立。即使关闭缓存，trace 仍可能包含脚本代码、工具参数与响应预览（默认模式会省略媒体字节并截断长预览，`--raw` 与无损 tape 则包含完整数据）。本地日志与缓存不会自动过期或脱敏，请仅在可信本机使用并按需清理。

## 测试与离线回归

### 单元测试与静态检查

```powershell
go test ./...
go vet ./...
python -m unittest discover -s scripts
```

### 历史 Tape 对比回归

对已有完整解码快照的单会话 tape，可用模拟 Host 离线回放并校验帧数、工具归属、字节统计与缓存原文（不执行录制中的真实工具；每次回归请使用新的 trace 输出路径，避免混入追加的旧帧）：

```powershell
$tape = 'scratch/live_codex_20261214.tape.jsonl'
$out = "scratch/replay-$(Get-Date -Format yyyyMMdd-HHmmss).jsonl"
go run ./cmd/codex-interpose interpose-replay --tape $tape --rules off --json
go run ./cmd/codex-interpose interpose-replay --tape $tape --trace-log $out --json
python scripts/check_replay.py scratch/live_codex_20261214_trace.jsonl $out
```

### 2026-12-14 分块路由回放

分别构建 `cb72aa6`、`f08a2c6` 和分块版本，使用相同的 `--cache-dir scratch/routebench/cache` 和独立 trace。以下是 `host->core` 的 outcome 文本字节数，含恢复提示。按 cell、RPC 和原始大小匹配各次返回。缓存路径长度会影响绝对数字。

| Tape（省略 .tape.jsonl） | 返回数 | 原始 B | cb72aa6 B | f08a2c6 B | 分块 B | 较 cb 净省 B | 较 f08 净省 B |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| real_base64_124calls | 124 | 150070 | 142243 | 122548 | 121233 | 21010 | 1315 |
| real_search_files_24calls | 24 | 138980 | 133455 | 130650 | 129267 | 4188 | 1383 |
| real_test_progress_28calls | 28 | 65925 | 61062 | 60106 | 55309 | 5753 | 4797 |
| real_dedup_long_102calls | 102 | 245585 | 235727 | 233775 | 224623 | 11104 | 9152 |
| live_codex_20261214 | 78 | 308090 | 306491 | 306491 | 303829 | 2662 | 2662 |
| 合计 | 356 | 908650 | 878978 | 853570 | 834261 | 44717 | 19309 |

相对两个基线分别有 61、57 次输出变短，均无变长。68 次白名单或诊断的解码结果与 f08 一致。两次乱码提示使输出比原始输入多 59 B 和 108 B，两个基线亦如此。两份缓存均核对长度、摘要及原始帧内容。live 快照另通过 `scripts/check_replay.py` 的 610 帧和 99 次工具关联校验。

实际回放中出现了同次返回的 `file_group` 与 `grep_group`、`dedup` 与 `grep_group`、`test_summary` 与 `progress`。这五条 Tape 未触发的 diff、重复时间戳日志、lint、HTML 和 Markdown 预览由 [auto_test.go](internal/filter/auto_test.go) 的构造样例验证。结果只代表上述样本。
### 2026-12-14 增量回放与路由审查

依次构建 `f9342cd`、`195648f`、`d93ee0e`、`976ed26`、`6783f89`、`fbb2a65`，另用 `--rules off` 获取原始输出。沿用上表的五份 Tape 和缓存路径，使用独立的 `--raw` trace，逐份执行 `scripts/check_replay.py`。按 Tape、RPC、cell 和返回顺序比较完整文本块，核对 UTF-8 字节数与 hook.after。token 使用 tiktoken 0.14.0 的 o200k_base 对每个文本块分别调用 encode_ordinary，含恢复提示，不含协议或其他上下文开销。请勿提交原始 trace。

| Tape | 原始 token | 过滤后 token | 过滤后 B |
| --- | ---: | ---: | ---: |
| real_base64_124calls | 55,742 | 40,186 | 121,172 |
| real_search_files_24calls | 37,181 | 32,912 | 129,267 |
| real_test_progress_28calls | 19,393 | 15,603 | 54,525 |
| real_dedup_long_102calls | 77,863 | 66,616 | 220,731 |
| live_codex_20261214 | 89,246 | 88,227 | 303,038 |
| 合计 | 279,425 | 243,544 | 828,733 |

六个启用过滤的版本返回文本逐块相同。每版校验 2,561 帧、372 次工具关联和 356 次返回，157 次改写，两份缓存原文通过校验。相对关闭过滤，整体节省 79,917 B 和 35,881 token（12.84%）。四个新增提交在此样本的增量均为零，不能据此估算它们在其他工作负载中的平均收益。

#### 定向样例与待处理问题

另用各版本的 Engine.Process 处理单块成功的 exec_command outcome，缓存根为 `../probe-cache`，会话为 `probe`。以下为构造样例的相邻版本对比，哈希和路径会影响提示的 token 数。

- `195648f` 支持源码独占一行的 `# interpose:pass`。匹配对象为 Execute 源码，JS 模板字面量中独占一行的示例也会触发白名单，而 cmd 字符串中转义的换行无法触发。作用范围见上文的指令说明。
- `d93ee0e` 在 50 行连续编号、竖线分隔、正文相同的样例中，由 shared 的 262 token 降至 rle 的 81。行号范围和缓存均保留。自动扫描要求连续至少五行，其中相同正文至少三行才折叠。
- `976ed26` 在 50 个 name/version 包的 uv 样例中从 910 降至 518 token，50 行 go.sum 从 1,000 降至 671。TOML 解析忽略不认识的尾行，追加独立的 `FAIL build failed` 后，摘要仍接管整块，状态行消失。后续已增加完整 TOML 校验。go.sum 已逐行校验。
- `6783f89` 在 div 内的 50 个带不同序号的段落上从 408 降至 262 token。尾部加未闭合的 script，再接独立的 `FAIL build failed`，状态行会被当成脚本丢弃。后续已对未闭合脚本和样式增加保护。带元信息、标题和重复注释的 Markdown 从 574 B 降到 177 B，token 却从 70 增至 71。当前收益门槛只比较字节和码点。
