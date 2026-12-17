package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deploystackr/pkg/auth"
	"deploystackr/pkg/config"
	"deploystackr/pkg/deployer"
	"deploystackr/pkg/indexer"
	"deploystackr/pkg/plugin"
	"deploystackr/pkg/store"
)

func TestPluginsAPISSEMCPAndRBAC(t *testing.T) {
	tmpDir := t.TempDir()
	repoDir := filepath.Join(tmpDir, "repo")
	if err := os.MkdirAll(repoDir, 0755); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "init", "-b", "main")
	_ = os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hi\n"), 0644)
	runGitCmd(t, repoDir, "add", ".")
	runGitCmd(t, repoDir, "commit", "-m", "init")
	runGitCmd(t, repoDir, "tag", "v1.0.0")

	pluginsDir := filepath.Join(tmpDir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0755); err != nil {
		t.Fatal(err)
	}

	manifestJSON := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"sec-scan","name":"Security Scanner","version":"1.0.0","capabilities":{"mcp_tools":true},"hooks":[{"event":"service.indexed"},{"event":"versions.loaded"}],"actions":[{"id":"rescan","title":"Rescan","scope":"service","required_permission":"deploy","expose_mcp":true},{"id":"info","title":"Info","scope":"service","required_permission":"read","expose_mcp":true}],"ui":{"views":{"detail":{"presentation":"modal","title":"Report"}},"slots":[{"id":"col","slot":"releases.table.column","header":"CVEs","bind":"/cves","on_click":{"open_view":"detail"}}]}}}`
	wasmBytes := buildAPITestWasm([]apiWasmRoute{
		{needle: `"manifest"`, response: manifestJSON},
		{needle: `"handshake"`, response: `{"ok":true,"result":{"abi_version":"v1"}}`},
		{needle: `"init"`, response: `{"ok":true}`},
		{needle: `"enrich.service"`, response: `{"ok":true,"result":{"service":{"grade":"A"},"environments":{"staging":{"verified":true}}}}`},
		{needle: `"enrich.versions"`, response: `{"ok":true,"result":{"versions":{"v1.0.0":{"cves":0}}}}`},
		{needle: `"action"`, response: `{"ok":true,"result":{"result":{"rescanned":true}}}`},
	})
	if err := os.WriteFile(filepath.Join(pluginsDir, "sec-scan.wasm"), wasmBytes, 0644); err != nil {
		t.Fatal(err)
	}

	mcpOAuthOff := false
	boolTrue := true
	cfg := &config.Config{
		Version: "1",
		GitOps:  config.GitOpsConfig{Repo: repoDir, Branch: "main"},
		Auth: &config.AuthConfig{
			Provider: "dev",
			DevMode:  true,
			MCPOAuth: &mcpOAuthOff,
		},
		Plugins: &config.PluginsConfig{
			Dir: pluginsDir,
			Installed: map[string]*config.PluginEntryConfig{
				"sec-scan": {
					Capabilities: &config.PluginCapabilityGrants{
						MCPTools: &boolTrue,
					},
				},
			},
		},
		Services: map[string]*config.ServiceConfig{
			"billing-service": {
				DisplayName: "Billing Service",
				Source: config.SourceConfig{
					Type:       "git_tags",
					Repository: repoDir,
					Filter:     "^v[0-9]+",
				},
				Context: config.ContextConfig{Repo: repoDir},
				Permissions: &config.ServicePermissions{
					GitHubTeams: []string{"org/platform-team"},
				},
				Environments: map[string]*config.EnvironmentConfig{
					"staging": {
						Repo:   repoDir,
						Branch: "main",
						Target: config.TargetConfig{File: "README.md", Path: "$"},
						WriteStrategy: config.WriteStrategy{
							Mode: "direct",
						},
					},
				},
			},
		},
	}

	memStore := store.NewMemoryStore()
	idx, err := indexer.NewIndexer(cfg, memStore, filepath.Join(tmpDir, "clones"))
	if err != nil {
		t.Fatal(err)
	}
	depMgr := deployer.NewManager(cfg, memStore, idx, filepath.Join(tmpDir, "promotions"))

	pm := plugin.NewManager(cfg, pluginsDir, plugin.HostDeps{
		Config:  cfg,
		Indexer: idx,
		Store:   memStore,
	})
	defer pm.Close(context.Background())
	if err := pm.LoadAll(context.Background()); err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}

	srv := NewServer(cfg, memStore, idx, depMgr, nil, pm)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	//1. GET /api/plugins
	resp, err := http.Get(ts.URL + "/api/plugins")
	if err != nil {
		t.Fatal(err)
	}
	var plugins []plugin.PluginStatus
	_ = json.NewDecoder(resp.Body).Decode(&plugins)
	resp.Body.Close()
	if len(plugins) != 1 || plugins[0].ID != "sec-scan" || !plugins[0].Loaded {
		t.Fatalf("unexpected /api/plugins response: %+v", plugins)
	}

	//2. Trigger service enrichment and verify GET /api/services attaches plugins without mutating core fields
	pm.TriggerServiceEnrichment(context.Background(), "billing-service", map[string]any{"service": "billing-service"})
	waitUntil(t, 2*time.Second, func() bool {
		return len(pm.AttachServicePlugins("billing-service")) > 0
	})

	svcResp, err := http.Get(ts.URL + "/api/services")
	if err != nil {
		t.Fatal(err)
	}
	var svcs []ServiceResponse
	_ = json.NewDecoder(svcResp.Body).Decode(&svcs)
	svcResp.Body.Close()
	if len(svcs) != 1 || svcs[0].DisplayName != "Billing Service" {
		t.Fatalf("core service fields mutated or missing: %+v", svcs)
	}
	if string(svcs[0].Plugins["sec-scan"].Data) != `{"grade":"A"}` {
		t.Fatalf("expected sec-scan service plugin data, got: %+v", svcs[0].Plugins)
	}
	if string(svcs[0].Environments["staging"].Plugins["sec-scan"].Data) != `{"verified":true}` {
		t.Fatalf("expected sec-scan env plugin data, got: %+v", svcs[0].Environments["staging"].Plugins)
	}

	//3. Subscribe to SSE /api/plugins/events, then hit /versions to trigger async version enrichment
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/plugins/events?service=billing-service", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()

	verResp, err := http.Get(ts.URL + "/api/services/billing-service/versions")
	if err != nil {
		t.Fatal(err)
	}
	verResp.Body.Close()

	//Read SSE until we see sec-scan enrichment/completed event
	scanner := bufio.NewScanner(sseResp.Body)
	sawEvent := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, `"plugin_id":"sec-scan"`) {
			sawEvent = true
			break
		}
	}
	if !sawEvent {
		t.Fatalf("expected SSE event from sec-scan plugin")
	}

	//Subsequent GET /versions should include attached v1.0.0 plugin data
	verResp2, err := http.Get(ts.URL + "/api/services/billing-service/versions")
	if err != nil {
		t.Fatal(err)
	}
	var vers []map[string]any
	_ = json.NewDecoder(verResp2.Body).Decode(&vers)
	verResp2.Body.Close()
	if len(vers) < 1 || vers[0]["plugins"] == nil {
		t.Fatalf("expected plugins attached on version item, got: %+v", vers)
	}

	//4. Action RBAC check: deploy-scoped action denied for guest, allowed for admin session cookie
	guestUser, _ := auth.NewDevProvider().HandleCallback(context.Background(), "dev_guest", "")
	_, guestCookie := srv.authMgr.CreateSession(guestUser)
	adminUser, _ := auth.NewDevProvider().HandleCallback(context.Background(), "dev_admin", "")
	_, adminCookie := srv.authMgr.CreateSession(adminUser)

	reqGuest, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/plugins/sec-scan/actions/rescan", strings.NewReader(`{"service":"billing-service"}`))
	reqGuest.AddCookie(&http.Cookie{Name: "deploystackr_session", Value: guestCookie})
	resGuest, err := http.DefaultClient.Do(reqGuest)
	if err != nil {
		t.Fatal(err)
	}
	resGuest.Body.Close()
	if resGuest.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for guest on deploy-scoped plugin action, got %d", resGuest.StatusCode)
	}

	reqAdmin, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/plugins/sec-scan/actions/rescan", strings.NewReader(`{"service":"billing-service"}`))
	reqAdmin.AddCookie(&http.Cookie{Name: "deploystackr_session", Value: adminCookie})
	resAdmin, err := http.DefaultClient.Do(reqAdmin)
	if err != nil {
		t.Fatal(err)
	}
	resAdmin.Body.Close()
	if resAdmin.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for admin on deploy-scoped plugin action, got %d", resAdmin.StatusCode)
	}

	//5. MCP tools/list & tools/call & list_services include_plugins
	listReq := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	mcpResp, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader(listReq))
	if err != nil {
		t.Fatal(err)
	}
	var listRPC struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	_ = json.NewDecoder(mcpResp.Body).Decode(&listRPC)
	mcpResp.Body.Close()
	foundMCPTool := false
	for _, tool := range listRPC.Result.Tools {
		if tool.Name == "plugin_sec-scan_info" {
			foundMCPTool = true
			break
		}
	}
	if !foundMCPTool {
		t.Fatalf("expected plugin_sec-scan_info in MCP tools/list, got %+v", listRPC.Result.Tools)
	}

	callReq := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"plugin_sec-scan_info","arguments":{"service":"billing-service"}}}`
	mcpCallResp, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader(callReq))
	if err != nil {
		t.Fatal(err)
	}
	var callRPC map[string]any
	_ = json.NewDecoder(mcpCallResp.Body).Decode(&callRPC)
	mcpCallResp.Body.Close()
	b, _ := json.Marshal(callRPC)
	if !strings.Contains(string(b), "rescanned") {
		t.Fatalf("expected plugin action result from MCP tools/call, got: %s", string(b))
	}

	lsReq := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_services","arguments":{"include_plugins":true}}}`
	lsResp, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader(lsReq))
	if err != nil {
		t.Fatal(err)
	}
	var lsRPC map[string]any
	_ = json.NewDecoder(lsResp.Body).Decode(&lsRPC)
	lsResp.Body.Close()
	lsb, _ := json.Marshal(lsRPC)
	if !strings.Contains(string(lsb), "sec-scan") {
		t.Fatalf("expected sec-scan plugin data in list_services include_plugins=true, got: %s", string(lsb))
	}
}

