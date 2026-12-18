package web

import (
	"encoding/json"

	"github.com/lubanAgent/luban/sdk/tracegorm"
	"gorm.io/gorm"
)

type trialTokenCount struct {
	Tokens   int64 `json:"tokens"`
	Reported int   `json:"reported"`
}

type trialTokenUsage struct {
	ModelCalls int             `json:"model_calls"`
	Input      trialTokenCount `json:"input"`
	Output     trialTokenCount `json:"output"`
	Cached     trialTokenCount `json:"cached"`
}

func (u *trialTokenUsage) recordModel(raw string) {
	u.ModelCalls++
	var fields struct {
		Input  *int64 `json:"inputTokens"`
		Output *int64 `json:"outputTokens"`
		Cached *int64 `json:"cachedInputTokens"`
	}
	if json.Unmarshal([]byte(raw), &fields) != nil {
		return
	}
	u.Input.add(fields.Input)
	u.Output.add(fields.Output)
	u.Cached.add(fields.Cached)
}

func (c *trialTokenCount) add(value *int64) {
	if value != nil && *value >= 0 {
		c.Tokens += *value
		c.Reported++
	}
}

// Read only summaries of authorized Run IDs, using the same shard
// function as the SDK writer. The list never transfers whole Trace payloads.
func addTrialTraceSummaries(db *gorm.DB, rows []trialHistoryRow) error {
	shards := make(map[string][]string)
	rowIndex := make(map[string]int, len(rows))
	for i, row := range rows {
		ids := []string{row.RunID}
		if row.TaskTraceIDs != nil {
			if err := json.Unmarshal(row.TaskTraceIDs, &ids); err != nil {
				return err
			}
		}
		for _, id := range ids {
			table := tracegorm.SpanTable(id)
			shards[table] = append(shards[table], id)
			rowIndex[id] = i
		}
	}
	for table, ids := range shards {
		var summaries []struct {
			RunID, Kind, InputPreview, UsageJSON string
		}
		err := db.Table(table).
			Select(`run_id, kind,
				CASE WHEN kind = 'run' THEN LEFT(JSON_UNQUOTE(JSON_EXTRACT(event_json, '$.input.messages[0].content[0].text')), 241) END AS input_preview,
				CASE WHEN kind = 'model' THEN JSON_EXTRACT(event_json, '$.output.usage') END AS usage_json`).
			Where("run_id IN ? AND kind IN ? AND deleted = 0", ids, []string{"run", "model"}).Scan(&summaries).Error
		if err != nil {
			return err
		}
		for _, summary := range summaries {
			i, ok := rowIndex[summary.RunID]
			if !ok {
				continue
			}
			if summary.Kind == "run" {
				if rows[i].TaskTraceIDs == nil {
					rows[i].InputPreview = summary.InputPreview
				}
			} else {
				rows[i].TokenUsage.recordModel(summary.UsageJSON)
			}
		}
	}
	return nil
}

func trialTaskUsage(db *gorm.DB, traceIDs []string) (trialTokenUsage, error) {
	var total trialTokenUsage
	rows := make([]trialHistoryRow, len(traceIDs))
	for i, id := range traceIDs {
		rows[i].RunID = id
	}
	if err := addTrialTraceSummaries(db, rows); err != nil {
		return total, err
	}
	for _, row := range rows {
		usage := row.TokenUsage
		total.ModelCalls += usage.ModelCalls
		total.Input.Tokens += usage.Input.Tokens
		total.Input.Reported += usage.Input.Reported
		total.Output.Tokens += usage.Output.Tokens
		total.Output.Reported += usage.Output.Reported
		total.Cached.Tokens += usage.Cached.Tokens
		total.Cached.Reported += usage.Cached.Reported
	}
	return total, nil
}
