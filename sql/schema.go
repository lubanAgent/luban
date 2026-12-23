// Package schema installs the platform and Trace tables in one MySQL database.
package schema

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

const version = 18

//go:embed init.sql
var script string

var checksum = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ReplaceAll(script, "\r\n", "\n"))))

type table struct {
	name, ddl string
	columns   []string
}

// init.sql uses one definition per line. Only a trailing semicolon terminates
// a table, since column comments can contain semicolons.
func definitions(sql string) ([]table, error) {
	var tables []table
	var t table
	var lines []string
	for line := range strings.SplitSeq(sql, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "--") {
			continue
		}
		lines = append(lines, line)
		if t.name == "" {
			name, ok := strings.CutPrefix(line, "CREATE TABLE IF NOT EXISTS ")
			if !ok || !strings.HasSuffix(name, " (") {
				return nil, fmt.Errorf("invalid table header: %s", line)
			}
			t.name = strings.TrimSuffix(name, " (")
		} else if strings.HasPrefix(line, ") ENGINE=") && strings.HasSuffix(line, ";") {
			t.ddl = strings.Join(lines, "\n")
			tables = append(tables, t)
			lines = nil
			t = table{}
		} else {
			column := strings.Fields(line)[0]
			switch column {
			case "PRIMARY", "UNIQUE", "KEY":
			default:
				t.columns = append(t.columns, column)
			}
		}
	}
	if len(lines) > 0 || len(tables) == 0 || tables[0].name != "tblLubanSchemaMigration" {
		return nil, fmt.Errorf("incomplete init.sql")
	}
	return tables, nil
}

type receipt struct {
	VersionNo int
	Checksum  []byte
}

func installed(db *gorm.DB) (int, error) {
	var rows []receipt
	if err := db.Table("tblLubanSchemaMigration").Select("version_no,checksum").Order("version_no").Find(&rows).Error; err != nil {
		return 0, err
	}
	var latest int
	for _, r := range rows {
		saved := string(r.Checksum)
		if len(r.Checksum) == sha256.Size {
			saved = fmt.Sprintf("%x", r.Checksum)
		}
		if r.VersionNo > version {
			return 0, fmt.Errorf("unsupported schema version %d", r.VersionNo)
		}
		if !knownLegacy(r.VersionNo, saved) && (r.VersionNo != version || saved != checksum) {
			return 0, fmt.Errorf("migration %d checksum mismatch", r.VersionNo)
		}
		latest = r.VersionNo
	}
	return latest, nil
}

// Skip CREATE on pre-provisioned tables so a DML-only account can bootstrap.
func createMissing(db *gorm.DB, tables []table) error {
	var names []string
	if err := db.Raw("SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE() AND TABLE_TYPE='BASE TABLE'").Scan(&names).Error; err != nil {
		return err
	}
	existing := make(map[string]bool, len(names))
	for _, name := range names {
		existing[name] = true
	}
	for _, t := range tables {
		if !existing[t.name] {
			if err := db.Exec(t.ddl).Error; err != nil {
				return fmt.Errorf("create %s: %w", t.name, err)
			}
		}
	}
	return nil
}

func verify(db *gorm.DB, tables []table) error {
	names := make([]string, 0, len(tables))
	for _, t := range tables {
		names = append(names, t.name)
	}
	var columns []string
	if err := db.Raw(`SELECT CONCAT(c.TABLE_NAME,'.',c.COLUMN_NAME)
 FROM information_schema.COLUMNS c JOIN information_schema.TABLES t USING(TABLE_SCHEMA,TABLE_NAME)
 WHERE c.TABLE_SCHEMA=DATABASE() AND t.TABLE_TYPE='BASE TABLE' AND c.TABLE_NAME IN ?`, names).Scan(&columns).Error; err != nil {
		return err
	}
	found := make(map[string]bool, len(columns))
	for _, key := range columns {
		found[key] = true
	}
	for _, t := range tables {
		for _, column := range t.columns {
			if !found[t.name+"."+column] {
				return fmt.Errorf("missing column %s.%s", t.name, column)
			}
		}
	}
	return nil
}

// The manual installer may have provisioned the index before migration.
// Check its column order as well as its name before recording v17.
func checkSkillIndex(db *gorm.DB, install bool) error {
	var columns []string
	if err := db.Raw(`SELECT COLUMN_NAME FROM information_schema.STATISTICS
 WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='tblLubanAgentRevisionSkill'
 AND INDEX_NAME='idx_skill_agent' ORDER BY SEQ_IN_INDEX`).Scan(&columns).Error; err != nil {
		return err
	}
	if len(columns) == 0 && install {
		return db.Exec("ALTER TABLE tblLubanAgentRevisionSkill ADD KEY idx_skill_agent (skill_id, agent_revision_id)").Error
	}
	if len(columns) != 2 || columns[0] != "skill_id" || columns[1] != "agent_revision_id" {
		return fmt.Errorf("missing or incompatible index tblLubanAgentRevisionSkill.idx_skill_agent")
	}
	return nil
}

// Ready never mutates the database. Servers and workers require every shard.
func Ready(db *gorm.DB) error {
	v, err := installed(db)
	if err != nil {
		return err
	}
	if v != version {
		return fmt.Errorf("schema version %d, expected %d", v, version)
	}
	tables, err := definitions(script)
	if err != nil {
		return err
	}
	if err := verify(db, tables); err != nil {
		return err
	}
	if err := checkSkillIndex(db, false); err != nil {
		return err
	}
	return checkWorkspace(db, tables, false)
}

func Migrate(db *gorm.DB, initialModels ...string) error {
	tables, err := definitions(script)
	if err != nil {
		return err
	}
	return db.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{})
		const lockName = "CONCAT('luban-', LEFT(SHA2(DATABASE(),256),48))"
		var locked int
		if err := conn.Raw("SELECT GET_LOCK(" + lockName + ",10)").Scan(&locked).Error; err != nil {
			return err
		}
		if locked != 1 {
			return fmt.Errorf("cannot lock platform migration")
		}
		defer conn.Exec("SELECT RELEASE_LOCK(" + lockName + ")")

		// Reject unknown receipts before modifying the rest of an existing database.
		if err := createMissing(conn, tables[:1]); err != nil {
			return err
		}
		v, err := installed(conn)
		if err != nil {
			return err
		}
		if err := createMissing(conn, tables[1:]); err != nil {
			return err
		}
		if v > 0 && v < 14 {
			if err := upgradeLegacy(conn, v); err != nil {
				return err
			}
		}
		if err := checkWorkspace(conn, tables, v < version); err != nil {
			return err
		}
		if err := verify(conn, tables); err != nil {
			return err
		}
		if err := checkSkillIndex(conn, true); err != nil {
			return err
		}
		if v == version {
			return nil
		}

		return conn.Transaction(func(tx *gorm.DB) error {
			if v < 5 {
				for _, name := range initialModels {
					if err := tx.Exec("INSERT INTO tblLubanModel (model_name) VALUES (?) ON DUPLICATE KEY UPDATE model_name=model_name", name).Error; err != nil {
						return err
					}
				}
			}
			return tx.Exec("INSERT INTO tblLubanSchemaMigration (version_no,checksum) VALUES (?,?)", version, checksum).Error
		})
	})
}
