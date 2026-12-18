package web

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClarificationQuestionRequiresDedicatedResponse(t *testing.T) {
	for _, tc := range []struct {
		output any
		want   string
	}{
		{`{"luban_request_material":" 请给部署版本 "}`, "请给部署版本"},
		{"```json\n{\"luban_request_material\":\"请给部署版本\"}\n```", "请给部署版本"},
		{`{"luban_request_material":"请给部署版本","result":"成功"}`, ""},
		{`# 报告\n{"luban_request_material":"请给部署版本"}`, ""},
		{map[string]string{"luban_request_material": "请给部署版本"}, ""},
	} {
		if got := clarificationQuestion(tc.output); got != tc.want {
			t.Errorf("clarificationQuestion(%v) = %q, want %q", tc.output, got, tc.want)
		}
	}
}

func TestTaskInputKeepsSignedURLsEncryptedAndOutOfPreview(t *testing.T) {
	p := Platform{ModelKeyPath: t.TempDir() + "/masterkey"}
	if _, err := p.modelCipher(true); err != nil {
		t.Fatal(err)
	}
	input := json.RawMessage(`{"attachment":"https://files.example/notes.txt?token=fixture-secret"}`)
	sealed, err := p.sealTask("run_one", taskMaterial{Input: input})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sealed), "fixture-secret") || strings.Contains(taskPreview(input), "fixture-secret") {
		t.Fatal("signed URL leaked into the stored cipher or preview")
	}
	got, err := p.openTask(taskRun{RunID: "run_one", InputCipher: sealed})
	if err != nil || string(got.Input) != string(input) {
		t.Fatalf("restore input failed: %v", err)
	}
	if _, err := p.openTask(taskRun{RunID: "run_other", InputCipher: sealed}); err == nil {
		t.Fatal("ciphertext was accepted under a different Run ID")
	}
}
