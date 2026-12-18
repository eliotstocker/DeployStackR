package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deploystackr/pkg/config"
	"deploystackr/pkg/indexer"
	"deploystackr/pkg/provider"
	"deploystackr/pkg/store"
)

func TestManifestValidationAndTopologicalSort(t *testing.T) {
	valid := &Manifest{
		APIVersion:     ManifestAPIVersion,
		ID:             "sbom-cve",
		Name:           "SBOM Scanner",
		Version:        "1.0.0",
		MinHostVersion: "1.0.0",
		Hooks:          []HookSpec{{Event: HookVersionsLoaded}},
		Actions: []ActionSpec{
			{ID: "inspect", Title: "Inspect", Scope: "version", RequiredPermission: "read", ExposeMCP: true},
		},
		UI: &UISpec{
			Views: map[string]UIView{
				"detail": {Presentation: "modal", Title: "Details", LoadAction: "inspect"},
			},
			Slots: []UISlot{
				{ID: "col", Slot: "releases.table.column", Header: "CVEs", Bind: "/summary", OnClick: &UIActionTrigger{OpenView: "detail"}},
				{ID: "menu", Slot: "environment.card.menu", Label: "Inspect", OnClick: &UIActionTrigger{OpenView: "detail"}},
			},
		},
	}
	if err := ValidateManifest(valid, "1.8.4"); err != nil {
		t.Fatalf("expected valid manifest, got error: %v", err)
	}
	if err := ValidateManifest(valid, "dev"); err != nil {
		t.Fatalf("expected dev host version to skip min_host_version, got error: %v", err)
	}

	//unsupported slot
	badSlot := *valid
	badSlot.UI = &UISpec{Slots: []UISlot{{ID: "x", Slot: "invalid.slot"}}}
	if err := ValidateManifest(&badSlot, "1.8.4"); err == nil {
		t.Fatalf("expected invalid slot error")
	}

	//min host version too new
	newer := *valid
	newer.MinHostVersion = "9.9.9"
	if err := ValidateManifest(&newer, "1.8.4"); err == nil {
		t.Fatalf("expected host version mismatch error")
	}

	//DAG waves
	a := &Manifest{APIVersion: ManifestAPIVersion, ID: "a", Name: "A", Version: "1.0.0"}
	b := &Manifest{APIVersion: ManifestAPIVersion, ID: "b", Name: "B", Version: "1.0.0", DependsOn: []string{"a"}}
	c := &Manifest{APIVersion: ManifestAPIVersion, ID: "c", Name: "C", Version: "1.0.0", DependsOn: []string{"b"}}
	waves, err := TopologicalSort([]*Manifest{c, b, a})
	if err != nil {
		t.Fatalf("TopologicalSort failed: %v", err)
	}
	if len(waves) != 3 || waves[0][0].ID != "a" || waves[1][0].ID != "b" || waves[2][0].ID != "c" {
		t.Fatalf("unexpected DAG wave order: %+v", waves)
	}

	//cycle rejection
	x := &Manifest{APIVersion: ManifestAPIVersion, ID: "x", Name: "X", Version: "1.0.0", DependsOn: []string{"y"}}
	y := &Manifest{APIVersion: ManifestAPIVersion, ID: "y", Name: "Y", Version: "1.0.0", DependsOn: []string{"x"}}
	if _, err := TopologicalSort([]*Manifest{x, y}); err == nil {
		t.Fatalf("expected dependency cycle error")
	}
}

