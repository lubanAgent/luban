package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/app/run"
	sdk "github.com/lubanAgent/luban/sdk"
	"github.com/lubanAgent/luban/sdk/tracegorm"
	"gorm.io/gorm"
)

const trialService = "luban-hosted-trial"

func (p *Platform) mountRuns(api *gin.RouterGroup) {
	p.mountDebug(api)
	api.GET("/runs", p.allTrialHistory)
	api.PUT("/agents/:id/execution-revision", p.setExecutionRevision)
	api.POST("/agents/:id/runs", p.startTrial)
	api.POST("/agents/:id/tasks", p.submitTask)
	api.POST("/agents/:id/revisions/:rev/runs", p.startTrial)
	api.POST("/agents/:id/revisions/:rev/tasks", p.submitTask)
	api.POST("/agents/:id/runs/:run/supplement", p.supplementTask)
	api.GET("/agents/:id/runs", p.trialHistory)
	api.GET("/agents/:id/replay-runs", p.replayRuns)
	api.GET("/agents/:id/runs/:run", p.trialTrace)
	api.GET("/agents/:id/runs/:run/result", p.trialResult)
	api.GET("/agents/:id/runs/:run/progress", p.taskProgress)
	api.GET("/agents/:id/runs/:run/artifacts/:index", p.taskArtifact)
}

func (p *Platform) trialAgent(c *gin.Context, rev uint64) (store.Detail, bool) {
	id, ok := number(c, "id")
	if !ok {
		return store.Detail{}, false
	}
	k, _ := store.Kind("agents")
	item, err := store.Get(p.db(c), k, member(c), id, rev)
	if err != nil {
		fail(c, err)
		return item, false
	}
	return item, true
}

type execution struct {
	Artifacts    []sdk.Artifact `json:"-"`
	RunID        string         `json:"run_id"`
	Output       any            `json:"output"`
	Revision     uint64         `json:"revision,omitempty"`
	Expected     string         `json:"-"`
	Simulated    bool           `json:"simulated,omitempty"`
	TraceWarning string         `json:"trace_warning,omitempty"`
	Error        string         `json:"error,omitempty"`
}

type taskSubmission struct {
	Input       json.RawMessage `json:"input"`
	Revision    *uint64         `json:"revision"`
	ReplayRunID string          `json:"replay_run_id"`
}

