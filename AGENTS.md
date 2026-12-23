# 在鲁班仓库中开发

先用 [README](README.md) 确认运行方式，再按 [开发任务指南](docs/ai-development.md) 定位实现与测试。开始前查看 `git status -sb`，保留用户已有修改。以当前分支代码、已有测试及用户明确要求为准。

## 先选改动位置

| 需求 | 起点 |
| --- | --- |
| 新增业务 Agent、Tool、函数、Skill | [agents/](agents/)、[登记示例](agents/summary/register.go) |
| 修改静态 Agent 的 CLI、HTTP 或配置加载 | [server/](server/)、[router/](router/) |
| 修改模型协议、编排、工具调用或 Trace 事件 | [sdk/](sdk/)、[sdk/internal/](sdk/internal/) |
| 修改工作台页面、API、任务生命周期 | [internal/app/web/](internal/app/web/)，前端在 [static/](internal/app/web/static/) |
| 修改节点执行范围或输入恢复 | [window.go](internal/app/run/window.go)、[replay.go](internal/app/run/replay.go)、[observe.go](sdk/observe.go) |
| 修改持久化、迁移或 Trace 存储 | [internal/app/mysql/](internal/app/mysql/)、[sql/](sql/)、[sdk/tracegorm/](sdk/tracegorm/) |

## 修改时保持的约定

- 根目录 [main.go](main.go) 统一分派 CLI、静态 HTTP 服务、工作台和迁移命令。部署适配使用 [现有选项](internal/app/options.go)。日志、COS、模型 HTTP 客户端、GORM 句柄可分别替换。业务 API 客户端归业务包维护。
- 纯配置 Agent 放在 `agents/<agentKey>/agent.json`。静态 Go 实现在 Agent 根包调用 `RegisterFuncs` 或 `RegisterTools`，由 [imports.go](agents/imports.go) 引入。工作台可用的 Go 实现另在 [workbench.go](agents/workbench.go) 登记。两个入口各自管理配置。
- SDK 保持通用。业务提示词、模型地址、私有依赖和部署定制不得写进 SDK。工具的适用场景写在描述里。修改自动提示时覆盖纯文本、业务 Tool、MCP、Skill 有无附件等组合，避免给无关节点追加指令。
- 工作台的自动保存只写草稿。用 `draft_id` 和 `lock_version` 防止旧页面覆盖。正式修订不可变，Agent 与引用的 Skill 联动保存要保持原子性。创建版本、切换执行版本、回退执行版本分别验证。
- 用 `node_uid` 标识节点，显示名称和步骤顺序都可能变化。复用入口时校验成员、资源、执行尝试、节点契约和有效期。已提交任务按冻结的配置执行。核对权限和依赖仍要读取当前状态。
- 对可能写入外部系统的调试调用，保留每次动作的授权、模拟、停止和租约校验。批量验证不能派发真实写入。外部结果未知时先核对下游，不能自动重放。
- 新库结构以 [sql/init.sql](sql/init.sql) 为准，旧库升级同步维护 [schema.go](sql/schema.go) 和迁移校验。保留 Trace Run 表及 20 张 Span 分表的路由兼容性。数据库测试使用独立库。
- 工作台静态页面用原生 JS 模块和 Go embed。改动后重新构建或重启 `go run . platform`。验证非根 `base_path` 下的链接、API 和 Trace 返回路径。

## 验证与交付

1. 先跑改动直接相关的测试。修复问题时尽量用回归用例复现。改动 Go 代码后用 `gofmt` 格式化修改的文件，再运行 `make check`。Trace 查看器另跑 `node --test sdk/trace-viewer/trace-data.test.js`。
2. MySQL 测试按 [验证说明](docs/public-platform.md#验证) 配置。区分已执行、被跳过和未验证的场景。页面修改用浏览器走实际操作路径，模型、工具和对象存储使用替身时注明范围。节点执行可对照[调用计数表](docs/ai-development.md#如何验收单节点调试)。
3. 提交前检查 `git diff --check`、暂存差异和新增文件。不要提交凭据、私有主机名、真实业务样本、运行目录或含用户输入的 Trace。示例使用虚构数据和环境变量，参见 [SECURITY.md](SECURITY.md)。
4. 说明改动的用户路径、验证结果和必要的迁移或重启步骤。涉及共享数据库、外部写入、部署及推送时，遵循用户授权的范围。
