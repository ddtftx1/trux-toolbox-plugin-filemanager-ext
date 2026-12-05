// Package safpath 解析主包使用的 SAF 虚拟路径（V-01 / V-06）。
//
// 语法（主包 SPEC 17）：saf:/<root label>/<sub path>
//   - saf:/                 根（只有 saf-roots 使用）
//   - saf:/Download         一个已添加目录
//   - saf:/Download/a.txt   目录内文件
//
// URI（content://...）只存在于插件内部，路径中不得出现 content:// 或 %3A。
package safpath

import (
	"errors"
	"fmt"
	"strings"
)

// Prefix 是 SAF 虚拟路径前缀。
const Prefix = "saf:/"

// Path 是解析后的 SAF 虚拟路径。
type Path struct {
	// Raw 是原始输入。
	Raw string
	// Root 是根目录显示名（saf:/ 时为空）。
	Root string
	// Segments 是根目录之下的路径段（已去除空段）。
	Segments []string
}

// IsSAF 判断字符串是否是 saf: 开头的虚拟路径。
func IsSAF(raw string) bool {
	return strings.HasPrefix(raw, "saf:")
}

// Parse 解析 SAF 虚拟路径；非法路径返回可展示的中文错误。
func Parse(raw string) (Path, error) {
	if !strings.HasPrefix(raw, Prefix) {
		return Path{}, fmt.Errorf("无效的 SAF 路径：%q（必须以 %s 开头）", raw, Prefix)
	}
	rest := raw[len(Prefix):]
	if strings.HasPrefix(rest, "/") {
		return Path{}, fmt.Errorf("无效的 SAF 路径：%q", raw)
	}
	rest = strings.TrimRight(rest, "/")
	if rest == "" {
		return Path{Raw: raw}, nil
	}
	if strings.Contains(rest, "content://") || strings.Contains(rest, "%3A") || strings.Contains(rest, "%3a") {
		return Path{}, fmt.Errorf("无效的 SAF 路径：%q（路径中不得出现 URI）", raw)
	}

	segments := strings.Split(rest, "/")
	cleaned := make([]string, 0, len(segments))
	for _, segment := range segments {
		if segment == "" {
			continue
		}
		if segment == "." || segment == ".." {
			return Path{}, fmt.Errorf("无效的 SAF 路径：%q（不允许 . 或 ..）", raw)
		}
		if strings.ContainsAny(segment, "\x00") {
			return Path{}, fmt.Errorf("无效的 SAF 路径：%q", raw)
		}
		cleaned = append(cleaned, segment)
	}
	if len(cleaned) == 0 {
		return Path{Raw: raw}, nil
	}
	return Path{
		Raw:      raw,
		Root:     cleaned[0],
		Segments: cleaned[1:],
	}, nil
}

// SubPath 返回根目录之下的子路径（以 "/" 开头；无子路径返回空串）。
func (p Path) SubPath() string {
	if len(p.Segments) == 0 {
		return ""
	}
	return "/" + strings.Join(p.Segments, "/")
}

// IsRoot 报告是否指向 saf:/ 根。
func (p Path) IsRoot() bool {
	return p.Root == ""
}

// String 返回规范化后的虚拟路径。
func (p Path) String() string {
	if p.Root == "" {
		return Prefix
	}
	return Prefix + p.Root + p.SubPath()
}

// ErrInvalid 是 SAF 路径错误的哨兵（便于上层判断）。
var ErrInvalid = errors.New("无效的 SAF 路径")
