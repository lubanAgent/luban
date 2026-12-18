package web

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"

	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	runtime "github.com/lubanAgent/luban/internal/app/run"
	"gorm.io/gorm"
)

const taskTable = "tblLubanTaskRun"
const taskBusinessType = "hosted_task"
const maxTaskInput = 128 << 10

type taskRun struct {
	ID, AgentID, RevisionNo, MemberID                            uint64
	RunID, Status                                                string
	TurnNo                                                       uint64
	InputCipher, ResultJSON, RequestJSON, TraceIDs, ProgressJSON []byte
	InputPreview, ErrorMsg, TraceWarning                         string
	CreatedAt                                                    time.Time
	DurationNS                                                   int64 `gorm:"column:duration_ns"`
}

type materialRequest struct {
	Question string               `json:"question,omitempty"`
	Fields   []store.MissingField `json:"fields,omitempty"`
}

type taskAnswer struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

type taskMaterial struct {
	Input       json.RawMessage `json:"input"`
	Answers     []taskAnswer    `json:"answers,omitempty"`
	ReplayRunID string          `json:"replay_run_id,omitempty"`
}

func (task taskRun) traces() []string {
	var ids []string
	_ = json.Unmarshal(task.TraceIDs, &ids)
	return ids
}

func (p *Platform) sealTask(runID string, material taskMaterial) ([]byte, error) {
	plain, err := json.Marshal(material)
	if err != nil {
		return nil, err
	}
	if len(plain) > maxTaskInput {
		return nil, store.Invalid("累计任务材料超过 128 KiB")
	}
	return p.sealMaterial("task:"+runID, plain, false)
}

func (p *Platform) sealMaterial(scope string, plain []byte, create bool) ([]byte, error) {
	cipher, err := p.modelCipher(create)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, cipher.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return cipher.Seal(nonce, nonce, plain, []byte(scope)), nil
}

func (p *Platform) openTask(task taskRun) (taskMaterial, error) {
	var material taskMaterial
	err := p.openMaterial("task:"+task.RunID, task.InputCipher, &material)
	return material, err
}

func (p *Platform) openMaterial(scope string, sealed []byte, dest any) error {
	cipher, err := p.modelCipher(false)
	if err != nil {
		return err
	}
	n := cipher.NonceSize()
	if len(sealed) < n {
		return errors.New("invalid encrypted material")
	}
	plain, err := cipher.Open(nil, sealed[:n], sealed[n:], []byte(scope))
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, dest)
}

func safeTaskInput(input json.RawMessage) string {
	var value any
	if json.Unmarshal(input, &value) != nil {
		return ""
	}
	encoded, _ := json.Marshal(value)
	safe := runtime.RedactInputURLs(encoded, encoded)
	var text string
	if json.Unmarshal(safe, &text) == nil {
		return text
	}
	return string(safe)
}

func taskPreview(input json.RawMessage) string {
	original := safeTaskInput(input)
	text := original
	for i := 0; i < 241 && len(text) > 0; i++ {
		_, size := utf8.DecodeRuneInString(text)
		text = text[size:]
	}
	return original[:len(original)-len(text)]
}

func taskRequirements(def store.Definition, input json.RawMessage) ([]store.MissingField, error) {
	if !store.TrialTextSchema(def.InputSchema) {
		if len(input) > maxTaskInput {
			return nil, store.Invalid("任务输入超过 128 KiB")
		}
		return store.MissingTrialFields(def.InputSchema, input)
	}
	_, err := runtime.Input(def, input)
	return nil, err
}

