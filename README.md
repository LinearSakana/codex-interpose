# codex-interpose

面向 Windows 版 **Codex Desktop**（官方 WindowsApp）的零侵入 Code Mode 插桩与响应过滤代理。

它在本地连接 Codex Core 与 Code Mode Host，完整保留工具交给 JS 运行时的原始输出，仅按规则精简最终进入模型上下文的文本内容，同时提供实时轨迹观测、旁路原文缓存与离线录制回放能力。

- **文档导航**：[过滤引擎与缓存指南](FILTERS.md) · [实证审计与评估报告](AUDIT-20261214.md)
- **规则参考**：[默认内置规则](internal/filter/default.json) · [自定义规则示例](examples/custom.json)

## 工作原理

Codex Desktop 启动时会通过用户级环境变量 `CODEX_CLI_PATH` 调用 `codex-interpose.exe`。代理根据启动参数区分普通 CLI 调用与长驻 `app-server`：

```text
Codex Desktop (OpenAI.Codex WindowsApp)
  │  通过用户级 CODEX_CLI_PATH 启动
  ▼
bin\codex-interpose.exe
  ├── 普通 CLI 调用（如 exec-server、--startup-oauth、--version）
  │     └── 原样透传至官方 codex.exe
  └── 长驻 app-server
        ├── 启动进程内 HTTP/2 (h2c) gRPC 代理（127.0.0.1:0）
        ├── 启动官方 codex-code-mode-host.exe（CREATE_NO_WINDOW）
        ├── 向官方 codex.exe app-server 注入 --code-mode-host
        └── 通过 Windows Job Object（KILL_ON_JOB_CLOSE）绑定子进程生命周期
```

- **抗客户端更新**：`internal/config` 通过读取 `HKCU\Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages\OpenAI.Codex_*` 动态定位官方 `codex.exe` 与 `codex-code-mode-host.exe`，无需随商店更新手动改路径。
- **双阶段拦截**：代理在协议层保留 `raw`（工具返回进入 V8 之前）与 `outcome`（`Execute` / `Wait` / `Terminate` 返回进入模型上下文之前）两个阶段。默认规则透传 `raw`、保留长正文，重点压缩结构化外层信封、工具目录、周期重复行、内嵌 base64 data URI、长哈希、跨行公共前缀及 ANSI/乱码噪音，并可按需启用总字节预算。

## 快速开始

需要 Go 工具链与已安装的 Windows 版 Codex Desktop。以下命令均在仓库根目录的 PowerShell 中执行。

### 首次安装

```powershell
go build -o bin\codex-interpose.exe ./cmd/codex-interpose
.\bin\codex-interpose.exe interpose-status
.\bin\codex-interpose.exe interpose-rules --init "$env:LOCALAPPDATA\codex-interpose\rules.json"
.\bin\codex-interpose.exe interpose-install
```

`interpose-install` 会设置用户级环境变量 `CODEX_CLI_PATH` 并广播 `WM_SETTINGCHANGE`。**完全退出并重新启动 Codex Desktop** 后生效。

### 实时观测

使用内置可视化工作台查看拦截轨迹、过滤前后对比与旁路缓存：

```powershell
.\scripts\observe.ps1 -Open
```

也可直接在终端流式跟踪默认轨迹文件：

```powershell
.\bin\codex-interpose.exe interpose-observe
```

### 升级与回退

对于使用默认路径（`bin\codex-interpose.exe` 与 `%LOCALAPPDATA%\codex-interpose\rules.json`）的安装，可在仓库根目录使用 PowerShell 7 运行升级脚本：

```powershell
.\scripts\upgrade.ps1          # 准备 rules.next.json，可在 Desktop 运行时执行
.\scripts\upgrade.ps1 -Deploy  # 完全退出 Desktop 后执行，编译并替换程序与规则
```

脚本会校验候选规则并将旧程序与旧规则备份为带时间戳的 `.bak` 文件，替换完成后重新启动 Desktop 即可（路径不变，无需重新执行 `interpose-install`）。如需回退，完全退出 Desktop 后将两个目录中相同时间戳的 `.bak` 文件还原即可。

若已自定义外部规则，请对照 [default.json](internal/filter/default.json) 手动合并变更；若使用 `builtin` 模式，只需重新编译并重启 Desktop。

### 卸载与临时禁用

```powershell
.\bin\codex-interpose.exe interpose-uninstall
```

卸载会移除用户级 `CODEX_CLI_PATH`，重启 Desktop 后即恢复官方直连。若需临时绕过代理，可设置环境变量 `CODEX_INTERPOSE_DISABLE=1`；若仅关闭过滤保留观测，可将 `CODEX_INTERPOSE_RULES` 设为 `off`。

## 命令与环境变量

### 子命令

所有管理与调试子命令均以 `interpose-` 为前缀，避免与原生 `codex` 参数冲突：

