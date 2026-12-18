package hosted

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

func simplifyCapabilities(db *gorm.DB) error {
	const version = 14
	checksum := fmt.Sprintf("%x", sha256.Sum256([]byte(simplifyCapabilitiesSchema)))
	matches := func(m installedMigration) bool { return m.VersionNo == version && string(m.Checksum) == checksum }
	var installed []installedMigration
	if err := db.Table("tblLubanSchemaMigration").Where("version_no=?", version).Find(&installed).Error; err != nil {
		return err
	}
	if len(installed) > 0 {
		if matches(installed[0]) {
			return nil
		}
		return fmt.Errorf("management migration %d checksum mismatch", version)
	}

	// Host operators may apply DDL first using a separate database account.
	// Each ALTER is atomic and a partially applied migration can be resumed.
	return db.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{})
		const lockName = "CONCAT('luban-', LEFT(SHA2(DATABASE(),256),48))"
		var locked int
		if err := conn.Raw("SELECT GET_LOCK(" + lockName + ", 10)").Scan(&locked).Error; err != nil {
			return err
		}
		if locked != 1 {
			return fmt.Errorf("cannot lock management migration %d", version)
		}
		defer conn.Exec("SELECT RELEASE_LOCK(" + lockName + ")")
		m := conn.Migrator()
		done := []bool{
			m.HasTable("tblLubanAgentRevisionMCP"),
			m.HasIndex("tblLubanWorkflowFunction", "uk_workflow_function_key") &&
				!m.HasColumn("tblLubanWorkflowFunction", "project_key") && !m.HasColumn("tblLubanWorkflowFunction", "app_key"),
			!m.HasColumn("tblLubanMCPConnection", "credential_ref") && !m.HasColumn("tblLubanMCPConnection", "credential_context"),
			!m.HasColumn("tblLubanTool", "connection_ref") && !m.HasColumn("tblLubanTool", "output_schema"),
			!m.HasColumn("tblLubanTaskRun", "last_trace_id"),
		}
		for i, query := range sqlStatements(simplifyCapabilitiesPreflight) {
			if done[i+1] {
				continue
			}
			var row struct {
				CheckName    string
				BlockingRows uint64
			}
			if err := conn.Raw(query).Scan(&row).Error; err != nil {
				return err
			}
			if row.BlockingRows > 0 {
				return fmt.Errorf("management migration %d blocked: %s (%d rows)", version, row.CheckName, row.BlockingRows)
			}
		}
		for i, statement := range sqlStatements(simplifyCapabilitiesSchema) {
			if !done[i] {
				if err := conn.Exec(statement).Error; err != nil {
					return fmt.Errorf("install 014_simplify_capabilities.mysql.sql step %d: %w", i+1, err)
				}
			}
		}
		return recordManagementChange(conn, version, 13, checksum, matches)
	})
}

func sqlStatements(script string) []string {
	var lines []string
	for _, line := range strings.Split(script, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "--") {
			lines = append(lines, line)
		}
	}
	var statements []string
	for _, part := range strings.Split(strings.Join(lines, "\n"), ";") {
		if statement := strings.TrimSpace(part); statement != "" {
			statements = append(statements, statement)
		}
	}
	return statements
}
