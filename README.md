# Luban（鲁班）

鲁班是一个用 Go 编写的 Agent 框架，包含可嵌入的 SDK、静态 Agent 服务和 Web 工作台。你可以用 JSON 描述执行流程，用 Go 编写函数和工具，也可以在浏览器里编辑草稿、单独调试节点、对比结果并保存版本。

[工作台部署与扩展](docs/public-platform.md) · [开发任务指南](docs/ai-development.md) · [AI 协作约定](AGENTS.md) · [Trace 查看器](sdk/trace-viewer/README.md)

## 从哪里开始

从仓库根目录运行命令，使用 Go 1.25 或以上版本。首次构建需要下载公开的 Go 依赖。

| 目标 | 从这里开始 | 运行条件 |
| --- | --- | --- |
| 先看一次完整执行 | `go run ./sdk/examples/call-summary` | 内置模拟模型，无需密钥或数据库 |
| 在自己的 Go 服务中使用 SDK | [创建 Runtime 并接入 Gin](sdk/examples/call-summary/main.go) | 由宿主提供配置和依赖 |
| 在仓库中开发 Agent | [静态 Agent](#用代码开发-agent) | 示例使用兼容 OpenAI 的模型网关 |
| 在浏览器中编排、调试和发布 | [Web 工作台](#启动-web-工作台) | MySQL 5.7 或以上版本，纯函数流程可不接模型 |

Go 模块路径为 `github.com/lubanAgent/luban`，仅依赖标准库和公开开源包。静态服务与工作台共用 [main.go](main.go) 和 [SDK](sdk/)，各自加载配置。静态服务读取 `agents/<名称>/agent.json`。工作台把草稿与版本保存在 MySQL，编辑时不会在 `agents/` 下生成文件。两边的配置不会自动同步。

## 先跑一个离线示例

```sh
go run ./sdk/examples/call-summary
```

示例从模拟的订单配送咨询中提取摘要。默认使用进程内 HTTP 请求，无需监听端口。成功时最后一行会包含以下 JSON。

```json
{"summary":"客户询问订单送达时间，客服将于明天下午确认配送时间并电话回复。"}
```

查看 [Agent 配置](sdk/examples/call-summary/agent.json) 和 [Go 实现](sdk/examples/call-summary/main.go)，可以看到输入处理、模型调用和结果组装如何串联。用 `go run ./sdk/examples/eino-call-summary` 可以运行同一任务的原生 Eino 示例。

## 用代码开发 Agent

1. 在运行环境中设置 `LUBAN_LLM_BASE_URL` 和 `LUBAN_LLM_API_KEY`。[conf/luban.yaml](conf/luban.yaml) 通过环境变量读取它们。地址填写完整的聊天端点，例如 `https://gateway.example.com/v1/chat/completions`。
2. 将 [chat 的 modelName](agents/chat/agent.json) 改成网关支持的模型名。下面的命令会发起真实模型请求。

```sh
go run . run chat --input '{"userPrompt":"用一句话介绍鲁班。"}'
```

CLI 把 JSON 结果写到标准输出，日志和 Trace 写到标准错误。静态服务启动时不会创建数据库、建表或探测模型网关。启动静态 HTTP 服务时，直接运行 `go run .`，然后在另一个终端调用同一 Agent。

```sh
curl -X POST http://127.0.0.1:8080/luban/ai/agent/chat \
  -H 'Content-Type: application/json' \
  -d '{"userPrompt":"用一句话介绍鲁班。"}'
```

### 新增自己的 Agent

复制 [chat/agent.json](agents/chat/agent.json) 到 `agents/<名称>/agent.json`，修改模型和提示词，重启服务。目录名就是 CLI 和 HTTP 使用的 Agent 标识。纯配置 Agent 无需修改 `server/` 或新增启动入口。

| 想增加的能力 | 示例与登记位置 |
| --- | --- |
| 在模型调用前后执行确定的业务步骤 | [通话摘要函数](agents/callsummary/functions.go) 通过 `RegisterFuncs` 登记，由 [agents/imports.go](agents/imports.go) 引入业务包 |
| 让模型选择何时调用工具 | [字数统计 Tool](agents/summary/tools/count.go) 展示参数与返回值。静态 Agent 通过 `RegisterTools` 登记，再在目标节点的 `tools` 列表中启用 |
| 按需加载 Skill 正文和附件 | [会议纪要配置](agents/summary/agent.json) 绑定 [meeting_notes](agents/summary/skills/meeting_notes/SKILL.md)，模型通过 `read_skill_file` 读取[格式说明](agents/summary/skills/meeting_notes/references/format.md) |
| 让工作台作者使用 Go 实现 | 在 [agents/workbench.go](agents/workbench.go) 加入业务包的 [Register](agents/summary/register.go)，重新构建，再在页面登记和绑定 |

如果要从零新增一个带 Go 函数的 Agent，可按[可运行的示例](docs/ai-development.md#新增静态-agent)操作。

## 启动 Web 工作台

先创建独立的 utf8mb4 MySQL 数据库。首次启动时复制[配置模板](conf/platform.example.yaml)，填写数据库地址、库名和用户名，并通过 `LUBAN_MYSQL_PASSWORD` 提供密码。已有本地配置时请保留原文件。

```sh
cp -n conf/platform.example.yaml conf/platform.local.yaml
# 编辑本地配置并设置数据库密码后执行
go run . platform migrate
go run . platform
```

打开 [本地工作台](http://127.0.0.1:8080/)。默认配置下首次迁移会生成 `conf/luban-admin.token`，用其中的成员凭据登录。两个服务默认都使用 8080 端口，同时运行时请先修改其中一个监听地址。

**首次验证可以只用函数。** 在能力库登记 `normalize_text`，新建 Agent 并选择文本输入，添加该函数节点。输入 `hello    鲁班`，运行后应得到 `hello 鲁班`。函数实现见 [normalize.go](agents/summary/functions/normalize.go)。

### 从一次失败结果开始调试

1. 从运行记录打开 Trace，选择出错的步骤，进入节点调试。已有可用入口时可以复用当时的输入，也可以手填或只运行上游来重建输入。
2. 在同一份草稿中反复修改。可选择只跑此节点、从此处跑到结束、从头跑到此处或完整运行。固定基线后，可以对照前后输出，或把输入存为用例批量验证。
3. 确认结果后点击「保存为版本」。引用了 Skill 草稿时，预览会列出一起保存的内容。**保存版本与切换执行版本是两个操作**，切换或回退请到版本列表完成。

模型调用需要在工作台登记模型，并将网关主机及显式端口加入 `model_gateway_hosts`。附件与文件归档需要私有对象存储。升级已有数据库前请先阅读[迁移与备份说明](docs/public-platform.md#首次启动)。

## 目录与扩展点

| 路径 | 职责 |
| --- | --- |
| [agents/](agents/) | 业务配置、函数、Tool、Skill 和工作台实现清单 |
| [sdk/](sdk/) | Runtime、Eino 编排、模型协议、节点传值及 [HTTP、MQ、Cron 适配](sdk/entrypoint/) |
| [server/](server/) | 静态配置与 Skill 加载、CLI、HTTP 路由和服务生命周期 |
| [internal/app/](internal/app/) | 工作台装配、[页面](internal/app/web/static/)、API、任务执行、存储和 MCP |
| [models/](models/) 与 [router/](router/) | 可选业务数据库连接和通用业务路由 |
| [sql/](sql/) | 统一建表脚本和工作台升级逻辑 |
| [sdk/tracegorm/](sdk/tracegorm/README.md) | 可选 Trace 写入器、Run 表和 20 张 Span 分表 |

部署方可在同一个 `main.go` 的 `platform` 分支按需替换日志、COS、大模型 HTTP 客户端或 GORM 句柄。只替换一项时，其余沿用默认实现。参见[四项可选 Hook](docs/public-platform.md#四项可选-hook)。

## 验证与构建

```sh
make check
node --test sdk/trace-viewer/trace-data.test.js
docker build -t luban .
```

- `make check` 覆盖 Go 格式、模块依赖、普通测试、竞态检测、vet 和构建。MySQL 集成测试需要[单独配置隔离库](docs/public-platform.md#验证)。页面交互需要另行验证。
- [Dockerfile](Dockerfile) 默认启动静态服务。运行工作台还需提供私有配置、可写工作目录和已迁移的数据库。
- 可用 `go run ./sdk/examples/trace-gorm` 生成模拟 Trace 数据，再按[离线查看指南](sdk/trace-viewer/README.md)检查调用过程。
- 请勿提交密钥、本地配置或真实输入输出。凭据处置见 [SECURITY.md](SECURITY.md)。