| 子命令 | 说明 |
| --- | --- |
| `interpose-status` | 查看当前二进制路径、`CODEX_CLI_PATH`、官方程序定位、规则与缓存路径 |
| `interpose-install` / `interpose-uninstall` | 写入或移除用户级 `CODEX_CLI_PATH` |
| `interpose-rules` | 输出内置规则；支持 `--init <path>` 初始化配置、`--check <path>` 校验规则与 `.d` 策略 |
| `interpose-host` | 独立运行 gRPC 代理（默认继承正式配置，支持 `--upstream`、`--rules`、`--trace-log`、`--cache-dir`、`--record`） |
| `interpose-observe` | 终端实时跟踪 JSONL 轨迹（支持 `--file`、`--follow`、`--json`） |
| `interpose-record` | 无损录制 Host ↔ Core 交互为 `.tape.jsonl`（支持独立监听或 `--prompt` 隔离运行） |
| `interpose-replay` | 一键串联 `MockCore → Proxy → MockHost` 进行离线回放与规则验证 |
| `interpose-mock-host` / `interpose-mock-core` | 分别启动模拟 Host 服务端或模拟 Core 客户端，用于分步联调 |

### 环境变量

| 环境变量 | 说明与默认值 |
| --- | --- |
| `CODEX_INTERPOSE_RULES` | 规则配置路径、`builtin` 或 `off`；未设置时优先读取 `%LOCALAPPDATA%\codex-interpose\rules.json`，不存在则回退到内置规则 |
| `CODEX_INTERPOSE_TRACE_LOG` | 轨迹日志路径，默认 `%LOCALAPPDATA%\codex-interpose\trace.jsonl` |
| `CODEX_INTERPOSE_CACHE_DIR` | 旁路原文缓存目录，默认 `<trace-log>.cache` |
| `CODEX_INTERPOSE_TAPE_LOG` | 可选的无损 `.tape.jsonl` 录制路径 |
| `CODEX_INTERPOSE_SHIM_LOG` | Shim 进程日志路径，默认 `%LOCALAPPDATA%\codex-interpose\shim.log` |
| `CODEX_INTERPOSE_REAL_CLI` / `CODEX_INTERPOSE_REAL_HOST` | 显式覆盖官方 `codex.exe` / `codex-code-mode-host.exe` 路径 |
| `CODEX_INTERPOSE_DISABLE` | 设为 `1` 或 `true` 时停用代理，直接透传官方 CLI |

## 本地隔离调试

开发与调试时无需影响正在运行的 Codex Desktop。

### 离线模拟回放

模拟回放不启动官方进程，也不会实际执行录制中的工具调用（生成器会重写演示 tape，trace 为追加写入）：

```powershell
go run ./examples/filter_demo.go
go run ./cmd/codex-interpose interpose-replay --tape scratch/demo.tape.jsonl --trace-log scratch/filter-demo.jsonl --json
.\scripts\observe.ps1 -File scratch\filter-demo.jsonl -Open
```

可通过 `--rules off` 对照原始输出，或通过 `--rules examples/custom.json` 验证自定义规则。若需分步联调，可分别启动 `interpose-mock-host`、`interpose-host --upstream` 与 `interpose-mock-core --target`（独立启动 `interpose-host` 时建议显式指定 `--rules builtin`、`--trace-log` 与 `--cache-dir`，避免写入线上目录）。

### 录制真实会话

如需录制真实交互用于回归测试，建议编译到独立二进制（如 `bin\codex-interpose-dev.exe`）。以下命令会发起一次真实 Codex 请求，生成的录制文件可能包含敏感信息，请仅在本机可信环境中使用：

```powershell
go build -o bin\codex-interpose-dev.exe ./cmd/codex-interpose
.\bin\codex-interpose-dev.exe interpose-record --out scratch\real.tape.jsonl --sandbox read-only --prompt "Run exec_command to read the first 3 lines of go.mod"
.\bin\codex-interpose-dev.exe interpose-replay --tape scratch\real.tape.jsonl --trace-log scratch\replay_trace.jsonl
```

完整测试与回归校验步骤见 [FILTERS.md](FILTERS.md#测试与离线回归)。

## 代码结构

| 目录 / 文件 | 职责 |
| --- | --- |
| `cmd/codex-interpose/` | 单二进制入口（`main.go`）与录制/回放调试子命令（`debug.go`） |
| `internal/shim/` | CLI 参数分发、长驻 `app-server` 识别与 `--code-mode-host` 注入 |
| `internal/config/` | `CODEX_INTERPOSE_*` 环境变量解析与 WindowsApp 注册表发现 |
| `internal/hook/` | HTTP/2 h2c gRPC 代理、会话/工具关联、策略接入与 JSONL trace 记录 |
| `internal/proto/` | 基于 [codex.code_mode.v1.proto](proto/codex.code_mode.v1.proto) 的无损 Protobuf 解码与改写（未知字段原样保留） |
| `internal/filter/` | 规则快照加载、热更新、路由分发、旁路缓存与 [strategy](internal/filter/strategy/) 策略注册 |
| `internal/tape/` | 无损 `.tape.jsonl` 录制器与 `MockHost` / `MockCore` 模拟端点 |
| `internal/winproc/` | Windows Job Object 进程生命周期管理 |
| `scripts/` | 升级脚本（`upgrade.ps1`）、可视化工作台（`observe.ps1` / `observe_server.py` / `workbench.html`）、缓存切片（`read_slice.py`）与回放校验（`check_replay.py`） |