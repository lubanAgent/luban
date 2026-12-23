# 鲁班开发任务指南

这份指南供开发者和 AI 编程助手按任务查阅。先确认需求作用于静态 Agent、工作台，还是两者共用的 SDK。两条运行路径见 [README](../README.md)，仓库约定见 [AGENTS.md](../AGENTS.md)。

## 新增静态 Agent

下面用一个只整理空白字符的 `tidy` Agent 验证输入绑定、包注册和 CLI。它只执行 Go 函数，不需要修改 `main.go`、`server/` 或数据库。

**第一步**　创建 `agents/tidy/agent.json`。目录名是 Agent 标识，文件名为单数 `agent.json`。

```json
{
  "description": "将多余空白整理为单个空格",
  "flow": [{"func": "Normalize"}]
}
```

**第二步**　创建 `agents/tidy/functions.go`。第一个节点接收 `Input`，调用方按其中的 JSON 字段传参。

```go
package tidy

import (
    "strings"

    "github.com/gin-gonic/gin"
    luban "github.com/lubanAgent/luban/sdk"
)

type Input struct {
    Text string `json:"text"`
}

func Normalize(_ *gin.Context, in Input) string {
    return strings.Join(strings.Fields(in.Text), " ")
}

func init() {
    luban.RegisterFuncs(Normalize)
}
```

**第三步**　在 [agents/imports.go](../agents/imports.go) 保留已有导入，追加下面的导入声明。

```go
import _ "github.com/lubanAgent/luban/agents/tidy"
```

`RegisterFuncs` 根据调用包确定 Agent 归属。请从 `agents/tidy` 包直接调用，使用命名的包级函数。函数代码可以按职责拆到子目录，登记调用仍需留在 Agent 根包。

**第四步**　在仓库根目录执行。静态服务启动时会扫描所有 Agent，并解析它们需要的模型连接。原仓库还包含模型示例，下面只为这次纯函数调用提供本机占位配置。

```sh
gofmt -w agents/tidy/functions.go agents/imports.go
LUBAN_LLM_BASE_URL=http://127.0.0.1:1/v1/chat/completions \
LUBAN_LLM_API_KEY=offline-placeholder \
go run . run tidy --input '{"text":"hello    鲁班"}'
```

标准输出应为 JSON 字符串 `"hello 鲁班"`。CLI 的输入由首节点类型决定。若首节点改成模型，通常使用 `{"userPrompt":"hello"}` 或 `messages` 格式。参见 [输入解码](../sdk/input.go) 和 [通话摘要示例](../agents/callsummary/functions.go)。

## 增加 Tool、函数或 Skill

| 需求 | 静态 Agent | 工作台 |
| --- | --- | --- |
| 每次都执行的步骤 | 用 `RegisterFuncs` 登记，在 `flow` 中按函数名引用 | 加入函数清单，在能力库登记后添加函数节点 |
| 模型自主选择的工具 | 用 `RegisterTools` 登记，将工具名放入使用它的模型节点的 `tools` | 加入工具清单，登记输入参数，在目标模型节点绑定 |
| 按需加载的指令和资料 | `agents/<名称>/skills/<标识>/SKILL.md` 和同目录下的附件，节点的 `skills` 填标识 | 由工作台保存 Skill 草稿、版本和附件，按需绑定草稿或固定版本 |

在工作台复用上面的函数时，可参考 [summary/register.go](../agents/summary/register.go) 暴露 `Register`，再由 [agents/workbench.go](../agents/workbench.go) 组装。先核对首节点输入类型，工作台的文本输入示例 [Normalize](../agents/summary/functions/normalize.go) 接收 `sdk.Request`，与上面的 `Input` 不同。仅工作台使用的包可省略 `agent.json`，但要保留包根目录下的 `register.go`，[静态加载器](../server/config.go) 据此跳过该目录。新增 Go 实现后重新构建，已保存的编排版本不会固定旧二进制。

