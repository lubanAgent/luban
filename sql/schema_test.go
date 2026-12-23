package schema

import (
	"slices"
	"strings"
	"testing"
)

func TestInstallSchema(t *testing.T) {
	tables, err := definitions(script)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string][]string{}
	for _, table := range tables {
		if len(table.columns) == 0 || seen[table.name] != nil {
			t.Fatalf("empty or duplicate table %s", table.name)
		}
		seen[table.name] = table.columns
	}
	if len(seen) != 41 {
		t.Fatalf("got %d tables, want 20 platform and 21 Trace tables", len(seen))
	}
	for table, column := range map[string]string{
		"tblLubanAgentRevision":  "source_draft_id",
		"tblLubanWorkspaceDraft": "lock_version",
		"tblLubanRunSnapshot":    "config_cipher",
		"tblLubanNodeCheckpoint": "visit_no",
		"tblLubanSkillRevision":  "save_hash",
		"tblLubanAgent":          "is_deleted",
		"tblLubanSkill":          "is_deleted",
		"tblLubanModel":          "model_type",
		"tblLubanMCPConnection":  "request_config",
		"tblLubanTaskRun":        "progress_json",
	} {
		if !slices.Contains(seen[table], column) {
			t.Errorf("missing %s.%s", table, column)
		}
	}
	if slices.Contains(seen["tblLubanTool"], "output_schema") {
		t.Error("obsolete tool output schema")
	}
}

func TestInitSQLBoundaries(t *testing.T) {
	for _, invalid := range []string{"", script + "DROP TABLE tblLubanAgent;", strings.TrimSuffix(strings.TrimSpace(script), ";")} {
		if _, err := definitions(invalid); err == nil {
			t.Fatal("accepted invalid init script")
		}
	}
}

func TestLegacyReceipts(t *testing.T) {
	for v := 1; v < version; v++ {
		if len(legacyChecksums[v]) != 64 || !knownLegacy(v, legacyChecksums[v]) || knownLegacy(v, "bad") {
			t.Errorf("unexpected checksum check for v%d", v)
		}
	}
	if knownLegacy(version, "") || knownLegacy(99, "") {
		t.Fatal("accepted unknown version")
	}
}