func (p *Platform) setExecutionRevision(c *gin.Context) {
	id, ok := number(c, "id")
	if !ok {
		return
	}
	var input struct {
		Epoch    *uint64 `json:"execution_epoch"`
		Revision uint64  `json:"revision"`
	}
	if !body(c, &input) {
		return
	}
	if input.Revision == 0 {
		fail(c, store.Invalid("请选择有效的执行版本"))
		return
	}
	if err := store.SetExecutionIfCurrent(p.db(c), member(c), id, input.Revision, input.Epoch); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (p *Platform) executionAgent(c *gin.Context, requested *uint64) (store.Detail, bool) {
	if requested != nil && *requested == 0 {
		fail(c, store.Invalid("版本必须为正整数"))
		return store.Detail{}, false
	}
	if c.Param("rev") != "" {
		revision, ok := number(c, "rev")
		if !ok {
			return store.Detail{}, false
		}
		if requested != nil && *requested != revision {
			fail(c, store.Invalid("请求体版本与路径版本不匹配"))
			return store.Detail{}, false
		}
		return p.trialAgent(c, revision)
	}
	if requested != nil {
		return p.trialAgent(c, *requested)
	}
	id, ok := number(c, "id")
	if !ok {
		return store.Detail{}, false
	}
	item, err := store.GetExecutionAgent(p.db(c), member(c), id)
	if err != nil {
		fail(c, err)
		return store.Detail{}, false
	}
	return item, true
}

func (p *Platform) startTrial(c *gin.Context) {
	var submission taskSubmission
	if !body(c, &submission) {
		return
	}
	if submission.ReplayRunID != "" {
		fail(c, store.Invalid("请通过异步任务接口重跑"))
		return
	}
	item, ok := p.executionAgent(c, submission.Revision)
	if !ok {
		return
	}
	plan, _, err := newPlan(p.db(c), member(c), item, debugSubmission{Config: configChoice{Source: "revision"}}, "execute", nil)
	if err != nil {
		fail(c, err)
		return
	}
	reply, err := p.executeTrial(c.Request.Context(), member(c), item, submission.Input, "agent_trial", nil, plan, taskRun{})
	if err != nil {
		if reply.RunID == "" {
			fail(c, err)
			return
		}
		reply.Error = err.Error()
		c.JSON(http.StatusBadGateway, reply)
		return
	}
	c.JSON(http.StatusOK, reply)
}

func (p *Platform) functionsFor(db *gorm.DB, actor store.Member, w *run.Window) (map[string]any, error) {
	functions := make(map[string]any)
	bindings := make(map[string]uint64)
	for _, step := range w.Definition.Flow {
		if step.Type != "function" {
			continue
		}
		binding, err := store.GetWorkflowFunction(db, actor, step.FunctionID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		if errors.Is(err, gorm.ErrRecordNotFound) || !binding.Enabled || binding.FunctionKey != step.Func {
			return nil, store.Invalid("Workflow 函数未绑定、停用或不可用：" + step.Func)
		}
		if previous, exists := bindings[step.Func]; exists && previous != binding.ID {
			return nil, store.Invalid("Workflow 中同名函数须绑定同一条登记：" + step.Func)
		}
		impl := p.WorkflowFunctions[binding.ImplRef]
		if impl == nil {
			return nil, store.Invalid("Workflow 函数尚未部署：" + step.Func)
		}
		functions[step.Func] = impl
		w.ReadOnlyFunctions[step.Func] = binding.ImplRef == "normalize_text"
		if policy, ok := p.ReplayPolicies[binding.ImplRef]; ok {
			w.ReplayPolicies[step.Func] = policy
		}
		bindings[step.Func] = binding.ID
	}
	return functions, nil
}

func (p *Platform) executeTrial(ctx context.Context, actor store.Member, item store.Detail, raw json.RawMessage, businessType string, progress *progressTracker, plan *runPlan, task taskRun) (execution, error) {

	if !item.Enabled || item.Deleted {
		return execution{}, store.Invalid("此智能体已停用或删除")
	}
	db := p.DB.WithContext(ctx)
	d := item.Definition
	var w *run.Window
	var err error
	if plan == nil {
		plan, w, err = newPlan(db, actor, item, debugSubmission{Config: configChoice{Source: "revision"}}, "execute", nil)
		if err == nil {
			plan.Row.RunID = task.RunID
			plan.Row.ExpiresAt = time.Now().UTC().Add(materialTTL)
		}
	} else {
		w, err = plan.window(db, actor, d)
	}
	if err != nil {
		return execution{}, err
	}
	w.TrustedEntry = plan.Row.SourceTraceID != ""
	d = w.Definition
	functions, err := p.functionsFor(db, actor, w)
	if err != nil {
		return execution{}, err
	}
	if next := plan.Config.PrepareEntryFor; next != "" {
		for _, n := range item.Definition.Flow {
			if n.NodeUID == next && n.Type == "function" {
				binding, e := store.GetWorkflowFunction(db, actor, n.FunctionID)
				if e != nil {
					return execution{}, e
				}
				if policy, ok := p.ReplayPolicies[binding.ImplRef]; ok {
					w.ReplayPolicies[n.Func] = policy
				}
			}
		}
	}
	input, err := w.Input(raw, functions)
	raw = run.EntryValue(raw)

	if err != nil {
		return execution{}, err
	}
	var key string
	var models []store.Model
	if d.NeedsModel() {
		key, err = p.modelKey(d)
		if err != nil {
			return execution{}, err
		}
		u, err := url.Parse(d.BaseURL)
		// Every gateway must match the deployment’s exact host and port.
		if err != nil || !slices.Contains(p.GatewayHosts, u.Host) {
			return execution{}, store.Invalid("请在部署的 model_gateway_hosts 中允许此模型网关")
		}
		models, err = store.ListModels(db)
		if err != nil {
			return execution{}, err
		}
	}
	skills := w.Skills(plan.Config.Skills)
	actorID := strconv.FormatUint(actor.ID, 10)
	writer, err := tracegorm.New(ctx, p.DB, tracegorm.Options{Service: trialService, Metadata: func(*gin.Context) tracegorm.Metadata {
		return tracegorm.Metadata{BusinessType: businessType, BusinessID: actorID, RequestID: strconv.FormatUint(item.Revision, 10)}
	}})
	if err != nil {
		return execution{}, err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = writer.Close(ctx)
	}()
	tools, err := run.TrialTools(db, actor, d, p.Objects, p.mcpClient(), p.WorkflowTools, skills...)
	if err != nil {
		return execution{}, err
	}
	if progress != nil {
		progress.setToolNames(tools.DisplayNames)
		ctx = sdk.ObserveProgress(ctx, progress.observe)
	}
	var artifactStore sdk.ArtifactStore
	if businessType == taskBusinessType {
		artifactStore, _ = p.Objects.(sdk.ArtifactStore)
	}
	rt, err := run.Build(d, models, key, skills, run.ProtectInputURLs(writer, raw), tools, functions, p.WorkflowModelTimeout, sdk.Options{HTTPDoer: p.ModelHTTP, WorkspaceRoot: p.WorkspaceRoot, ArtifactStore: artifactStore})
	if err != nil {
		return execution{}, err
	}
	timeout := 2 * time.Minute
	if d.Mode == "workflow" && p.WorkflowModelTimeout > 0 {
		for _, step := range d.Flow {
			if step.Type == "model" {
				timeout += p.WorkflowModelTimeout
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	trial := &gin.Context{}
	if err := sdk.BindContext(trial, ctx); err != nil {
		return execution{}, err
	}
	actions := actionGate{p: p, task: task, plan: plan, actor: actor}
	if plan.Row.Channel != "execute" {
		w.Authorize = actions.dispatch
	}
	captureWarning := ""
	w.Observe = func(e run.NodeEvent) error {
		if plan.Row.RunID == "" {
			plan.Row.RunID = e.TraceRunID
			if err := plan.freeze(p, taskMaterial{Input: raw}, true); err != nil || db.Table(snapshotTable).Create(&plan.Row).Error != nil {
				captureWarning = "本次运行快照未保存"
				return nil
			}
		}
		if captureWarning != "" {
			return nil
		}
		var err error
		if task.ID == 0 {
			err = p.capture(db, plan, e)
		} else {
			err = withLease(db, task, func(tx *gorm.DB) error { return p.capture(tx, plan, e) })
			if errors.Is(err, store.Conflict) {
				return err
			}
		}
		if err != nil {
			if plan.Row.Channel != "execute" {
				return store.Invalid("节点入口或结果保存失败")
			}
			captureWarning = "节点入口未完整保存"
		}
		return nil
	}
	result, runErr := w.Execute(trial, rt, item.ResourceKey, input)
	flush, cancelFlush := context.WithTimeout(context.Background(), 5*time.Second)
	flushErr := writer.Close(flush)
	cancelFlush()
	reply := execution{Expected: plan.Config.Expected, TraceWarning: captureWarning, Simulated: actions.simulated.Load(), Artifacts: sdk.Artifacts(trial), RunID: sdk.RunID(trial), Output: result, Revision: item.Revision}
	if flushErr != nil || writer.Stats().Rejected > 0 {
		reply.TraceWarning = "执行过程未完整保存"
	}
	return reply, runErr
}

func (p *Platform) trialRows(c *gin.Context, item store.Detail) *gorm.DB {
	return p.memberTrialRows(c).Where("r.agent_key=?", item.ResourceKey)
}

func (p *Platform) memberTrialRows(c *gin.Context) *gorm.DB {
	actor := member(c).ID
	legacy := p.db(c).Table("tblLubanTraceRun").
		Select("id,run_id,agent_key,request_id,status,started_at,duration_ns,error_msg,NULL AS task_trace_ids,'' AS input_preview,'full' AS scope,'' AS node_uid,'' AS config_hash").
		Where("service=? AND business_type=? AND business_id=? AND deleted=0", trialService, "agent_trial", strconv.FormatUint(actor, 10))
	channel := "execute"
	if c.Query("channel") == "debug" && strings.HasSuffix(c.FullPath(), "/agents/:id/runs") {
		channel = "debug"
		legacy = legacy.Where("1=0")
	}
	tasks := p.db(c).Table(taskTable+" t").Joins("JOIN tblLubanAgent a ON a.id=t.agent_id").Joins("LEFT JOIN tblLubanRunSnapshot snap ON snap.run_id=t.run_id").Where("t.channel=?", channel).
		Select("t.id,t.run_id,a.agent_key,CAST(t.revision_no AS CHAR) AS request_id,t.status,t.created_at AS started_at,t.duration_ns,t.error_msg,COALESCE(t.trace_ids,JSON_ARRAY()) AS task_trace_ids,t.input_preview,COALESCE(snap.scope,'full') AS scope,COALESCE(snap.node_uid,'') AS node_uid,COALESCE(LOWER(HEX(snap.config_hash)),'') AS config_hash").
		Where("t.member_id=?", actor)
	return p.db(c).Table("(? UNION ALL ?) AS r", legacy, tasks)
}

type trialHistoryRow struct {
	Scope        string          `json:"scope,omitempty"`
	NodeUID      string          `json:"node_uid,omitempty"`
	ConfigHash   string          `json:"config_hash,omitempty"`
	TaskTraceIDs []byte          `gorm:"column:task_trace_ids" json:"-"`
	AgentID      uint64          `json:"agent_id,omitempty"`
	AgentName    string          `json:"agent_name,omitempty"`
	RunID        string          `json:"run_id"`
	RequestID    string          `json:"revision"`
	Status       string          `json:"status"`
	StartedAt    time.Time       `json:"started_at"`
	DurationNS   int64           `gorm:"column:duration_ns" json:"duration_ns"`
	ErrorPreview string          `json:"error_preview,omitempty"`
	InputPreview string          `gorm:"column:input_preview" json:"input_preview,omitempty"`
	TokenUsage   trialTokenUsage `gorm:"-" json:"token_usage"`
}

func (p *Platform) trialHistory(c *gin.Context) {
	id, ok := number(c, "id")
	if !ok {
		return
	}
	res, err := checkParent(p.db(c), member(c), id, 0)
	if err != nil {
		fail(c, err)
		return
	}
	item := store.Detail{Resource: res}
	const maxLimit = 30
	limit := uint64(maxLimit)
	if c.Query("limit") != "" {
		var err error
		limit, err = positiveQuery(c, "limit", "记录条数")
		if err != nil {
			fail(c, err)
			return
		}
		if limit > maxLimit {
			fail(c, store.Invalid("最多返回 30 条记录"))
			return
		}
	}
	rows, _, err := loadTrialHistory(p.db(c), p.trialRows(c, item), "", 1, int(limit))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, rows)
}

func loadTrialHistory(db, query *gorm.DB, extraColumns string, page, pageSize int) ([]trialHistoryRow, bool, error) {
	rows := []trialHistoryRow{}
	err := query.Select("r.run_id,r.request_id,r.status,r.started_at,r.duration_ns,r.task_trace_ids,r.input_preview,r.scope,r.node_uid,r.config_hash,LEFT(r.error_msg,160) AS error_preview" + extraColumns).
		Order("r.started_at DESC,r.id DESC,r.run_id DESC").Offset((page - 1) * pageSize).Limit(pageSize + 1).Find(&rows).Error
	if err != nil {
		return nil, false, err
	}
	hasMore := len(rows) > pageSize
	if hasMore {
		rows = rows[:pageSize]
	}
	err = addTrialTraceSummaries(db, rows)
	return rows, hasMore, err
}

func (p *Platform) authorizedTrialRun(c *gin.Context) (trialHistoryRow, bool) {
	item, ok := p.trialAgent(c, 0)
	if !ok {
		return trialHistoryRow{}, false
	}
	var row trialHistoryRow
	if err := p.trialRows(c, item).Select("run_id,request_id,status,started_at,duration_ns").
		Where("run_id=?", c.Param("run")).Take(&row).Error; err != nil {
		fail(c, err)
		return trialHistoryRow{}, false
	}
	row.AgentName = item.Name
	return row, true
}

func (p *Platform) trialResult(c *gin.Context) {
	if p.respondTaskResult(c) {
		return
	}
	row, ok := p.authorizedTrialRun(c)
	if !ok {
		return
	}
	payload, err := readTrialPayload(p.db(c), row.RunID)
	if err != nil {
		fail(c, err)
		return
	}
	rows := []trialHistoryRow{row}
	if err := addTrialTraceSummaries(p.db(c), rows); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"input": payload.Input, "output": payload.Output, "error": payload.Error, "run": rows[0]})
}

type trialPayload struct {
	Input  string
	Output json.RawMessage
	Error  string
}

func readTrialPayload(db *gorm.DB, runID string) (trialPayload, error) {
	var root struct{ EventJSON string }
	if err := db.Table(tracegorm.SpanTable(runID)).Select("event_json").
		Where("run_id=? AND kind=? AND deleted=0", runID, "run").Take(&root).Error; err != nil {
		return trialPayload{}, err
	}
	var event struct {
		Input  sdk.Request
		Output json.RawMessage
		Error  string
	}
	if err := json.Unmarshal([]byte(root.EventJSON), &event); err != nil {
		return trialPayload{}, err
	}
	payload := trialPayload{Output: event.Output, Error: event.Error}
	if len(event.Input.Messages) > 0 && len(event.Input.Messages[0].Content) > 0 {
		payload.Input = event.Input.Messages[0].Content[0].Text
	}
	return payload, nil
}

func (p *Platform) trialTrace(c *gin.Context) {
	if task, exists := p.requestTask(c); exists {
		if task == nil {
			return
		}
		attempt := c.Query("attempt")
		traces := task.traces()
		if attempt == "" && len(traces) > 0 {
			attempt = traces[len(traces)-1]
		}
		if attempt == "" || !slices.Contains(traces, attempt) {
			c.JSON(http.StatusOK, []json.RawMessage{})
			return
		}
		p.writeTrialTrace(c, attempt)
		return
	}
	row, ok := p.authorizedTrialRun(c)
	if !ok {
		return
	}
	p.writeTrialTrace(c, row.RunID)
}

func (p *Platform) writeTrialTrace(c *gin.Context, id string) {
	var events []string
	if err := p.db(c).Table(tracegorm.SpanTable(id)).Where("run_id=? AND deleted=0", id).Order("started_at,id").Pluck("event_json", &events).Error; err != nil {
		fail(c, err)
		return
	}
	out := make([]json.RawMessage, 0, len(events))
	for _, event := range events {
		out = append(out, json.RawMessage(event))
	}
	c.JSON(http.StatusOK, out)
}