type apiWasmRoute struct {
	needle   string
	response string
}

func appendULEB(buf *bytes.Buffer, v uint32) {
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

func appendSLEB(buf *bytes.Buffer, v int32) {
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

func appendSection(out *bytes.Buffer, id byte, content []byte) {
	out.WriteByte(id)
	appendULEB(out, uint32(len(content)))
	out.Write(content)
}

func appendName(buf *bytes.Buffer, s string) {
	appendULEB(buf, uint32(len(s)))
	buf.WriteString(s)
}

func emitPackedReturn(buf *bytes.Buffer, ptr, length uint32) {
	packed := int64((uint64(ptr) << 32) | uint64(length))
	buf.WriteByte(0x42)
	for {
		b := byte(packed & 0x7f)
		packed >>= 7
		done := (packed == 0 && (b&0x40) == 0) || (packed == -1 && (b&0x40) != 0)
		if !done {
			b |= 0x80
		}
		buf.WriteByte(b)
		if done {
			break
		}
	}
	buf.WriteByte(0x0f)
}

func buildAPITestWasm(routes []apiWasmRoute) []byte {
	var dataBuf bytes.Buffer
	offset := uint32(0x0400)
	type placedRoute struct {
		needlePtr, needleLen uint32
		respPtr, respLen     uint32
	}
	var placed []placedRoute
	for _, r := range routes {
		np := offset + uint32(dataBuf.Len())
		dataBuf.WriteString(r.needle)
		rp := offset + uint32(dataBuf.Len())
		dataBuf.WriteString(r.response)
		placed = append(placed, placedRoute{np, uint32(len(r.needle)), rp, uint32(len(r.response))})
	}
	fb := `{"ok":true}`
	fbPtr := offset + uint32(dataBuf.Len())
	dataBuf.WriteString(fb)

	var typeSec, funcSec, memSec, expSec, codeSec, dataSec bytes.Buffer
	appendULEB(&typeSec, 2)
	typeSec.Write([]byte{0x60, 1, 0x7f, 1, 0x7f})
	typeSec.Write([]byte{0x60, 2, 0x7f, 0x7f, 1, 0x7e})

	appendULEB(&funcSec, 2)
	appendULEB(&funcSec, 0)
	appendULEB(&funcSec, 1)

	appendULEB(&memSec, 1)
	memSec.WriteByte(0x00)
	appendULEB(&memSec, 4)

	appendULEB(&expSec, 3)
	appendName(&expSec, "memory")
	expSec.WriteByte(0x02)
	appendULEB(&expSec, 0)
	appendName(&expSec, "ds_alloc")
	expSec.WriteByte(0x00)
	appendULEB(&expSec, 0)
	appendName(&expSec, "ds_call")
	expSec.WriteByte(0x00)
	appendULEB(&expSec, 1)

	var allocBody bytes.Buffer
	appendULEB(&allocBody, 1)
	appendULEB(&allocBody, 1)
	allocBody.WriteByte(0x7f)
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.Write([]byte{0x28, 0x02, 0x00, 0x45, 0x04, 0x40})
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x8000)
	allocBody.Write([]byte{0x36, 0x02, 0x00, 0x0b})
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.Write([]byte{0x28, 0x02, 0x00, 0x21, 0x01})
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.Write([]byte{0x20, 0x01, 0x20, 0x00, 0x6a, 0x36, 0x02, 0x00, 0x20, 0x01, 0x0b})

	var callBody bytes.Buffer
	appendULEB(&callBody, 1)
	appendULEB(&callBody, 3)
	callBody.WriteByte(0x7f)
	for _, pr := range placed {
		callBody.Write([]byte{0x20, 0x01})
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, int32(pr.needleLen))
		callBody.Write([]byte{0x4f, 0x04, 0x40, 0x41, 0x00, 0x21, 0x02, 0x02, 0x40, 0x03, 0x40, 0x20, 0x02, 0x20, 0x01})
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, int32(pr.needleLen))
		callBody.Write([]byte{0x6b, 0x4b, 0x0d, 0x01, 0x41, 0x01, 0x21, 0x04, 0x41, 0x00, 0x21, 0x03, 0x02, 0x40, 0x03, 0x40, 0x20, 0x03})
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, int32(pr.needleLen))
		callBody.Write([]byte{0x4f, 0x0d, 0x01, 0x20, 0x00, 0x20, 0x02, 0x6a, 0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00})
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, int32(pr.needlePtr))
		callBody.Write([]byte{0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00, 0x47, 0x04, 0x40, 0x41, 0x00, 0x21, 0x04, 0x0c, 0x02, 0x0b})
		callBody.Write([]byte{0x20, 0x03, 0x41, 0x01, 0x6a, 0x21, 0x03, 0x0c, 0x00, 0x0b, 0x0b, 0x20, 0x04, 0x04, 0x40})
		emitPackedReturn(&callBody, pr.respPtr, pr.respLen)
		callBody.Write([]byte{0x0b, 0x20, 0x02, 0x41, 0x01, 0x6a, 0x21, 0x02, 0x0c, 0x00, 0x0b, 0x0b, 0x0b})
	}
	emitPackedReturn(&callBody, fbPtr, uint32(len(fb)))
	callBody.WriteByte(0x0b)

	appendULEB(&codeSec, 2)
	appendULEB(&codeSec, uint32(allocBody.Len()))
	codeSec.Write(allocBody.Bytes())
	appendULEB(&codeSec, uint32(callBody.Len()))
	codeSec.Write(callBody.Bytes())

	appendULEB(&dataSec, 1)
	dataSec.WriteByte(0x00)
	dataSec.WriteByte(0x41)
	appendSLEB(&dataSec, int32(offset))
	dataSec.WriteByte(0x0b)
	appendULEB(&dataSec, uint32(dataBuf.Len()))
	dataSec.Write(dataBuf.Bytes())

	var out bytes.Buffer
	out.Write([]byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00})
	appendSection(&out, 1, typeSec.Bytes())
	appendSection(&out, 3, funcSec.Bytes())
	appendSection(&out, 5, memSec.Bytes())
	appendSection(&out, 7, expSec.Bytes())
	appendSection(&out, 10, codeSec.Bytes())
	appendSection(&out, 11, dataSec.Bytes())
	return out.Bytes()
}

func runGitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %s: %v", args, string(out), err)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}
