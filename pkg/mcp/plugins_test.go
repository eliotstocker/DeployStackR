package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deploystackr/pkg/config"
	"deploystackr/pkg/plugin"
	"deploystackr/pkg/store"
)

func TestBuildPluginToolSchemaClonesInputSchemaProperties(t *testing.T) {
	origProps := map[string]any{
		"path_prefix": map[string]any{"type": "string"},
		"top_n":       map[string]any{"type": "integer"},
	}
	origReq := []string{"path_prefix"}
	act := plugin.ActionSpec{
		ID:          "language_stats",
		Title:       "Language Stats",
		Scope:       "service",
		ExposeMCP:   true,
		InputSchema: map[string]any{"type": "object", "properties": origProps, "required": origReq},
	}

	s1 := buildPluginToolSchema(act)
	props1 := s1["properties"].(map[string]any)
	if _, ok := props1["service"]; !ok {
		t.Fatal("expected service property injected into merged schema")
	}
	if _, ok := props1["context_repo"]; !ok {
		t.Fatal("expected context_repo property injected into merged schema")
	}
	if _, ok := props1["path_prefix"]; !ok {
		t.Fatal("expected custom path_prefix property preserved")
	}
	if _, mutated := origProps["service"]; mutated {
		t.Fatal("buildPluginToolSchema mutated original InputSchema properties map")
	}

	req1 := s1["required"].([]string)
	req1[0] = "changed"
	if origReq[0] != "path_prefix" {
		t.Fatal("buildPluginToolSchema mutated original required slice")
	}
}

