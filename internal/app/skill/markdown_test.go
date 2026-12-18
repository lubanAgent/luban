package skill

import "testing"

func TestParseMarkdown(t *testing.T) {
	d, e := ParseMarkdown("\ufeff---\r\nname: 告警排查\r\ndescription: >\n  分析告警\n  并核实日志\nmetadata: {team: ops}\n---\n查阅 references/手册.md")
	if e != nil || d.Name != "告警排查" || d.Description != "分析告警 并核实日志\n" || !d.ExtraMetadata || d.Instructions != "查阅 references/手册.md" {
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
