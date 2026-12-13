# codex-interpose — 工程背景与现状交接

`codex-interpose` 是一个面向 **Codex Desktop（官方 WindowsApp）** 的零侵入插桩层，用于在运行时观测并干预 **Codex Core**（`codex.exe app-server`）与 **Code Mode Host**（`codex-code-mode-host.exe`）之间的双向通信流。

项目下一阶段的演进方向是将其扩展为通用的 **Tool Response 过滤器**（支持白名单机制、条件/旁路处理分叉及用户按需动态追加过滤逻辑）。本文档汇总当前已完成的基础设施、已验证的协议与系统事实，以及对本机近期 Codex 聊天记录工具调用轨迹（Trajectory）的实证审计结果，供后续开发参考。

---

## 1. 当前工程状态与已验证事实

### 1.1 运行链路（已在本机实测通过）

```text
Codex Desktop (OpenAI.Codex WindowsApp, 26.1209.5187.0 / codex-cli 0.177.4)
  │  通过用户级环境变量 CODEX_CLI_PATH 启动
  ▼
bin\codex-interpose.exe  [CLI Shim + 进程内 Host Hook 单二进制]
  ├── 非服务态调用 (exec-server, app-server --startup-oauth, --version, ...)
  │     └── 原样透传至真实 codex.exe
  └── 长驻服务态 app-server
        ├── 进程内启动 HTTP/2 (h2c) gRPC MITM 代理 (127.0.0.1:0)
        ├── 拉起真实 codex-code-mode-host.exe --listen grpc://127.0.0.1:0 (CREATE_NO_WINDOW)
        ├── 向真实 codex.exe app-server 注入 --code-mode-host http://127.0.0.1:<proxy_port>
        └── 通过 Windows Job Object (KILL_ON_JOB_CLOSE) 绑定全部子进程，退出零残留
```

### 1.2 已验证的关键约束与边界
1. **WindowsApp 接管行为**：设置用户级 `CODEX_CLI_PATH` 并广播 `WM_SETTINGCHANGE` 后，官方 WindowsApp 会稳定启动该原生 `.exe`（不可用 `.cmd` 包装脚本，会触发 `spawn EINVAL`）。Desktop 启动时会先后拉起 `app-server --startup-oauth`、长驻 `app-server` 和 `exec-server`。
2. **抗客户端更新**：`WindowsApps` 目录存在列举 ACL 限制，当前通过读取 `HKCU\Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages\OpenAI.Codex_*` 的 `PackageRootFolder` 动态发现真实 `codex.exe` 与 `codex-code-mode-host.exe`。
3. **协议与可改写性**：
   - 官方 Protobuf 定义归档于 `proto/codex.code_mode.v1.proto`（`codex.code_mode.v1.CodeModeHost`）。
   - `internal/proto/codemode.go` 直接使用 `protowire` 解码/无损改写 gRPC 帧，未知 RPC 方法与未知 Protobuf 字段默认原样透传。
   - 已端到端实测验证：在代理层改写 `ExecuteEvent.outcome.content_items`（`TextContent.text`）会直接改变最终进入模型 context 的 tool output。
   - 协议层存在两个天然拦截面：
     - **Core → Host (`CompleteToolCall`)**：原始工具输出 `output_json` 进入 V8 JS runtime 之前（注意该 RPC 本身只携带 `invocation_id`，工具名 `tool_name` / `namespace` 与参数 `input_json` 在更早的 `SubscribeToToolCalls` 回调中传递）。
     - **Host → Core (`Execute` / `Wait` / `Terminate`)**：JS runtime 产出并即将进入模型 context 的最终 `ExecutionOutcome.content_items`（包含 `text` / `image` / `audio`）。

