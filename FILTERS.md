# 过滤引擎与缓存指南

本文档说明 `codex-interpose` 响应过滤引擎的拦截边界、配置语法、内置策略、自定义扩展、旁路缓存与回归验证方法。

## 拦截边界与设计原则

代理位于 Codex Core（或 MockCore）与 Code Mode Host 之间，按协议中的 `session_id` 隔离状态，在会话结束时释放关联表：

- **调用关联**：`SubscribeToToolCalls` 提供实际工具名（含可选 `namespace`），`CompleteToolCall` 通过同一会话内的 `invocation_id` 回查对应工具。一次执行可触发多个工具，`Wait` 与 `Terminate` 通过 `cell_id` 继承原执行的源码与工具集合。由于 `CellClosed` 可能早于最终返回到达，代理会等到非 yielded 结果才清理该次执行记录。
- **双阶段职责**：
  - `raw`：进入 V8 JS 运行时之前的工具原始返回。过滤引擎在此阶段仅支持透传（`pass`）或显式缓存（`cache`），不修改 JSON 结构或进程状态，确保脚本逻辑不受影响。
  - `outcome`：`Execute` / `Wait` / `Terminate` 返回给模型的文本块列表。路由按整次结果匹配，策略按声明顺序处理文本；图片、音频、未知内容项与额外 Protobuf 字段保持原样，`error_text` 不参与改写。
- **能力边界**：仅处理 Host 实际送达的字节，Host 上游已经截断或丢弃的内容无法从 `outcome` 缓存恢复；不会重试命令、取消轮询、合并真实调用、跳过图像或改写 JS 代码。
- **整次放行语义**：同一个 cell 内的 JS 可以自由重组多项工具结果，无法可靠地把每个输出块归属到单一来源，因此白名单只要命中任一关联工具，即放行整次结果。注意重建 Host 后，同一聊天可能获得新的 `session_id`。

## 配置加载与热更新

### 规则解析优先级

启动代理时，规则来源按以下顺序确定：

1. 环境变量 `CODEX_INTERPOSE_RULES`（可为 JSON 文件路径、`builtin` 或 `off`）。
2. 默认外部规则文件 `%LOCALAPPDATA%\codex-interpose\rules.json`（文件存在时自动使用）。
3. 编译进二进制的内置规则 [internal/filter/default.json](internal/filter/default.json)。

特殊取值说明：

- `builtin`：强制使用编译内置规则（不轮询磁盘）。
- `off`：关闭过滤链，仅保留观测与录制。
- `CODEX_INTERPOSE_DISABLE=1`：停用整个代理，直接透传官方 CLI。

不同子命令的默认配置行为：

- `interpose-host`：默认继承上述正式配置。
- `interpose-replay`：默认使用 `builtin` 规则，缓存目录位于指定 trace 或 tape 旁，与正式环境隔离。
- 两者均可通过 `--rules` 与 `--cache-dir` 显式覆盖。`interpose-record` 始终执行原始无损录制。调试参数 `--mutate-suffix` 若有设置，会在过滤链完成后追加文本后缀。

### 初始化与校验

```powershell
# 导出内置规则到新文件（不覆盖已有文件）
go run ./cmd/codex-interpose interpose-rules --init scratch/rules.json

# 校验主规则文件及同级 .d/ 策略目录
go run ./cmd/codex-interpose interpose-rules --check scratch/rules.json

# 使用自定义规则离线回放验证
go run ./cmd/codex-interpose interpose-replay --tape scratch/demo.tape.jsonl --rules scratch/rules.json --trace-log scratch/custom-trace.jsonl --json
```

### 热更新与容错

加载外部规则文件后，引擎在处理响应时至多每秒检查一次主规则文件及同名 `.d` 目录（例如 `rules.json` 对应 `rules.d/`）。

- 仅当整组配置与正则完整校验通过后才原子切换快照；并发流中的单次请求始终使用同一不可变快照。
- 热更新校验失败时，继续沿用最近一次有效快照，并在 trace 的 `hook.warning` 中记录原因。
- 首次加载失败时，shim 模式会透传响应并记录日志；独立调试命令（如 `interpose-host`、`interpose-rules --check`）直接报错退出。

## 规则结构、白名单与路由

规则文件为严格 JSON（不允许未知字段），顶层结构如下：