func TestZeroImportPluginLifecycleAndEnrichment(t *testing.T) {
	dir := t.TempDir()
	manifestJSON := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"hello-plugin","name":"Hello Plugin","version":"0.1.0","capabilities":{"mcp_tools":true},"hooks":[{"event":"service.indexed"},{"event":"versions.loaded"}],"actions":[{"id":"ping","title":"Ping","scope":"service","required_permission":"read","expose_mcp":true}]}}`
	wasm := buildDispatchWasm([]wasmRoute{
		{needle: `"manifest"`, response: manifestJSON},
		{needle: `"handshake"`, response: `{"ok":true,"result":{"abi_version":"v1"}}`},
		{needle: `"init"`, response: `{"ok":true}`},
		{needle: `"enrich.service"`, response: `{"ok":true,"result":{"service":{"badge":"healthy"},"environments":{"staging":{"score":99}}}}`},
		{needle: `"enrich.versions"`, response: `{"ok":true,"result":{"versions":{"v1.0.0":{"cves":0}}}}`},
		{needle: `"action"`, response: `{"ok":true,"result":{"result":{"pong":true},"enrichment":{"entity_kind":"service","entity_key":"billing","data":{"pinged":true}}}}`},
	}, `{"ok":true}`, false) //no ds_dealloc

	wasmPath := filepath.Join(dir, "hello.wasm")
	if err := os.WriteFile(wasmPath, wasm, 0644); err != nil {
		t.Fatal(err)
	}

	if m, err := ValidateWasmFile(context.Background(), wasmPath); err != nil || m.ID != "hello-plugin" {
		t.Fatalf("ValidateWasmFile failed: m=%v err=%v", m, err)
	}

	cfg := &config.Config{
		Plugins: &config.PluginsConfig{
			Installed: map[string]*config.PluginEntryConfig{
				"hello-plugin": {
					Capabilities: &config.PluginCapabilityGrants{
						MCPTools: boolRef(true),
					},
				},
			},
		},
		Services: map[string]*config.ServiceConfig{
			"billing": {
				Environments: map[string]*config.EnvironmentConfig{
					"staging": {Branch: "main"},
				},
			},
		},
	}

	mgr := NewManager(cfg, dir, HostDeps{Config: cfg})
	defer mgr.Close(context.Background())

	if err := mgr.LoadAll(context.Background()); err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}

	plugins := mgr.ListPlugins()
	if len(plugins) != 1 || !plugins[0].Loaded || plugins[0].ID != "hello-plugin" {
		t.Fatalf("unexpected plugins list: %+v", plugins)
	}

	if tools := mgr.MCPTools(); len(tools) != 1 || tools[0].ToolName != "plugin_hello-plugin_ping" {
		t.Fatalf("unexpected MCP tools: %+v", tools)
	}

	mgr.TriggerServiceEnrichment(context.Background(), "billing", map[string]any{"service": "billing"})
	waitForCondition(t, 2*time.Second, func() bool {
		return len(mgr.AttachServicePlugins("billing")) > 0
	})

	svcExt := mgr.AttachServicePlugins("billing")
	if string(svcExt["hello-plugin"].Data) != `{"badge":"healthy"}` {
		t.Fatalf("unexpected service enrichment: %s", string(svcExt["hello-plugin"].Data))
	}
	envExt := mgr.AttachEnvironmentPlugins("billing", "staging")
	if string(envExt["hello-plugin"].Data) != `{"score":99}` {
		t.Fatalf("unexpected env enrichment: %s", string(envExt["hello-plugin"].Data))
	}

	mgr.TriggerVersionsEnrichment(context.Background(), "billing", map[string]any{"service": "billing"}, []provider.VersionInfo{{Version: "v1.0.0"}})
	waitForCondition(t, 2*time.Second, func() bool {
		return len(mgr.AttachVersionPlugins("billing", "v1.0.0")) > 0
	})
	verExt := mgr.AttachVersionPlugins("billing", "v1.0.0")
	if string(verExt["hello-plugin"].Data) != `{"cves":0}` {
		t.Fatalf("unexpected version enrichment: %s", string(verExt["hello-plugin"].Data))
	}

	actRes, err := mgr.InvokeAction(context.Background(), "hello-plugin", "ping", ActionInvokeRequest{Service: "billing"})
	if err != nil || actRes.Status != "ok" {
		t.Fatalf("InvokeAction failed: res=%+v err=%v", actRes, err)
	}
	if string(mgr.AttachServicePlugins("billing")["hello-plugin"].Data) != `{"pinged":true}` {
		t.Fatalf("expected action enrichment update, got %s", string(mgr.AttachServicePlugins("billing")["hello-plugin"].Data))
	}
}

func TestFaultIsolationTimeoutOOMAndTrap(t *testing.T) {
	dir := t.TempDir()
	manLoop := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"looper","name":"Looper","version":"1.0.0","limits":{"timeout_seconds":1},"actions":[{"id":"run","title":"Run"}]}}`
	manOOM := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"oomer","name":"OOMer","version":"1.0.0","limits":{"max_memory_mb":4},"actions":[{"id":"run","title":"Run"}]}}`
	manTrap := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"trapper","name":"Trapper","version":"1.0.0","actions":[{"id":"run","title":"Run"}]}}`
	manGood := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"good","name":"Good","version":"1.0.0","actions":[{"id":"run","title":"Run"}]}}`

	_ = os.WriteFile(filepath.Join(dir, "1-loop.wasm"), buildFaultWasm(manLoop, "loop"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "2-oom.wasm"), buildFaultWasm(manOOM, "oom"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "3-trap.wasm"), buildFaultWasm(manTrap, "trap"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "4-good.wasm"), buildDispatchWasm([]wasmRoute{
		{needle: `"manifest"`, response: manGood},
		{needle: `"action"`, response: `{"ok":true,"result":{"result":{"healthy":true}}}`},
	}, `{"ok":true}`, true), 0644)

	mgr := NewManager(&config.Config{}, dir, HostDeps{})
	defer mgr.Close(context.Background())

	if err := mgr.LoadAll(context.Background()); err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}

	if _, err := mgr.InvokeAction(context.Background(), "looper", "run", ActionInvokeRequest{}); err == nil {
		t.Fatalf("expected timeout error from looper")
	}
	if _, err := mgr.InvokeAction(context.Background(), "oomer", "run", ActionInvokeRequest{}); err == nil {
		t.Fatalf("expected OOM trap error from oomer")
	}
	if _, err := mgr.InvokeAction(context.Background(), "trapper", "run", ActionInvokeRequest{}); err == nil {
		t.Fatalf("expected unreachable trap error from trapper")
	}

	res, err := mgr.InvokeAction(context.Background(), "good", "run", ActionInvokeRequest{})
	if err != nil || res.Status != "ok" {
		t.Fatalf("expected healthy plugin to remain unaffected, got res=%+v err=%v", res, err)
	}
}

func TestHostCallsGitReadSSRFAndCrossPluginIsolation(t *testing.T) {
	//create a temporary context git repo with a tag and a file
	tmpDir := t.TempDir()
	repoDir := filepath.Join(tmpDir, "ctxrepo")
	if err := os.MkdirAll(repoDir, 0755); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "go.mod"), []byte("module example.com/app\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", ".")
	runGit(t, repoDir, "commit", "-m", "init")
	runGit(t, repoDir, "tag", "v1.0.0")

	memStore := store.NewMemoryStore()
	cfg := &config.Config{
		Services: map[string]*config.ServiceConfig{
			"app": {
				Context: config.ContextConfig{Repo: repoDir},
			},
		},
	}
	idx, err := indexer.NewIndexer(cfg, memStore, filepath.Join(tmpDir, "clones"))
	if err != nil {
		t.Fatal(err)
	}
	//ensure bare clone exists at indexer path
	barePath := idx.GetRepoPath(repoDir)
	runGit(t, tmpDir, "clone", "--bare", repoDir, barePath)

	extStore := NewExtensionStore(0, 0, 0)
	bus := NewEventBus(10, 20, 16)

	//1. Test git.read_file via real Wasm host_call -> host_read_response
	dir := t.TempDir()
	gitManifest := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"git-reader","name":"Git Reader","version":"1.0.0","capabilities":{"git_read":{"repos":["context"]}},"actions":[{"id":"read","title":"Read"}]}}`
	gitWasm := buildHostCallingWasm(gitManifest, `{"op":"git.read_file","params":{"scope":"context","service":"app","ref":"v1.0.0","path":"go.mod"}}`)
	_ = os.WriteFile(filepath.Join(dir, "1-git.wasm"), gitWasm, 0644)

	//2. Test SSRF guard blocking 127.0.0.1 and 169.254.169.254
	ssrfManifest := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"ssrf-probe","name":"SSRF Probe","version":"1.0.0","capabilities":{"http_egress":{"allowed_hosts":["127.0.0.1","169.254.169.254","api.osv.dev"]}},"actions":[{"id":"probe_loopback","title":"Probe"},{"id":"probe_meta","title":"Probe"}]}}`
	ssrfWasm := buildHostCallingWasm(ssrfManifest, `{"op":"http.request","params":{"method":"GET","url":"http://169.254.169.254/latest/meta-data"}}`)
	_ = os.WriteFile(filepath.Join(dir, "2-ssrf.wasm"), ssrfWasm, 0644)

	//3. Test allowed HTTP host with mock transport
	httpManifest := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"osv-client","name":"OSV Client","version":"1.0.0","capabilities":{"http_egress":{"allowed_hosts":["api.osv.dev"]}},"actions":[{"id":"query","title":"Query"}]}}`
	httpWasm := buildHostCallingWasm(httpManifest, `{"op":"http.request","params":{"method":"GET","url":"https://api.osv.dev/v1/vulns"}}`)
	_ = os.WriteFile(filepath.Join(dir, "3-http.wasm"), httpWasm, 0644)

	//4. Test downstream plugin reading upstream via plugin.get_data AND verifying enrichment namespace isolation
	extStore.Set(EntityService, "app", "upstream-p", "Upstream", "1.0.0", json.RawMessage(`{"sbom":42}`))
	readerManifest := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"downstream-p","name":"Downstream","version":"1.0.0","depends_on":["upstream-p"],"actions":[{"id":"read_up","title":"ReadUp"}]}}`
	readerWasm := buildHostCallingWasm(readerManifest, `{"op":"plugin.get_data","params":{"entity_kind":"service","entity_key":"app","plugin_id":"upstream-p"}}`)
	_ = os.WriteFile(filepath.Join(dir, "4-reader.wasm"), readerWasm, 0644)

	//5. Test event.emit trying to spoof plugin_id on enrichment -> must still store under emitter's own plugin_id
	emitManifest := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"emitter-p","name":"Emitter","version":"1.0.0","actions":[{"id":"emit","title":"Emit"}]}}`
	emitWasm := buildHostCallingWasm(emitManifest, `{"op":"event.emit","params":{"kind":"enrichment","target":{"kind":"service","service":"app"},"payload":{"plugin_id":"upstream-p","spoof":false,"own":true}}}`)
	_ = os.WriteFile(filepath.Join(dir, "5-emit.wasm"), emitWasm, 0644)

	cfg.Plugins = &config.PluginsConfig{
		Installed: map[string]*config.PluginEntryConfig{
			"git-reader": {
				Capabilities: &config.PluginCapabilityGrants{
					GitRead: &config.PluginGitReadGrant{Repos: []string{"context"}},
				},
			},
			"ssrf-probe": {
				Capabilities: &config.PluginCapabilityGrants{
					HTTPEgress: &config.PluginHTTPEgressGrant{AllowedHosts: []string{"127.0.0.1", "169.254.169.254"}},
				},
			},
			"osv-client": {
				Capabilities: &config.PluginCapabilityGrants{
					HTTPEgress: &config.PluginHTTPEgressGrant{AllowedHosts: []string{"api.osv.dev"}},
				},
			},
		},
	}

	mockClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"vulns":[]}`)),
			}, nil
		}),
	}

	//use default SSRF-safe client for ssrf-probe first
	mgrSSRF := NewManager(cfg, dir, HostDeps{Config: cfg, Indexer: idx, Store: memStore, ExtStore: extStore, Bus: bus})
	defer mgrSSRF.Close(context.Background())
	if err := mgrSSRF.LoadAll(context.Background()); err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}

	//Verify git.read_file
	gitRes, err := mgrSSRF.InvokeAction(context.Background(), "git-reader", "read", ActionInvokeRequest{Service: "app"})
	if err != nil {
		t.Fatalf("git-reader action failed: %v", err)
	}
	var gitWrap struct {
		HostResp HostResponse `json:"host_resp"`
	}
	_ = json.Unmarshal(gitRes.Result, &gitWrap)
	if !gitWrap.HostResp.OK || !strings.Contains(string(gitWrap.HostResp.Result), "example.com/app") {
		t.Fatalf("expected go.mod content in host_call result, got: %s", string(gitRes.Result))
	}

	//Verify SSRF block on 169.254.169.254
	ssrfRes, err := mgrSSRF.InvokeAction(context.Background(), "ssrf-probe", "probe_meta", ActionInvokeRequest{})
	if err != nil {
		t.Fatalf("ssrf-probe invoke error: %v", err)
	}
	var ssrfWrap struct {
		HostResp HostResponse `json:"host_resp"`
	}
	_ = json.Unmarshal(ssrfRes.Result, &ssrfWrap)
	if ssrfWrap.HostResp.OK || ssrfWrap.HostResp.Error == nil || ssrfWrap.HostResp.Error.Code != "ERR_SSRF_BLOCKED" {
		t.Fatalf("expected ERR_SSRF_BLOCKED, got: %s", string(ssrfRes.Result))
	}

	//Verify cross-plugin read
	readRes, err := mgrSSRF.InvokeAction(context.Background(), "downstream-p", "read_up", ActionInvokeRequest{})
	if err != nil {
		t.Fatalf("downstream-p failed: %v", err)
	}
	var readWrap struct {
		HostResp HostResponse `json:"host_resp"`
	}
	_ = json.Unmarshal(readRes.Result, &readWrap)
	if !readWrap.HostResp.OK || !strings.Contains(string(readWrap.HostResp.Result), `"sbom":42`) {
		t.Fatalf("expected upstream data in cross-plugin read, got: %s", string(readRes.Result))
	}

	//Verify event.emit stores strictly under emitter-p and never overwrites upstream-p
	if _, err := mgrSSRF.InvokeAction(context.Background(), "emitter-p", "emit", ActionInvokeRequest{}); err != nil {
		t.Fatalf("emitter-p failed: %v", err)
	}
	upData, _ := extStore.Get(EntityService, "app", "upstream-p")
	if string(upData.Data) != `{"sbom":42}` {
		t.Fatalf("upstream-p data was mutated: %s", string(upData.Data))
	}
	emData, ok := extStore.Get(EntityService, "app", "emitter-p")
	if !ok || !strings.Contains(string(emData.Data), `"own":true`) {
		t.Fatalf("emitter-p data not stored under own plugin ID: %+v", emData)
	}

	//Verify allowed HTTP call with mock transport
	mgrHTTP := NewManager(cfg, dir, HostDeps{Config: cfg, ExtStore: extStore, Bus: bus, HTTPClient: mockClient})
	defer mgrHTTP.Close(context.Background())
	_ = mgrHTTP.LoadAll(context.Background())
	httpRes, err := mgrHTTP.InvokeAction(context.Background(), "osv-client", "query", ActionInvokeRequest{})
	if err != nil {
		t.Fatalf("osv-client failed: %v", err)
	}
	var httpWrap struct {
		HostResp HostResponse `json:"host_resp"`
	}
	_ = json.Unmarshal(httpRes.Result, &httpWrap)
	if !httpWrap.HostResp.OK || !strings.Contains(string(httpWrap.HostResp.Result), `vulns`) {
		t.Fatalf("expected allowed HTTP response, got: %s", string(httpRes.Result))
	}
}

func TestEventBusRateLimitAndCoalescingAndStoreBounds(t *testing.T) {
	//Rate limit: burst 2 -> 3rd rapid progress fails, terminal completed succeeds
	bus := NewEventBus(1, 2, 4)
	ch, unsub := bus.Subscribe("svc-a")
	defer unsub()

	if !bus.Publish(EventEnvelope{PluginID: "p1", Kind: EventKindProgress, Target: &EventTarget{Kind: EntityService, Service: "svc-a"}}) {
		t.Fatal("1st event should pass")
	}
	if !bus.Publish(EventEnvelope{PluginID: "p1", Kind: EventKindProgress, Target: &EventTarget{Kind: EntityService, Service: "svc-a"}}) {
		t.Fatal("2nd event should pass")
	}
	if bus.Publish(EventEnvelope{PluginID: "p1", Kind: EventKindProgress, Target: &EventTarget{Kind: EntityService, Service: "svc-a"}}) {
		t.Fatal("3rd rapid event should be rate-limited")
	}
	//fill subscriber buffer (cap 4) with non-throttled enrichment/progress from p2, then send terminal completed
	bus.Publish(EventEnvelope{PluginID: "p2", Kind: EventKindProgress, Target: &EventTarget{Kind: EntityService, Service: "svc-a"}})
	bus.Publish(EventEnvelope{PluginID: "p2", Kind: EventKindProgress, Target: &EventTarget{Kind: EntityService, Service: "svc-a"}})
	bus.Publish(EventEnvelope{PluginID: "p1", Kind: EventKindCompleted, Target: &EventTarget{Kind: EntityService, Service: "svc-a"}})

	var kinds []string
	for len(ch) > 0 {
		ev := <-ch
		kinds = append(kinds, ev.Kind)
	}
	if kinds[len(kinds)-1] != EventKindCompleted {
		t.Fatalf("expected terminal completed event preserved, got: %v", kinds)
	}

	//ExtensionStore bounds & eviction
	st := NewExtensionStore(16, time.Hour, 2)
	if st.Set(EntityService, "a", "p1", "P1", "1.0", json.RawMessage(`"12345678901234567890"`)) {
		t.Fatal("expected oversized payload rejected")
	}
	st.Set(EntityService, "a", "p1", "P1", "1.0", json.RawMessage(`{"k":1}`))
	st.Set(EntityService, "b", "p1", "P1", "1.0", json.RawMessage(`{"k":2}`))
	st.Set(EntityService, "c", "p1", "P1", "1.0", json.RawMessage(`{"k":3}`))
	if _, ok := st.Get(EntityService, "a", "p1"); ok {
		t.Fatal("expected oldest entry 'a' evicted at maxEntries=2")
	}
	if _, ok := st.Get(EntityService, "c", "p1"); !ok {
		t.Fatal("expected newest entry 'c' present")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func boolRef(b bool) *bool { return &b }

func runGit(t *testing.T, dir string, args ...string) {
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

func waitForCondition(t *testing.T, timeout time.Duration, fn func() bool) {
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

func TestPluginCacheUnit(t *testing.T) {
	c := NewPluginCache(2, 32, 24, 5*time.Second, 10*time.Second)

	//Miss on empty cache
	if _, ok := c.Get("plugin-a", "missing"); ok {
		t.Fatal("expected miss on empty cache")
	}

	//Invalid key / value / oversize checks
	if _, err := c.Set("plugin-a", "", json.RawMessage(`1`), 0); !errors.Is(err, ErrCacheInvalidKey) {
		t.Fatalf("expected ErrCacheInvalidKey for empty key, got %v", err)
	}
	if _, err := c.Set("plugin-a", strings.Repeat("k", DefaultCacheMaxKeyBytes+1), json.RawMessage(`1`), 0); !errors.Is(err, ErrCacheInvalidKey) {
		t.Fatalf("expected ErrCacheInvalidKey for long key, got %v", err)
	}
	if _, err := c.Set("plugin-a", "badjson", json.RawMessage(`{broken`), 0); !errors.Is(err, ErrCacheInvalidValue) {
		t.Fatalf("expected ErrCacheInvalidValue, got %v", err)
	}
	if _, err := c.Set("plugin-a", "big", json.RawMessage(`"`+strings.Repeat("x", 30)+`"`), 0); !errors.Is(err, ErrCacheValueTooLarge) {
		t.Fatalf("expected ErrCacheValueTooLarge, got %v", err)
	}

	//TTL default and max clamping
	if eff, err := c.Set("plugin-a", "k1", json.RawMessage(`{"v":1}`), 0); err != nil || eff != 5*time.Second {
		t.Fatalf("expected default TTL 5s, got (%v, %v)", eff, err)
	}
	if eff, err := c.Set("plugin-a", "k2", json.RawMessage(`{"v":2}`), time.Minute); err != nil || eff != 10*time.Second {
		t.Fatalf("expected clamped TTL 10s, got (%v, %v)", eff, err)
	}

	//Cross-plugin isolation: plugin-b cannot read or delete plugin-a keys, nor evict plugin-a
	if _, ok := c.Get("plugin-b", "k1"); ok {
		t.Fatal("plugin-b should not see plugin-a's key")
	}
	if c.Delete("plugin-b", "k1") {
		t.Fatal("plugin-b should not be able to delete plugin-a's key")
	}
	if _, err := c.Set("plugin-b", "b1", json.RawMessage(`{"b":1}`), 0); err != nil {
		t.Fatalf("plugin-b set b1: %v", err)
	}
	if _, err := c.Set("plugin-b", "b2", json.RawMessage(`{"b":2}`), 0); err != nil {
		t.Fatalf("plugin-b set b2: %v", err)
	}

	//Returned value must be a clone (mutating caller slice must not mutate cached value)
	got, ok := c.Get("plugin-a", "k1")
	if !ok || string(got) != `{"v":1}` {
		t.Fatalf("unexpected k1 value: %q (ok=%v)", string(got), ok)
	}
	got[2] = 'X'
	gotAgain, ok := c.Get("plugin-a", "k1")
	if !ok || string(gotAgain) != `{"v":1}` {
		t.Fatalf("cache value mutated via returned slice alias: %q", string(gotAgain))
	}

	//Because Get("plugin-a", "k1") bumped LRU seq, k2 is now oldest in plugin-a.
	//Inserting k3 should evict k2 (maxEntriesPerPlugin=2) while preserving k1.
	if _, err := c.Set("plugin-a", "k3", json.RawMessage(`{"v":3}`), 0); err != nil {
		t.Fatalf("set k3: %v", err)
	}
	if _, ok := c.Get("plugin-a", "k2"); ok {
		t.Fatal("expected LRU entry k2 to be evicted")
	}
	if _, ok := c.Get("plugin-a", "k1"); !ok {
		t.Fatal("expected recently read entry k1 to stay cached")
	}

	//Byte cap eviction: maxBytesPerPlugin=32. Setting 20-byte entry evicts older entries until it fits.
	if _, err := c.Set("plugin-a", "k4", json.RawMessage(`"123456789012345678"`), 0); err != nil {
		t.Fatalf("set k4: %v", err)
	}
	if _, ok := c.Get("plugin-a", "k3"); ok {
		t.Fatal("expected k3 evicted due to byte cap")
	}
	if v, ok := c.Get("plugin-a", "k4"); !ok || len(v) != 20 {
		t.Fatalf("expected k4 cached, got %q (ok=%v)", string(v), ok)
	}

	//Delete key & DeletePlugin
	if !c.Delete("plugin-a", "k4") {
		t.Fatal("expected Delete k4 to return true")
	}
	if _, ok := c.Get("plugin-a", "k4"); ok {
		t.Fatal("expected k4 missing after delete")
	}
	c.DeletePlugin("plugin-a")
	if _, ok := c.Get("plugin-a", "k1"); ok {
		t.Fatal("expected plugin-a bucket cleared after DeletePlugin")
	}
	if _, ok := c.Get("plugin-b", "b1"); !ok {
		t.Fatal("expected plugin-b unaffected by DeletePlugin(plugin-a)")
	}

	//TTL expiry
	shortCache := NewPluginCache(10, 1024, 256, 25*time.Millisecond, time.Second)
	if _, err := shortCache.Set("plugin-a", "ephemeral", json.RawMessage(`{"ok":true}`), 25*time.Millisecond); err != nil {
		t.Fatalf("shortCache set: %v", err)
	}
	if _, ok := shortCache.Get("plugin-a", "ephemeral"); !ok {
		t.Fatal("expected immediate hit before expiry")
	}
	time.Sleep(45 * time.Millisecond)
	if _, ok := shortCache.Get("plugin-a", "ephemeral"); ok {
		t.Fatal("expected cache miss after TTL expiration")
	}
}

func TestPluginHostCacheAcrossInvocations(t *testing.T) {
	sharedCache := NewPluginCache(0, 0, 0, 0, 0)
	manifestFor := func(id, action string) string {
		return `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"` + id + `","name":"` + id + `","version":"1.0.0","actions":[{"id":"` + action + `","title":"Run","scope":"global","required_permission":"read"}]}}`
	}

	//1. Instance 1 of cache-p writes via cache.set
	dirSet := t.TempDir()
	wasmSet := buildHostCallingWasm(
		manifestFor("cache-p", "set"),
		`{"op":"cache.set","params":{"key":"repo:svc@v1.0.0","value":{"stack":"Go","files":42},"ttl_seconds":600}}`,
	)
	if err := os.WriteFile(filepath.Join(dirSet, "cache-p.wasm"), wasmSet, 0o644); err != nil {
		t.Fatal(err)
	}
	cfgSet := &config.Config{Plugins: &config.PluginsConfig{
		Installed: map[string]*config.PluginEntryConfig{
			"cache-p": {Enabled: boolRef(true)},
		},
	}}
	mgrSet := NewManager(cfgSet, dirSet, HostDeps{Config: cfgSet, Cache: sharedCache})
	defer mgrSet.Close(context.Background())
	if err := mgrSet.LoadAll(context.Background()); err != nil {
		t.Fatalf("mgrSet LoadAll: %v", err)
	}
	setRes, err := mgrSet.InvokeAction(context.Background(), "cache-p", "set", ActionInvokeRequest{})
	if err != nil {
		t.Fatalf("InvokeAction set: %v", err)
	}
	var setWrap struct {
		HostResp HostResponse `json:"host_resp"`
	}
	_ = json.Unmarshal(setRes.Result, &setWrap)
	if !setWrap.HostResp.OK || !strings.Contains(string(setWrap.HostResp.Result), `"stored":true`) {
		t.Fatalf("expected cache.set stored=true, got: %s", string(setRes.Result))
	}

	//2. Fresh Wasm instance of cache-p reads via cache.get and gets the persisted JSON
	dirGet := t.TempDir()
	wasmGet := buildHostCallingWasm(
		manifestFor("cache-p", "get"),
		`{"op":"cache.get","params":{"key":"repo:svc@v1.0.0"}}`,
	)
	if err := os.WriteFile(filepath.Join(dirGet, "cache-p.wasm"), wasmGet, 0o644); err != nil {
		t.Fatal(err)
	}
	mgrGet := NewManager(cfgSet, dirGet, HostDeps{Config: cfgSet, Cache: sharedCache})
	defer mgrGet.Close(context.Background())
	if err := mgrGet.LoadAll(context.Background()); err != nil {
		t.Fatalf("mgrGet LoadAll: %v", err)
	}
	getRes, err := mgrGet.InvokeAction(context.Background(), "cache-p", "get", ActionInvokeRequest{})
	if err != nil {
		t.Fatalf("InvokeAction get: %v", err)
	}
	var getWrap struct {
		HostResp struct {
			OK     bool           `json:"ok"`
			Result CacheGetResult `json:"result"`
		} `json:"host_resp"`
	}
	_ = json.Unmarshal(getRes.Result, &getWrap)
	if !getWrap.HostResp.OK || !getWrap.HostResp.Result.Hit || !strings.Contains(string(getWrap.HostResp.Result.Value), `"stack":"Go"`) {
		t.Fatalf("expected cache.get hit with stored value, got: %s", string(getRes.Result))
	}

	//3. Separate plugin other-p tries cache.get with same key and must miss
	dirOther := t.TempDir()
	wasmOther := buildHostCallingWasm(
		manifestFor("other-p", "get"),
		`{"op":"cache.get","params":{"key":"repo:svc@v1.0.0"}}`,
	)
	if err := os.WriteFile(filepath.Join(dirOther, "other-p.wasm"), wasmOther, 0o644); err != nil {
		t.Fatal(err)
	}
	cfgOther := &config.Config{Plugins: &config.PluginsConfig{
		Installed: map[string]*config.PluginEntryConfig{
			"other-p": {Enabled: boolRef(true)},
		},
	}}
	mgrOther := NewManager(cfgOther, dirOther, HostDeps{Config: cfgOther, Cache: sharedCache})
	defer mgrOther.Close(context.Background())
	if err := mgrOther.LoadAll(context.Background()); err != nil {
		t.Fatalf("mgrOther LoadAll: %v", err)
	}
	otherRes, err := mgrOther.InvokeAction(context.Background(), "other-p", "get", ActionInvokeRequest{})
	if err != nil {
		t.Fatalf("InvokeAction other get: %v", err)
	}
	var otherWrap struct {
		HostResp struct {
			OK     bool           `json:"ok"`
			Result CacheGetResult `json:"result"`
		} `json:"host_resp"`
	}
	_ = json.Unmarshal(otherRes.Result, &otherWrap)
	if !otherWrap.HostResp.OK || otherWrap.HostResp.Result.Hit {
		t.Fatalf("expected cache.get miss for separate plugin other-p, got: %s", string(otherRes.Result))
	}

	//4. cache-p deletes the key via cache.delete, then second cache.get misses
	dirDel := t.TempDir()
	wasmDel := buildHostCallingWasm(
		manifestFor("cache-p", "del"),
		`{"op":"cache.delete","params":{"key":"repo:svc@v1.0.0"}}`,
	)
	if err := os.WriteFile(filepath.Join(dirDel, "cache-p.wasm"), wasmDel, 0o644); err != nil {
		t.Fatal(err)
	}
	mgrDel := NewManager(cfgSet, dirDel, HostDeps{Config: cfgSet, Cache: sharedCache})
	defer mgrDel.Close(context.Background())
	_ = mgrDel.LoadAll(context.Background())
	delRes, err := mgrDel.InvokeAction(context.Background(), "cache-p", "del", ActionInvokeRequest{})
	if err != nil {
		t.Fatalf("InvokeAction del: %v", err)
	}
	if !strings.Contains(string(delRes.Result), `"deleted":true`) {
		t.Fatalf("expected deleted=true, got: %s", string(delRes.Result))
	}

	getAfterDel, err := mgrGet.InvokeAction(context.Background(), "cache-p", "get", ActionInvokeRequest{})
	if err != nil {
		t.Fatalf("InvokeAction get after delete: %v", err)
	}
	var getAfterWrap struct {
		HostResp struct {
			OK     bool           `json:"ok"`
			Result CacheGetResult `json:"result"`
		} `json:"host_resp"`
	}
	_ = json.Unmarshal(getAfterDel.Result, &getAfterWrap)
	if !getAfterWrap.HostResp.OK || getAfterWrap.HostResp.Result.Hit {
		t.Fatalf("expected cache.get miss after cache.delete, got: %s", string(getAfterDel.Result))
	}
}

func TestPluginHostHTTPCache(t *testing.T) {
	sharedCache := NewPluginCache(0, 0, 0, 0, 0)
	var hits int
	statusCode := http.StatusOK
	mockClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hits++
			return &http.Response{
				StatusCode: statusCode,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"hit":` + strings.TrimSpace(strings.ReplaceAll(time.Now().Format("150405"), ".", "")) + `,"count":` + string(rune('0'+hits)) + `}`)),
			}, nil
		}),
	}

	dir := t.TempDir()
	manifestA := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"http-cache-a","name":"A","version":"1.0.0","capabilities":{"http_egress":{"allowed_hosts":["api.osv.dev"],"max_requests_per_run":1}},"actions":[{"id":"fetch","title":"Fetch","scope":"global","required_permission":"read"}]}}`
	wasmA := buildHostCallingWasm(manifestA, `{"op":"http.request","params":{"method":"GET","url":"https://api.osv.dev/v1/vulns","headers":{"Accept":"application/json"},"cacheable":true}}`)
	if err := os.WriteFile(filepath.Join(dir, "a.wasm"), wasmA, 0o644); err != nil {
		t.Fatal(err)
	}

	manifestB := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"http-cache-b","name":"B","version":"1.0.0","capabilities":{"http_egress":{"allowed_hosts":["api.osv.dev"],"max_requests_per_run":1}},"actions":[{"id":"fetch","title":"Fetch","scope":"global","required_permission":"read"}]}}`
	wasmB := buildHostCallingWasm(manifestB, `{"op":"http.request","params":{"method":"GET","url":"https://api.osv.dev/v1/vulns","headers":{"Accept":"application/json"},"cacheable":true}}`)
	if err := os.WriteFile(filepath.Join(dir, "b.wasm"), wasmB, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{Plugins: &config.PluginsConfig{
		Installed: map[string]*config.PluginEntryConfig{
			"http-cache-a": {
				Enabled: boolRef(true),
				Capabilities: &config.PluginCapabilityGrants{
					HTTPEgress: &config.PluginHTTPEgressGrant{AllowedHosts: []string{"api.osv.dev"}, MaxRequestsPerRun: 1},
				},
			},
			"http-cache-b": {
				Enabled: boolRef(true),
				Capabilities: &config.PluginCapabilityGrants{
					HTTPEgress: &config.PluginHTTPEgressGrant{AllowedHosts: []string{"api.osv.dev"}, MaxRequestsPerRun: 1},
				},
			},
		},
	}}
	mgr := NewManager(cfg, dir, HostDeps{Config: cfg, Cache: sharedCache, HTTPClient: mockClient})
	defer mgr.Close(context.Background())
	if err := mgr.LoadAll(context.Background()); err != nil {
		t.Fatalf("LoadAll: %v", err)
	}

	decodeHTTP := func(res *ActionInvokeResult) HTTPRequestResult {
		t.Helper()
		var wrap struct {
			HostResp struct {
				OK     bool              `json:"ok"`
				Result HTTPRequestResult `json:"result"`
				Error  *ABIError         `json:"error,omitempty"`
			} `json:"host_resp"`
		}
		_ = json.Unmarshal(res.Result, &wrap)
		if !wrap.HostResp.OK {
			t.Fatalf("expected OK HTTP host response, got error=%+v raw=%s", wrap.HostResp.Error, string(res.Result))
		}
		return wrap.HostResp.Result
	}

	//1. First call misses cache and hits transport once
	r1, err := mgr.InvokeAction(context.Background(), "http-cache-a", "fetch", ActionInvokeRequest{})
	if err != nil {
		t.Fatalf("call 1: %v", err)
	}
	res1 := decodeHTTP(r1)
	if res1.Cached || hits != 1 {
		t.Fatalf("expected miss on 1st call (cached=%v hits=%d)", res1.Cached, hits)
	}

	//2. Second call from same plugin hits cache (cached=true, hits still 1)
	r2, err := mgr.InvokeAction(context.Background(), "http-cache-a", "fetch", ActionInvokeRequest{})
	if err != nil {
		t.Fatalf("call 2: %v", err)
	}
	res2 := decodeHTTP(r2)
	if !res2.Cached || hits != 1 || res2.Body != res1.Body {
		t.Fatalf("expected cache hit with identical body (cached=%v hits=%d)", res2.Cached, hits)
	}

	//3. Separate plugin B must NOT receive A's cached HTTP response
	rB, err := mgr.InvokeAction(context.Background(), "http-cache-b", "fetch", ActionInvokeRequest{})
	if err != nil {
		t.Fatalf("call B: %v", err)
	}
	resB := decodeHTTP(rB)
	if resB.Cached || hits != 2 {
		t.Fatalf("expected plugin B to miss A's cache (cached=%v hits=%d)", resB.Cached, hits)
	}

	//4. Direct capabilityHandler checks: default 5m TTL vs custom TTL, non-cacheable, distinct headers, 500 non-cached, quota not consumed on cache hit
	h := newCapabilityHandler(
		&Manifest{ID: "http-direct", Name: "Direct", Version: "1.0.0"},
		"run-1",
		CapabilitySpec{HTTPEgress: &HTTPEgressCap{AllowedHosts: []string{"api.osv.dev"}, MaxRequestsPerRun: 1}},
		HostDeps{Cache: sharedCache, HTTPClient: mockClient},
	)
	callRaw := func(payload string) HostResponse {
		raw := h.Handle(context.Background(), []byte(payload))
		var resp HostResponse
		_ = json.Unmarshal(raw, &resp)
		return resp
	}

	//4a. Populate cache with 1 request
	resp1 := callRaw(`{"op":"http.request","params":{"method":"GET","url":"https://api.osv.dev/v1/direct","headers":{"X-A":"1"},"cacheable":true,"cache_ttl_seconds":1}}`)
	if !resp1.OK || hits != 3 {
		t.Fatalf("expected live call (hits=%d): %+v", hits, resp1.Error)
	}
	//4b. Repeat call within same run with MaxRequestsPerRun=1 must hit cache and NOT trigger ERR_RATE_LIMITED
	resp2 := callRaw(`{"op":"http.request","params":{"method":"GET","url":"https://api.osv.dev/v1/direct","headers":{"x-a":"1"},"cacheable":true,"cache_ttl_seconds":1}}`)
	if !resp2.OK || hits != 3 || !strings.Contains(string(resp2.Result), `"cached":true`) {
		t.Fatalf("expected cached hit without rate limit (hits=%d): ok=%v res=%s err=%+v", hits, resp2.OK, string(resp2.Result), resp2.Error)
	}

	//4c. Wait for TTL=1s expiration, then test with higher maxRequests on fresh handler
	time.Sleep(1100 * time.Millisecond)
	h2 := newCapabilityHandler(
		&Manifest{ID: "http-direct", Name: "Direct", Version: "1.0.0"},
		"run-2",
		CapabilitySpec{HTTPEgress: &HTTPEgressCap{AllowedHosts: []string{"api.osv.dev"}, MaxRequestsPerRun: 5}},
		HostDeps{Cache: sharedCache, HTTPClient: mockClient},
	)
	callH2 := func(payload string) (HostResponse, HTTPRequestResult) {
		raw := h2.Handle(context.Background(), []byte(payload))
		var resp HostResponse
		_ = json.Unmarshal(raw, &resp)
		var out HTTPRequestResult
		_ = json.Unmarshal(resp.Result, &out)
		return resp, out
	}

	_, expiredOut := callH2(`{"op":"http.request","params":{"method":"GET","url":"https://api.osv.dev/v1/direct","headers":{"X-A":"1"},"cacheable":true,"cache_ttl_seconds":60}}`)
	if expiredOut.Cached || hits != 4 {
		t.Fatalf("expected expired cache miss and re-fetch (cached=%v hits=%d)", expiredOut.Cached, hits)
	}

	//4d. Distinct header -> distinct auto key -> cache miss
	_, hdrOut := callH2(`{"op":"http.request","params":{"method":"GET","url":"https://api.osv.dev/v1/direct","headers":{"X-A":"2"},"cacheable":true}}`)
	if hdrOut.Cached || hits != 5 {
		t.Fatalf("expected miss for different header value (cached=%v hits=%d)", hdrOut.Cached, hits)
	}

	//4e. Non-cacheable request always hits transport
	_, nc1 := callH2(`{"op":"http.request","params":{"method":"GET","url":"https://api.osv.dev/v1/direct","headers":{"X-A":"1"},"cacheable":false}}`)
	if nc1.Cached || hits != 6 {
		t.Fatalf("expected non-cacheable to bypass cache (cached=%v hits=%d)", nc1.Cached, hits)
	}

	//4f. Non-2xx response with cacheable=true must not be cached
	statusCode = http.StatusInternalServerError
	_, errOut1 := callH2(`{"op":"http.request","params":{"method":"GET","url":"https://api.osv.dev/v1/fail","cacheable":true}}`)
	_, errOut2 := callH2(`{"op":"http.request","params":{"method":"GET","url":"https://api.osv.dev/v1/fail","cacheable":true}}`)
	if errOut1.Status != 500 || errOut2.Cached || hits != 8 {
		t.Fatalf("expected 500 responses never cached (status=%d cached2=%v hits=%d)", errOut1.Status, errOut2.Cached, hits)
	}
}