### 1.3 仓库结构与现有命令
- `cmd/codex-interpose/main.go`：单二进制入口，管理子命令均以 `interpose-` 为前缀避免与 `codex` 原生命令冲突（`interpose-status` / `interpose-install` / `interpose-uninstall` / `interpose-host` / `interpose-observe`）。
- `cmd/codex-interpose/debug.go`：本地隔离录制与重放调试子命令（`interpose-record` / `interpose-mock-host` / `interpose-mock-core` / `interpose-replay`）。
- `internal/config/config.go`：环境变量覆盖（`CODEX_INTERPOSE_*`）与 WindowsApp 路径发现。
- `internal/shim/shim.go`：CLI Shim 分发与 `--code-mode-host` 注入。
- `internal/hook/`：`proxy.go`（HTTP/2 h2c gRPC 代理 + zstd 解码 + JSONL trace 输出）与 `middleware.go`（当前 `Interceptor` 钩子原型）。
- `internal/tape/`：无损 Host ↔ Core 轨迹录制（`Recorder` / `.tape.jsonl`）与模拟端点重放（`MockHost` HTTP/2 gRPC 服务端、`MockCore` HTTP/2 gRPC 客户端）。
- `internal/winproc/job_windows.go`：Windows Job Object 与 `CREATE_NO_WINDOW`。
- `scripts/observe_server.py`、`scripts/workbench.html`、`scripts/observe.ps1`：基于 Python 标准库的 HTTP + SSE 微型观察服务端与单文件 HTML 可视化工作台（支持按方向/RPC/关键词筛选、嵌套 JSON 美化展开与高亮）。
- `scratch/`：前期验证实验脚本及本次 rollout 审计脚本（运行时日志与产物已 `.gitignore`）。

常用命令：
```powershell
go build -o bin\codex-interpose.exe ./cmd/codex-interpose
.\bin\codex-interpose.exe interpose-status
.\bin\codex-interpose.exe interpose-install      # 写入用户级 CODEX_CLI_PATH
.\bin\codex-interpose.exe interpose-uninstall    # 恢复官方直连
.\scripts\observe.ps1 -Open                      # 启动可视化观察工作台 (http://127.0.0.1:18765)
```

### 1.4 本地隔离调试（录制真实轨迹 & Mock Host/Core 重放）
当本地 Codex 自身已通过 `bin\codex-interpose.exe` 运行时，开发调试应编译到独立二进制（如 `bin\codex-interpose-dev.exe`）或直接运行 `go test ./...`，避免占用或覆盖线上二进制与 `%LOCALAPPDATA%\codex-interpose`。

```powershell
# 1. 编译隔离调试版（不影响正在运行的 bin\codex-interpose.exe）
go build -o bin\codex-interpose-dev.exe ./cmd/codex-interpose

# 2. 录制真实 Host <-> Core 轨迹（完全独立于当前 Codex Desktop）
#    方式 A：一键拉起临时隔离 app-server + codex exec 录制单次真实会话
.\bin\codex-interpose-dev.exe interpose-record --out scratch\real.tape.jsonl --sandbox read-only --prompt "Run exec_command to read the first 3 lines of go.mod"
#    方式 B：仅启动录制代理，手动将外部 codex app-server --code-mode-host 指向打印出的 URL
.\bin\codex-interpose-dev.exe interpose-record --out scratch\manual.tape.jsonl

# 3. 一键全链路重放（MockCore -> 主程序 hook.Proxy -> MockHost，零真实进程/零 LLM 调用）
.\bin\codex-interpose-dev.exe interpose-replay --tape scratch\real.tape.jsonl --trace-log scratch\replay_trace.jsonl
.\bin\codex-interpose-dev.exe interpose-replay --tape scratch\real.tape.jsonl --mutate-suffix " [TEST]" --json

# 4. 独立进程模式：将模拟 Host / 模拟 Core 分别暴露给主程序（interpose-host）
.\bin\codex-interpose-dev.exe interpose-mock-host --tape scratch\real.tape.jsonl --listen grpc://127.0.0.1:0
.\bin\codex-interpose-dev.exe interpose-host --upstream http://127.0.0.1:<mock_host_port> --trace-log scratch\debug_trace.jsonl
.\bin\codex-interpose-dev.exe interpose-mock-core --tape scratch\real.tape.jsonl --target http://127.0.0.1:<proxy_port>

#    注：MockCore 会自动重映射 live session_id 与 invocation_id，也可直接驱动挂载真实 codex-code-mode-host.exe 的 interpose-host。

# 5. Go 集成测试（覆盖双端透传、OnRawToolOutput + OnExecutionOutcome 双向改写及二次录制回环）
go test -v ./...
```

