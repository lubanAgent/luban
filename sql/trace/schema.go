// Package trace installs the Trace tables only during explicit platform migration.
package trace

import (
	_ "embed"
	"gorm.io/gorm"
	"strings"
)

//go:embed 001_create_tables.mysql.sql
var schema string

func Install(db *gorm.DB) error {
	for _, stmt := range strings.Split(schema, ";") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if err := db.Exec(strings.Replace(stmt, "CREATE TABLE ", "CREATE TABLE IF NOT EXISTS ", 1)).Error; err != nil {
			return err
		}
	}
	return nil
}

// Ready checks every physical shard before the server accepts runs.
func Ready(db *gorm.DB) bool {
	var tables []string
	for _, line := range strings.Split(schema, "\n") {
		if strings.HasPrefix(line, "CREATE TABLE ") {
			tables = append(tables, strings.Fields(line)[2])
		}
	}
	var count int64
	return len(tables) > 0 && db.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_type='BASE TABLE' AND table_name IN ?", tables).Scan(&count).Error == nil && count == int64(len(tables))
}