| 字段 | 类型 | 说明与约束 |
| --- | --- | --- |
| `version` | `int` | 必填，当前固定为 `1` |
| `limit_bytes` | `int` | 可选，默认 `24000`，须 `>= 512`（仅在路由启用 `limit` 策略时生效） |
| `shared_chars` | `int` | 可选，默认 `18`，取值范围 `[10, 1024]`（`shared` 策略的公共子串最小长度） |
| `allowlist` | `condition[]` | 白名单条件数组，优先于 `routes` 求值，命中任一项即直接透传 |
| `routes` | `route[]` | 路由规则数组，自上而下选择第一条命中的规则；名称不可重复 |

未命中任何路由、缺少 `session_id` 或未知 RPC 均默认透传。内置白名单默认放行 `apply_patch`、`view_image`，以及 JS 源码中包含独占一行 `// interpose:pass` 注释的执行（可在需要核对原始输出或读取缓存时临时使用）。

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

每条路由的 `action` 支持三种动作：

- `pass`：直接放行，不允许配置 `filters` 或缓存标志。
- `cache`：将原文写入旁路缓存后原样放行，不允许配置 `filters` 或缓存标志。
- `filter`：仅可用于 `outcome` 阶段，按 `filters` 数组顺序执行策略。支持两种互斥的缓存模式：
  - `"cache": true`：无论是否产生改写，处理前均先保存原文。
  - `"cache_on_change": true`：仅在实际发生改写时保存原文。

配置校验强制要求：

- 使用 `catalog`、`repeat` 或 `inline_data` 策略的路由，必须启用 `cache` 或 `cache_on_change` 之一。
- 使用 `limit` 策略的路由，必须设置 `"cache": true`，且 `limit` 必须位于 `filters` 末尾。
- 返回改写结果前会先落盘所需原文；若写盘失败、策略发生 panic 或输出异常，自动回退为原始文本并在 trace 的 `hook.error` 中记录原因。

### 默认内置路由

| 路由名 | 匹配场景 | 处理行为 | 原文缓存 |
| --- | --- | --- | --- |
| `raw` | `stage == "raw"` | 透传，保留 JS 所需的完整工具返回 | 关 |
| `diagnostics` | `failed == true` | 保留失败上下文，仅执行 `ansi` 与 `mojibake` | 关 |
| `catalog` | `ALL_TOOLS` 直接导出且 `>= 4,096 B` | 核对目录结构后保留名称列表（`catalog`） | 改写时 |
| `large` | `>= 24,001 B` 的普通结果 | 依次执行 `envelope`、`repeat`、`ansi`、`mojibake`、`inline_data`、`hash`、`shared`，默认不强制裁剪 | 改写时 |
| `inline-data` | `>= 1,024 B` 且含大段 base64 data URI | 执行 `envelope`、`ansi`、`inline_data` | 改写时 |
| `shell` | 工具为 `exec_command` 或 `write_stdin` | 执行 `envelope`、`ansi`、`mojibake`、`hash`、`shared` | 关 |
| `context` | 其他 `Execute` / `Wait` / `Terminate` 结果 | 执行 `envelope`、`ansi`、`mojibake`、`hash`、`shared` | 关 |

## 内置策略参考

下表汇总全部内置策略的用途与边界：

