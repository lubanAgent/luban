package web

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
)

func (p *Platform) allTrialHistory(c *gin.Context) {
	const pageSize = 20
	agentID, err := positiveQuery(c, "agent_id", "智能体")
	if err != nil {
		fail(c, err)
		return
	}
	revision, err := positiveQuery(c, "revision", "版本")
	if err != nil {
		fail(c, err)
		return
	}
	if revision != 0 && agentID == 0 {
		fail(c, store.Invalid("筛选版本前请先选择智能体"))
		return
	}
	page := 1
	if raw := c.Query("page"); raw != "" {
		value, err := strconv.ParseUint(raw, 10, 31)
		if err != nil || value == 0 {
			fail(c, store.Invalid("无效的页码"))
			return
		}
		page = int(value)
	}
	start, err := queryTime(c, "from")
	if err != nil {
		fail(c, err)
		return
	}
	end, err := queryTime(c, "before")
	if err != nil {
		fail(c, err)
		return
	}
	if !start.IsZero() && !end.IsZero() && !start.Before(end) {
		fail(c, store.Invalid("结束时间必须晚于开始时间"))
		return
	}

	query := p.memberTrialRows(c).
		Joins("JOIN tblLubanAgent a ON a.agent_key=r.agent_key").
		Joins("JOIN tblLubanAgentRevision head ON head.agent_id=a.id AND head.revision_no=a.head_no")
	if actor := member(c); !actor.Admin() {
		query = query.Where("a.owner_id=?", actor.ID)
	}
	if agentID != 0 {
		query = query.Where("a.id=?", agentID)
	}
	if revision != 0 {
		// Trace metadata records the actual revision number as text.
		query = query.Where("r.request_id=?", strconv.FormatUint(revision, 10))
	}
	if !start.IsZero() {
		query = query.Where("r.started_at >= ?", start)
	}
	if !end.IsZero() {
		query = query.Where("r.started_at < ?", end)
	}
	rows, more, err := loadTrialHistory(p.db(c), query, ",a.id AS agent_id,head.name AS agent_name", page, pageSize)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": rows, "has_more": more, "page_size": pageSize})
}

func positiveQuery(c *gin.Context, key, label string) (uint64, error) {
	raw := c.Query(key)
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || value == 0 {
		return 0, store.Invalid("无效的" + label)
	}
	return value, nil
}

func queryTime(c *gin.Context, key string) (time.Time, error) {
	raw := c.Query(key)
	if raw == "" {
		return time.Time{}, nil
	}
	value, err := time.Parse(time.RFC3339, raw)
	if err != nil || value.UTC().Year() < 1000 || value.UTC().Year() > 9999 {
		return time.Time{}, store.Invalid("无效的筛选时间")
	}
	return value.UTC(), nil
}
