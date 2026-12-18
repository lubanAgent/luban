// Package tracefixture supplies the offline Trace example and SQLite tests.
package tracefixture

import (
	"fmt"
	"strings"
)

func SQLiteSchema() string {
	var sql strings.Builder
	sql.WriteString(`CREATE TABLE tblLubanTraceRun (
    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
    run_id TEXT NOT NULL,
    service TEXT NOT NULL,
    agent_key TEXT NOT NULL,
    business_type TEXT NOT NULL DEFAULT '',
    business_id TEXT NOT NULL DEFAULT '',
    request_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,
    started_at DATETIME NOT NULL,
    duration_ns INTEGER NOT NULL,
    error_msg TEXT,
    create_time INTEGER NOT NULL DEFAULT 0,
    update_time INTEGER NOT NULL DEFAULT 0,
    deleted INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX uk_trace_run_run_id ON tblLubanTraceRun(run_id);
CREATE INDEX idx_trace_run_agent_time ON tblLubanTraceRun(service, agent_key, started_at, run_id);
CREATE INDEX idx_trace_run_business ON tblLubanTraceRun(service, business_type, business_id, started_at);
CREATE INDEX idx_trace_run_time ON tblLubanTraceRun(started_at, run_id);
`)
	for i := range 20 {
		fmt.Fprintf(&sql, `CREATE TABLE tblLubanTraceSpan%[1]d (
    id INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
    run_id TEXT NOT NULL,
    span_id TEXT NOT NULL,
    parent_span_id TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL,
    status TEXT NOT NULL,
    started_at DATETIME NOT NULL,
    duration_ns INTEGER NOT NULL,
    event_json TEXT,
    create_time INTEGER NOT NULL DEFAULT 0,
    update_time INTEGER NOT NULL DEFAULT 0,
    deleted INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX uk_trace_span_identity%[1]d ON tblLubanTraceSpan%[1]d(run_id, span_id);
CREATE INDEX idx_trace_span_time%[1]d ON tblLubanTraceSpan%[1]d(started_at, run_id, span_id);
`, i)
	}
	return sql.String()
}
