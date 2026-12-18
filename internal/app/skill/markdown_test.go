package skill

import "testing"

func TestParseMarkdown(t *testing.T) {
	d, e := ParseMarkdown("\ufeff---\r\nname: 会议纪要\r\ndescription: >\n  整理会议记录\n  并列出待办\nmetadata: {team: ops}\n---\n查阅 references/手册.md")
	if e != nil || d.Name != "会议纪要" || d.Description != "整理会议记录 并列出待办\n" || !d.ExtraMetadata || d.Instructions != "查阅 references/手册.md" {
		t.Fatalf("%+v %v", d, e)
	}
	plain, e := ParseMarkdown("# 标题\n规则")
	if e != nil || plain.Name != "标题" {
		t.Fatal(plain, e)
	}
	for _, s := range []string{"---\nname: broken", "---\nname: x\n---\n", "---\nname: [a]\n---\nx"} {
		if _, err := ParseMarkdown(s); err == nil {
			t.Fatal("unexpected success")
		}
	}
}
