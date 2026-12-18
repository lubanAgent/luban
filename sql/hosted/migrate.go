// Package hosted installs the management schema in a dedicated MySQL database.
package hosted

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

//go:embed 001_management.mysql.sql
var schema string

//go:embed 005_model_registry.mysql.sql
var modelSchema string

//go:embed 006_model_type.mysql.sql
var modelTypeSchema string

//go:embed 007_capability_catalog.mysql.sql
var capabilitySchema string

const (
	preReviewChecksum    = "ac63350c59607716befb8c266e2393bbf6775b6a01ba35a0b43d5bc055a5a5e7"
	firstReviewChecksum  = "1b5f097351c4eab5b20cd05deeec0c11e7d2346cb3feaf51eb9ee53ea369777a"
	previewCaseChecksum  = "b24965ba8517e8f034b8685e493fc7beec7aa5feb294544246dceeea5e6816c1"
	previewTaskChecksum  = "c5534cebfb10123749b5eef902796d93d2ba74a8062c3a25526e13c489126fbd"
	secondReviewChecksum = "6d69dbde1d01165b75d55ba91b73e12dd13fa21b3801101254196149539ee756"
	reviewVersion        = 4
	modelVersion         = 5
	modelTypeVersion     = 6
	capabilityVersion    = 7
)

type installedMigration struct {
	VersionNo int
	Checksum  []byte
}

//go:embed 008_mcp_request_config.mysql.sql
var mcpRequestSchema string

//go:embed 009_mcp_unique_connection_name.mysql.sql
var mcpConnectionNameSchema string

//go:embed 010_agent_is_deleted.mysql.sql
var agentDeleteSchema string

//go:embed 011_durable_runs.mysql.sql
var taskSchema string

//go:embed 012_task_progress.mysql.sql
var taskProgressSchema string

//go:embed 013_skill_is_deleted.mysql.sql
var skillDeleteSchema string

//go:embed 014_simplify_capabilities.mysql.sql
var simplifyCapabilitiesSchema string

//go:embed 014_simplify_capabilities.preflight.sql
var simplifyCapabilitiesPreflight string

//go:embed 015_trial_cases.mysql.sql
var trialCaseSchema string

func Migrate(db *gorm.DB, initialModels ...string) error {
	if err := migrateCapabilities(db, initialModels...); err != nil {
		return err
	}
	if err := migrateManagementChange(db, 8, capabilityVersion, "008_mcp_request_config.mysql.sql", mcpRequestSchema, func() bool {
		return db.Migrator().HasColumn("tblLubanMCPConnection", "request_config")
	}); err != nil {
		return err
	}
	if err := migrateManagementChange(db, 9, 8, "009_mcp_unique_connection_name.mysql.sql", mcpConnectionNameSchema, func() bool {
		migrator := db.Migrator()
		return migrator.HasColumn("tblLubanMCPConnection", "credential_context") &&
			migrator.HasIndex("tblLubanMCPConnection", "uk_mcp_connection_key")
	}); err != nil {
		return err
	}
	if err := migrateManagementChange(db, 10, 9, "010_agent_is_deleted.mysql.sql", agentDeleteSchema, func() bool {
		return db.Migrator().HasColumn("tblLubanAgent", "is_deleted")
	}); err != nil {
		return err
	}
	if err := migrateManagementChange(db, 11, 10, "011_durable_runs.mysql.sql", taskSchema, func() bool {
		return db.Migrator().HasTable("tblLubanTaskRun")
	}, previewTaskChecksum); err != nil {
		return err
	}
	if err := migrateManagementChange(db, 12, 11, "012_task_progress.mysql.sql", taskProgressSchema, func() bool {
		return db.Migrator().HasColumn("tblLubanTaskRun", "progress_json")
	}); err != nil {
		return err
	}
	if err := migrateManagementChange(db, 13, 12, "013_skill_is_deleted.mysql.sql", skillDeleteSchema, func() bool {
		return db.Migrator().HasColumn("tblLubanSkill", "is_deleted")
	}); err != nil {
		return err
	}
	if err := simplifyCapabilities(db); err != nil {
		return err
	}
	return migrateManagementChange(db, 15, 14, "015_trial_cases.mysql.sql", trialCaseSchema, func() bool {
		return db.Migrator().HasTable("tblLubanTrialCase")
	}, previewCaseChecksum)
}

