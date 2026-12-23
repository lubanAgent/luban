package web

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/lubanAgent/luban/internal/logging"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	runtime "github.com/lubanAgent/luban/internal/app/run"
	"github.com/lubanAgent/luban/internal/runworkspace"
	"gorm.io/gorm"
)

const taskLease = 45 * time.Second
const clarificationPrompt = "\n\n如果继续执行确实需要用户补充材料，仅返回 JSON 对象 {\"luban_request_material\":\"一条具体的补充问题\"}。只有确认缺少必要材料时才用这个格式。收到补充记录后沿用原始任务。"

// StartTaskWorker keeps execution independent of browser and HTTP request lifetimes.
func (p *Platform) StartTaskWorker(ctx context.Context) func() {
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() { p.workTasks(ctx) })
	}
	workers.Go(func() {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for ctx.Err() == nil {
			if err := p.purgeMaterials(p.DB.WithContext(ctx)); err != nil && ctx.Err() == nil {
				logging.Error("materials.cleanup.failed")
			}
			if err := p.sweepSkillFiles(p.DB.WithContext(ctx)); err != nil && ctx.Err() == nil {
				logging.Error("skill.cleanup.failed")
			}
			if err := runworkspace.Reap(p.WorkspaceRoot); err != nil {
				logging.Error("workspace.cleanup.failed")
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
	return workers.Wait
}

func (p *Platform) workTasks(ctx context.Context) {
	tick := time.NewTicker(350 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		task, token, err := p.claimTask(ctx)
		switch {
		case err != nil:
			if ctx.Err() == nil {
				logging.Error("task.claim.failed")
			}
		case task.ID != 0:
			p.processTask(ctx, task, token)
			continue
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}

func (p *Platform) claimTask(ctx context.Context) (taskRun, string, error) {
	db := p.DB.WithContext(ctx).Table(taskTable).Session(&gorm.Session{})
	var task taskRun
	// An abandoned worker might have produced external effects. Mark the outcome
	// unknown and let the operator inspect it before starting another task.
	if err := p.expireTasks(p.DB.WithContext(ctx)); err != nil {
		return task, "", err
	}
	if err := db.Where("status=?", "queued").Order("id").Take(&task).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return task, "", nil
		}
		return task, "", err
	}
	token := uuid.NewString()
	claimed := db.Where("id=? AND status=?", task.ID, task.Status).Updates(map[string]any{
		"status": "running", "lease_token": token, "lease_until": gorm.Expr("DATE_ADD(UTC_TIMESTAMP(6), INTERVAL ? SECOND)", int(taskLease.Seconds()))})
	if claimed.RowsAffected == 0 {
		task = taskRun{}
	}
	return task, token, claimed.Error
}

func (p *Platform) processTask(parent context.Context, task taskRun, token string) {
	start := time.Now()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	progress := &progressTracker{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(taskLease / 3)
		defer tick.Stop()
		updates := time.NewTicker(400 * time.Millisecond)
		defer updates.Stop()
		var saved uint64
		for {
			select {
			case <-ctx.Done():
				return
			case <-updates.C:
				if err := p.checkLease(ctx, task); err != nil {
					cancel()
					return
				}
				payload, version := progress.snapshot(saved)
				if payload != nil {
					if err := p.ownedTask(ctx, task.ID, token).Update("progress_json", []byte(payload)).Error; err == nil {
						saved = version
					}
				}
			case <-tick.C:
				renewed := p.ownedTask(ctx, task.ID, token).Update("lease_until", gorm.Expr("DATE_ADD(UTC_TIMESTAMP(6), INTERVAL ? SECOND)", int(taskLease.Seconds())))
				if renewed.Error != nil || renewed.RowsAffected != 1 {
					cancel()
					return
				}
			}
		}
	}()
	task.LeaseToken = token
	reply, status, question, note := p.performTask(ctx, task, progress)
	cancel()
	<-done
	if parent.Err() != nil {
		status, note = "interrupted", "执行进程已停止，部分操作结果可能未知"
	}
	values := map[string]any{"status": status, "lease_token": "", "error_msg": note, "trace_warning": reply.TraceWarning,
		"duration_ns": task.DurationNS + time.Since(start).Nanoseconds(), "request_json": nil}
	if finalProgress, _ := progress.snapshot(0); finalProgress != nil {
		values["progress_json"] = []byte(finalProgress)
	}
	if reply.RunID != "" {
		traceIDs, _ := json.Marshal(append(task.traces(), reply.RunID))
		values["trace_ids"] = traceIDs
	}
	if question != "" {
		values["request_json"], _ = json.Marshal(materialRequest{Question: question})
	}
	if status == "success" {
		encoded, err := json.Marshal(reply.Output)
		if err == nil && len(reply.Artifacts) != 0 {
			encoded, err = json.Marshal(taskOutput{Format: "artifact-references-v1", Output: encoded, Artifacts: reply.Artifacts})
		}
		if err != nil || len(encoded) > 8<<20 {
			values["status"], values["error_msg"] = "error", "任务结果无法保存或超过 8 MiB"
		} else {
			values["result_json"] = encoded
		}
	}
	persist, persistCancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer persistCancel()
	saved := false
	for attempt := 0; attempt < 3; attempt++ {
		err := p.finishTask(persist, task, values, reply)
		if err == nil {
			saved = true
			break
		}
		if errors.Is(err, store.Conflict) {
			break
		}
		logging.Error("task.result.write.failed")
	}
	if len(reply.Artifacts) > 0 && (!saved || values["status"] != "success") {
		p.discardUnpublishedArtifacts(parent, task.ID, reply.Artifacts)
	}

}

func (p *Platform) ownedTask(ctx context.Context, id uint64, token string) *gorm.DB {
	return p.DB.WithContext(ctx).Table(taskTable).Where("id=? AND status='running' AND lease_token=? AND lease_until>UTC_TIMESTAMP(6)", id, token)
}

func (p *Platform) performTask(ctx context.Context, task taskRun, progress *progressTracker) (execution, string, string, string) {
	db := p.DB.WithContext(ctx)
	var actor store.Member
	if err := db.Table("tblLubanMember").Where("id=? AND enabled=1", task.MemberID).Take(&actor).Error; err != nil {
		return execution{}, "error", "", "提交者已停用或不可用"
	}
	if task.Channel == "skill" {
		if e := db.Table(snapshotTable).Where("run_id=? AND member_id=? AND channel='skill'", task.RunID, task.MemberID).Select("skill_id").Scan(&task.SkillID).Error; e != nil || task.SkillID == 0 {
			return execution{}, "error", "", "Skill 不可用"
		}
	}
	item, plan, err := p.loadTaskConfig(db, actor, task)
	if err != nil {
		_, msg := store.Status(err)
		return execution{}, "error", "", msg
	}
	allowClarify := item.Definition.TextLoop() && (plan == nil || plan.Row.Scope == "full" && plan.Row.BatchID == nil)
	material, err := p.openTask(task)
	if err != nil {
		return execution{}, "error", "", "无法读取任务材料，请检查实例密钥"
	}
	raw := material.Input
	if allowClarify {
		if len(material.Answers) < 8 {
			item.Definition.Flow[0].Prompt += clarificationPrompt
		}
		if len(material.Answers) > 0 {
			var initial string
			if err := json.Unmarshal(material.Input, &initial); err != nil {
				return execution{}, "error", "", "任务文本无效"
			}
			answers, _ := json.Marshal(material.Answers)
			raw, _ = json.Marshal(initial + "\n\n【本任务此前请求的材料及用户补充】\n" + string(answers))
		}
	}
	progress.reset(item.Definition, len(task.traces())+1)
	reply, err := p.executeTrial(ctx, actor, item, raw, taskBusinessType, progress, plan, task)
	if ctx.Err() != nil {
		return reply, "interrupted", "", "执行已中断，部分操作结果可能未知"
	}
	if err != nil {
		if reply.RunID != "" {
			message, _ := json.Marshal(err.Error())
			var safe string
			_ = json.Unmarshal(runtime.RedactInputURLs(material.Input, message), &safe)
			return reply, "error", "", safe
		}
		_, msg := store.Status(err)
		return reply, "error", "", msg
	}
	if allowClarify && len(material.Answers) < 8 {
		if question := clarificationQuestion(reply.Output); question != "" {
			return reply, "waiting", question, ""
		}
	}
	if !item.Definition.TextLoop() {
		encoded, err := json.Marshal(reply.Output)
		if err != nil {
			return reply, "error", "", "任务结果无法保存"
		}
		reply.Output = runtime.RedactInputURLs(material.Input, encoded)
	}
	return reply, "success", "", ""
}

func clarificationQuestion(output any) string {
	text, ok := output.(string)
	if !ok {
		return ""
	}
	text = strings.TrimSpace(text)
	if lines, ok := strings.CutPrefix(text, "```json\n"); ok {
		text = strings.TrimSuffix(lines, "\n```")
	}
	var fields map[string]string
	if json.Unmarshal([]byte(text), &fields) != nil || len(fields) != 1 {
		return ""
	}
	question := strings.TrimSpace(fields["luban_request_material"])
	if len(question) > 4096 {
		return ""
	}
	return question
}
