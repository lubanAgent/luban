package web

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/sdk/tracegorm"
	"gorm.io/gorm"
)

type replayRun struct {
	RunID        string `json:"run_id"`
	Revision     string `json:"revision"`
	InputPreview string `json:"input_preview,omitempty"`
	Legacy       bool   `json:"-"`
}

func (p *Platform) replayRuns(c *gin.Context) {
	id, ok := number(c, "id")
	if !ok {
		return
	}
	db := p.db(c)
	agent, err := store.GetAgentResource(db, member(c), id)
	if err != nil {
		fail(c, err)
		return
	}
	const limit = 30
	rows := []replayRun{}
	err = p.memberTrialRows(c).Where("r.agent_key=?", agent.ResourceKey).
		Select("r.run_id,r.request_id AS revision,r.input_preview,r.task_trace_ids IS NULL AS legacy").
		Order("r.started_at DESC,r.id DESC,r.run_id DESC").Limit(limit).Scan(&rows).Error
	if err == nil {
		err = addLegacyReplayPreviews(db, rows)
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, rows)
}

// Hosted tasks already store redacted previews. Only historical synchronous
// runs need a lightweight lookup of their root span.
func addLegacyReplayPreviews(db *gorm.DB, rows []replayRun) error {
	shards := make(map[string][]string)
	for _, row := range rows {
		if row.Legacy {
			table := tracegorm.SpanTable(row.RunID)
			shards[table] = append(shards[table], row.RunID)
		}
	}
	if len(shards) == 0 {
		return nil
	}

	queries := make([]string, 0, len(shards))
	args := make([]any, 0, len(shards))
	for table, ids := range shards {
		queries = append(queries, `SELECT run_id,
			LEFT(JSON_UNQUOTE(JSON_EXTRACT(event_json, '$.input.messages[0].content[0].text')), 241) AS input_preview
			FROM `+table+` WHERE run_id IN ? AND kind = 'run' AND deleted = 0`)
		args = append(args, ids)
	}
	var previews []struct{ RunID, InputPreview string }
	if err := db.Raw(strings.Join(queries, " UNION ALL "), args...).Scan(&previews).Error; err != nil {
		return err
	}
	byID := make(map[string]string, len(previews))
	for _, preview := range previews {
		byID[preview.RunID] = preview.InputPreview
	}
	for i := range rows {
		if rows[i].Legacy {
			rows[i].InputPreview = byID[rows[i].RunID]
		}
	}
	return nil
}
