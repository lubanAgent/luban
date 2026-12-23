package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lubanAgent/luban/internal/app/mcpclient"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/app/run"
	"gorm.io/gorm"
)

type checkpoint struct {
	TraceRunID                                                                     string          `json:"trace_run_id"`
	NodeUID                                                                        string          `json:"node_uid"`
	VisitNo                                                                        int             `json:"visit_no"`
	RunID                                                                          string          `json:"run_id"`
	AgentID, MemberID                                                              uint64          `json:"-"`
	StepNo                                                                         int             `json:"step_no"`
	SpanID                                                                         string          `json:"span_id"`
	NodeState                                                                      string          `json:"node_state"`
	ReplayState                                                                    string          `json:"replay_state"`
	ReasonCode                                                                     string          `json:"reason_code"`
	CodecVersion                                                                   int             `json:"codec_version"`
	ContractHash, UpstreamHash, InputHash, PayloadCipher, OutputCipher, OutputHash []byte          `json:"-"`
	Meta                                                                           json.RawMessage `json:"meta" gorm:"type:json"`
	CreatedAt                                                                      time.Time       `json:"created_at"`
	ExpiresAt                                                                      time.Time       `json:"expires_at"`
	Input                                                                          json.RawMessage `json:"input,omitempty" gorm:"-"`
	Output                                                                         json.RawMessage `json:"output,omitempty" gorm:"-"`
}

func (cp checkpoint) aad(part string) string {
	return fmt.Sprintf("checkpoint:%s:%d:%d:%s:%s:%s:%d", part, cp.AgentID, cp.MemberID, cp.RunID, cp.TraceRunID, cp.NodeUID, cp.VisitNo)
}

func nodeContract(d store.Definition, uid string) ([]byte, []byte) {
	for i, n := range d.Flow {
		if n.NodeUID == uid {
			return digest([]any{1, n.Type, n.Func, n.FunctionID}), digest(d.Flow[:i])
		}
	}
	return nil, nil
}
func (p *Platform) capture(db *gorm.DB, plan *runPlan, e run.NodeEvent) error {
	r := plan.Row
	cp := checkpoint{RunID: r.RunID, TraceRunID: e.TraceRunID, MemberID: r.MemberID, AgentID: r.AgentID, StepNo: e.StepNo, NodeUID: e.NodeUID, SpanID: e.SpanID, VisitNo: 1, CodecVersion: 1, NodeState: e.State, ExpiresAt: r.ExpiresAt}
	if cp.NodeUID == "" || cp.TraceRunID == "" {
		return store.Invalid("节点身份缺失")
	}
	if e.State == "entered" || e.State == "prepared" {
		cp.ContractHash, cp.UpstreamHash = nodeContract(plan.Config.Definition, e.NodeUID)
		cp.ReplayState, cp.ReasonCode = "unsupported", e.Reason
		cp.Meta = encode(gin.H{"input_bytes": len(e.Input)})
		switch {
		case e.Reason != "":
		case len(e.Input) > 1<<20:
			cp.ReasonCode = "INPUT_TOO_LARGE"
		case len(e.Input) == 0:
			cp.ReasonCode = "NO_ENTRY"
		default:
			var err error
			cp.PayloadCipher, err = p.sealMaterial(cp.aad("in"), e.Input, false)
			if err != nil {
				return err
			}
			cp.InputHash, err = p.signature(e.Input)
			if err != nil {
				return err
			}
			cp.ReplayState = "ready"
		}
		return db.Table(checkpointTable).Create(&cp).Error
	}
	values := map[string]any{"node_state": e.State}
	if len(e.Output) > 0 {
		values["output_hash"] = digest(e.Output)
		if len(e.Output) <= 256<<10 {
			enc, err := p.sealMaterial(cp.aad("out"), e.Output, false)
			if err != nil {
				return err
			}
			values["output_cipher"] = enc
		}
	}
	return db.Table(checkpointTable).Where("trace_run_id=? AND node_uid=? AND visit_no=? AND run_id=?", cp.TraceRunID, cp.NodeUID, cp.VisitNo, r.RunID).Updates(values).Error
}
func checkRows(db *gorm.DB, actor store.Member, id uint64, runID, traceID, node string, visit int) *gorm.DB {
	q := db.Table(checkpointTable).Where("agent_id=? AND member_id=?", id, actor.ID)
	if runID != "" {
		q = q.Where("(run_id=? OR trace_run_id=?)", runID, runID)
	}
	if traceID != "" {
		q = q.Where("trace_run_id=?", traceID)
	}
	if node != "" {
		q = q.Where("node_uid=?", node)
	}
	if visit > 0 {
		q = q.Where("visit_no=?", visit)
	}
	return q
}
func (p *Platform) checkpoints(c *gin.Context) {
	id, ok := number(c, "id")
	if !ok {
		return
	}
	a, db := member(c), p.db(c)
	if _, e := checkParent(db, a, id, 0); e != nil {
		fail(c, e)
		return
	}
	rid, uid := c.Param("run"), c.Query("node_uid")
	visit, _ := strconv.Atoi(c.Query("visit_no"))
	q := checkRows(db, a, id, rid, c.Query("trace_run_id"), uid, visit)
	detail := rid != "" && uid != ""
	if !detail {
		q = q.Omit("payload_cipher", "output_cipher")
	}
	if rid == "" {
		q = q.Where("replay_state='ready' AND expires_at>UTC_TIMESTAMP(6)").Limit(20)
	}
	rows := []checkpoint{}
	if err := q.Order("created_at DESC,step_no DESC").Find(&rows).Error; err != nil {
		fail(c, err)
		return
	}
	for i := range rows {
		cp := &rows[i]
		if !cp.ExpiresAt.After(time.Now()) {
			cp.ReplayState = "expired"
			cp.ReasonCode = "EXPIRED"
			continue
		}
		if !detail {
			continue
		}
		if cp.ReplayState == "ready" {
			var raw json.RawMessage
			if err := p.openMaterial(cp.aad("in"), cp.PayloadCipher, &raw); err != nil {
				fail(c, err)
				return
			}
			cp.Input = safeView(run.EntryValue(raw))
		}
		if len(cp.OutputCipher) > 0 {
			if err := p.openMaterial(cp.aad("out"), cp.OutputCipher, &cp.Output); err != nil {
				fail(c, err)
				return
			}
			cp.Output = safeView(cp.Output)
		}
	}
	c.JSON(200, rows)
}
func safeView(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	return mcpclient.Redact(run.RedactInputURLs(raw, raw))
}