func migrateManagementChange(db *gorm.DB, version, prior int, name, schema string, ready func() bool, compatibleChecksums ...string) error {
	sum := sha256.Sum256([]byte(schema))
	checksum := hex.EncodeToString(sum[:])
	matches := func(m installedMigration) bool {
		return m.VersionNo == version && (string(m.Checksum) == checksum ||
			slices.Contains(compatibleChecksums, string(m.Checksum)))
	}
	var installed []installedMigration
	if err := db.Table("tblLubanSchemaMigration").Where("version_no = ?", version).Find(&installed).Error; err != nil {
		return err
	}
	if len(installed) > 0 {
		if matches(installed[0]) {
			return nil
		}
		return fmt.Errorf("management migration %d checksum mismatch", version)
	}
	if !ready() {
		if err := db.Exec(schema).Error; err != nil && !ready() {
			return fmt.Errorf("install %s: %w", name, err)
		}
	}
	return recordManagementChange(db, version, prior, checksum, matches)
}

func recordManagementChange(db *gorm.DB, version, prior int, checksum string, matches func(installedMigration) bool) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var baseline installedMigration
		if err := tx.Table("tblLubanSchemaMigration").Clauses(clause.Locking{Strength: "UPDATE"}).Where("version_no = ?", 1).Take(&baseline).Error; err != nil {
			return err
		}
		var latest installedMigration
		if err := tx.Table("tblLubanSchemaMigration").Where("version_no <= ?", version).Order("version_no DESC").Take(&latest).Error; err != nil {
			return err
		}
		if matches(latest) {
			return nil
		}
		if latest.VersionNo != prior {
			return fmt.Errorf("management migration %d checksum mismatch", latest.VersionNo)
		}
		return recordMigration(tx, version, checksum)
	})
}

func migrateCapabilities(db *gorm.DB, initialModels ...string) error {
	sum := sha256.Sum256([]byte(schema))
	checksum := hex.EncodeToString(sum[:])
	modelSum := sha256.Sum256([]byte(modelSchema))
	modelChecksum := hex.EncodeToString(modelSum[:])
	typeSum := sha256.Sum256([]byte(modelTypeSchema))
	typeChecksum := hex.EncodeToString(typeSum[:])
	capabilitySum := sha256.Sum256([]byte(capabilitySchema))
	capabilityChecksum := hex.EncodeToString(capabilitySum[:])
	// A restart against the installed schema only needs a read. Acquire the
	// deployment lock for installations or upgrades, then recheck under lock.
	if db.Migrator().HasTable("tblLubanSchemaMigration") {
		var latest []installedMigration
		if err := db.Table("tblLubanSchemaMigration").Select("version_no, checksum").Where("version_no <= ?", capabilityVersion).Order("version_no DESC").Limit(1).Find(&latest).Error; err != nil {
			return err
		}
		if len(latest) > 0 {
			if latest[0].matches(capabilityVersion, capabilityChecksum) {
				return nil
			}
			if latest[0].matches(modelTypeVersion, typeChecksum) {
				ready, err := capabilityTablesProvisioned(db)
				if err != nil {
					return err
				}
				if ready {
					return recordCapabilityMigration(db, typeChecksum, capabilityChecksum)
				}
			}
		}
	}
	return db.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{})
		var locked int
		const lockName = "CONCAT('luban-', LEFT(SHA2(DATABASE(),256),48))"
		if err := conn.Raw("SELECT GET_LOCK(" + lockName + ", 10)").Scan(&locked).Error; err != nil {
			return err
		}
		if locked != 1 {
			return fmt.Errorf("management schema is locked")
		}
		defer conn.Exec("SELECT RELEASE_LOCK(" + lockName + ")")
		if conn.Migrator().HasTable("tblLubanSchemaMigration") {
			var installed []installedMigration
			if err := conn.Table("tblLubanSchemaMigration").Where("version_no = ?", capabilityVersion).Find(&installed).Error; err != nil {
				return err
			}
			if len(installed) > 0 {
				if installed[0].matches(capabilityVersion, capabilityChecksum) {
					return nil
				}
				return fmt.Errorf("management migration %d checksum mismatch", capabilityVersion)
			}
		}
		if err := installSchema(conn, checksum, modelChecksum, typeChecksum, initialModels); err != nil {
			return err
		}
		for _, statement := range strings.Split(strings.TrimSpace(capabilitySchema), ";\n\n") {
			if err := createTable(conn, statement); err != nil {
				return err
			}
		}
		return recordCapabilityMigration(conn, typeChecksum, capabilityChecksum)
	})
}