---

## 2. 本机聊天记录工具调用 Trajectory 审计报告

数据来源：`%USERPROFILE%\.codex\sessions\2026\12\**\*.jsonl`（2026 年 12 月全部本地 Rollout 记录，审计脚本位于 `scratch/audit_trajectories.py` 与 `scratch/audit_deep.py`）。

### 2.1 总体画像
- **覆盖范围**：共 **87** 个会话文件，其中 **82** 个包含工具调用。
- **调用规模**：总计 **3,233** 次工具调用、**3,239** 条工具输出、**927** 个图像输出块（`input_image`）。
- **文本输出体量**：总计 **10,089,976 字符**（粗略估算约 252 万 tokens）。
- **单次文本输出分布**：`p50 = 401`、`p75 = 2,015`、`p90 = 8,137`、`p95 = 16,792`、`p99 = 36,204` 字符；顶部集中在 Codex 内置截断上限 ~40KB 附近。
- **外层调用分布**：`exec`（Code Mode JS，3,011 次，占 93.1%）、`wait`（165 次）、`js`（23 次）、`sleep`（16 次）、`send_message_to_user_async`（9 次）、`request_user_input_async`（9 次）。
- **Code Mode 内层高频工具**：`exec_command`（1,631）、`apply_patch`（286）、`mcp__node_repl__js`（260）、`write_stdin`（259）、`mcp__codex_app__update_running_summary`（163）、`web__run`（82）、`view_image`（57）、`mcp__codex_app__read_thread`（19）。

---

### 2.2 观察到的核心 Failure Modes 与上下文损耗模式

#### Mode 1：大输出触发硬截断与二次重读级联（最高频上下文浪费）
- **实测数据**：共出现 **109 次** `Warning: truncated output (original token count: ...)` 硬截断；被截断前的原始 token 总计达 **2,162,333 tokens**（中位数 6,057，P90 23,416，单次最高 985,035 tokens）。
- **级联后果**：**82 / 109 次（75.2%）** 截断后，下一轮紧接着触发了针对同一目标的切片重读（`Get-Content` / `Select-Object` / `Skip` / `.slice()`），消耗额外 turn 与 token。
- **主要触发来源**：
  1. Shell 文件读取与搜索（`Get-Content -Raw`、`Promise.all` 批量读多文件、`rg`/`Select-String`）：**53 次**
  2. `exec_command` 长标准输出（含 `adb shell`、构建/脚本日志等）：**17 次**
  3. Code Mode 内直接 `text(ALL_TOOLS.filter(...))` 序列化完整工具 Schema：**14 次**（单次原始输出可达 63,375–76,202 tokens）
  4. `mcp__codex_app__read_thread` 读取长历史会话：**9 次**
  5. `web__run` 搜索/页面抓包（5 次）、`wait` 汇总输出（5 次）、`mcp__node_repl__js` / CUA 状态树转储（4 次，如 `sky.get_window_state()` 达 45,822 tokens）、`write_stdin`（2 次）。