为模型写清 Tool 的用途、参数和副作用。Skill 使用 `skill` 读取正文，通过 `read_skill_file` 读取当前节点可访问的附件。`references/format.md` 只是示例文件名。增加附件时要同时验证正文可用、正确附件可读、越权路径被拒绝。详见 [Skill 附件](public-platform.md#skill-附件)。

## 修改工作台

页面代码通过 Go embed 发布。改动 JS 或 CSS 后重新启动 `go run . platform`，再用新进程验证。不要把正在运行的旧进程当成本次构建。

| 用户遇到的问题 | 从哪里查起 | 回归时核对 |
| --- | --- | --- |
| 自动保存丢失或覆盖别人的编辑 | [编辑会话](../internal/app/web/static/draft.js) → [草稿 API](../internal/app/web/draft.go) → [数据层](../internal/app/mysql/draft.go) | 刷新后保留，旧标签页收到冲突，连续编辑不增加正式版本 |
| 联动保存产生重复版本 | [预览和提交](../internal/app/mysql/draft_publish.go) → [版本列表](../internal/app/web/static/revision-list.js) | 同一提交重试只保存一次，子修订写入后父修订失败应整体回滚，执行指针不变 |
| 节点执行范围或入口有误 | [调试面板](../internal/app/web/static/debug-panel.js) → [计划与提交](../internal/app/web/debug.go) → [范围规划](../internal/app/run/window.go) → [观察接口](../sdk/observe.go) | 实际调用顺序、节点输入、原步骤号和 Trace 一致 |
| 历史输入无法复用 | [快照](../internal/app/web/snapshot.go)、[节点检查点](../internal/app/web/checkpoint.go)、[入口恢复](../internal/app/run/replay.go) | 对应成员、Agent、执行尝试和节点，材料过期或缺失时提供手填或重建路径 |
| 停止后仍写回，或外部动作重复执行 | [任务执行](../internal/app/web/task_worker.go)、[动作确认](../internal/app/web/debug_action.go) | 旧租约失效，旧批准不能用于新动作，外部结果未知时停止自动重试 |
| 批量对照显示不一致 | [用例](../internal/app/web/trial_cases.go)、[结果](../internal/app/web/tasks.go)、[调试面板](../internal/app/web/static/debug-panel.js) | 用例版本、输入、实际运行范围、模拟标记和预期结果分别核对 |

### 如何验收单节点调试

用能记录每个步骤实际调用次数的四节点流程 `A → B → C → D`，选中 B。单步和向后运行时给 B 一份有效入口。每个节点只发起一次调用，关闭自动重试，避免把模型内部的多轮工具调用算作多次节点访问。

| 操作 | 预期执行 | A / B / C / D 次数 |
| --- | --- | --- |
| 只跑此节点 | B | 0 / 1 / 0 / 0 |
| 从此处跑到结束 | B → C → D | 0 / 1 / 1 / 1 |
| 从头跑到此处 | A → B | 1 / 1 / 0 / 0 |
| 完整运行 | A → B → C → D | 1 / 1 / 1 / 1 |
| 先跑到上一步并带入结果 | A，准备 B 的入口 | 1 / 0 / 0 / 0 |

记录每次 Run ID，核对真实调用与模拟调用。再修改 B 的提示词，复用相同输入并固定基线。保存版本前检查修订数量，保存后单独验证执行版本切换与回退。

## 选择验证命令

```sh
# 静态加载、注册与 SDK
go test -count=1 ./server ./sdk ./tools/skillfile

# 节点范围、输入恢复与工作台
go test -count=1 ./internal/app/run ./internal/app/web ./internal/app/mysql ./sql

# Trace 数据解析
node --test sdk/trace-viewer/trace-data.test.js

# 全仓 Go 检查
make check
```

未设置 `LUBAN_TEST_MYSQL_DSN` 时部分集成测试会跳过。需要数据库时先在专用测试库执行 [迁移](public-platform.md#首次启动)，确保测试 DSN 指向同一隔离库。用以下命令查看实际执行和跳过的用例。

```sh
go test -v -count=1 ./internal/app/mysql ./internal/app/web ./internal/app/run \
  -run 'TestLinkedPublishRollsBackChildOnFailure|TestDebugSnapshotLifecycle|TestSkillFileUsesPinnedObject'
```

浏览器验证需另行执行。说明使用的构建、测试数据、外部依赖替身和未覆盖项。报告中只保留脱敏证据。
