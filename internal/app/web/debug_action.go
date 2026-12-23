package web

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/app/run"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Only one of the two workers may wait on a human. Batch runs never wait.
var waitingForDecision = make(chan struct{}, 1)

type actionGate struct {
	p         *Platform
	task      taskRun
	actor     store.Member
	plan      *runPlan
	mu        sync.Mutex
	serial    int
	simulated atomic.Bool
}
type pendingAction struct {
	Kind      string          `json:"kind"`
	ID        string          `json:"action_id"`
	TraceID   string          `json:"trace_id"`
	NodeUID   string          `json:"node_uid"`
	Name      string          `json:"name"`
	Operation string          `json:"operation"`
	Input     json.RawMessage `json:"input"`
	Grant     string          `json:"grant_hash"`
	State     string          `json:"state"`
	Expires   int64           `json:"expires_unix"`
	Call      int             `json:"call"`
	Output    []byte          `json:"output,omitempty"`
}

func readAction(b []byte) (d pendingAction) {
	if json.Unmarshal(b, &d) != nil || d.Kind != "action" {
		return pendingAction{}
	}
	return d
}
func actionPreview(b []byte) any {
	d := readAction(b)
	if d.State != "pending" || d.Expires <= time.Now().Unix() {
		return nil
	}
	return gin.H{"action_id": d.ID, "name": d.Name, "kind": d.Operation, "input": d.Input, "state": d.State, "expires_unix": d.Expires, "node_uid": d.NodeUID}
}
func (p *Platform) checkLease(ctx context.Context, t taskRun) error {
	var n int64
	if err := p.ownedTask(ctx, t.ID, t.LeaseToken).Count(&n).Error; err != nil {
		return err
	}
	if n != 1 {
		return store.Conflict
	}
	return nil
}

// Serialize each checkpoint and decision with cancellation and lease recovery.
func withLease(db *gorm.DB, task taskRun, fn func(*gorm.DB) error) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var row taskRun
		err := tx.Table(taskTable).Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id=? AND status='running' AND lease_token=? AND lease_until>UTC_TIMESTAMP(6)", task.ID, task.LeaseToken).Take(&row).Error
		if err == gorm.ErrRecordNotFound {
			return store.Conflict
		}
		if err != nil {
			return err
		}
		return fn(tx)
	})
}
func lockRun(tx *gorm.DB, id uint64) (taskRun, error) {
	var t taskRun
	err := tx.Table(taskTable).Clauses(clause.Locking{Strength: "UPDATE"}).Select("id,agent_id,run_id,member_id,channel,request_json,status,lease_token").Where("id=?", id).Take(&t).Error
	return t, err
}
func grantAllowed(tx *gorm.DB, t taskRun) error {
	if t.Channel != "debug" || t.Status != "running" || t.LeaseToken == "" {
		return store.Conflict
	}
	var n int64
	err := tx.Table(snapshotTable+" s").Joins("JOIN tblLubanTaskRun t ON s.run_id=t.run_id AND s.agent_id=t.agent_id AND s.member_id=t.member_id").
		Joins("JOIN tblLubanMember m ON m.id=t.member_id AND m.enabled=1").
		Joins("JOIN tblLubanAgent a ON a.id=t.agent_id AND a.enabled=1 AND a.is_deleted=0 AND (a.owner_id=m.id OR m.role_code='admin')").
		Where("t.id=? AND t.lease_until>UTC_TIMESTAMP(6) AND s.batch_id IS NULL AND s.channel='debug' AND JSON_UNQUOTE(JSON_EXTRACT(s.manifest,'$.write_policy'))='simulate_or_ask'", t.ID).Count(&n).Error
	if err != nil {
		return err
	}
	if n != 1 {
		return store.Forbidden
	}
	return nil
}

