package mysql

import (
	"context"
	"testing"
)

func TestSkillTreePaths(t *testing.T) {
	for _, paths := range [][]string{{"SKILL.md"}, {"SKILL.md/x.txt"}, {"refs", "refs/a.py"}, {"refs/a.py", "refs"}, {"../guide.md"}, {"x.yaml", "x.yaml"}} {
		d := Definition{Key: "notes", Name: "整理纪要", Instructions: "使用规则"}
		for _, p := range paths {
			d.Files = append(d.Files, FileInput{Path: p})
		}
		if err := d.validate("skills"); err == nil {
			t.Fatalf("accepted conflicting paths %v", paths)
		}
	}
}
func TestRenameUsesPreviousSkillRevision(t *testing.T) {
	old := []File{{RelativePath: "references/a.md", ObjectKey: "old-object", Bucket: "private", SizeBytes: 3}}
	d := Definition{Files: []FileInput{{Path: "rules/a.conf", SourcePath: "references/a.md"}}}
	files, err := prepareFiles(context.Background(), nil, d, old)
	if err != nil || len(files) != 1 || files[0].ObjectKey != "old-object" || files[0].RelativePath != "rules/a.conf" || old[0].RelativePath != "references/a.md" {
		t.Fatalf("rename failed: %v %v", files, err)
	}
	d.Files[0].SourcePath = "another-revision/secret.md"
	if _, err := prepareFiles(context.Background(), nil, d, old); err == nil {
		t.Fatal("unbound object was accepted")
	}
}
