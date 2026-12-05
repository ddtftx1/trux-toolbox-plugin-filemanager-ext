// manifest_test.go 校验融合模式（P-EXT-02）的 manifest 字段约束。
package main

import (
	"encoding/json"
	"os"
	"regexp"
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

// semverShape 是 x.y.z 形式的版本号（FIX-06）。
var semverShape = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

func TestManifestFusionFields(t *testing.T) {
	doc := loadManifest(t)

	if doc.Schema != 1 {
		t.Errorf("schema = %d", doc.Schema)
	}
	if doc.Name != "filemanager-ext" || doc.Display != "文件扩展" {
		t.Errorf("name/display = %q/%q", doc.Name, doc.Display)
	}
	// 版本号不写死字面量（FIX-06）：只校两处一致 + 形如 x.y.z。
	// 硬编码会让「改版本号」变成「改测试」，且 CI 会因忘记改测试而失败。
	if doc.Version != version {
		t.Errorf("manifest version = %q，main.version = %q，两者必须一致", doc.Version, version)
	}
	if !semverShape.MatchString(doc.Version) {
		t.Errorf("version = %q，应为 x.y.z 形式", doc.Version)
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

	var unpackCap, packCap *capability
	archiveCaps := 0
	kinds := map[string]int{}
	for i := range doc.Capabilities {
		cap := &doc.Capabilities[i]
		kinds[cap.Kind]++
		if cap.Kind != "archive" {
			continue
		}
		archiveCaps++
		ops := strings.Join(cap.Ops, ",")
		switch ops {
		case "unpack":
			unpackCap = cap
		case "pack":
			packCap = cap
		default:
			t.Errorf("archive capability ops = %v，只允许单独 unpack 或 pack", cap.Ops)
		}
	}
	if archiveCaps != 2 {
		t.Fatalf("archive capability 数量 = %d，期望 2（unpack/pack 各一条）", archiveCaps)
	}
	if unpackCap == nil || packCap == nil {
		t.Fatalf("缺少 unpack 或 pack capability：%+v", doc.Capabilities)
	}

	mainBuiltin := map[string]bool{".zip": true, ".7z": true, ".tar.gz": true, ".rar": true, ".tgz": true}
	unpackExpected := []string{
		".tar", ".tar.bz2", ".tbz2", ".tbz", ".tar.xz", ".txz", ".tar.zst", ".tzst",
		".gz", ".bz2", ".xz", ".zst", ".lz4",
		".cab", ".iso", ".arj", ".lzh", ".lha", ".cpio", ".xar", ".wim", ".rpm", ".deb",
	}
	packExpected := []string{
		".tar", ".tar.bz2", ".tbz2", ".tbz", ".tar.xz", ".txz", ".tar.zst", ".tzst",
		".gz", ".bz2", ".xz", ".zst",
	}

	checkSet := func(name string, got []string, expected []string) map[string]bool {
		set := map[string]bool{}
		for _, format := range got {
			if mainBuiltin[format] {
				t.Errorf("%s formats 不得包含主包内置格式：%s", name, format)
			}
			if format != strings.ToLower(format) || !strings.HasPrefix(format, ".") {
				t.Errorf("%s formats 必须小写带点：%q", name, format)
			}
			set[format] = true
		}
		for _, want := range expected {
			if !set[want] {
				t.Errorf("%s formats 缺少 %s", name, want)
			}
		}
		if len(got) != len(expected) {
			t.Errorf("%s formats 数量 = %d，期望 %d", name, len(got), len(expected))
		}
		return set
	}

	unpackSet := checkSet("unpack", unpackCap.Formats, unpackExpected)
	packSet := checkSet("pack", packCap.Formats, packExpected)

	// P-EXT-03：压缩白名单不能包含只能解压的格式。
	for _, notPack := range []string{".cab", ".iso", ".wim", ".lz4", ".deb"} {
		if packSet[notPack] {
			t.Errorf("pack 白名单不应包含 %s（只能解压）", notPack)
		}
		if !unpackSet[notPack] {
			t.Errorf("unpack 应包含 %s", notPack)
		}
	}

	hashCap, ok := func() (capability, bool) {
		for _, cap := range doc.Capabilities {
			if cap.Kind == "hash" {
				return cap, true
			}
		}
		return capability{}, false
	}()
	if !ok {
		t.Fatal("缺少 hash capability")
	}
	if strings.Join(hashCap.Algos, ",") != "MD5,SHA-1,SHA-512" {
		t.Errorf("hash.algos = %v", hashCap.Algos)
	}
	for _, algo := range hashCap.Algos {
		if strings.EqualFold(algo, "SHA-256") {
			t.Errorf("algos 不得包含主包内置 SHA-256")
		}
	}
	if kinds["storage"] != 1 {
		t.Errorf("storage capability 数量 = %d，期望 1", kinds["storage"])
	}
	if len(doc.Capabilities) != 4 {
		t.Errorf("capabilities 总数 = %d，期望 4", len(doc.Capabilities))
	}
}