// Persist decisions alongside the exact node visit, never the raw parameters.
func logAction(tx *gorm.DB, t taskRun, d pendingAction, state string) error {
	audit := encode(gin.H{"id": d.ID, "name": d.Name, "member_id": t.MemberID, "state": state, "call": d.Call, "at": time.Now().UTC()})
	change := tx.Table(checkpointTable).Where("run_id=? AND trace_run_id=? AND node_uid=? AND member_id=? AND visit_no=1", t.RunID, d.TraceID, d.NodeUID, t.MemberID).
		Update("meta", gorm.Expr("JSON_SET(meta,'$.actions',JSON_ARRAY_APPEND(COALESCE(JSON_EXTRACT(meta,'$.actions'),JSON_ARRAY()),'$',CAST(? AS JSON)))", string(audit)))
	if change.Error != nil {
		return change.Error
	}
	if change.RowsAffected != 1 {
		return store.Conflict
	}
	return nil
}
func (p *Platform) decide(c *gin.Context) {
	t, _ := p.requestTask(c)
	if t == nil {
		if !c.IsAborted() {
			fail(c, store.Missing)
		}
		return
	}
	var in struct {
		Decision string          `json:"decision"`
		Output   json.RawMessage `json:"output"`
	}
	if !body(c, &in) {
		return
	}
	err := p.db(c).Transaction(func(tx *gorm.DB) error {
		now, err := lockRun(tx, t.ID)
		if err != nil {
			return err
		}
		d := readAction(now.RequestJSON)
		if d.ID != c.Param("action") || d.State != "pending" || d.Expires <= time.Now().Unix() {
			return store.Conflict
		}
		if err = grantAllowed(tx, now); err != nil {
			return err
		}
		switch in.Decision {
		case "approve":
			d.State = "approved"
		case "deny":
			d.State = "denied"
		case "mock":
			if len(in.Output) == 0 || len(in.Output) > maxTaskInput {
				return store.Invalid("请输入有效的模拟结果")
			}
			d.State = "mock"
			d.Output, err = p.sealMaterial("mock:"+d.ID, in.Output, false)
			if err != nil {
				return err
			}
		default:
			return store.Invalid("不支持的确认操作")
		}
		if err = logAction(tx, now, d, d.State); err != nil {
			return err
		}
		return tx.Table(taskTable).Where("id=?", t.ID).Update("request_json", encode(d)).Error
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"accepted": true})
}
func (g *actionGate) dispatch(ctx context.Context, a run.Action, call func() (any, error)) (any, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.serial++
	d := pendingAction{Kind: "action", ID: uuid.NewString(), State: "pending", Operation: a.Kind, Name: a.Name, TraceID: a.TraceRunID, NodeUID: a.NodeUID, Input: safeView(a.Input), Call: g.serial, Expires: time.Now().Add(75 * time.Second).Unix()}
	sig, err := g.p.signature([]any{d, g.task.RunID, g.task.MemberID, g.task.LeaseToken, g.plan.Row.ConfigHash, a.Input})
	if err != nil {
		return nil, err
	}
	d.Grant = hex.EncodeToString(sig)
	db := g.p.DB.WithContext(ctx)
	if raw, ok := g.plan.Config.Mocks[a.Name]; ok {
		err := withLease(db, g.task, func(tx *gorm.DB) error { return logAction(tx, g.task, d, "simulated") })
		if err != nil {
			return nil, err
		}
		g.simulated.Store(true)
		return raw, nil
	}
	if g.plan.Row.BatchID != nil || g.plan.Row.Channel != "debug" {
		return nil, store.Invalid("写入已阻止，请提供模拟结果：" + a.Name)
	}
	select {
	case waitingForDecision <- struct{}{}:
		defer func() { <-waitingForDecision }()
	default:
		return nil, store.Invalid("当前有其他任务等待确认，请提供模拟结果或稍后重试")
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		t, e := lockRun(tx, g.task.ID)
		if e != nil {
			return e
		}
		if t.LeaseToken != g.task.LeaseToken || len(t.RequestJSON) != 0 {
			return store.Conflict
		}
		if e = grantAllowed(tx, t); e != nil {
			return e
		}
		if e = logAction(tx, t, d, "pending"); e != nil {
			return e
		}
		return tx.Table(taskTable).Where("id=?", t.ID).Update("request_json", encode(d)).Error
	})
	if err != nil {
		return nil, err
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
		var row taskRun
		if err := g.p.ownedTask(ctx, g.task.ID, g.task.LeaseToken).Select("request_json").Take(&row).Error; err != nil {
			return nil, err
		}
		seen := readAction(row.RequestJSON)
		if seen.ID != d.ID || seen.Grant != d.Grant {
			return nil, store.Conflict
		}
		if time.Now().Unix() >= d.Expires {
			return nil, store.Invalid("确认超时，写入未执行")
		}
		if seen.State == "pending" {
			continue
		}
		if seen.State == "denied" {
			return nil, store.Invalid("本次写入已拒绝")
		}
		if seen.State == "mock" {
			var out json.RawMessage
			if err := g.p.openMaterial("mock:"+d.ID, seen.Output, &out); err != nil {
				return nil, err
			}
			g.simulated.Store(true)
			return out, g.complete(ctx, d, "simulated")
		}
		if seen.State != "approved" {
			return nil, store.Conflict
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			t, e := lockRun(tx, g.task.ID)
			if e != nil {
				return e
			}
			cur := readAction(t.RequestJSON)
			if t.LeaseToken != g.task.LeaseToken || cur.ID != d.ID || cur.Grant != d.Grant || cur.State != "approved" || cur.Expires <= time.Now().Unix() {
				return store.Conflict
			}
			if e = grantAllowed(tx, t); e != nil {
				return e
			}
			if _, e = g.plan.window(tx, g.actor, g.plan.Config.Definition); e != nil {
				return e
			}
			d.State = "dispatching"
			if e = logAction(tx, t, d, d.State); e != nil {
				return e
			}
			return tx.Table(taskTable).Where("id=?", t.ID).Update("request_json", encode(d)).Error
		})
		if err != nil {
			return nil, err
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		out, err := call()
		if err != nil {
			return nil, store.Invalid("外部执行结果未知，请先核对，禁止自动重试")
		}
		if err = g.complete(ctx, d, "done"); err != nil {
			return nil, store.Invalid("外部执行结果未知，请核对")
		}
		return out, nil
	}
}
func (g *actionGate) complete(ctx context.Context, d pendingAction, state string) error {
	return withLease(g.p.DB.WithContext(ctx), g.task, func(tx *gorm.DB) error {
		t, err := lockRun(tx, g.task.ID)
		if err != nil {
			return err
		}
		if t.LeaseToken != g.task.LeaseToken || readAction(t.RequestJSON).ID != d.ID {
			return store.Conflict
		}
		if err = logAction(tx, t, d, state); err != nil {
			return err
		}
		return tx.Table(taskTable).Where("id=?", t.ID).Update("request_json", nil).Error
	})
}
func closeDecision(tx *gorm.DB, t taskRun, values map[string]any) error {
	d := readAction(t.RequestJSON)
	if d.ID == "" {
		return nil
	}
	state := "expired"
	if d.State == "dispatching" {
		state = "unknown"
		values["status"] = "interrupted"
		values["error_msg"] = "外部执行结果未知，请先核对"
		delete(values, "result_json")
	}
	if d.State == "denied" {
		state = "denied"
	}
	values["request_json"] = nil
	return logAction(tx, t, d, state)
}
func (p *Platform) stopTask(c *gin.Context) {
	t, _ := p.requestTask(c)
	if t == nil {
		if !c.IsAborted() {
			fail(c, store.Missing)
		}
		return
	}
	err := p.db(c).Transaction(func(tx *gorm.DB) error {
		row, e := lockRun(tx, t.ID)
		if e != nil {
			return e
		}
		if row.Status != "running" && row.Status != "queued" && row.Status != "waiting" {
			return nil
		}
		updates := map[string]any{"status": "stopped", "request_json": nil, "lease_token": "", "error_msg": "用户已停止运行"}
		if e = closeDecision(tx, row, updates); e != nil {
			return e
		}
		if e = markInterrupted(tx, row.RunID, "stopped"); e != nil {
			return e
		}
		return tx.Table(taskTable).Where("id=?", row.ID).Updates(updates).Error
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"accepted": true})
}
func markInterrupted(tx *gorm.DB, id, state string) error {
	expires := time.Now().UTC().Add(materialTTL)
	if err := tx.Table(checkpointTable).Where("run_id=?", id).Updates(map[string]any{
		"node_state": gorm.Expr("IF(node_state='entered',?,node_state)", state), "expires_at": expires,
	}).Error; err != nil {
		return err
	}
	return tx.Table(snapshotTable).Where("run_id=?", id).Update("expires_at", expires).Error
}
func (p *Platform) expireTasks(db *gorm.DB) error {
	var ids []uint64
	if e := db.Table(taskTable).Where("status='running' AND lease_until<=UTC_TIMESTAMP(6)").Limit(10).Pluck("id", &ids).Error; e != nil {
		return e
	}
	for _, id := range ids {
		err := db.Transaction(func(tx *gorm.DB) error {
			t, e := lockRun(tx, id)
			if e != nil {
				return e
			}
			if t.Status != "running" {
				return nil
			}
			var n int64
			if e = tx.Table(taskTable).Where("id=? AND lease_until<=UTC_TIMESTAMP(6)", id).Count(&n).Error; e != nil || n == 0 {
				return e
			}
			fields := map[string]any{"status": "interrupted", "error_msg": "执行进程已中断，部分操作结果可能未知", "lease_token": ""}
			if e = closeDecision(tx, t, fields); e != nil {
				return e
			}
			if e = markInterrupted(tx, t.RunID, "interrupted"); e != nil {
				return e
			}
			return tx.Table(taskTable).Where("id=?", id).Updates(fields).Error
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *Platform) finishTask(ctx context.Context, t taskRun, values map[string]any, reply execution) error {
	return p.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, e := lockRun(tx, t.ID)
		if e != nil {
			return e
		}
		if row.Status != "running" || row.LeaseToken != t.LeaseToken {
			return store.Conflict
		}
		if e = closeDecision(tx, row, values); e != nil {
			return e
		}
		if t.HasSnapshot {
			expires := time.Now().UTC().Add(materialTTL)
			if e = tx.Table(checkpointTable).Where("run_id=?", t.RunID).Update("expires_at", expires).Error; e != nil {
				return e
			}
			check := ""
			if t.Channel == "debug" {
				check = checkOutput(reply.Output, reply.Expected)
			}
			if values["status"] != "success" {
				check = ""
			}
			manifest := gorm.Expr("JSON_SET(manifest,'$.simulated',CAST(? AS JSON),'$.check',?)", string(encode(reply.Simulated)), check)
			if e = tx.Table(snapshotTable).Where("run_id=?", t.RunID).Updates(map[string]any{"expires_at": expires, "manifest": manifest}).Error; e != nil {
				return e
			}
		}
		result := tx.Table(taskTable).Where("id=? AND lease_until>UTC_TIMESTAMP(6)", t.ID).Updates(values)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return store.Conflict
		}
		return nil
	})
}
func checkOutput(output any, expected string) string {
	if expected == "" {
		return "待人工判断"
	}
	var text string
	if json.Unmarshal(encode(output), &text) != nil {
		text = string(encode(output))
	}
	if text == expected {
		return "通过"
	}
	var want, got map[string]json.RawMessage
	if json.Unmarshal([]byte(expected), &want) == nil && json.Unmarshal([]byte(text), &got) == nil && want != nil && got != nil {
		for k, v := range want {
			if !jsonEqual(v, got[k]) {
				return "不通过"
			}
		}
		return "通过"
	}
	return "不通过"
}
func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	decode := func(raw json.RawMessage, dest *any) error {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		return d.Decode(dest)
	}
	return decode(a, &x) == nil && decode(b, &y) == nil && bytes.Equal(encode(x), encode(y))
}