func (p *Platform) submitTask(c *gin.Context) {
	var submission taskSubmission
	if !body(c, &submission) {
		return
	}
	item, ok := p.executionAgent(c, submission.Revision)
	if !ok {
		return
	}
	if !item.Enabled || item.Deleted {
		fail(c, store.Invalid("此智能体已停用或删除"))
		return
	}
	if item.Definition.NeedsModel() && !item.Definition.HasModelKey {
		fail(c, store.Invalid("模型连接尚未配置"))
		return
	}
	material, err := p.materialForSubmission(c, item, submission)
	if err != nil {
		fail(c, err)
		return
	}
	missing, err := taskRequirements(item.Definition, material.Input)
	if err != nil {
		fail(c, err)
		return
	}
	id := "run_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	sealed, err := p.sealTask(id, material)
	if err != nil {
		fail(c, err)
		return
	}
	task := taskRun{RunID: id, AgentID: item.ID, RevisionNo: item.Revision, MemberID: member(c).ID, Status: "queued",
		TurnNo: 1, InputCipher: sealed, InputPreview: taskPreview(material.Input)}
	task.ProgressJSON, _ = json.Marshal(initialTaskProgress(item.Definition, 1))
	if len(missing) > 0 {
		task.Status = "waiting"
		task.RequestJSON, _ = json.Marshal(materialRequest{Fields: missing})
	}
	if err := p.db(c).Table(taskTable).Create(&task).Error; err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"run_id": id, "status": task.Status, "revision": task.RevisionNo})
}

// materialForSubmission reuses only Runs visible to the submitting member and
// belonging to the same Agent. Existing task material stays encrypted at rest.
func (p *Platform) materialForSubmission(c *gin.Context, item store.Detail, submission taskSubmission) (taskMaterial, error) {
	runID := strings.TrimSpace(submission.ReplayRunID)
	if runID == "" {
		return taskMaterial{Input: submission.Input}, nil
	}
	if len(runID) > 64 || len(submission.Input) > 0 {
		return taskMaterial{}, store.Invalid("请在重跑记录和输入新任务中选择一种方式")
	}
	db := p.db(c)
	var source taskRun
	err := db.Table(taskTable).Where("run_id=? AND agent_id=? AND member_id=?", runID, item.ID, member(c).ID).Take(&source).Error
	if err == nil {
		material, err := p.openTask(source)
		if err != nil {
			return taskMaterial{}, err
		}
		material.ReplayRunID = runID
		return material, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return taskMaterial{}, err
	}
	var legacy trialHistoryRow
	err = p.trialRows(c, item).Select("r.run_id,r.request_id").Where("r.run_id=?", runID).Take(&legacy).Error
	if err != nil {
		return taskMaterial{}, err
	}
	payload, err := readTrialPayload(db, legacy.RunID)
	if err != nil {
		return taskMaterial{}, err
	}
	sourceRevision, err := strconv.ParseUint(legacy.RequestID, 10, 64)
	if err != nil || sourceRevision == 0 {
		return taskMaterial{}, store.Invalid("原记录缺少可重跑的版本")
	}
	kind, _ := store.Kind("agents")
	original, err := store.Get(db, kind, member(c), item.ID, sourceRevision)
	if err != nil {
		return taskMaterial{}, err
	}
	raw := json.RawMessage(payload.Input)
	if store.TrialTextSchema(original.Definition.InputSchema) {
		raw, _ = json.Marshal(payload.Input)
	}
	return taskMaterial{Input: raw, ReplayRunID: runID}, nil
}

// The boolean distinguishes an async Run from legacy synchronous Trace IDs.
func (p *Platform) requestTask(c *gin.Context, columns ...string) (*taskRun, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		return nil, false
	}
	var task taskRun
	query := p.db(c).Table(taskTable).Where("run_id=? AND agent_id=? AND member_id=?", c.Param("run"), id, member(c).ID)
	if len(columns) > 0 {
		query = query.Select(columns)
	}
	err = query.Take(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false
	}
	if err != nil {
		fail(c, err)
		return nil, true
	}
	if _, ok := p.trialAgent(c, task.RevisionNo); !ok {
		return nil, true
	}

	return &task, true
}

