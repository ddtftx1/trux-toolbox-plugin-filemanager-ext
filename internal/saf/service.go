// service.go 实现 P-EXT-04 / PK-24 的 saf-* 无交互服务（路径解析 + 流式读写 + 递归删除）。
//
// 主包只把 saf:/<label>/<sub> 原样传进来；URI 解析、label↔uri 映射、递归删除等
// SAF 语义全部在本包内完成（SPEC V-04/V-11）。
package saf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ddtftx1/trux-toolbox-plugin-filemanager-ext/internal/safpath"
)

// maxRemoveDepth 是递归删除的最大目录深度（防御异常 SAF 树）。
const maxRemoveDepth = 64

// maxRemoveEntries 是一次 saf-rm 递归删除的条目上限（防御失控）。
const maxRemoveEntries = 100000

// RootsList 返回本地列表里的根目录（saf-roots 的 data.roots）。
func (c *Client) RootsList() ([]Root, error) {
	stored, err := c.LoadStored()
	if err != nil {
		return nil, err
	}
	roots := make([]Root, 0, len(stored))
	for _, dir := range stored {
		roots = append(roots, Root{Label: dir.Name, URI: dir.URI})
	}
	return roots, nil
}

// ListPath 列出 saf:/<label>/<sub> 目录（saf-list）。
//
// saf:/ 根本身返回本地列表里的目录（dir=true），便于主包渲染根层。
func (c *Client) ListPath(ctx context.Context, p safpath.Path) ([]Entry, error) {
	if p.IsRoot() {
		roots, err := c.RootsList()
		if err != nil {
			return nil, err
		}
		entries := make([]Entry, 0, len(roots))
		for _, root := range roots {
			entries = append(entries, Entry{Name: root.Label, URI: root.URI, IsDir: true, Size: -1})
		}
		return entries, nil
	}
	uri, entry, err := c.resolve(ctx, p)
	if err != nil {
		return nil, err
	}
	if !entry.IsDir {
		return nil, fmt.Errorf("%w：%s", ErrNotDirectory, p.String())
	}
	entries, err := c.listURI(ctx, uri)
	if err != nil {
		return nil, fmt.Errorf("列出目录 %s 失败：%w", p.String(), err)
	}
	return entries, nil
}

// ReadPath 把 SAF 文件流式读到本地 dest（saf-read）。
func (c *Client) ReadPath(ctx context.Context, p safpath.Path, dest string) error {
	if p.IsRoot() {
		return fmt.Errorf("%w：不能读取根路径", ErrIsDirectory)
	}
	uri, entry, err := c.resolve(ctx, p)
	if err != nil {
		return err
	}
	if entry.IsDir {
		return fmt.Errorf("%w：%s", ErrIsDirectory, p.String())
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("创建本地目标目录失败：%w", err)
	}
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("打开本地目标文件失败：%w", err)
	}
	backend := c.backend()
	if streamErr := backend.ReadTo(ctx, uri, file); streamErr != nil {
		_ = file.Close()
		_ = os.Remove(dest)
		return mapSAFError("读取 SAF 文件失败", streamErr)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(dest)
		return fmt.Errorf("写入本地文件失败：%w", err)
	}
	return nil
}

// WritePath 把本地 src 流式写入 SAF 目标（saf-write）。
//
// 目标不存在时先 create（legacy 的 write 只能覆盖已存在文件）；存在则直接写入。
func (c *Client) WritePath(ctx context.Context, src string, p safpath.Path) error {
	if p.IsRoot() || len(p.Segments) == 0 {
		return errors.New("无效的 SAF 目标路径：缺少文件名")
	}
	info, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("本地源文件不存在")
		}
		return fmt.Errorf("读取本地源文件失败：%w", err)
	}
	if info.IsDir() {
		return errors.New("本地源路径是目录，saf-write 只支持文件")
	}

	parentSegments := p.Segments[:len(p.Segments)-1]
	name := p.Segments[len(p.Segments)-1]
	parentURI, err := c.resolveDirURI(ctx, safpath.Path{Raw: p.Raw, Root: p.Root, Segments: parentSegments})
	if err != nil {
		return err
	}

	targetURI := ""
	entries, err := c.listURI(ctx, parentURI)
	if err != nil {
		return fmt.Errorf("列出 SAF 父目录失败：%w", err)
	}
	for _, entry := range entries {
		if entry.Name != name {
			continue
		}
		if entry.IsDir {
			return fmt.Errorf("%w：%s", ErrIsDirectory, p.String())
		}
		targetURI = entry.URI
		break
	}
	if targetURI == "" {
		createdURI, createErr := c.backend().Create(ctx, parentURI, name)
		if createErr != nil {
			return mapSAFError("新建 SAF 文件失败", createErr)
		}
		createdURI = strings.TrimSpace(createdURI)
		if createdURI == "" {
			return errors.New("新建 SAF 文件失败：返回空 URI")
		}
		targetURI = createdURI
	}

	file, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("打开本地源文件失败：%w", err)
	}
	defer func() { _ = file.Close() }()
	if err := c.backend().WriteFrom(ctx, targetURI, file); err != nil {
		return mapSAFError("写入 SAF 文件失败", err)
	}
	return nil
}

