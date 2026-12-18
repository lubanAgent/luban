# Luban Trace 查看页

本页随 SDK 源码维护：[index.html](index.html)。本机打开页面，粘贴业务日志中的 `luban_trace` JSON 行，点击“解析 Trace”，再按 runId 查看可展开的调用树、时间线和节点输入输出。也可选择本地日志文件；普通业务日志行会被跳过。支持一行一个 `TraceEvent`、一行一个包含 `traceEvent` 字段的日志对象，以及完整的 JSON 数组。

页面按最初 Trace 原型保留顶部概览、左侧调用链、右侧节点详情。调用树默认只展示节点名称、类型、状态、耗时以及有来源的 Token；右侧切换“输入”“输出”查看完整 JSON。模型节点的输入和输出 Token 来自业务 `ModelInvoker` 返回的 `ModelResponse.Usage`，SDK 不自行估算。旧日志或网关未返回用量时显示“未提供”；只有部分模型轮次有用量时总数标“部分”。页面顶部按模型名汇总输入、输出和缓存命中 Token。业务适配器可将网关本次实际返回的缓存命中用量映射到可选 `CachedInputTokens`，其中零表示显式上报零，省略表示未知。输入总量已包含缓存命中。

其他模块注册同一个 SDK `TraceWriter`，把 SDK 的版本 1 `TraceEvent` 直接写成 JSON 行，或者放在业务日志的 `traceEvent` 字段中，即可复用。日志外层的 `level`、`module`、`requestId` 等字段只属于业务包装；页面按 `runId` 分组，要求事件本身保留 `spanId`、`parentSpanId` 等 SDK 字段。若模块只输出自己的业务 JSON、没有 `TraceEvent`，页面不会把它自动解释成调用树。

空 Request/Batch 且声明 `Output[T]()` 时，当前模型节点的外层 Agent 事件标记 `status: "skipped"`、`skipReason: "empty_input"`；页面显示“已跳过”及原因。该节点没有实际模型/Tool/Skill span，后续业务函数照常展示。Run 的最终状态仍反映整个执行结果；`parseLogs` 返回的 `skipped` 行数只统计未识别的日志行，与节点的跳过状态不是同一指标。

“查看演示数据”会加载**明确标记的模拟事件**，只供预览布局，不代表真实 Agent 执行结果。页面会提示缺失父节点、重复 spanId 和缺失 Run 根事件，无法判断日志系统是否丢掉了未收到的其他事件。Token 没有来源时显示“未提供”。

新 Trace 事件会把配置 `description` 放在业务函数/Agent 节点上：调用树显示业务描述，下一行保留技术名称，详情保留完整说明。旧日志没有该字段时，可以展开导入区的“附加 Agent 配置 JSON”，粘贴或选择对应的 `luban_agents.json` 后重新解析；配置最外层直接是 appKey，不使用 `agents` 包装层。如果配置里有多个 Agent 且日志缺失 Run 根节点，页面无法判断该用哪个 appKey，须等待完整日志。缺失父节点会显示为明确标记的占位层级，例如 `s_12` 未收到时 Skill 归在其下，但占位不是一次真实执行事件。

父选择 Agent 移交后即结束；子 Agent 与父 Agent 同在外层 flow Agent 节点下，模型/Skill/Tool 在实际执行的 Agent 下。新版 SDK 用 `transferFromSpanId` 表示移交。旧日志若把子 Agent 记在父 Agent 下，页面仅在实际 `transferTo` 和时间顺序均匹配时按同级展示；详情仍显示原始 `parentSpanId` 和展示父级。

调用树会折叠成功且只包含实际 Agent 调用的外层 flow 适配节点：前置检查只显示一次，选择 Agent 与子 Agent 并列。原始事件不会删除，事件总数仍以日志为准；选中实际 Agent 可在详情中展开外层步骤的耗时和输入输出。外层步骤失败或还有其他类型子节点时保持可见，避免遮住错误和独立工作。

离线打开时，页面读取本机粘贴或选择的日志。托管工作台的执行记录可以直接打开同一查看器，由同源 API 校验身份后读取该 Run。在线查看可返回对应版本的执行记录。Trace 可能包含用户消息、Tool 参数、Skill 正文；仅使用授权的测试日志，勿粘贴到公共网站。

解析器离线测试：

```sh
cd sdk/trace-viewer
node --test trace-data.test.js
```
