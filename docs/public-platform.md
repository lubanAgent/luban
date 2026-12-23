# 从源码运行鲁班工作台

根目录只有一个服务入口 [main.go](../main.go)。工作台、API、后台任务和 Trace 查看器随同一 Go 程序构建。页面源文件在 [internal/app/web/static](../internal/app/web/static)，通过 Go embed 打包，修改页面后重新构建即可。原有静态 Agent 服务、CLI 和工作台共用 SDK。

## 首次启动

准备 Go 1.25 或以上版本和独立的 MySQL 库。使用 utf8mb4。初次安装和升级账户需要建表及变更结构的权限，日常运行账户只需访问业务数据和读取表结构。迁移会修改已有结构，升级前请备份。请勿让两个部署共用一个工作台库。

```sh
cp -n conf/platform.example.yaml conf/platform.local.yaml
# 修改本地副本中的 MySQL 地址、库名、用户名，通过环境或挂载文件提供密码
go build -trimpath -o luban .
./luban platform migrate
./luban platform
```

- 可以用 `LUBAN_CONFIG` 指向其他 YAML。默认读取 `conf/platform.local.yaml`。配置中的相对路径从配置文件所在目录解析。`mysql.password_env` 填环境变量名，也可以改用 `password_file`。避免在命令行传入密码。
- `platform migrate` 内嵌并执行 [sql/init.sql](../sql/init.sql)，新库共创建 41 张表，包含 20 张平台表、1 张 Trace Run 表和 20 张 Trace Span 分表。命令会初始化管理员及内置工具。可重复执行。首次安装会在配置目录生成 `luban-admin.token`，也可提前通过 `LUBAN_BOOTSTRAP_TOKEN` 提供至少 32 个字符的随机凭据。已有管理员时重新迁移不会重置凭据。
- 需要单独审批建表时，可在空库中先执行 `mysql --default-character-set=utf8mb4 -u "$DB_USER" -p "$DB_NAME" < sql/init.sql`，之后仍需运行 `./luban platform migrate` 写入版本记录、初始模型、管理员和内置工具。
- 旧库升级前停止写入并备份，直接运行 `./luban platform migrate`。初始化 SQL 只建缺少的表，不会更新已有表结构。升级会保留既有迁移记录，遇到未知版本、校验失败或未处理的旧凭据时会中止。
- v16 升级至 v17 会为 `tblLubanAgentRevisionSkill` 添加 `idx_skill_agent (skill_id, agent_revision_id)`。请在更新服务前执行迁移并预留建索引时间。现有 Agent 修订保持原样，20 张 Trace 明细分表和路由不变。
- v17 升级至 v18 会更新五张原表，分别存储 Agent、Agent 修订、Skill 修订、任务和用例，新增草稿、运行快照与节点检查点三张表。先停写、排空运行中的任务，再备份数据库、主密钥和私有附件。升级期间请勿同时运行旧服务。迁移中断后可用同一版本重试。需要回退时从升级前的备份恢复到独立库，用旧程序验证后切换，保留新库用于核对升级后的写入。
- 默认在 [本地工作台](http://127.0.0.1:8080/) 输入成员凭据登录。当前标签页使用 sessionStorage，退出时清除。API 使用 `Authorization: Bearer <成员凭据>`。仅限本机调试时可在回环地址显式开启 `local_workbench`，该模式下同机浏览器可使用管理员身份。部署到网络时请保持关闭，使用 TLS 和受控访问入口。
- `address` 是 Web 监听地址。`base_path` 是页面和 API 的共同前缀。设为 `/lab` 时访问 `/lab/`，探活为 `/lab/ready`，API 从 `/lab/api/hosted/v1` 开始。`shutdown_timeout` 控制收到退出信号后等待 HTTP 请求的时间。
- 运行账户需要独占可写的 `workspace_root`，目录权限为 0700。模型、MCP 和任务密文需要稳定的主密钥。默认首次使用时在配置目录生成 `luban-model.masterkey`。在只读配置环境提前挂载 `model_master_key_file`，内容为 32 字节随机密钥的 Base64 编码。备份密钥并限制读取权限，丢失密钥将导致历史密文无法解密。
- 首次部署可用 `models` 预置模型名，也可以由管理员在页面登记模型及协议。在 `model_gateway_hosts` 中列出允许访问的精确主机名，显式端口也需匹配。例 `["gateway.example.org:8443"]`。在智能体中填写网关地址和 API Key。OpenAI 工作台支持根地址、`/v1` 和完整的 `/v1/chat/completions` 地址。独立 SDK 按传入的 OpenAI 端点原样发送。MCP 由 `mcp_allowed_hosts` 单独控制。
- 不配置 COS 时可以使用纯文本和函数。附件及需归档文件的任务需要私有桶。示例中的凭据可以改用 `secret_id_file`、`secret_key_file`。不要提交本地凭据、工作目录或包含真实输入的 Trace。

## 模型与修订

工作台在运行模型节点前，按 URL 的主机部分精确检查 `model_gateway_hosts`。例如网关填 `https://gateway.example.com:8443/v1`，则配置中添加以下主机及端口。修改后重启工作台。默认空列表会阻止模型请求，纯函数流程仍可运行。

```yaml
model_gateway_hosts:
  - "gateway.example.com:8443"
```

列表项省略协议和路径。网关 URL 里显式填写端口时，列表项也需要写上相同端口。静态 Agent 的模型连接由 `conf/luban.yaml` 管理。

工作台保存 Agent 正式版本时校验每个模型节点的名称。请先在模型目录登记所用模型，纯函数工作流无需登记模型。模型被当前或历史修订引用后，改名、变更协议或删除会返回 HTTP 409，并提示一个引用它的智能体及修订号。已删除智能体保留的修订也受保护。如需切换协议，请登记新模型并保存新的 Agent 修订。

新修订的 `agent_config` 只在 `flow` 节点中保存模型、提示词、思考程度和轮次上限。旧版 Loop 仍可用顶层字段提交，读取时会还原成单个模型节点。接口继续返回单节点的兼容字段，同时提交两种格式时以 `flow` 为准。编辑旧修订时请同步修改节点内容。

## 开发和验证

1. 新建或从历史版本进入编辑。每个 Agent 和 Skill 各有一份共享草稿，自动保存允许半成品。冲突时先核对不同标签页的修改。只在点击「保存为版本」并确认后生成不可变修订。引用 Skill 草稿时，预览会列出联动保存的内容。
2. 在开发页选中节点，选择单步、从此处到结束、从头至此或完整运行。可以手填、使用用例、复用本人的历史入口，或只运行上游重建输入。在 Trace 中选中对应尝试可回到节点。旧任务没有入口时需要手填或重建。调试不会切换执行版本。
3. 固定基线后修改提示词，对比输出和配置。存用例时检查输入中的敏感信息。默认个人可见。批量验证每批最多 32 份。预期为空时显示待人工判断，文本按完整内容匹配，JSON 对象按指定字段比较。
4. 在开发页调试时，可能有副作用的调用会被拦截。可提供模拟结果，或逐次确认真实调用。批量验证和独立 Skill 试用仅允许模拟此类调用。停止任务无法撤销已经发出的请求，结果未知时先核对下游。正式版本试跑和对外调用仍按原业务逻辑执行。
5. 在版本列表单独切换执行版本。回退只更新指针，在途任务继续使用提交时的配置。历史配置可恢复到草稿。多个 Skill 的历史恢复需要逐一处理，发生冲突时已恢复的草稿仍然保留。

运行快照与节点材料默认保留 14 天，活动任务在结束后重新计算。节点入口最多 1 MiB，比较输出最多 256 KiB，整单输入和补充材料累计限 128 KiB。调试材料清理与历史任务、Trace 和正式修订的留存分别处理。请保管好模型主密钥，丢失后无法解密历史材料。附件按不可变对象和摘要核对，过期或缺失时需要重新提供。

自定义函数依赖额外上下文时，可按已注册的实现名用 `app.WithReplayPolicies` 声明可恢复字段和相对文件路径。提供配套的 Encode 与 Decode 时请设置非空 Version，类型或编码变化时升级 Version。未声明的外部状态需要通过重跑上游或重新准备材料获取。

## 新增 Agent、Tool 和函数

```text
agents/
  workbench.go                工作台可用实现清单
  summary/
    agent.json                静态 Agent 的配置
    functions/normalize.go    工作流函数
    tools/count.go            模型可调用的工具
    register.go               业务包登记
```

**在页面创建的 Agent** 由工作台保存配置和修订，不会在源码目录生成文件。纯页面编排可直接在智能体管理中完成。

**新增 Go 实现** 时复制 [summary 的登记方式](../agents/summary/register.go)，在 `agents/<业务名>/` 下编写实现，在 [agents/workbench.go](../agents/workbench.go) 中调用该包的 `Register`，重新编译。仅工作台使用的扩展包可以省略 `agent.json`，但必须在该包根目录保留 `register.go`，以便[静态加载器](../server/config.go)识别并跳过该目录。函数和工具各自使用全局唯一的实现名，只有允许工作台作者使用的代码才应加入清单。数据库登记决定哪些条目可供当前用户选择和绑定。涉及业务资源的权限校验应由实现本身负责。

1. 无模型试跑。到能力库登记函数，函数标识填 `normalize_text`。创建一个使用文本输入的智能体，添加一个函数节点并选中该函数。保存修订，输入 `hello    鲁班` 试跑，得到 `hello 鲁班`。实现见 [normalize.go](../agents/summary/functions/normalize.go)。
2. 工具调用。在能力库登记 Tool，工具名填 `count_text`，添加字符串输入参数 `text`。在模型节点绑定工具，选择支持工具调用的模型并配置网关。要求模型用工具统计 `鲁班✨` 的 Unicode 码点数。若模型发起调用，在 Trace 中可核对参数和工具返回值 `3`。实现见 [count.go](../agents/summary/tools/count.go)。
3. 修改 Go 代码需重新构建和发布。页面保存的是编排修订，历史修订不会冻结 Go 二进制。需要兼容旧行为时使用版本化的实现名，并保留旧实现。

**静态 Agent** 沿用 `agents/<业务名>/agent.json`、`skills/` 和 [agents/imports.go](../agents/imports.go) 的 SDK 注册流程。`go run .` 和原有 CLI 仍读取 `conf/luban.yaml`。例如 [会议纪要 Skill](../agents/summary/skills/meeting_notes/SKILL.md) 在 [摘要 Agent](../agents/summary/agent.json) 中按目录名绑定。静态配置与工作台数据独立管理，不会自动相互导入。

调试时选择“按 Run ID 重跑”可以复用历史输入。手动指定目标执行版本后，再输入其他版本的 Run ID 会保留手动选择。重跑会创建新记录，原记录不变。

## 模型节点的系统提示词

框架保留节点的业务提示词，并按当前节点实际拥有的能力补充使用说明。普通文本调用、业务 Tool 和正常可用的 MCP 工具不额外添加使用说明。工具的适用场景请写在工具描述中。

- 绑定 Skill 时，提示模型按需调用 `skill` 加载正文。名称和描述列在工具说明中，正文与附件按需读取。
- 节点绑定的 Skill 有附件且 `read_skill_file` 可用时，补充相对路径和读取失败时的处理规则。工作台按绑定的修订判断，其他节点的附件不影响当前节点。
- SDK 使用 `Output[T]()` 且结果提交工具与其他工具并存时，提示模型完成必要调用后单独使用 `__runtime_output` 提交。只有该工具时沿用强制调用。

模型节点输入为空且声明了有效的 `Output[T]()` 时，SDK 会跳过模型请求，将零值传给下一节点并在 Trace 中标记 `skipped`。详见[空输入测试](../sdk/empty_input_test.go)。

工作台已有的 MCP 不可用状态提示和异步任务补充材料协议仍按各自条件生效。

## Skill 附件

两种来源都使用 `skill` 加载正文，用 `read_skill_file` 按需读取文本附件。模型传入 Skill 标识和相对于该 Skill 根目录的文件路径，例如下面的请求。

```json
{"skill_key":"meeting_notes","path":"references/format.md"}
```

- 本地 Agent 在 `agent.json` 的模型节点或子 Agent 上绑定 `"skills": ["meeting_notes"]`，把[附件](../agents/summary/skills/meeting_notes/references/format.md)放在与 `SKILL.md` 同级的 `references/` 下。启动时索引附件路径，发现附件后自动提供工具，无需在 `tools` 中重复声明。新增或重命名文件后重启进程。只在 Skill 目录中放允许模型读取的文件，本地忽略隐藏文件、隐藏目录和符号链接。
- 直接用 Go SDK 注册静态 Skill 时，可用 `files, err := skillfile.NewLocal(os.DirFS(skillDir), ".")` 创建索引，检查错误后赋给 `sdk.Skill.Files`。`skillfile` 的导入路径是 `github.com/lubanAgent/luban/tools/skillfile`。只提供正文的 Skill 不会增加工具。
- 工作台使用已配置的对象存储。把附件上传到对应 Skill 修订，在模型节点绑定该修订并启用 `read_skill_file`。执行时校验权限、版本、大小和摘要，直接读取对象内容，不在项目里生成 Skill 目录。

每次只允许读取当前节点绑定的 Skill。附件须为不超过 1 MiB 的 UTF-8 文本，路径使用正斜杠，不能使用绝对路径、`..` 或入口文件 `SKILL.md`。路径不存在时，工具会返回该 Skill 可选的附件路径。

## 四项可选 Hook

在 [main.go](../main.go) 的 `platform` 分支修改 `luban.New()`。`luban` 是本仓库 `internal/app` 的导入别名。只换日志时，增加 `log/slog` 导入并修改一处构造调用即可。

```go
logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
app, err := luban.New(luban.WithLogger(logger.LogAttrs))
```

也可以组合选项。所有选项均可省略。重复传入同一项、nil 或接口中的空指针会报错。

```go
app, err := luban.New(
    luban.WithLogger(logger.LogAttrs),
    luban.WithCOS(store),
    luban.WithModelHTTPClient(client),
    luban.WithDB(db),
)
```

| 选项 | 默认行为 | 实现约定 |
| --- | --- | --- |
| `WithLogger` | 平台结构化日志写 stderr，按 `log.level` 过滤 | 接收 `func(context.Context, slog.Level, string, ...slog.Attr)`。进程内 Web、Worker、SDK 已创建的 Runtime、默认 log 和 slog 共用最新接收器。独立进程、浏览器和 Trace 存储保持独立。使用并发安全的独立日志实例，回调中调用默认日志会递归。 |
| `WithCOS` | 未配置时禁用附件，配置后用腾讯云 COS | 实现 [Store](../internal/app/skill/files.go) 的 Upload、Read、GetURL、Delete。保留 `cos.bucket`，可去掉地域和凭据。平台生成路径、计算摘要和检查大小。适配器绑定私有桶，限制读取大小，签发短期 HTTPS 链接。 |
| `WithModelHTTPClient` | 使用 SDK 标准 HTTP 客户端，Workflow 支持配置超时 | 实现 `Do(*http.Request) (*http.Response, error)`。仅处理工作台 Loop 和 Workflow 的大模型请求。保留请求上下文、方法、URL、头、正文和原始状态，返回可关闭的 Body。自行设置超时并禁止自动重定向和重试。业务 API、MCP、COS、Web 监听均独立。 |
| `WithDB` | 根据 `mysql` 连接 MySQL | 提供指向工作台库的根 `*gorm.DB`，使用 MySQL、parseTime、utf8mb4 和 UTC 会话。不要传事务或带查询条件的句柄。可省略 `mysql`。迁移和运行使用同一选项，平台派生独立会话，复用外部池。 |

外部传入的资源由调用方初始化并在运行结束后关闭。平台自行创建的连接池和 COS 客户端由平台释放。Hook 的定义和校验见 [options.go](../internal/app/options.go)。业务调用其他服务时请直接在业务包中管理自己的客户端。

## 验证

`make check` 执行格式、依赖、单元测试、竞态、静态检查及构建。`node --test sdk/trace-viewer/trace-data.test.js` 验证 Trace 数据解析。MySQL 集成测试需要先在专用测试库执行迁移，再设置 `LUBAN_TEST_MYSQL_DSN`，包含 `parseTime=true&charset=utf8mb4` 并使用 UTC 会话。测试会创建数据，请勿使用生产库。页面回归可参考[单节点调用计数和用例选择](ai-development.md#如何验收单节点调试)。