// MkdirPath 在 SAF 中新建目录（saf-mkdir）。
func (c *Client) MkdirPath(ctx context.Context, p safpath.Path) error {
	if p.IsRoot() || len(p.Segments) == 0 {
		return errors.New("无效的 SAF 目录路径：缺少目录名")
	}
	parentSegments := p.Segments[:len(p.Segments)-1]
	name := p.Segments[len(p.Segments)-1]
	parentURI, err := c.resolveDirURI(ctx, safpath.Path{Raw: p.Raw, Root: p.Root, Segments: parentSegments})
	if err != nil {
		return err
	}
	entries, err := c.listURI(ctx, parentURI)
	if err != nil {
		return fmt.Errorf("列出 SAF 父目录失败：%w", err)
	}
	for _, entry := range entries {
		if entry.Name == name {
			return fmt.Errorf("%w：%s", ErrAlreadyExists, p.String())
		}
	}
	if _, err := c.backend().Mkdir(ctx, parentURI, name); err != nil {
		return mapSAFError("新建 SAF 目录失败", err)
	}
	return nil
}

// RemovePath 删除 SAF 文件或目录（saf-rm；目录递归删除，P-EXT-04 硬约束 4）。
func (c *Client) RemovePath(ctx context.Context, p safpath.Path) error {
	if p.IsRoot() {
		return errors.New("不能删除根路径")
	}
	uri, entry, err := c.resolve(ctx, p)
	if err != nil {
		return err
	}
	budget := maxRemoveEntries
	return c.removeURI(ctx, uri, entry.IsDir, 0, &budget)
}

// removeURI 递归删除一个 URI（先删子项，再删自身）。
func (c *Client) removeURI(ctx context.Context, uri string, isDir bool, depth int, budget *int) error {
	if depth > maxRemoveDepth {
		return errors.New("SAF 目录层级过深，已中止删除")
	}
	if *budget <= 0 {
		return errors.New("SAF 条目过多，已中止删除")
	}
	*budget--

	if isDir {
		children, err := c.listURI(ctx, uri)
		if err != nil {
			return fmt.Errorf("列出待删除目录失败：%w", err)
		}
		for _, child := range children {
			if err := c.removeURI(ctx, child.URI, child.IsDir, depth+1, budget); err != nil {
				return err
			}
		}
	}
	code, err := c.backend().Remove(ctx, uri)
	if err != nil {
		return mapSAFError("删除 SAF 条目失败", err)
	}
	switch code {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("%w：目标不存在或无法删除（退出码 1）", ErrRemoveFailed)
	case 2:
		return fmt.Errorf("%w：URI 无效或已失效（退出码 2）", ErrNeedsReauth)
	default:
		return fmt.Errorf("%w：退出码 %d", ErrRemoveFailed, code)
	}
}

