package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type scope struct {
	ProjectID int64  `json:"projectId" jsonschema:"Apifox 项目 ID"`
	Branch    string `json:"branch" jsonschema:"目标分支名或分支 ID，例如 main"`
}

func (s scope) flags() ([]string, error) {
	if s.ProjectID <= 0 {
		return nil, errors.New("projectId 必须为正整数")
	}
	if s.Branch == "" || strings.TrimSpace(s.Branch) != s.Branch || strings.ContainsAny(s.Branch, "\x00\r\n") {
		return nil, errors.New("branch 必须显式指定有效的分支名或分支 ID")
	}
	return []string{"--project", strconv.FormatInt(s.ProjectID, 10), "--branch=" + s.Branch}, nil
}

type listProjectsInput struct {
	TeamID *int64 `json:"teamId,omitempty" jsonschema:"可选的 Apifox 团队 ID，省略时列出当前账号可访问的项目"`
}

type projectSummary struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type listProjectsOutput struct {
	Projects []projectSummary `json:"projects"`
}

type findInput struct {
	scope
	Method string `json:"method" jsonschema:"HTTP 方法，例如 GET"`
	Path   string `json:"path" jsonschema:"接口路径，例如 /users/{id}，精确匹配"`
}

type writeInput struct {
	scope
	EndpointID *int64         `json:"endpointId,omitempty" jsonschema:"更新时必填，创建时省略"`
	Create     bool           `json:"create,omitempty" jsonschema:"显式设为 true 才创建接口"`
	Fields     map[string]any `json:"fields" jsonschema:"要写入的 Apifox 原生字段。对象和数组按整个顶层字段替换"`
}

type verifyInput struct {
	scope
	EndpointID int64          `json:"endpointId" jsonschema:"要重新读取的 Apifox 接口 ID"`
	Expected   map[string]any `json:"expected" jsonschema:"使用 write 返回的 expected，或指定要精确核对的顶层字段"`
}