func (p *Platform) supplementTask(c *gin.Context) {
	task, _ := p.requestTask(c)
	if task == nil {
		if !c.IsAborted() {
			fail(c, store.Missing)
		}
		return
	}
	var submission struct {
		Turn  uint64          `json:"turn"`
		Input json.RawMessage `json:"input"`
	}
	if !body(c, &submission) {
		return
	}
	if task.Status != "waiting" || task.TurnNo != submission.Turn {
		fail(c, store.Problem{Status: 409, Message: "任务状态已更新，请刷新后查看"})
		return
	}
	item, ok := p.trialAgent(c, task.RevisionNo)
	if !ok {
		return
	}
	if !item.Enabled || item.Deleted {
		fail(c, store.Invalid("此智能体已停用或删除"))
		return
	}
	material, err := p.openTask(*task)
	if err != nil {
		fail(c, err)
		return
	}
	var pending materialRequest
	if err := json.Unmarshal(task.RequestJSON, &pending); err != nil {
		fail(c, err)
		return
	}
	if len(pending.Fields) != 0 {
		var original, patch map[string]string
		if json.Unmarshal(material.Input, &original) != nil || json.Unmarshal(submission.Input, &patch) != nil || len(patch) == 0 {
			fail(c, store.Invalid("请填写待补充字段"))
			return
		}
		for key, value := range patch {
			if !slices.ContainsFunc(pending.Fields, func(field store.MissingField) bool { return field.Key == key }) || strings.TrimSpace(value) == "" {
				fail(c, store.Invalid("请填写待补充字段："+key))
				return
			}
			original[key] = value
		}
		material.Input, _ = json.Marshal(original)
	} else {
		var answer string
		if json.Unmarshal(submission.Input, &answer) != nil || strings.TrimSpace(answer) == "" {
			fail(c, store.Invalid("请输入补充材料"))
			return
		}
		material.Answers = append(material.Answers, taskAnswer{Question: pending.Question, Answer: answer})
	}
	missing, err := taskRequirements(item.Definition, material.Input)
	if err != nil {
		fail(c, err)
		return
	}
	sealed, err := p.sealTask(task.RunID, material)
	if err != nil {
		fail(c, err)
		return
	}
	status := "queued"
	var request any
	if len(missing) > 0 {
		status = "waiting"
		payload, _ := json.Marshal(materialRequest{Fields: missing})
		request = payload
	}
	updates := map[string]any{"input_cipher": sealed, "input_preview": taskPreview(material.Input), "status": status,
		"request_json": request, "turn_no": task.TurnNo + 1}
	if status == "queued" {
		updates["status"] = "queued"
		updates["progress_json"], _ = json.Marshal(initialTaskProgress(item.Definition, len(task.traces())+1))
	}
	result := p.db(c).Table(taskTable).Where("id=? AND status=? AND turn_no=?", task.ID, "waiting", task.TurnNo).Updates(updates)
	if result.Error != nil {
		fail(c, result.Error)
		return
	}
	if result.RowsAffected != 1 {
		fail(c, store.Problem{Status: 409, Message: "任务状态已更新，请刷新后查看"})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"run_id": task.RunID, "status": status})
}

func (p *Platform) taskProgress(c *gin.Context) {
	task, _ := p.requestTask(c, "revision_no", "status", "progress_json")
	if task == nil {
		if !c.IsAborted() {
			fail(c, store.Missing)
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": task.Status, "progress": json.RawMessage(task.ProgressJSON)})
}

func (p *Platform) respondTaskResult(c *gin.Context) bool {
	task, exists := p.requestTask(c)
	if task == nil {
		return exists
	}
	item, ok := p.trialAgent(c, task.RevisionNo)
	if !ok {
		return true
	}
	row := trialHistoryRow{RunID: task.RunID, AgentID: task.AgentID, AgentName: item.Name,
		RequestID: strconv.FormatUint(task.RevisionNo, 10), StartedAt: task.CreatedAt, DurationNS: task.DurationNS, Status: task.Status}
	usage, err := trialTaskUsage(p.db(c), task.traces())
	if err != nil {
		fail(c, err)
		return true
	}
	row.TokenUsage = usage
	// Read the persisted material, but do not expose credentials in signed input URLs.
	material, err := p.openTask(*task)
	if err != nil {
		fail(c, err)
		return true
	}
	output, refs := task.output()
	c.JSON(http.StatusOK, gin.H{"run": row, "input": safeTaskInput(material.Input), "answers": material.Answers,
		"output": output, "artifacts": artifactLinks(refs), "error": task.ErrorMsg, "request": json.RawMessage(task.RequestJSON),
		"progress": json.RawMessage(task.ProgressJSON), "replay_run_id": material.ReplayRunID, "turn": task.TurnNo, "traces": task.traces(), "trace_warning": task.TraceWarning})
	return true
}