func TestMCPPluginToolsListAndCall(t *testing.T) {
	tmpDir := t.TempDir()
	pluginsDir := filepath.Join(tmpDir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	manifestJSON := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"repo-inspector","name":"Repo Inspector","version":"1.0.0","capabilities":{"mcp_tools":true},"actions":[{"id":"language_stats","title":"Language Stats","description":"Compute repository language stats.","scope":"service","required_permission":"read","expose_mcp":true,"input_schema":{"type":"object","properties":{"path_prefix":{"type":"string"},"top_n":{"type":"integer"}}}}]}}`
	wasmBytes := buildTestMCPWasm(
		manifestJSON,
		`"path_prefix":"pkg/"`,
		`{"ok":true,"result":{"result":{"total_files":7,"prefix":"pkg/"}}}`,
		`{"ok":true,"result":{"result":{"total_files":42}}}`,
	)
	if err := os.WriteFile(filepath.Join(pluginsDir, "repo-inspector.wasm"), wasmBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	boolPtrTrue := true
	boolPtrFalse := false
	baseCfg := func(mcpGranted bool) *config.Config {
		grant := boolPtrFalse
		if mcpGranted {
			grant = boolPtrTrue
		}
		return &config.Config{
			Version: "1",
			Services: map[string]*config.ServiceConfig{
				"deploystackr": {
					DisplayName: "DeployStackr",
					Context:     config.ContextConfig{Repo: "eliotstocker/deploystackr"},
				},
			},
			Plugins: &config.PluginsConfig{
				Dir: pluginsDir,
				Installed: map[string]*config.PluginEntryConfig{
					"repo-inspector": {
						Enabled: &boolPtrTrue,
						Capabilities: &config.PluginCapabilityGrants{
							MCPTools: &grant,
						},
					},
				},
			},
		}
	}

	//1. When server config does NOT grant mcp_tools, tools/list must omit plugin tools
	cfgDenied := baseCfg(false)
	pmDenied := plugin.NewManager(cfgDenied, pluginsDir, plugin.HostDeps{Config: cfgDenied, Store: store.NewMemoryStore()})
	defer pmDenied.Close(context.Background())
	if err := pmDenied.LoadAll(context.Background()); err != nil {
		t.Fatalf("LoadAll denied: %v", err)
	}
	srvDenied := NewServer(Deps{Config: cfgDenied, Store: store.NewMemoryStore(), Plugins: pmDenied})
	deniedList := rpcCall(t, srvDenied, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if strings.Contains(deniedList, "plugin_repo-inspector_language_stats") {
		t.Fatalf("expected plugin MCP tool omitted without mcp_tools grant: %s", deniedList)
	}

	//2. When server config grants mcp_tools: true, tools/list exposes plugin tool + custom schema and tools/call forwards args
	cfgGranted := baseCfg(true)
	pmGranted := plugin.NewManager(cfgGranted, pluginsDir, plugin.HostDeps{Config: cfgGranted, Store: store.NewMemoryStore()})
	defer pmGranted.Close(context.Background())
	if err := pmGranted.LoadAll(context.Background()); err != nil {
		t.Fatalf("LoadAll granted: %v", err)
	}
	srvGranted := NewServer(Deps{Config: cfgGranted, Store: store.NewMemoryStore(), Plugins: pmGranted})

	listBody := rpcCall(t, srvGranted, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if !strings.Contains(listBody, `"plugin_repo-inspector_language_stats"`) || !strings.Contains(listBody, `"path_prefix"`) {
		t.Fatalf("expected plugin tool and custom input_schema in tools/list: %s", listBody)
	}

	callBody := rpcCall(t, srvGranted, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"plugin_repo-inspector_language_stats","arguments":{"context_repo":"eliotstocker/deploystackr","path_prefix":"pkg/","top_n":5}}}`)
	var rpcResp struct {
		Result CallToolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(callBody), &rpcResp); err != nil || rpcResp.Result.IsError || len(rpcResp.Result.Content) < 1 {
		t.Fatalf("unexpected tools/call RPC response: %s (err=%v)", callBody, err)
	}
	var toolPayload struct {
		Status string `json:"status"`
		Result struct {
			TotalFiles int    `json:"total_files"`
			Prefix     string `json:"prefix"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(rpcResp.Result.Content[0].Text), &toolPayload); err != nil {
		t.Fatalf("invalid tool text JSON: %v (%s)", err, rpcResp.Result.Content[0].Text)
	}
	if toolPayload.Status != "ok" || toolPayload.Result.TotalFiles != 7 || toolPayload.Result.Prefix != "pkg/" {
		t.Fatalf("expected forwarded path_prefix result in tools/call, got: %s", rpcResp.Result.Content[0].Text)
	}

	//3. With empty Installed map (zero config.yaml grant boilerplate), mcp_tools=true is auto-granted
	cfgAuto := baseCfg(false)
	cfgAuto.Plugins.Installed = nil
	pmAuto := plugin.NewManager(cfgAuto, pluginsDir, plugin.HostDeps{Config: cfgAuto, Store: store.NewMemoryStore()})
	defer pmAuto.Close(context.Background())
	if err := pmAuto.LoadAll(context.Background()); err != nil {
		t.Fatalf("LoadAll auto: %v", err)
	}
	srvAuto := NewServer(Deps{Config: cfgAuto, Store: store.NewMemoryStore(), Plugins: pmAuto})
	autoList := rpcCall(t, srvAuto, `{"jsonrpc":"2.0","id":4,"method":"tools/list"}`)
	if !strings.Contains(autoList, `"plugin_repo-inspector_language_stats"`) {
		t.Fatalf("expected plugin MCP tool auto-granted with zero config.yaml grants: %s", autoList)
	}
}

func rpcCall(t *testing.T, srv *Server, payload string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from MCP, got %d: %s", rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

// buildTestMCPWasm builds a minimal zero-import Wasm module routing "manifest", one needle match, and a fallback response.
func buildTestMCPWasm(manifestResp, needle, matchResp, fallbackResp string) []byte {
	uleb := func(buf *bytes.Buffer, v uint32) {
		for {
			b := byte(v & 0x7f)
			v >>= 7
			if v != 0 {
				b |= 0x80
			}
			buf.WriteByte(b)
			if v == 0 {
				break
			}
		}
	}
	sleb := func(buf *bytes.Buffer, v int32) {
		for {
			b := byte(v & 0x7f)
			v >>= 7
			done := (v == 0 && (b&0x40) == 0) || (v == -1 && (b&0x40) != 0)
			if !done {
				b |= 0x80
			}
			buf.WriteByte(b)
			if done {
				break
			}
		}
	}
	section := func(out *bytes.Buffer, id byte, content []byte) {
		out.WriteByte(id)
		uleb(out, uint32(len(content)))
		out.Write(content)
	}
	name := func(buf *bytes.Buffer, s string) {
		uleb(buf, uint32(len(s)))
		buf.WriteString(s)
	}
	packed := func(buf *bytes.Buffer, ptr, length uint32) {
		v := (uint64(ptr) << 32) | uint64(length)
		buf.WriteByte(0x42) // i64.const
		sv := int64(v)
		for {
			b := byte(sv & 0x7f)
			sv >>= 7
			done := (sv == 0 && (b&0x40) == 0) || (sv == -1 && (b&0x40) != 0)
			if !done {
				b |= 0x80
			}
			buf.WriteByte(b)
			if done {
				break
			}
		}
		buf.WriteByte(0x0f) // return
	}
	matchBranch := func(buf *bytes.Buffer, needlePtr, needleLen, respPtr, respLen uint32) {
		buf.Write([]byte{0x20, 0x01})
		buf.WriteByte(0x41)
		sleb(buf, int32(needleLen))
		buf.Write([]byte{0x4f, 0x04, 0x40, 0x41, 0x00, 0x21, 0x02, 0x02, 0x40, 0x03, 0x40, 0x20, 0x02, 0x20, 0x01})
		buf.WriteByte(0x41)
		sleb(buf, int32(needleLen))
		buf.Write([]byte{0x6b, 0x4b, 0x0d, 0x01, 0x41, 0x01, 0x21, 0x04, 0x41, 0x00, 0x21, 0x03, 0x02, 0x40, 0x03, 0x40, 0x20, 0x03})
		buf.WriteByte(0x41)
		sleb(buf, int32(needleLen))
		buf.Write([]byte{0x4f, 0x0d, 0x01, 0x20, 0x00, 0x20, 0x02, 0x6a, 0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00})
		buf.WriteByte(0x41)
		sleb(buf, int32(needlePtr))
		buf.Write([]byte{0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00, 0x47, 0x04, 0x40, 0x41, 0x00, 0x21, 0x04, 0x0c, 0x02, 0x0b})
		buf.Write([]byte{0x20, 0x03, 0x41, 0x01, 0x6a, 0x21, 0x03, 0x0c, 0x00, 0x0b, 0x0b, 0x20, 0x04, 0x04, 0x40})
		packed(buf, respPtr, respLen)
		buf.Write([]byte{0x0b, 0x20, 0x02, 0x41, 0x01, 0x6a, 0x21, 0x02, 0x0c, 0x00, 0x0b, 0x0b, 0x0b})
	}

	var dataBuf bytes.Buffer
	offset := uint32(0x0400)
	manNeedle := `"manifest"`
	mnPtr := offset
	dataBuf.WriteString(manNeedle)
	mp := offset + uint32(dataBuf.Len())
	dataBuf.WriteString(manifestResp)
	nPtr := offset + uint32(dataBuf.Len())
	dataBuf.WriteString(needle)
	mrPtr := offset + uint32(dataBuf.Len())
	dataBuf.WriteString(matchResp)
	fbPtr := offset + uint32(dataBuf.Len())
	dataBuf.WriteString(fallbackResp)

	var typeSec, funcSec, memSec, expSec, codeSec, dataSec bytes.Buffer
	uleb(&typeSec, 2)
	typeSec.Write([]byte{0x60, 1, 0x7f, 1, 0x7f})
	typeSec.Write([]byte{0x60, 2, 0x7f, 0x7f, 1, 0x7e})

	uleb(&funcSec, 2)
	uleb(&funcSec, 0)
	uleb(&funcSec, 1)

	uleb(&memSec, 1)
	memSec.WriteByte(0x00)
	uleb(&memSec, 4)

	uleb(&expSec, 3)
	name(&expSec, "memory")
	expSec.WriteByte(0x02)
	uleb(&expSec, 0)
	name(&expSec, "ds_alloc")
	expSec.WriteByte(0x00)
	uleb(&expSec, 0)
	name(&expSec, "ds_call")
	expSec.WriteByte(0x00)
	uleb(&expSec, 1)

	var allocBody bytes.Buffer
	allocBody.Write([]byte{0x00, 0x41})
	sleb(&allocBody, 0x8000)
	allocBody.WriteByte(0x0b)

	var callBody bytes.Buffer
	uleb(&callBody, 1)
	uleb(&callBody, 3)
	callBody.WriteByte(0x7f)
	matchBranch(&callBody, mnPtr, uint32(len(manNeedle)), mp, uint32(len(manifestResp)))
	matchBranch(&callBody, nPtr, uint32(len(needle)), mrPtr, uint32(len(matchResp)))
	packed(&callBody, fbPtr, uint32(len(fallbackResp)))
	callBody.WriteByte(0x0b)

	uleb(&codeSec, 2)
	uleb(&codeSec, uint32(allocBody.Len()))
	codeSec.Write(allocBody.Bytes())
	uleb(&codeSec, uint32(callBody.Len()))
	codeSec.Write(callBody.Bytes())

	uleb(&dataSec, 1)
	dataSec.WriteByte(0x00)
	dataSec.WriteByte(0x41)
	sleb(&dataSec, int32(offset))
	dataSec.WriteByte(0x0b)
	uleb(&dataSec, uint32(dataBuf.Len()))
	dataSec.Write(dataBuf.Bytes())

	var out bytes.Buffer
	out.Write([]byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00})
	section(&out, 1, typeSec.Bytes())
	section(&out, 3, funcSec.Bytes())
	section(&out, 5, memSec.Bytes())
	section(&out, 7, expSec.Bytes())
	section(&out, 10, codeSec.Bytes())
	section(&out, 11, dataSec.Bytes())
	return out.Bytes()
}
