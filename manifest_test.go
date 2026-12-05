// manifest_test.go 校验融合模式（P-EXT-02）的 manifest 字段约束。
package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type capability struct {
	Kind    string   `json:"kind"`
	Ops     []string `json:"ops"`
	Formats []string `json:"formats"`
	Algos   []string `json:"algos"`
}

type manifestDoc struct {
	Schema       int          `json:"schema"`
	Name         string       `json:"name"`
	Display      string       `json:"display"`
	Version      string       `json:"version"`
	Entry        string       `json:"entry"`
	Args         []string     `json:"args"`
	TimeoutSec   int          `json:"timeout_sec"`
	Order        int          `json:"order"`
	Requires     []string     `json:"requires"`
	Accepts      []string     `json:"accepts"`
	ExtraMenu    bool         `json:"extra_menu"`
	Summary      string       `json:"summary"`
	Capabilities []capability `json:"capabilities"`
}

func loadManifest(t *testing.T) manifestDoc {
	t.Helper()
	data, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatalf("读取 manifest.json 失败：%v", err)
	}
	var doc manifestDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("manifest.json 不是合法 JSON：%v", err)
	}
	return doc
}

func TestManifestFusionFields(t *testing.T) {
	doc := loadManifest(t)

	if doc.Schema != 1 {
		t.Errorf("schema = %d", doc.Schema)
	}
	if doc.Name != "filemanager-ext" || doc.Display != "文件扩展" {
		t.Errorf("name/display = %q/%q", doc.Name, doc.Display)
	}
	if doc.Version != "0.2.0" {
		t.Errorf("manifest version = %q，期望 0.2.0", doc.Version)
	}
	if version != "0.2.0" {
		t.Errorf("main.version = %q，期望 0.2.0", version)
	}
	if doc.Entry != "bin/filemanager-ext" {
		t.Errorf("entry = %q", doc.Entry)
	}
	if doc.TimeoutSec != 300 || doc.Order != 100 {
		t.Errorf("timeout/order = %d/%d", doc.TimeoutSec, doc.Order)
	}
	// 融合模式硬约束：不再出现在主菜单 / 文件管理器「扩展…」。
	if len(doc.Accepts) != 0 {
		t.Errorf("accepts = %v，融合模式必须清空", doc.Accepts)
	}
	if doc.ExtraMenu {
		t.Error("extra_menu 必须为 false")
	}
	if strings.TrimSpace(doc.Summary) == "" {
		t.Error("summary 不能为空")
	}
	if len(doc.Requires) == 0 {
		t.Error("requires 不能为空")
	}
}

func TestManifestCapabilities(t *testing.T) {
	doc := loadManifest(t)
	byKind := map[string]capability{}
	for _, cap := range doc.Capabilities {
		byKind[cap.Kind] = cap
	}

	archive, ok := byKind["archive"]
	if !ok {
		t.Fatal("缺少 archive capability")
	}
	if strings.Join(archive.Ops, ",") != "unpack,pack" {
		t.Errorf("archive.ops = %v", archive.Ops)
	}
	mainBuiltin := map[string]bool{".zip": true, ".7z": true, ".tar.gz": true, ".rar": true}
	required := []string{
		".tar", ".tar.bz2", ".tbz2", ".tbz", ".tar.xz", ".txz", ".tar.zst", ".tzst",
		".gz", ".bz2", ".xz", ".zst", ".lz4",
		".cab", ".iso", ".arj", ".lzh", ".lha", ".cpio", ".xar", ".wim", ".rpm", ".deb",
	}
	formatSet := map[string]bool{}
	for _, format := range archive.Formats {
		if mainBuiltin[format] {
			t.Errorf("formats 不得包含主包内置格式：%s", format)
		}
		if format != strings.ToLower(format) || !strings.HasPrefix(format, ".") {
			t.Errorf("formats 必须小写带点：%q", format)
		}
		formatSet[format] = true
	}
	for _, want := range required {
		if !formatSet[want] {
			t.Errorf("formats 缺少 %s", want)
		}
	}
	if len(archive.Formats) != len(required) {
		t.Errorf("formats 数量 = %d，期望 %d", len(archive.Formats), len(required))
	}

	hashCap, ok := byKind["hash"]
	if !ok {
		t.Fatal("缺少 hash capability")
	}
	if strings.Join(hashCap.Algos, ",") != "MD5,SHA-1,SHA-512" {
		t.Errorf("hash.algos = %v", hashCap.Algos)
	}
	for _, algo := range hashCap.Algos {
		if strings.Contains(algo, "SHA-256") || algo == "SHA-256" {
			t.Errorf("algos 不得包含主包内置 SHA-256")
		}
	}

	if _, ok := byKind["storage"]; !ok {
		t.Error("缺少 storage capability")
	}
	if len(byKind) != 3 {
		t.Errorf("capabilities 数量 = %d，期望 3", len(byKind))
	}
}