func capabilityTablesProvisioned(db *gorm.DB) (bool, error) {
	var tables []struct {
		TableName   string
		ColumnCount int
	}
	err := db.Raw(`SELECT TABLE_NAME AS table_name, COUNT(*) AS column_count FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME IN
		('tblLubanMCPConnection', 'tblLubanWorkflowFunction', 'tblLubanAgentRevisionFunction')
		GROUP BY table_name`).Scan(&tables).Error
	if err != nil {
		return false, err
	}
	required := map[string]int{"tblLubanMCPConnection": 9, "tblLubanWorkflowFunction": 12, "tblLubanAgentRevisionFunction": 3}
	for _, table := range tables {
		if table.ColumnCount >= required[table.TableName] {
			delete(required, table.TableName)
		}
	}
	return len(required) == 0, nil
}

func recordCapabilityMigration(db *gorm.DB, priorChecksum, checksum string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// Manual DDL deployments only need the row lock used for migration receipts.
		var baseline installedMigration
		if err := tx.Table("tblLubanSchemaMigration").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("version_no = ?", 1).Take(&baseline).Error; err != nil {
			return err
		}
		var latest installedMigration
		if err := tx.Table("tblLubanSchemaMigration").Order("version_no DESC").Take(&latest).Error; err != nil {
			return err
		}
		if latest.matches(capabilityVersion, checksum) {
			return nil
		}
		if !latest.matches(modelTypeVersion, priorChecksum) {
			return fmt.Errorf("management migration %d checksum mismatch", latest.VersionNo)
		}
		return recordMigration(tx, capabilityVersion, checksum)
	})
}

func installSchema(conn *gorm.DB, checksum, modelChecksum, typeChecksum string, initialModels []string) error {
	// Split on statement boundaries, not semicolons inside column comments.
	statements := strings.Split(strings.TrimSpace(schema), ";\n\n")
	if err := createTable(conn, statements[0]); err != nil {
		return err
	}
	var applied []installedMigration
	if err := conn.Table("tblLubanSchemaMigration").Select("version_no, checksum").Order("version_no DESC").Limit(1).Find(&applied).Error; err != nil {
		return err
	}
	if len(applied) > 0 {
		if applied[0].VersionNo == modelTypeVersion {
			if applied[0].matches(modelTypeVersion, typeChecksum) {
				return nil
			}
			return fmt.Errorf("management migration %d checksum mismatch", modelTypeVersion)
		}
		if applied[0].VersionNo == modelVersion {
			if !applied[0].matches(modelVersion, modelChecksum) {
				return fmt.Errorf("management migration %d checksum mismatch", modelVersion)
			}
		} else if err := checkInstalledSchema(conn, applied[0], checksum); err != nil {
			return err
		}
		return installModels(conn, checksum, modelChecksum, typeChecksum, initialModels)
	}

	for _, statement := range statements[1:] {
		if err := createTable(conn, statement); err != nil {
			return err
		}
	}
	// A manual install or a failed startup may have created the older tables
	// before inserting the first migration row.
	needsReview, err := schemaNeedsReview(conn)
	if err != nil {
		return err
	}
	if needsReview {
		if err := upgradeReviewedSchema(conn); err != nil {
			return err
		}
	}
	if err := upgradeToolConnectionRef(conn); err != nil {
		return err
	}
	if err := recordMigration(conn, 1, checksum); err != nil {
		return err
	}
	return installModels(conn, checksum, modelChecksum, typeChecksum, initialModels)
}