type endpointSummary struct {
	ID     int64  `json:"id"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Name   string `json:"name"`
}

type difference struct {
	Field    string          `json:"field"`
	Expected any             `json:"expected"`
	Actual   json.RawMessage `json:"actual"`
	Present  bool            `json:"present"`
}

func newServer(c cli) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "apifox-mcp-server", Version: "0.1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "apifox_list_projects",
		Description: "列出当前 Apifox 账号可访问的项目，支持按团队 ID 筛选。返回项目 ID、名称和描述。",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPointer(true)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listProjectsInput) (*mcp.CallToolResult, listProjectsOutput, error) {
		out, err := c.listProjects(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "apifox_find_endpoint",
		Description: "按项目、分支、方法和路径精确定位接口并返回当前定义。若有重名路由，返回候选接口。",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPointer(true)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in findInput) (*mcp.CallToolResult, map[string]any, error) {
		out, err := c.find(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "apifox_write_endpoint",
		Description: "按 ID 更新接口，或显式创建接口。仅提交传入的顶层字段。编辑复杂字段时先读定义，再提交该字段的完整新值。",
		Annotations: &mcp.ToolAnnotations{OpenWorldHint: boolPointer(true)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in writeInput) (*mcp.CallToolResult, map[string]any, error) {
		out, err := c.write(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "apifox_verify_endpoint",
		Description: "按 ID 从目标分支重新读取接口，精确核对指定字段并返回差异。",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPointer(true)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in verifyInput) (*mcp.CallToolResult, map[string]any, error) {
		out, err := c.verify(ctx, in)
		return nil, out, err
	})
	return server
}

func boolPointer(value bool) *bool { return &value }

func (c cli) listProjects(ctx context.Context, in listProjectsInput) (listProjectsOutput, error) {
	var out listProjectsOutput
	args := []string{"project", "list"}
	if in.TeamID != nil {
		if *in.TeamID <= 0 {
			return out, errors.New("teamId 必须为正整数")
		}
		args = append(args, "--team", strconv.FormatInt(*in.TeamID, 10))
	}
	data, err := c.run(ctx, args...)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(data, &out.Projects); err != nil || out.Projects == nil {
		return out, errors.New("CLI 未返回有效的项目列表")
	}
	return out, nil
}

func (c cli) find(ctx context.Context, in findInput) (map[string]any, error) {
	flags, err := in.flags()
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(in.Path, "/") || strings.TrimSpace(in.Path) != in.Path || strings.ContainsAny(in.Path, "\x00\r\n") {
		return nil, errors.New("path 必须是以 / 开头的 Apifox 接口路径")
	}
	if in.Method == "" || strings.IndexFunc(in.Method, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}) >= 0 {
		return nil, errors.New("method 必须是有效的 HTTP 方法")
	}
	args := append([]string{"endpoint", "list", "--path-contains=" + in.Path}, flags...)
	data, err := c.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	var endpoints []endpointSummary
	if err := json.Unmarshal(data, &endpoints); err != nil || endpoints == nil {
		return nil, errors.New("CLI 未返回有效的接口列表")
	}
	matches := make([]endpointSummary, 0)
	for _, endpoint := range endpoints {
		if endpoint.Path == in.Path && strings.EqualFold(endpoint.Method, in.Method) {
			if endpoint.ID <= 0 {
				return nil, errors.New("CLI 列表中的接口缺少有效 ID")
			}
			matches = append(matches, endpoint)
		}
	}
	out := map[string]any{"projectId": in.ProjectID, "branch": in.Branch, "matches": matches}
	switch len(matches) {
	case 0:
		out["status"] = "not_found"
	case 1:
		id := matches[0].ID
		definition, err := c.get(ctx, flags, id)
		if err != nil {
			return nil, err
		}
		var path, method string
		_ = json.Unmarshal(definition["path"], &path)
		_ = json.Unmarshal(definition["method"], &method)
		if path != in.Path || !strings.EqualFold(method, in.Method) {
			return nil, errors.New("接口在列表查询后发生变化，请重新查找")
		}
		out["status"], out["endpointId"], out["definition"] = "found", id, definition
	default:
		out["status"] = "ambiguous"
	}
	return out, nil
}

func (c cli) get(ctx context.Context, flags []string, id int64) (map[string]json.RawMessage, error) {
	args := append([]string{"endpoint", "get", strconv.FormatInt(id, 10)}, flags...)
	data, err := c.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	var definition map[string]json.RawMessage
	if err := json.Unmarshal(data, &definition); err != nil || endpointID(definition["id"]) != id {
		return nil, errors.New("CLI 未返回与请求 ID 一致的接口定义")
	}
	return definition, nil
}

func endpointID(raw json.RawMessage) int64 {
	id, _ := strconv.ParseInt(strings.Trim(string(raw), "\""), 10, 64)
	return id
}

func (c cli) write(ctx context.Context, in writeInput) (map[string]any, error) {
	flags, err := in.flags()
	if err != nil {
		return nil, err
	}
	if (in.Create && in.EndpointID != nil) || (!in.Create && (in.EndpointID == nil || *in.EndpointID <= 0)) {
		return nil, errors.New("更新必须指定正整数 endpointId，创建必须设置 create=true 并省略 endpointId")
	}
	if len(in.Fields) == 0 {
		return nil, errors.New("fields 至少需要一个字段")
	}
	operation := "update"
	if in.Create {
		operation = "create"
	}
	schema := "endpoint-" + operation
	data, err := c.run(ctx, "cli-schema", "get", schema)
	if err != nil {
		return nil, err
	}
	var definition struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(data, &definition); err != nil || len(definition.Properties) == 0 {
		return nil, errors.New("CLI 未返回有效的写入 schema")
	}
	for field := range in.Fields {
		if _, ok := definition.Properties[field]; !ok {
			return nil, fmt.Errorf("不支持写入字段 %q", field)
		}
	}
	if method, ok := in.Fields["method"].(string); ok {
		in.Fields["method"] = strings.ToLower(method)
	}
	if value, supplied := in.Fields["path"]; supplied {
		path, ok := value.(string)
		if !ok || !strings.HasPrefix(path, "/") || strings.TrimSpace(path) != path || strings.ContainsAny(path, "\x00\r\n") {
			return nil, errors.New("fields.path 必须是以 / 开头的接口路径")
		}
	}

	payload, err := json.Marshal(in.Fields)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "apifox-mcp-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "endpoint.json")
	if err := os.WriteFile(file, payload, 0600); err != nil {
		return nil, err
	}
	if _, err := c.run(ctx, "cli-schema", "validate", schema, "--file", file); err != nil {
		return nil, err
	}
	args := []string{"endpoint", operation}
	if !in.Create {
		args = append(args, strconv.FormatInt(*in.EndpointID, 10))
	}
	args = append(args, flags...)
	data, err = c.run(ctx, append(args, "--file", file)...)
	if err != nil {
		return nil, err
	}

	var id int64
	if in.EndpointID != nil {
		id = *in.EndpointID
	}
	if in.Create {
		var created struct {
			ID         json.RawMessage `json:"id"`
			EndpointID json.RawMessage `json:"endpointId"`
		}
		_ = json.Unmarshal(data, &created)
		id = endpointID(created.ID)
		if id <= 0 {
			id = endpointID(created.EndpointID)
		}
		if id <= 0 {
			id = endpointID(data)
		}
		if id <= 0 {
			// The write already succeeded. Report this without inviting a retry.
			return map[string]any{"status": "created_id_unknown", "projectId": in.ProjectID, "branch": in.Branch,
				"expected": in.Fields, "message": "CLI 已报告创建成功，但响应无可识别 ID。按方法和路径查找新接口后再核对。"}, nil
		}
	}
	return map[string]any{"status": operation + "d", "projectId": in.ProjectID, "branch": in.Branch,
		"endpointId": id, "expected": in.Fields}, nil
}

func (c cli) verify(ctx context.Context, in verifyInput) (map[string]any, error) {
	flags, err := in.flags()
	if err != nil {
		return nil, err
	}
	if in.EndpointID <= 0 || len(in.Expected) == 0 {
		return nil, errors.New("必须提供正整数 endpointId 和至少一个待核对的 expected 字段")
	}
	definition, err := c.get(ctx, flags, in.EndpointID)
	if err != nil {
		return nil, err
	}
	differences := make([]difference, 0)
	for field, expected := range in.Expected {
		raw, present := definition[field]
		expectedJSON, err := json.Marshal(expected)
		if err != nil {
			return nil, err
		}
		if !present || !equalJSON(raw, expectedJSON) {
			differences = append(differences, difference{field, expected, raw, present})
		}
	}
	sort.Slice(differences, func(i, j int) bool { return differences[i].Field < differences[j].Field })
	return map[string]any{"verified": len(differences) == 0, "differences": differences,
		"projectId": in.ProjectID, "branch": in.Branch, "endpointId": in.EndpointID}, nil
}

func equalJSON(a, b []byte) bool {
	var left, right any
	decoderA := json.NewDecoder(bytes.NewReader(a))
	decoderB := json.NewDecoder(bytes.NewReader(b))
	decoderA.UseNumber()
	decoderB.UseNumber()
	return decoderA.Decode(&left) == nil && decoderB.Decode(&right) == nil && reflect.DeepEqual(left, right)
}
