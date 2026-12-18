package mysql

import "testing"

func TestWorkflowFields(t *testing.T) {
	for _, tc := range []struct {
		schema string
		want   bool
	}{
		{`{"type":"object","properties":{"code":{"type":"string","examples":["0012"]},"document":{"type":"string","format":"binary"}},"required":["document"]}`, true},
		{`{"type":"object","properties":{"n":{"type":"number"}}}`, false},
		{`{"type":"object","properties":{"f":{"type":"string","format":"date"}}}`, false},
		{`{"type":"object","properties":{"f":{"type":"string","format":"binary","examples":["abc"]}}}`, false},
		{`{"type":"object","anyOf":[{}]}`, false},
	} {
		if workflowFieldsSupported([]byte(tc.schema)) != tc.want {
			t.Errorf("unexpected result for %s", tc.schema)
		}
	}
}