func installModels(conn *gorm.DB, checksum, modelChecksum, typeChecksum string, initialModels []string) error {
	if err := createTable(conn, modelSchema); err != nil {
		return err
	}
	if !conn.Migrator().HasColumn("tblLubanModel", "model_type") {
		if err := conn.Exec(modelTypeSchema).Error; err != nil {
			return fmt.Errorf("add tblLubanModel.model_type: %w", err)
		}
	}
	return recordModelMigrations(conn, checksum, modelChecksum, typeChecksum, initialModels)
}

func recordModelMigrations(db *gorm.DB, checksum, modelChecksum, typeChecksum string, initialModels []string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// Lock the baseline row so concurrent writers serialize even if the latest version changes.
		var baseline installedMigration
		if err := tx.Table("tblLubanSchemaMigration").Clauses(clause.Locking{Strength: "UPDATE"}).Where("version_no = ?", 1).Take(&baseline).Error; err != nil {
			return err
		}
		var latest installedMigration
		if err := tx.Table("tblLubanSchemaMigration").Order("version_no DESC").Take(&latest).Error; err != nil {
			return err
		}
		switch {
		case latest.matches(modelTypeVersion, typeChecksum):
			return nil
		case latest.matches(modelVersion, modelChecksum):
		case latest.current(checksum):
			for _, name := range initialModels {
				if err := tx.Exec("INSERT INTO tblLubanModel (model_name) VALUES (?) ON DUPLICATE KEY UPDATE model_name = model_name", name).Error; err != nil {
					return err
				}
			}
			if err := recordMigration(tx, modelVersion, modelChecksum); err != nil {
				return err
			}
		default:
			return fmt.Errorf("management migration %d checksum mismatch", latest.VersionNo)
		}
		return recordMigration(tx, modelTypeVersion, typeChecksum)
	})
}

func (m installedMigration) matches(version int, checksum string) bool {
	return m.VersionNo == version && string(m.Checksum) == checksum
}

func (m installedMigration) current(checksum string) bool {
	return (m.VersionNo == 1 || m.VersionNo == reviewVersion) && string(m.Checksum) == checksum
}

func checkInstalledSchema(conn *gorm.DB, latest installedMigration, checksum string) error {
	if latest.current(checksum) {
		return nil
	}
	saved := string(latest.Checksum)
	if len(latest.Checksum) == sha256.Size {
		saved = hex.EncodeToString(latest.Checksum)
	}
	knownOriginal := latest.VersionNo == 1 && saved == preReviewChecksum
	knownFirstReview := (latest.VersionNo == 1 || latest.VersionNo == 2) && saved == firstReviewChecksum
	knownSecondReview := (latest.VersionNo == 1 || latest.VersionNo == 3) && saved == secondReviewChecksum
	if !knownOriginal && !knownFirstReview && !knownSecondReview {
		return fmt.Errorf("management migration %d checksum mismatch", latest.VersionNo)
	}
	if knownOriginal || knownFirstReview {
		if err := upgradeReviewedSchema(conn); err != nil {
			return err
		}
	}
	if err := upgradeToolConnectionRef(conn); err != nil {
		return err
	}
	return recordMigration(conn, reviewVersion, checksum)
}

func recordMigration(conn *gorm.DB, version int, checksum string) error {
	return conn.Table("tblLubanSchemaMigration").Create(map[string]any{
		"version_no": version, "checksum": checksum,
	}).Error
}

func createTable(conn *gorm.DB, statement string) error {
	// MySQL checks CREATE privileges even with IF NOT EXISTS. A deployment
	// with pre-provisioned tables may use a read/write-only application user.
	fields := strings.Fields(statement)
	if len(fields) < 4 || fields[0] != "CREATE" || fields[1] != "TABLE" {
		return fmt.Errorf("invalid embedded management table definition")
	}
	var count int
	if err := conn.Raw("SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND TABLE_TYPE = 'BASE TABLE'", fields[2]).Scan(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	return conn.Exec(strings.Replace(statement, "CREATE TABLE ", "CREATE TABLE IF NOT EXISTS ", 1)).Error
}
