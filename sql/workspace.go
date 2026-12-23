package schema

import (
	"fmt"
	"gorm.io/gorm"
	"strings"
)

// The manual install and resumable upgrade share the same column/index definitions.
// Never infer ADD COLUMN for arbitrary missing legacy fields.
var workspaceChanges = map[string]string{
	"tblLubanAgent":          "execution_epoch",
	"tblLubanAgentRevision":  "change_note base_revision_id content_hash source_draft_id save_hash uk_agent_source_draft",
	"tblLubanSkillRevision":  "change_note base_revision_id content_hash source_draft_id save_hash uk_skill_source_draft",
	"tblLubanTaskRun":        "channel has_snapshot idx_task_channel",
	"tblLubanTrialCase":      "node_uid contract_hash owner_id source_run_id uk_case_scope_name idx_case_scope",
	"tblLubanWorkspaceDraft": "*",
	"tblLubanRunSnapshot":    "*",
	"tblLubanNodeCheckpoint": "*",
}

func checkWorkspace(db *gorm.DB, tables []table, migrate bool) error {
	var columns []struct{ TableName, ColumnName, ColumnType, IsNullable string }
	var indices []struct {
		TableName, IndexName, Cols string
		NonUnique                  int
	}
	var names []string
	for name := range workspaceChanges {
		names = append(names, name)
	}
	if err := db.Raw(`SELECT TABLE_NAME AS table_name,COLUMN_NAME AS column_name,COLUMN_TYPE AS column_type,IS_NULLABLE AS is_nullable
 FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME IN ?`, names).Scan(&columns).Error; err != nil {
		return err
	}
	if err := db.Raw(`SELECT TABLE_NAME AS table_name,INDEX_NAME AS index_name,NON_UNIQUE AS non_unique,
 GROUP_CONCAT(IF(SUB_PART IS NULL,COLUMN_NAME,'!prefix') ORDER BY SEQ_IN_INDEX) AS cols
 FROM information_schema.STATISTICS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME IN ?
 GROUP BY TABLE_NAME,INDEX_NAME,NON_UNIQUE`, names).Scan(&indices).Error; err != nil {
		return err
	}
	existing := map[string]string{}
	for _, c := range columns {
		kind := strings.ToUpper(c.ColumnType)
		// MySQL 5.7 includes display widths for integer types, 8.0 may omit them.
		if strings.Contains(kind, "INT(") {
			start, end := strings.IndexByte(kind, '('), strings.IndexByte(kind, ')')
			kind = kind[:start] + kind[end+1:]
		}
		if c.IsNullable == "NO" {
			kind += " NOT NULL"
		}
		existing[c.TableName+"."+c.ColumnName] = kind
	}
	for _, i := range indices {
		kind := "KEY "
		if i.NonUnique == 0 {
			kind = "UNIQUE KEY "
		}
		existing[i.TableName+"."+i.IndexName] = kind + i.Cols
	}
	for _, t := range tables {
		wanted, ok := workspaceChanges[t.name]
		if !ok {
			continue
		}
		var changes []string
		for line := range strings.SplitSeq(t.ddl, "\n") {
			line = strings.TrimSuffix(line, ",")
			words := strings.Fields(line)
			name, expected := words[0], words[1]
			switch name {
			case "CREATE", ")":
				continue
			case "KEY", "PRIMARY", "UNIQUE":
				kind := "UNIQUE KEY "
				switch name {
				case "KEY":
					kind = "KEY "
					name = words[1]
				case "UNIQUE":
					name = words[2]
				}
				expected = kind + strings.ReplaceAll(line[strings.IndexByte(line, '(')+1:strings.LastIndexByte(line, ')')], " ", "")
			default:
				if words[2] == "UNSIGNED" {
					expected += " UNSIGNED"
				}
				if strings.Contains(line, " NOT NULL") {
					expected += " NOT NULL"
				}
			}
			if wanted != "*" && !strings.Contains(" "+wanted+" ", " "+name+" ") {
				continue
			}
			key := t.name + "." + name
			actual := existing[key]
			if actual == expected {
				continue
			}
			if !migrate || actual != "" || wanted == "*" {
				return fmt.Errorf("missing or incompatible %s: got %q, expected %q", key, actual, expected)
			}
			changes = append(changes, "ADD "+line)
		}
		if t.name == "tblLubanTrialCase" {
			if old := existing[t.name+".uk_agent_case_name"]; old != "" {
				if !migrate || old != "UNIQUE KEY agent_id,name" {
					return fmt.Errorf("incompatible trial case index: %s", old)
				}
				changes = append(changes, "DROP INDEX uk_agent_case_name")
			}
		}
		if len(changes) > 0 {
			if err := db.Exec("ALTER TABLE " + t.name + " " + strings.Join(changes, ", ")).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
