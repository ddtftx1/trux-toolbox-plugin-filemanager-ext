// safpath_test.go 覆盖 SAF 虚拟路径解析（SPEC 17 V-01）。
package safpath

import (
	"strings"
	"testing"
)

func TestParseValid(t *testing.T) {
	cases := []struct {
		raw      string
		root     string
		segments []string
		sub      string
		normal   string
	}{
		{raw: "saf:/", normal: "saf:/"},
		{raw: "saf:/Download", root: "Download", normal: "saf:/Download"},
		{raw: "saf:/Download/", root: "Download", normal: "saf:/Download"},
		{raw: "saf:/Download/a.txt", root: "Download", segments: []string{"a.txt"}, sub: "/a.txt", normal: "saf:/Download/a.txt"},
		{raw: "saf:/Download/sub/a.txt", root: "Download", segments: []string{"sub", "a.txt"}, sub: "/sub/a.txt", normal: "saf:/Download/sub/a.txt"},
		{raw: "saf:/Download (2)/a", root: "Download (2)", segments: []string{"a"}, sub: "/a", normal: "saf:/Download (2)/a"},
		{raw: "saf:/中文目录/文件.txt", root: "中文目录", segments: []string{"文件.txt"}, sub: "/文件.txt", normal: "saf:/中文目录/文件.txt"},
	}
	for _, tc := range cases {
		path, err := Parse(tc.raw)
		if err != nil {
			t.Errorf("Parse(%q) 失败：%v", tc.raw, err)
			continue
		}
		if path.Root != tc.root {
			t.Errorf("Parse(%q).Root = %q，期望 %q", tc.raw, path.Root, tc.root)
		}
		if strings.Join(path.Segments, "|") != strings.Join(tc.segments, "|") {
			t.Errorf("Parse(%q).Segments = %v，期望 %v", tc.raw, path.Segments, tc.segments)
		}
		if path.SubPath() != tc.sub {
			t.Errorf("Parse(%q).SubPath = %q，期望 %q", tc.raw, path.SubPath(), tc.sub)
		}
		if path.String() != tc.normal {
			t.Errorf("Parse(%q).String = %q，期望 %q", tc.raw, path.String(), tc.normal)
		}
	}
}

func TestParseInvalid(t *testing.T) {
	cases := []string{
		"",
		"saf:foo",
		"saf://Download",
		"content://x/y",
		"/Download",
		"saf:/Download/../etc",
		"saf:/Download/./x",
		"saf:/Download/%3A",
		"saf:/Download/content://x",
	}
	for _, raw := range cases {
		if _, err := Parse(raw); err == nil {
			t.Errorf("Parse(%q) 应报错", raw)
		}
	}
}

func TestIsRootAndIsSAF(t *testing.T) {
	root, err := Parse("saf:/")
	if err != nil || !root.IsRoot() {
		t.Fatalf("saf:/ 应是根：%+v, %v", root, err)
	}
	dir, err := Parse("saf:/Download")
	if err != nil || dir.IsRoot() {
		t.Fatalf("saf:/Download 不应是根：%+v, %v", dir, err)
	}
	if !IsSAF("saf:/D") || IsSAF("content://x") || IsSAF("/D") {
		t.Error("IsSAF 判定错误")
	}
}
