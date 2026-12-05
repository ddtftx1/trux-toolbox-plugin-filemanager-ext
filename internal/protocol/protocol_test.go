// protocol_test.go 覆盖请求/结果行协议（主包 PACKAGING 第 4 节）。
package protocol

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestReadRequestWithContext(t *testing.T) {
	line := `{"schema":1,"op":"invoke","argv":[],"env":{"TERM":"xterm"},"cwd":"/tmp","context":{"source":"fm","dir":"/sdcard/Download","selected":["/sdcard/Download/a.csv"],"multi":false}}`
	req, err := ReadRequest(strings.NewReader(line + "\n"))
	if err != nil {
		t.Fatalf("ReadRequest 失败：%v", err)
	}
	if req.Schema != 1 || req.Op != "invoke" {
		t.Errorf("Schema/Op = %d/%q", req.Schema, req.Op)
	}
	if req.Context == nil || req.Context.Source != "fm" || req.Context.Dir != "/sdcard/Download" {
		t.Fatalf("Context = %+v", req.Context)
	}
	if got := req.SelectedPath(); got != "/sdcard/Download/a.csv" {
		t.Errorf("SelectedPath() = %q", got)
	}
}

func TestReadRequestWithoutContext(t *testing.T) {
	req, err := ReadRequest(strings.NewReader(`{"schema":1,"op":"invoke","argv":[],"env":{},"cwd":"/tmp"}`))
	if err != nil {
		t.Fatalf("ReadRequest 失败：%v", err)
	}
	if req.Context != nil {
		t.Errorf("Context = %+v，期望 nil", req.Context)
	}
	if got := req.SelectedPath(); got != "" {
		t.Errorf("SelectedPath() = %q，期望空", got)
	}
}

func TestReadRequestNoTrailingNewline(t *testing.T) {
	req, err := ReadRequest(strings.NewReader(`{"schema":1,"op":"invoke"}`))
	if err != nil {
		t.Fatalf("EOF 边界应接受：%v", err)
	}
	if req.Schema != 1 {
		t.Errorf("Schema = %d", req.Schema)
	}
}

func TestReadRequestErrors(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "空", input: "\n", want: "请求为空"},
		{name: "非法 JSON", input: "{", want: "请求 JSON 不合法"},
		{name: "schema 不对", input: `{"schema":2}`, want: "schema"},
		{name: "op 不支持", input: `{"schema":1,"op":"exec"}`, want: "不支持的 op"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ReadRequest(strings.NewReader(tc.input)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v，期望包含 %q", err, tc.want)
			}
		})
	}
}

func TestWriteResponseOneLine(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteResponse(&buf, Failure("boom")); err != nil {
		t.Fatalf("WriteResponse 失败：%v", err)
	}
	output := buf.String()
	if strings.Count(output, "\n") != 1 || !strings.HasSuffix(output, "\n") {
		t.Fatalf("结果必须恰好一行：%q", output)
	}
	var resp Response
	if err := json.Unmarshal([]byte(strings.TrimSpace(output)), &resp); err != nil {
		t.Fatalf("结果行不是合法 JSON：%v", err)
	}
	if resp.Schema != SchemaVersion || resp.OK || resp.Exit != 1 || resp.Error != "boom" {
		t.Errorf("Response = %+v", resp)
	}
}

func TestSuccessDefaultsSchema(t *testing.T) {
	var buf bytes.Buffer
	resp := Success()
	if resp.Schema != SchemaVersion || !resp.OK || resp.Exit != 0 {
		t.Errorf("Success() = %+v", resp)
	}
	if err := WriteResponse(&buf, resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"ok":true`) {
		t.Errorf("输出 = %q", buf.String())
	}
}

func TestFailureIsNotSuccess(t *testing.T) {
	resp := Failure("x")
	if resp.OK || resp.Exit != 1 {
		t.Errorf("Failure() = %+v", resp)
	}
}

func TestWriteResponseWithData(t *testing.T) {
	var buf bytes.Buffer
	resp := Response{Schema: SchemaVersion, OK: true, Exit: 0, Data: map[string]string{"algo": "MD5", "value": "abc"}}
	if err := WriteResponse(&buf, resp); err != nil {
		t.Fatalf("WriteResponse 失败：%v", err)
	}
	line := strings.TrimSpace(buf.String())
	if !strings.Contains(line, `"data":{"algo":"MD5","value":"abc"}`) {
		t.Errorf("结果行 = %s", line)
	}
	if strings.Count(buf.String(), "\n") != 1 {
		t.Errorf("结果行必须恰好一行：%q", buf.String())
	}

	var plain bytes.Buffer
	if err := WriteResponse(&plain, Success()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain.String(), `"data"`) {
		t.Errorf("无数据时不应输出 data 字段：%q", plain.String())
	}
}