// resolve 把 saf:/<label>/<sub> 解析为文档 URI，并返回最后一级条目。
func (c *Client) resolve(ctx context.Context, p safpath.Path) (string, Entry, error) {
	if p.IsRoot() {
		return "", Entry{}, errors.New("根路径没有文档 URI")
	}
	root, err := c.findStoredRoot(p.Root)
	if err != nil {
		return "", Entry{}, err
	}
	uri := root.URI
	entry := Entry{Name: root.Name, URI: uri, IsDir: true, Size: -1}
	for index, segment := range p.Segments {
		entries, listErr := c.listURI(ctx, uri)
		if listErr != nil {
			return "", Entry{}, fmt.Errorf("解析路径 %s 失败：%w", p.String(), listErr)
		}
		var next *Entry
		for i := range entries {
			if entries[i].Name == segment {
				next = &entries[i]
				break
			}
		}
		if next == nil {
			return "", Entry{}, fmt.Errorf("%w：%s", ErrPathNotFound, pathPrefix(p, index+1))
		}
		if index < len(p.Segments)-1 && !next.IsDir {
			return "", Entry{}, fmt.Errorf("%w：%s", ErrNotDirectory, pathPrefix(p, index+1))
		}
		uri = next.URI
		entry = *next
	}
	return uri, entry, nil
}

// resolveDirURI 解析一个目录路径（允许根）为 URI。
func (c *Client) resolveDirURI(ctx context.Context, p safpath.Path) (string, error) {
	if p.IsRoot() {
		return "", errors.New("根路径不能作为操作目标")
	}
	uri, entry, err := c.resolve(ctx, p)
	if err != nil {
		return "", err
	}
	if !entry.IsDir {
		return "", fmt.Errorf("%w：%s", ErrNotDirectory, p.String())
	}
	return uri, nil
}

// listURI 列出 URI 目录；SAF 命令失败会转成可展示错误（退出码 2 视为需重新授权）。
func (c *Client) listURI(ctx context.Context, uri string) ([]Entry, error) {
	entries, err := c.backend().List(ctx, uri)
	if err != nil {
		return nil, mapSAFError("列出 SAF 目录失败", err)
	}
	return entries, nil
}

// findStoredRoot 按 label 查本地列表；URI 非法/失效的根目录直接提示重新授权。
func (c *Client) findStoredRoot(label string) (StoredDir, error) {
	stored, err := c.LoadStored()
	if err != nil {
		return StoredDir{}, err
	}
	for _, dir := range stored {
		if dir.Name != label {
			continue
		}
		if !isContentURI(dir.URI) {
			return StoredDir{}, fmt.Errorf("%w：本地存储目录 %q 的 URI 无效，请重新添加", ErrNeedsReauth, label)
		}
		return dir, nil
	}
	return StoredDir{}, fmt.Errorf("%w：%s", ErrUnknownRoot, label)
}

// pathPrefix 返回 saf:/<label>/<前 n 段>，用于路径不存在/不是目录的错误定位。
func pathPrefix(p safpath.Path, n int) string {
	return safpath.Prefix + p.Root + "/" + strings.Join(p.Segments[:n], "/")
}

// isContentURI 判断字符串是否是可用的 content:// URI。
func isContentURI(uri string) bool {
	return strings.HasPrefix(uri, "content://") && len(uri) > len("content://")
}

// mapSAFError 把底层 CommandError 归一化为中文错误；退出码 2 视为需重新授权。
func mapSAFError(prefix string, err error) error {
	if err == nil {
		return nil
	}
	var command *CommandError
	if errors.As(err, &command) {
		if command.ExitCode == 2 || command.ExitCode < 0 {
			return fmt.Errorf("%w：%s（%v）", ErrNeedsReauth, prefix, command)
		}
		return fmt.Errorf("%s：%w", prefix, err)
	}
	if errors.Is(err, ErrNeedsReauth) || errors.Is(err, ErrRemoveFailed) {
		return err
	}
	return fmt.Errorf("%s：%w", prefix, err)
}

// CopyToWriter 是给测试/调试用的流式读取辅助。
func (c *Client) CopyToWriter(ctx context.Context, p safpath.Path, dst io.Writer) error {
	if p.IsRoot() {
		return errors.New("不能读取根路径")
	}
	uri, entry, err := c.resolve(ctx, p)
	if err != nil {
		return err
	}
	if entry.IsDir {
		return fmt.Errorf("%w：%s", ErrIsDirectory, p.String())
	}
	if err := c.backend().ReadTo(ctx, uri, dst); err != nil {
		return mapSAFError("读取 SAF 文件失败", err)
	}
	return nil
}