| 策略 ID | 核心作用 | 关键边界与保守保护 |
| --- | --- | --- |
| `envelope` | 解包可完整识别的成功 Shell、MCP 文本和 `Promise.allSettled` fulfilled 批次 | 运行中保留 `session_id`，空输出保留状态；遇到未知字段、混合媒体或 `rejected` 项时阻止解包 |
| `ansi` | 清理真实 ESC（`\x1b`）引入的 SGR 样式序列 | 保留非样式 CSI 序列与字面转义文本 |
| `mojibake` | 保守反解少数明显的 UTF-8 误读并附带提示；将 `�` 与 `锟斤拷` 标注为字符丢失 | 不推测混合片段原字，保护转义对照样本 |
| `catalog` | 识别直接的 `text(ALL_TOOLS)` 或 `JSON.stringify(ALL_TOOLS, ...)`（允许一行短标题）并压缩为名称列表 | 仅接受由 `name`、`description` 组成且名称唯一的非空目录；需要详细描述时可按名查询或使用白名单 |
| `repeat` | 对 `>= 8,192 B` 的整行逐字节验证周期（周期上限 `128 B`），折叠为重复单元、次数、原长度与行尾 | 默认仅在 `large` 路由启用 |
| `inline_data` | 校验内嵌 base64 data URI 编码，折叠为类型、大小与缓存切片提示 | 仅做编码合法性校验，不验证媒体是否可解码 |
| `hash` | 在单个文本块内保留长十六进制串的首次完整值，后续相同值缩略为前 10 位 + 后 4 位 | 仅处理 32 / 40 / 64 / 96 / 128 位十六进制串，跳过纯数字、孤立值及缩写冲突 |
| `shared` | 在同一文本块内逐行对照未改写的前两行与后两行，折叠长度 `>= shared_chars`（默认 18）的共同子串 | 允许多个不对齐共同子串；跳过行长超 `4,096 B` 的窗口；跳过含长十六进制串的文本块以避免重复折叠 |
| `limit` | 汇总全部文本块，按 UTF-8 边界保留开头约 2/3 与末尾约 1/3，并预留省略提示与缓存路径预算 | 字节数不等价于模型 token 数；默认路由未启用，须显式配置 |

**结构化与代码保护**：`ansi`、`inline_data`、`repeat`、`hash`、`shared`、`mojibake` 共同跳过可识别的源码文件、代码围栏、diff、完整 JSON 对象或数组、带标题的 JSON 以及 JSONL。启发式识别无法覆盖所有边界情况，如需核对精确原始文本，请在 JS 源码中加入独占一行的 `// interpose:pass`。

### 按需启用总字节预算（`limit`）

默认路由不含 `limit`，仅调低顶层 `limit_bytes` 不会触发裁剪。如需对特定任务施加总字节上限，可在 `diagnostics` 之后、`large` 之前插入类似路由（预算作用于整次结果的所有文本块）：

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

### 方式一：免编译正则替换规则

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

### 方式二：编写 Go 策略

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

- `plain`：自动跳过源码与 JSON，仅对普通文本逐块处理。
- `each`：对所有文本块逐块处理。
- `Func`：直接接收并处理全部文本块切片。

自定义策略必须是并发安全的，且不应重排文本块顺序或在跨会话之间保留可变共享状态。

## 旁路缓存与可视化观测

### 缓存路径与文件布局

- **目录位置**：默认位于 `<trace 路径>.cache`（可通过 `CODEX_INTERPOSE_CACHE_DIR` 或 `--cache-dir` 覆盖）；`interpose-replay` 未指定 trace 时位于 `<tape 路径>.cache`。
- **目录布局**：`<cache_dir>/<session_id 的 SHA-256 前 32 位>/<原文 SHA-256>.txt`。包含多个文本块时以 JSON 字符串数组存为 `.json`。
- **去重与索引**：同会话内相同原文自动复用文件；仅实际命中缓存的帧会追加记录到会话目录内的 `trajectory.jsonl` 索引。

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

若使用了自定义缓存目录，传入 `-CacheDir <路径>`。工作台支持按会话、方向、RPC、路由或关键字筛选；选中任意返回帧后，可通过“查看同次执行”回溯来源脚本，并在详情面板查看路由、策略链、字节变化、耗时与前后对比预览。初始 SSE 最多回看末尾 `8 MiB`，页面保留最近 `1,000` 帧；按需读取旁路缓存时单次上限 `1 MiB`（磁盘文件保留完整原文）。

> **安全与隐私提示**：常规 trace 与旁路缓存彼此独立。即使关闭缓存，trace 仍可能包含脚本代码、工具参数与响应预览（默认模式会省略媒体字节并截断长预览，`--raw` 与无损 tape 则包含完整数据）。本地日志与缓存不会自动过期或脱敏，请仅在可信本机使用并按需清理。

## 测试与离线回归

### 单元测试与静态检查

```powershell
go test ./...
go vet ./...
python -m unittest discover -s scripts -p test_observe.py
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

如需验证预览审计样本，可将环境变量 `INTERPOSE_TEST_AUDIT` 设为本地 `scratch/audit_summary.json` 的绝对路径后运行：

```powershell
go test -v -run TestAuditPreviewsMockHost ./internal/hook
```

该测试仅回放样本中已有的输出预览，不会重建被截断的 JSON、命令或工具参数。