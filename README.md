# Luban（鲁班）

一份 Agent 配置描述执行流程，框架负责模型调用、Tool/Skill、节点传值、HTTP/MQ/Cron 入口和 Trace。一个服务、一份 `main.go`，运行多个 Agent。

主 module `github.com/lubanAgent/luban` 只依赖标准库和公开开源包。

## Web 工作台和源码扩展

按[工作台启动与二次开发指南](docs/public-platform.md)准备 MySQL 和本地配置，运行 `go run . platform migrate`，再运行 `go run . platform`。可在工作台管理 Agent 修订、Skill、工具、模型和运行记录，回看 Trace。

手写 Tool 和函数的示例在 [agents/summary](agents/summary)，实现清单在 [agents/workbench.go](agents/workbench.go)。[四个可选 Hook](internal/app/options.go) 分别替换日志、COS、大模型 HTTP 客户端和 GORM 句柄。

## 三步运行第一个 Agent

1. 将示例地址替换为完整的 OpenAI 兼容聊天端点。`conf/luban.yaml` 只保存环境变量引用，不提交真实 Key：

   ```sh
   export LUBAN_LLM_BASE_URL="https://gateway.example.com/v1/chat/completions"
   export LUBAN_LLM_API_KEY="your-key"
   ```

2. 在 `agents/summary/agent.json` 中填写支持工具调用的模型名。只想测试文本对话时可改用 `chat`。
3. 在仓库根目录执行：

   ```sh
   go run . run summary --input '{"userPrompt":"会议结论：先完成迁移，再安排联调。"}'
   ```

CLI 的机器可读结果写 stdout；普通日志和 Trace 写 stderr。HTTP 使用 `go run .` 启动，默认入口为 `POST /luban/ai/agent/<agentKey>`。

增加纯配置 Agent 只需增加 `agents/<名字>/agent.json`。含 Go 函数或 Tool 的 Agent 才需要登记对应包。

## 框架能力

- `sdk/`：Runtime、Eino 编排、模型协议、Tool/Skill、节点传值、Trace 和 MQ/HTTP/Cron 入口适配。
- `server/`：配置与 Skill 加载、模型连接选择、HTTP/CLI 装配、默认监听和服务生命周期。
- `agents/`：Agent 配置、业务函数、Tool、Skill、领域规则和示例。
- `models/`、`router/`：业务数据库与通用路由；核心 SDK 不依赖这些包。
- `sdk/tracegorm/`：可选 Gorm Trace writer、Run 表与 20 张 Span 分表。

Trace 表采用 `tblLubanTraceRun` 和 `tblLubanTraceSpan0`～`tblLubanTraceSpan19`。Span 按完整 runId 的 CRC32 IEEE 值取模 20，编号从 0 开始且不补零。建表 SQL 见 [sql/init.sql](sql/init.sql) 的 `-- Trace` 部分。

模型节点的输入为空且声明了有效的 `Output[T]()` 时，SDK 会跳过模型请求，将零值传给下一节点，并在 Trace 中标记 `skipped`。只有 `__runtime_output` 工具可用时，SDK 要求模型通过它提交结构化结果。详见[执行测试](sdk/empty_input_test.go)和 [Trace 存储指南](sdk/tracegorm/README.md)。

## 通用示例

- [对话](agents/chat/agent.json)展示只靠配置运行的 Agent。
- [摘要](agents/summary/agent.json)按需加载[会议纪要 Skill](agents/summary/skills/meeting_notes/SKILL.md)，并通过 [read_skill_file](docs/public-platform.md#skill-附件) 读取待办格式。该业务包还提供工作台可用的文本整理函数和字数统计工具。
- [客服通话摘要](agents/callsummary/functions.go)演示如何在模型调用前准备请求，在调用后把结果与原始通话 ID 组合起来。

## 目录与边界

```text
main.go                 通用启动入口，仅使用公开依赖
agents/<name>/          Agent 配置、函数、Tool、Skill
sdk/                    Runtime 与 SDK
server/                 通用服务和默认实现
models/                 可选的数据库连接管理
router/                 通用业务路由
conf/luban.yaml         公开服务、模型连接和服务配置
```

静态 Agent 服务启动时不创建数据库、不建表、不 Ping 模型网关。数据库、模型 HTTP、日志、Renderer、TraceWriter 和服务监听都可以由宿主注入。

模型连接和其他密钥必须通过部署环境注入。`conf/luban.yaml` 中只允许 `${ENV_NAME}` 引用，不允许提交字面凭据。

`make check` 会扫描常见密钥字段。若不慎提交凭据，请立即按 [SECURITY.md](SECURITY.md) 轮换并处理历史记录。

## 离线试跑

在仓库根目录运行以下命令。两个示例都使用模拟模型处理订单配送咨询，无需模型密钥或数据库。第一个示例默认使用内置的 [Agent 配置](sdk/examples/call-summary/agent.json)，也可以用 `-config` 指定其他 JSON 文件。

```sh
go run ./sdk/examples/call-summary
go run ./sdk/examples/eino-call-summary
```

## 验证与部署

```sh
make check
docker build -t luban .
```

`make check` 覆盖格式、module tidy、普通测试、race、vet 和 build。

离线 Trace 查看页位于 [sdk/trace-viewer/index.html](sdk/trace-viewer/index.html)，可用 `go run ./sdk/examples/trace-gorm` 生成假数据和临时 SQLite 数据。