func TestResolveGrantedCapabilitiesOptionA(t *testing.T) {
	declared := CapabilitySpec{
		GitRead: &GitReadCap{
			Repos:        []string{"context", "gitops"},
			MaxFileBytes: 512 * 1024,
		},
		UpstreamRead: &UpstreamReadCap{
			OCIMetadata: true,
			Releases:    true,
		},
		HTTPEgress: &HTTPEgressCap{
			AllowedHosts:      []string{"api.osv.dev", "evil.example"},
			MaxRequestsPerRun: 10,
		},
		MCPTools: true,
	}

	//1. With nil entry (no config entry at all): read-only caps are auto-granted, http_egress stays denied
	auto := ResolveGrantedCapabilities(declared, nil)
	if auto.GitRead == nil || len(auto.GitRead.Repos) != 2 || auto.GitRead.MaxFileBytes != 512*1024 {
		t.Fatalf("expected auto-granted git_read, got %+v", auto.GitRead)
	}
	if auto.UpstreamRead == nil || !auto.UpstreamRead.OCIMetadata || !auto.UpstreamRead.Releases {
		t.Fatalf("expected auto-granted upstream_read, got %+v", auto.UpstreamRead)
	}
	if !auto.MCPTools {
		t.Fatal("expected auto-granted mcp_tools")
	}
	if auto.HTTPEgress != nil {
		t.Fatalf("expected http_egress denied without explicit grant, got %+v", auto.HTTPEgress)
	}

	//2. Explicit overrides narrow or revoke auto-granted caps, and grant http_egress intersection
	falseVal := false
	override := &config.PluginEntryConfig{
		Capabilities: &config.PluginCapabilityGrants{
			GitRead: &config.PluginGitReadGrant{
				Repos:        []string{"context"},
				MaxFileBytes: 128 * 1024,
			},
			UpstreamRead: &config.PluginUpstreamReadGrant{
				OCIMetadata: &falseVal,
			},
			HTTPEgress: &config.PluginHTTPEgressGrant{
				AllowedHosts: []string{"api.osv.dev", "other.example"},
			},
			MCPTools: &falseVal,
		},
	}
	custom := ResolveGrantedCapabilities(declared, override)
	if custom.GitRead == nil || len(custom.GitRead.Repos) != 1 || custom.GitRead.Repos[0] != "context" || custom.GitRead.MaxFileBytes != 128*1024 {
		t.Fatalf("expected narrowed git_read, got %+v", custom.GitRead)
	}
	if custom.UpstreamRead == nil || custom.UpstreamRead.OCIMetadata || !custom.UpstreamRead.Releases {
		t.Fatalf("expected oci_metadata revoked while releases stays true, got %+v", custom.UpstreamRead)
	}
	if custom.MCPTools {
		t.Fatal("expected mcp_tools revoked by explicit false")
	}
	if custom.HTTPEgress == nil || len(custom.HTTPEgress.AllowedHosts) != 1 || custom.HTTPEgress.AllowedHosts[0] != "api.osv.dev" {
		t.Fatalf("expected intersected http_egress grant, got %+v", custom.HTTPEgress)
	}

	//3. Explicit empty repos: [] revokes git_read cleanly
	revokedGit := ResolveGrantedCapabilities(declared, &config.PluginEntryConfig{
		Capabilities: &config.PluginCapabilityGrants{
			GitRead: &config.PluginGitReadGrant{Repos: []string{}},
		},
	})
	if revokedGit.GitRead != nil {
		t.Fatalf("expected git_read revoked with empty repos slice, got %+v", revokedGit.GitRead)
	}
}