func (p *Platform) debugMaterial(c *gin.Context, db *gorm.DB, item store.Detail, in entryChoice, plan *runPlan, warnings *[]string) (taskMaterial, error) {
	a := member(c)
	r := &plan.Row
	var mat taskMaterial
	uid := ""
	if nodeScope(r.Scope) {
		uid = r.NodeUID
	}
	switch in.Source {
	case "custom":
		mat.Input = in.Value
	case "checkpoint":
		if uid == "" || in.RunID == "" || in.NodeUID != uid || in.TraceRunID == "" || in.VisitNo != 1 {
			return mat, store.Invalid("请选择本节点的具体执行尝试")
		}
		var cp checkpoint
		if err := checkRows(db, a, item.ID, in.RunID, in.TraceRunID, uid, in.VisitNo).Take(&cp).Error; err != nil {
			return mat, err
		}
		if cp.ReplayState != "ready" || !cp.ExpiresAt.After(time.Now()) {
			return mat, expiredMaterial
		}
		contract, upstream := nodeContract(item.Definition, uid)
		if !bytes.Equal(cp.ContractHash, contract) {
			return mat, store.Invalid("节点输入契约已改变，请从上游重跑或手动填写")
		}
		if !bytes.Equal(upstream, cp.UpstreamHash) {
			*warnings = append(*warnings, "上游已变化，本次仍使用历史输入")
		}
		if err := p.openMaterial(cp.aad("in"), cp.PayloadCipher, &mat.Input); err != nil {
			return mat, err
		}
		mat.ReplayRunID = cp.RunID
		r.SourceTraceID = cp.TraceRunID
		r.SourceNodeUID = uid
	case "run":
		if uid != "" || in.RunID == "" {
			return mat, store.Invalid("请选择整单运行记录")
		}
		return p.materialForSubmission(c, item, taskSubmission{ReplayRunID: in.RunID})
	case "case":
		var row trialCase
		err := db.Table(trialCasesTable).Where("id=? AND agent_id=? AND node_uid=? AND owner_id IN ?", in.CaseID, item.ID, uid, []uint64{0, a.ID}).Take(&row).Error
		if err != nil {
			return mat, err
		}
		if uid != "" {
			hash, _ := nodeContract(item.Definition, uid)
			if !bytes.Equal(hash, row.ContractHash) {
				return mat, store.Invalid("用例与当前节点类型不兼容")
			}
		}
		var m caseMaterial
		if err = p.openMaterial(row.scope(), row.Material, &m); err != nil {
			return mat, err
		}
		mat.Input = m.Input
		r.CaseID, r.CaseVersion = row.ID, row.Version
		plan.Config.Expected = m.Expected
	default:
		return mat, store.Invalid("请选择有效的输入来源")
	}
	if uid != "" {
		w, err := run.PlanWindow(item.Definition, r.Scope, r.NodeUID, "")
		if err != nil {
			return mat, err
		}
		w.TrustedEntry = r.SourceTraceID != ""
		funcs, err := p.functionsFor(db, a, w)
		if err != nil {
			return mat, err
		}
		if _, err = w.Input(mat.Input, funcs); err != nil {
			return mat, err
		}
	}
	return mat, nil
}