#### Mode 2：结构化外层信封与双重转义噪音
- **MCP Envelope 原样序列化（181 次）**：Code Mode 脚本直接对 MCP 工具返回值调用 `text(await tools.mcp__...(...))` 或 `Promise.allSettled([...])` 时，外层信封（`{"content":[{"type":"text","text":"..."}],"isError":false}`）及 `{"status":"fulfilled","value":...}` 被整块 JSON 字符串化并双重转义进入上下文。主要集中在 `mcp__codex_app__update_running_summary`（115 次，实质内容仅为 `"Running summary updated."`）与 `mcp__node_repl__js`（52 次）。
- **`exec_command` 包装字段冗余**：当脚本直接 `text(await tools.exec_command(...))` 而不取 `.output` 时，`chunk_id`、`wall_time_seconds`、`exit_code`、`original_token_count` 与转义后的 `output` 一并进入上下文。
- **对象文本化导致大载荷泄漏**：个别 `mcp__node_repl__js` 调用直接序列化包含截图/大状态的对象（如 `JSON.stringify(s.screenshots)`，原始 57,807 tokens 被截断至 40,151 字符的截断 JSON 碎片）。

#### Mode 3：高频空轮询与重复调用
- **`write_stdin` 空轮询**：257 次 `write_stdin` 调用中，**249 次（96.9%）** 为空输入轮询（`chars: ""` 或省略 `chars`）。
- **完全重复的连续调用**：全样本共出现 **110 次**与上一步完全一致的连续调用，其中 **97 次（88.2%）** 为 `write_stdin` 轮询，6 次为 `wait` 轮询。
- **`wait` 状态异常**：165 次 `wait` 调用中，出现 3 次 `missing_cell`。

#### Mode 4：多模态（图像）块在长会话中快速堆积
- 共产生 **927 个** `input_image` 块，高度集中在桌面控制（CUA / `mcp__node_repl__js`）、浏览器截图（Playwright）和视频抽帧审阅会话。
- 单会话图像峰值高达 **147、137、132、117 张**（前 4 个会话即占全部图像块的 57.5%），导致单个 rollout 文件膨胀至 29MB–51MB。

#### Mode 5：Code Mode JS 运行时与工具调用失败（14 次显式 `Script error:`）
- **模板字符串 / 嵌套引号转义错误（5 次）**：在 Code Mode JS 内拼接多行 PowerShell/Python 脚本或 `apply_patch` 时出现 `SyntaxError: missing ) after argument list`、`Unexpected token '^'`、`Unexpected identifier 'n'`。
- **沙箱 / 进程创建被拒（3 次）**：`exec_command failed: CreateProcess { message: "Rejected(...)" }`（涉及 WindowsApp 运行时路径）。
- **工具可见性与运行时状态误用（3 次）**：
  - 在 Code Mode 内尝试调用非 Code Mode 暴露的工具：`TypeError: tools.send_message_to_user_async is not a function`、`TypeError: tools.mcp__codex_app__update_running_summary is not a function`。
  - 跨 cell 依赖 `store()`/`load()` 时取值为空：`TypeError: eval(...) is not a function`。
  - 对 `web__run` 返回结构假设错误：`TypeError: Cannot read properties of undefined (reading 'map')`。
- **`apply_patch` 校验失败**：出现预期行不匹配（`Failed to find expected lines`）及空 hunk（`Update hunk does not contain any lines`）。

#### Mode 6：Windows / PowerShell 环境摩擦与连续错误链
- **结构化非零退出码**：共捕获 **111 次** `exit_code != 0`。
- **POSIX / Bash 语法混入 PowerShell**：多次在 PowerShell 中使用大括号展开（如 `src/mycapswriter/{app,control,...}`、`src/medagent/{normalized,evidence,...}`）或 POSIX 变量赋值（`The term '=' is not recognized`）触发 `ParserError`。
- **GBK / UTF-8 编码乱码**：未显式指定 UTF-8 时，PowerShell 与 Python 子进程输出中文出现 `` / `\ufffd` 或 `UnicodeEncodeError`，触发后续加 `-Encoding utf8` / `$env:PYTHONIOENCODING='utf-8'` 重试。
- **连续失败/截断链**：全样本共出现 **21 段**长度 ≥ 3 的连续错误或截断重试链（最长 8 步，常见于复杂桌面/浏览器自动化或大文件多轮排查）。
