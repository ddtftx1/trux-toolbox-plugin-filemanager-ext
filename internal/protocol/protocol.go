// Package protocol 定义主包 <-> 附加包之间的一行 JSON 请求/结果协议
// （主包 docs/PACKAGING.md 第 4 节：schema/op/argv/env/cwd/context）。
package protocol

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// SchemaVersion 是唯一支持的协议 schema（主包新增可选字段不升版本）。
const SchemaVersion = 1

// opInvoke 是目前唯一支持的操作。
const opInvoke = "invoke"

// Context 是主包提供的调用上下文（PK-19）；从主菜单进入时整体可能缺席（nil）。
type Context struct {
	Source   string   `json:"source"`
	Dir      string   `json:"dir"`
	Selected []string `json:"selected"`
	Multi    bool     `json:"multi"`
}

// Request 是主包写到 stdin 的一行请求。
type Request struct {
	Schema  int               `json:"schema"`
	Op      string            `json:"op"`
	Argv    []string          `json:"argv"`
	Env     map[string]string `json:"env"`
	Cwd     string            `json:"cwd"`
	Context *Context          `json:"context"`
}

// Response 是附加包写到 stdout 最后一行、供主包解析的结果。
//
// Data 用于融合模式（P-EXT-02）携带结构化结果，例如 hash 的
// {"algo":"MD5","value":"..."}；其它结果行省略该字段。
type Response struct {
	Schema int    `json:"schema"`
	OK     bool   `json:"ok"`
	Exit   int    `json:"exit"`
	Error  string `json:"error,omitempty"`
	Data   any    `json:"data,omitempty"`
}

// ReadRequest 从 r 读取一行 JSON 请求并校验 schema/op。
//
// 只读一行：主包写完请求即关闭 stdin；这里允许最后一行没有换行符（EOF 边界）。
func ReadRequest(r io.Reader) (Request, error) {
	reader := bufio.NewReaderSize(r, 64*1024)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return Request{}, fmt.Errorf("读取请求失败：%w", err)
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return Request{}, errors.New("请求为空")
	}

	var req Request
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		return Request{}, fmt.Errorf("请求 JSON 不合法：%w", err)
	}
	if req.Schema != SchemaVersion {
		return Request{}, fmt.Errorf("请求 schema 必须为 %d，实际为 %d", SchemaVersion, req.Schema)
	}
	if req.Op != "" && req.Op != opInvoke {
		return Request{}, fmt.Errorf("不支持的 op：%q", req.Op)
	}
	return req, nil
}

// SelectedPath 返回默认路径：优先 context.selected[0]，否则 context.dir。
//
// PK-19：凡是需要知道「用户选中了什么」的包必须读 context，不能读 cwd。
func (r Request) SelectedPath() string {
	if r.Context == nil {
		return ""
	}
	if len(r.Context.Selected) > 0 {
		return r.Context.Selected[0]
	}
	return r.Context.Dir
}

// ContextDir 返回文件管理器当前目录（可能为空）。
func (r Request) ContextDir() string {
	if r.Context == nil {
		return ""
	}
	return r.Context.Dir
}

// WriteResponse 把结果写成恰好一行 JSON（含结尾换行），并保证是 stdout 的最后一行。
func WriteResponse(w io.Writer, resp Response) error {
	if resp.Schema == 0 {
		resp.Schema = SchemaVersion
	}
	encoded, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("结果 JSON 编码失败：%w", err)
	}
	if _, err := w.Write(append(encoded, '\n')); err != nil {
		return fmt.Errorf("结果 JSON 输出失败：%w", err)
	}
	return nil
}

// Success 返回成功结果行。
func Success() Response {
	return Response{Schema: SchemaVersion, OK: true, Exit: 0}
}

// Failure 返回失败结果行（退出码固定 1）。
func Failure(message string) Response {
	return Response{Schema: SchemaVersion, OK: false, Exit: 1, Error: message}
}
