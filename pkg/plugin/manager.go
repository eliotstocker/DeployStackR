package plugin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"deploystackr/pkg/config"
	"deploystackr/pkg/ext"
	"deploystackr/pkg/git"
	"deploystackr/pkg/provider"
	"deploystackr/pkg/version"
)

// PluginStatus summarizes a discovered/loaded plugin for API & diagnostics.
type PluginStatus struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Version      string         `json:"version"`
	Description  string         `json:"description,omitempty"`
	Enabled      bool           `json:"enabled"`
	Loaded       bool           `json:"loaded"`
	Error        string         `json:"error,omitempty"`
	Path         string         `json:"path,omitempty"`
	DependsOn    []string       `json:"depends_on,omitempty"`
	Capabilities CapabilitySpec `json:"capabilities"`
	Hooks        []HookSpec     `json:"hooks,omitempty"`
	Actions      []ActionSpec   `json:"actions,omitempty"`
	UI           *UISpec        `json:"ui,omitempty"`
}

// MCPToolBinding describes an opt-in plugin action exposed via MCP.
type MCPToolBinding struct {
	ToolName string
	PluginID string
	Manifest *Manifest
	Action   ActionSpec
}

// ActionInvokeRequest passes target context and user metadata into ds_call("action").
type ActionInvokeRequest struct {
	Service     string          `json:"service,omitempty"`
	Environment string          `json:"environment,omitempty"`
	Version     string          `json:"version,omitempty"`
	Input       json.RawMessage `json:"input,omitempty"`
	User        *ActionUserInfo `json:"user,omitempty"`
}

// ActionInvokeResult returns the action output and run correlation ID.
type ActionInvokeResult struct {
	RunID      string                  `json:"run_id"`
	PluginID   string                  `json:"plugin_id"`
	Action     string                  `json:"action"`
	Status     string                  `json:"status"`
	Result     json.RawMessage         `json:"result,omitempty"`
	Enrichment *ActionEnrichmentTarget `json:"enrichment,omitempty"`
	Error      string                  `json:"error,omitempty"`
}

type loadedPlugin struct {
	manifest     *Manifest
	compiled     *CompiledPlugin
	granted      CapabilitySpec
	globalConfig map[string]any
	enabled      bool
	path         string
	loadErr      string
	hookSet      map[string]bool
	actionMap    map[string]ActionSpec
}

type generation struct {
	plugins map[string]*loadedPlugin
	waves   [][]*loadedPlugin
	ordered []*loadedPlugin
}

// Manager coordinates plugin discovery, sandboxing, DAG execution, reloading, and SSE events.
type Manager struct {
	mu         sync.RWMutex
	cfg        *config.Config
	pluginsDir string
	deps       HostDeps
	extStore   *ExtensionStore
	cache      *PluginCache
	bus        *EventBus
	gen        *generation
	inFlight   sync.Map // string key -> struct{}
}

func NewManager(cfg *config.Config, pluginsDir string, deps HostDeps) *Manager {
	if deps.ExtStore == nil {
		deps.ExtStore = NewExtensionStore(0, 0, 0)
	}
	if deps.Cache == nil {
		deps.Cache = NewPluginCache(0, 0, 0, 0, 0)
	}
	if deps.Bus == nil {
		deps.Bus = NewEventBus(0, 0, 0)
	}
	if deps.Config == nil {
		deps.Config = cfg
	}
	dir := strings.TrimSpace(pluginsDir)
	if dir == "" && cfg != nil && cfg.Plugins != nil {
		dir = strings.TrimSpace(cfg.Plugins.Dir)
	}
	return &Manager{
		cfg:        cfg,
		pluginsDir: dir,
		deps:       deps,
		extStore:   deps.ExtStore,
		cache:      deps.Cache,
		bus:        deps.Bus,
		gen:        &generation{plugins: make(map[string]*loadedPlugin)},
	}
}

func (m *Manager) ExtStore() *ExtensionStore {
	if m == nil {
		return nil
	}
	return m.extStore
}

func (m *Manager) Cache() *PluginCache {
	if m == nil {
		return nil
	}
	return m.cache
}

func (m *Manager) Bus() *EventBus {
	if m == nil {
		return nil
	}
	return m.bus
}

// ValidateWasmFile validates a standalone .wasm file inside the zero-cap sandbox.
func ValidateWasmFile(ctx context.Context, path string) (*Manifest, error) {
	wasmBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read wasm file: %w", err)
	}
	manifest, err := DiscoverManifest(ctx, wasmBytes)
	if err != nil {
		return nil, err
	}
	if err := ValidateManifest(manifest, version.Version); err != nil {
		return nil, err
	}
	return manifest, nil
}

// LoadAll scans pluginsDir for *.wasm modules, validates manifests, resolves DAG waves, and initializes plugins.
func (m *Manager) LoadAll(ctx context.Context) error {
	if m == nil || m.pluginsDir == "" {
		return nil
	}
	entries, err := os.ReadDir(m.pluginsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read plugins dir %s: %w", m.pluginsDir, err)
	}

	var wasmFiles []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".wasm") {
			wasmFiles = append(wasmFiles, filepath.Join(m.pluginsDir, e.Name()))
		}
	}
	sort.Strings(wasmFiles)

	nextGen := &generation{
		plugins: make(map[string]*loadedPlugin),
	}
	var validManifests []*Manifest

	for _, filePath := range wasmFiles {
		lp := m.loadSingleFile(ctx, filePath)
		nextGen.plugins[lp.manifest.ID] = lp
		if lp.loadErr == "" && lp.enabled && lp.compiled != nil {
			validManifests = append(validManifests, lp.manifest)
		}
	}

	if len(validManifests) > 0 {
		waves, err := TopologicalSort(validManifests)
		if err != nil {
			//close newly compiled modules before surfacing cycle error
			for _, lp := range nextGen.plugins {
				if lp.compiled != nil {
					_ = lp.compiled.Close(ctx)
				}
			}
			return err
		}
		for _, w := range waves {
			wavePlugins := make([]*loadedPlugin, 0, len(w))
			for _, man := range w {
				lp := nextGen.plugins[man.ID]
				wavePlugins = append(wavePlugins, lp)
				nextGen.ordered = append(nextGen.ordered, lp)
			}
			nextGen.waves = append(nextGen.waves, wavePlugins)
		}
	}

	//initialize plugins in wave order
	for _, wave := range nextGen.waves {
		for _, lp := range wave {
			if err := m.initPlugin(ctx, lp); err != nil {
				log.Printf("[plugins] Warning: plugin %s init failed: %v", lp.manifest.ID, err)
				lp.loadErr = err.Error()
			}
		}
	}

	m.mu.Lock()
	oldGen := m.gen
	m.gen = nextGen
	m.mu.Unlock()

	if oldGen != nil {
		if m.cache != nil {
			for id := range oldGen.plugins {
				nextLP, ok := nextGen.plugins[id]
				if !ok || !nextLP.enabled || nextLP.loadErr != "" {
					m.cache.DeletePlugin(id)
				}
			}
		}
		m.closeGeneration(ctx, oldGen)
	}
	return nil
}

func (m *Manager) loadSingleFile(ctx context.Context, filePath string) *loadedPlugin {
	fallbackID := strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath))
	wasmBytes, err := os.ReadFile(filePath)
	if err != nil {
		return &loadedPlugin{
			manifest: &Manifest{ID: fallbackID, Name: fallbackID},
			path:     filePath,
			loadErr:  err.Error(),
		}
	}

	manifest, err := DiscoverManifest(ctx, wasmBytes)
	if err != nil {
		log.Printf("[plugins] Failed to discover manifest for %s: %v", filePath, err)
		return &loadedPlugin{
			manifest: &Manifest{ID: fallbackID, Name: fallbackID},
			path:     filePath,
			loadErr:  err.Error(),
		}
	}

	if err := ValidateManifest(manifest, version.Version); err != nil {
		log.Printf("[plugins] Invalid manifest in %s (%s): %v", filePath, manifest.ID, err)
		return &loadedPlugin{
			manifest: manifest,
			path:     filePath,
			loadErr:  err.Error(),
		}
	}

	var entryCfg *config.PluginEntryConfig
	enabled := true
	if m.cfg != nil && m.cfg.Plugins != nil && m.cfg.Plugins.Installed != nil {
		entryCfg = m.cfg.Plugins.Installed[manifest.ID]
		if entryCfg != nil && entryCfg.Enabled != nil {
			enabled = *entryCfg.Enabled
		}
	}

	limits := m.effectiveLimits(manifest.Limits)
	granted := ResolveGrantedCapabilities(manifest.Capabilities, entryCfg)

	var globalCfg map[string]any
	if entryCfg != nil && entryCfg.Config != nil {
		globalCfg = entryCfg.Config
	}

	hookSet := make(map[string]bool, len(manifest.Hooks))
	for _, h := range manifest.Hooks {
		hookSet[h.Event] = true
	}
	actionMap := make(map[string]ActionSpec, len(manifest.Actions))
	for _, a := range manifest.Actions {
		actionMap[a.ID] = a
	}

	if !enabled {
		return &loadedPlugin{
			manifest:     manifest,
			granted:      granted,
			globalConfig: globalCfg,
			enabled:      false,
			path:         filePath,
			hookSet:      hookSet,
			actionMap:    actionMap,
		}
	}

	compiled, err := CompilePlugin(ctx, manifest.ID, wasmBytes, limits)
	if err != nil {
		log.Printf("[plugins] Failed to compile %s: %v", manifest.ID, err)
		return &loadedPlugin{
			manifest:     manifest,
			granted:      granted,
			globalConfig: globalCfg,
			enabled:      true,
			path:         filePath,
			loadErr:      err.Error(),
			hookSet:      hookSet,
			actionMap:    actionMap,
		}
	}

	log.Printf("[plugins] Loaded plugin %s (%s v%s) from %s", manifest.ID, manifest.Name, manifest.Version, filepath.Base(filePath))
	return &loadedPlugin{
		manifest:     manifest,
		compiled:     compiled,
		granted:      granted,
		globalConfig: globalCfg,
		enabled:      true,
		path:         filePath,
		hookSet:      hookSet,
		actionMap:    actionMap,
	}
}

func (m *Manager) effectiveLimits(req ResourceLimits) ResourceLimits {
	out := ResourceLimits{
		MaxMemoryMB:    defaultMaxMemoryMB,
		TimeoutSeconds: defaultTimeoutSeconds,
		MaxConcurrency: defaultMaxConcurrency,
	}
	if m.cfg != nil && m.cfg.Plugins != nil && m.cfg.Plugins.Defaults != nil {
		d := m.cfg.Plugins.Defaults
		if d.MaxMemoryMB > 0 {
			out.MaxMemoryMB = d.MaxMemoryMB
		}
		if d.TimeoutSeconds > 0 {
			out.TimeoutSeconds = d.TimeoutSeconds
		}
		if d.MaxConcurrency > 0 {
			out.MaxConcurrency = d.MaxConcurrency
		}
	}
	if req.MaxMemoryMB > 0 && req.MaxMemoryMB < out.MaxMemoryMB {
		out.MaxMemoryMB = req.MaxMemoryMB
	}
	if req.TimeoutSeconds > 0 && req.TimeoutSeconds < out.TimeoutSeconds {
		out.TimeoutSeconds = req.TimeoutSeconds
	}
	if req.MaxConcurrency > 0 && req.MaxConcurrency < out.MaxConcurrency {
		out.MaxConcurrency = req.MaxConcurrency
	}
	return out
}

func (m *Manager) initPlugin(ctx context.Context, lp *loadedPlugin) error {
	if lp == nil || lp.compiled == nil {
		return nil
	}
	handler := newCapabilityHandler(lp.manifest, "init", lp.granted, m.deps)
	supportedOps := SupportedHostOps(lp.granted)

	hsResp, err := lp.compiled.Call(ctx, "init-hs", GuestOpHandshake, HandshakeParams{
		HostVersion:  version.Version,
		SupportedABI: []string{ABIVersionV1},
		SupportedOps: supportedOps,
	}, handler)
	if err == nil && hsResp != nil && !hsResp.OK && hsResp.Error != nil && hsResp.Error.Code != "ERR_UNKNOWN_OP" {
		return fmt.Errorf("handshake failed: %s: %s", hsResp.Error.Code, hsResp.Error.Message)
	}

	initResp, err := lp.compiled.Call(ctx, "init", GuestOpInit, InitParams{
		PluginID:            lp.manifest.ID,
		Config:              lp.globalConfig,
		GrantedCapabilities: lp.granted,
		SupportedOps:        supportedOps,
	}, handler)
	if err != nil {
		return err
	}
	if initResp != nil && !initResp.OK && initResp.Error != nil && initResp.Error.Code != "ERR_UNKNOWN_OP" {
		return fmt.Errorf("init failed: %s: %s", initResp.Error.Code, initResp.Error.Message)
	}
	return nil
}

// ReloadConfig updates non-privileged per-service/global config overrides and notifies SSE clients.
func (m *Manager) ReloadConfig(ctx context.Context, cfg *config.Config) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.cfg = cfg
	m.deps.Config = cfg
	gen := m.gen
	m.mu.Unlock()

	if gen != nil && cfg != nil && cfg.Plugins != nil && cfg.Plugins.Installed != nil {
		for id, lp := range gen.plugins {
			if entry, ok := cfg.Plugins.Installed[id]; ok && entry != nil {
				lp.globalConfig = entry.Config
			}
		}
	}

	if m.bus != nil {
		m.bus.Publish(EventEnvelope{
			PluginID: "host",
			Kind:     EventKindReloaded,
			Target:   &EventTarget{Kind: "global"},
		})
	}
}

// ListPlugins returns status and UI metadata for all discovered plugins.
func (m *Manager) ListPlugins() []PluginStatus {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	gen := m.gen
	m.mu.RUnlock()
	if gen == nil || len(gen.plugins) < 1 {
		return []PluginStatus{}
	}

	ids := make([]string, 0, len(gen.plugins))
	for id := range gen.plugins {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	out := make([]PluginStatus, 0, len(ids))
	for _, id := range ids {
		lp := gen.plugins[id]
		out = append(out, PluginStatus{
			ID:           lp.manifest.ID,
			Name:         lp.manifest.Name,
			Version:      lp.manifest.Version,
			Description:  lp.manifest.Description,
			Enabled:      lp.enabled,
			Loaded:       lp.compiled != nil && lp.loadErr == "",
			Error:        lp.loadErr,
			Path:         lp.path,
			DependsOn:    lp.manifest.DependsOn,
			Capabilities: lp.granted,
			Hooks:        lp.manifest.Hooks,
			Actions:      lp.manifest.Actions,
			UI:           lp.manifest.UI,
		})
	}
	return out
}

// GetAction returns a loaded plugin's action definition if available.
func (m *Manager) GetAction(pluginID, actionID string) (*ActionSpec, bool) {
	if m == nil {
		return nil, false
	}
	m.mu.RLock()
	gen := m.gen
	m.mu.RUnlock()
	if gen == nil {
		return nil, false
	}
	lp, ok := gen.plugins[pluginID]
	if !ok || !lp.enabled || lp.compiled == nil || lp.loadErr != "" {
		return nil, false
	}
	act, ok := lp.actionMap[actionID]
	if !ok {
		return nil, false
	}
	return &act, true
}

// MCPTools returns opt-in MCP tool bindings for plugins granted mcp_tools capability.
func (m *Manager) MCPTools() []MCPToolBinding {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	gen := m.gen
	m.mu.RUnlock()
	if gen == nil {
		return nil
	}

	var out []MCPToolBinding
	for _, lp := range gen.ordered {
		if !lp.enabled || lp.compiled == nil || lp.loadErr != "" || !lp.granted.MCPTools {
			continue
		}
		for _, act := range lp.manifest.Actions {
			if !act.ExposeMCP {
				continue
			}
			out = append(out, MCPToolBinding{
				ToolName: sanitizeMCPToolName(lp.manifest.ID, act.ID),
				PluginID: lp.manifest.ID,
				Manifest: lp.manifest,
				Action:   act,
			})
		}
	}
	return out
}

func sanitizeMCPToolName(pluginID, actionID string) string {
	clean := func(s string) string {
		var b strings.Builder
		for _, r := range strings.ToLower(s) {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
				b.WriteRune(r)
			} else {
				b.WriteByte('_')
			}
		}
		return b.String()
	}
	return "plugin_" + clean(pluginID) + "_" + clean(actionID)
}

func (m *Manager) servicePluginConfig(lp *loadedPlugin, serviceName string) (bool, map[string]any) {
	if lp == nil || !lp.enabled || lp.compiled == nil || lp.loadErr != "" {
		return false, nil
	}
	merged := make(map[string]any, len(lp.globalConfig))
	for k, v := range lp.globalConfig {
		merged[k] = v
	}

	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()

	if cfg != nil && serviceName != "" {
		if svcCfg, ok := cfg.Services[serviceName]; ok && svcCfg != nil && svcCfg.Plugins != nil {
			if ov, ok := svcCfg.Plugins[lp.manifest.ID]; ok && ov != nil {
				if ov.Enabled != nil && !*ov.Enabled {
					return false, nil
				}
				for k, v := range ov.Config {
					merged[k] = v
				}
			}
		}
	}
	return true, merged
}

// TriggerServiceEnrichment runs service.indexed plugins asynchronously in DAG wave order.
func (m *Manager) TriggerServiceEnrichment(ctx context.Context, serviceName string, svcSnapshot any) {
	if m == nil || serviceName == "" {
		return
	}
	flightKey := "svc:" + serviceName
	if _, loaded := m.inFlight.LoadOrStore(flightKey, struct{}{}); loaded {
		return
	}

	m.mu.RLock()
	gen := m.gen
	m.mu.RUnlock()
	if gen == nil || len(gen.waves) < 1 {
		m.inFlight.Delete(flightKey)
		return
	}

	go func() {
		defer m.inFlight.Delete(flightKey)
		runCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_ = ctx // detached background context bounded by 2m

		for _, wave := range gen.waves {
			var wg sync.WaitGroup
			for _, lp := range wave {
				if !lp.hookSet[HookServiceIndexed] {
					continue
				}
				enabled, mergedCfg := m.servicePluginConfig(lp, serviceName)
				if !enabled {
					continue
				}
				wg.Add(1)
				go func(p *loadedPlugin, pCfg map[string]any) {
					defer wg.Done()
					m.runServiceEnrichmentOne(runCtx, p, serviceName, svcSnapshot, pCfg)
				}(lp, mergedCfg)
			}
			wg.Wait()
		}
	}()
}

func (m *Manager) runServiceEnrichmentOne(ctx context.Context, lp *loadedPlugin, serviceName string, svcSnapshot any, pCfg map[string]any) {
	runID := newRunID()
	snapBytes, err := m.attachPluginsToServiceSnapshot(serviceName, svcSnapshot)
	if err != nil {
		return
	}

	handler := newCapabilityHandler(lp.manifest, runID, lp.granted, m.deps)
	resp, err := lp.compiled.Call(ctx, runID, GuestOpEnrichService, EnrichServiceParams{
		RunID:   runID,
		Service: snapBytes,
		Config:  pCfg,
	}, handler)
	if err != nil {
		m.extStore.SetStatus(EntityService, ServiceEntityKey(serviceName), lp.manifest.ID, lp.manifest.Name, lp.manifest.Version, "error", err.Error())
		m.emitTerminal(lp.manifest.ID, runID, &EventTarget{Kind: EntityService, Service: serviceName}, EventKindError, map[string]string{"error": err.Error()})
		return
	}
	if !resp.OK {
		errMsg := "plugin error"
		if resp.Error != nil {
			errMsg = resp.Error.Message
		}
		m.extStore.SetStatus(EntityService, ServiceEntityKey(serviceName), lp.manifest.ID, lp.manifest.Name, lp.manifest.Version, "error", errMsg)
		m.emitTerminal(lp.manifest.ID, runID, &EventTarget{Kind: EntityService, Service: serviceName}, EventKindError, map[string]string{"error": errMsg})
		return
	}

	var res EnrichServiceResult
	if len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, &res); err == nil {
			if len(res.Service) > 0 {
				m.extStore.Set(EntityService, ServiceEntityKey(serviceName), lp.manifest.ID, lp.manifest.Name, lp.manifest.Version, res.Service)
				m.emitTerminal(lp.manifest.ID, runID, &EventTarget{Kind: EntityService, Service: serviceName}, EventKindEnrichment, res.Service)
			}
			for envName, envData := range res.Environments {
				if len(envData) > 0 {
					m.extStore.Set(EntityEnvironment, EnvEntityKey(serviceName, envName), lp.manifest.ID, lp.manifest.Name, lp.manifest.Version, envData)
					m.emitTerminal(lp.manifest.ID, runID, &EventTarget{Kind: EntityEnvironment, Service: serviceName, Environment: envName}, EventKindEnrichment, envData)
				}
			}
		}
	}
	m.emitTerminal(lp.manifest.ID, runID, &EventTarget{Kind: EntityService, Service: serviceName}, EventKindCompleted, map[string]string{"status": "ok"})
}

func (m *Manager) attachPluginsToServiceSnapshot(serviceName string, svcSnapshot any) (json.RawMessage, error) {
	b, err := json.Marshal(svcSnapshot)
	if err != nil {
		return nil, err
	}
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		return b, nil
	}
	if plugins := m.extStore.GetAll(EntityService, ServiceEntityKey(serviceName)); len(plugins) > 0 {
		obj["plugins"] = plugins
	}
	if envs, ok := obj["environments"].(map[string]any); ok {
		for envName, rawEnv := range envs {
			if envObj, ok := rawEnv.(map[string]any); ok {
				if ep := m.extStore.GetAll(EntityEnvironment, EnvEntityKey(serviceName, envName)); len(ep) > 0 {
					envObj["plugins"] = ep
				}
			}
		}
	}
	return json.Marshal(obj)
}

// TriggerVersionsEnrichment enriches a service's version list asynchronously in DAG wave order.
func (m *Manager) TriggerVersionsEnrichment(ctx context.Context, serviceName string, svcSnapshot any, versions []provider.VersionInfo) {
	if m == nil || serviceName == "" || len(versions) < 1 {
		return
	}
	flightKey := "vers:" + serviceName
	if _, loaded := m.inFlight.LoadOrStore(flightKey, struct{}{}); loaded {
		return
	}

	m.mu.RLock()
	gen := m.gen
	m.mu.RUnlock()
	if gen == nil || len(gen.waves) < 1 {
		m.inFlight.Delete(flightKey)
		return
	}

	//copy slice for background goroutine
	versCopy := make([]provider.VersionInfo, len(versions))
	copy(versCopy, versions)

	go func() {
		defer m.inFlight.Delete(flightKey)
		runCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_ = ctx

		for _, wave := range gen.waves {
			var wg sync.WaitGroup
			for _, lp := range wave {
				if !lp.hookSet[HookVersionsLoaded] {
					continue
				}
				enabled, mergedCfg := m.servicePluginConfig(lp, serviceName)
				if !enabled {
					continue
				}
				//only trigger if at least one version is missing fresh data for this plugin
				needsRun := false
				for _, v := range versCopy {
					if _, ok := m.extStore.Get(EntityVersion, VersionEntityKey(serviceName, v.Version), lp.manifest.ID); !ok {
						needsRun = true
						break
					}
				}
				if !needsRun {
					continue
				}
				wg.Add(1)
				go func(p *loadedPlugin, pCfg map[string]any) {
					defer wg.Done()
					m.runVersionsEnrichmentOne(runCtx, p, serviceName, svcSnapshot, versCopy, pCfg)
				}(lp, mergedCfg)
			}
			wg.Wait()
		}
	}()
}

func (m *Manager) runVersionsEnrichmentOne(ctx context.Context, lp *loadedPlugin, serviceName string, svcSnapshot any, versions []provider.VersionInfo, pCfg map[string]any) {
	runID := newRunID()
	svcSnap, err := m.attachPluginsToServiceSnapshot(serviceName, svcSnapshot)
	if err != nil {
		return
	}

	enrichedVers := make([]provider.VersionInfo, len(versions))
	for i, v := range versions {
		v.Plugins = m.extStore.GetAll(EntityVersion, VersionEntityKey(serviceName, v.Version))
		enrichedVers[i] = v
	}
	versSnap, err := json.Marshal(enrichedVers)
	if err != nil {
		return
	}

	handler := newCapabilityHandler(lp.manifest, runID, lp.granted, m.deps)
	resp, err := lp.compiled.Call(ctx, runID, GuestOpEnrichVersions, EnrichVersionsParams{
		RunID:    runID,
		Service:  svcSnap,
		Versions: versSnap,
		Config:   pCfg,
	}, handler)
	if err != nil {
		m.emitTerminal(lp.manifest.ID, runID, &EventTarget{Kind: EntityService, Service: serviceName}, EventKindError, map[string]string{"error": err.Error()})
		return
	}
	if !resp.OK {
		errMsg := "plugin error"
		if resp.Error != nil {
			errMsg = resp.Error.Message
		}
		m.emitTerminal(lp.manifest.ID, runID, &EventTarget{Kind: EntityService, Service: serviceName}, EventKindError, map[string]string{"error": errMsg})
		return
	}

	if len(resp.Result) > 0 {
		var res EnrichVersionsResult
		if err := json.Unmarshal(resp.Result, &res); err == nil {
			for ver, data := range res.Versions {
				if len(data) > 0 {
					m.extStore.Set(EntityVersion, VersionEntityKey(serviceName, ver), lp.manifest.ID, lp.manifest.Name, lp.manifest.Version, data)
					m.emitTerminal(lp.manifest.ID, runID, &EventTarget{Kind: EntityVersion, Service: serviceName, Version: ver}, EventKindEnrichment, data)
				}
			}
		}
	}
	m.emitTerminal(lp.manifest.ID, runID, &EventTarget{Kind: EntityService, Service: serviceName}, EventKindCompleted, map[string]string{"status": "ok"})
}

// TriggerDiffEnrichment runs diff.computed plugins asynchronously in DAG wave order.
func (m *Manager) TriggerDiffEnrichment(ctx context.Context, serviceName string, diff *git.ChangelogDiff) {
	if m == nil || serviceName == "" || diff == nil {
		return
	}
	flightKey := "diff:" + DiffEntityKey(serviceName, diff.FromVersion, diff.ToVersion)
	if _, loaded := m.inFlight.LoadOrStore(flightKey, struct{}{}); loaded {
		return
	}

	m.mu.RLock()
	gen := m.gen
	m.mu.RUnlock()
	if gen == nil || len(gen.waves) < 1 {
		m.inFlight.Delete(flightKey)
		return
	}

	diffCopy := *diff
	go func() {
		defer m.inFlight.Delete(flightKey)
		runCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = ctx

		for _, wave := range gen.waves {
			var wg sync.WaitGroup
			for _, lp := range wave {
				if !lp.hookSet[HookDiffComputed] {
					continue
				}
				enabled, mergedCfg := m.servicePluginConfig(lp, serviceName)
				if !enabled {
					continue
				}
				if _, ok := m.extStore.Get(EntityDiff, DiffEntityKey(serviceName, diffCopy.FromVersion, diffCopy.ToVersion), lp.manifest.ID); ok {
					continue
				}
				wg.Add(1)
				go func(p *loadedPlugin, pCfg map[string]any) {
					defer wg.Done()
					runID := newRunID()
					dc := diffCopy
					dc.Plugins = m.extStore.GetAll(EntityDiff, DiffEntityKey(serviceName, dc.FromVersion, dc.ToVersion))
					diffBytes, err := json.Marshal(dc)
					if err != nil {
						return
					}
					handler := newCapabilityHandler(p.manifest, runID, p.granted, m.deps)
					resp, err := p.compiled.Call(runCtx, runID, GuestOpEnrichDiff, EnrichDiffParams{
						RunID:   runID,
						Service: serviceName,
						Diff:    diffBytes,
						Config:  pCfg,
					}, handler)
					if err == nil && resp != nil && resp.OK && len(resp.Result) > 0 {
						var res EnrichDiffResult
						if err := json.Unmarshal(resp.Result, &res); err == nil && len(res.Data) > 0 {
							key := DiffEntityKey(serviceName, dc.FromVersion, dc.ToVersion)
							m.extStore.Set(EntityDiff, key, p.manifest.ID, p.manifest.Name, p.manifest.Version, res.Data)
							m.emitTerminal(p.manifest.ID, runID, &EventTarget{Kind: EntityDiff, Service: serviceName, Key: key}, EventKindEnrichment, res.Data)
						}
					}
				}(lp, mergedCfg)
			}
			wg.Wait()
		}
	}()
}

// InvokeAction executes an on-demand plugin action synchronously inside the sandbox.
func (m *Manager) InvokeAction(ctx context.Context, pluginID, actionID string, req ActionInvokeRequest) (*ActionInvokeResult, error) {
	if m == nil {
		return nil, fmt.Errorf("plugin manager unavailable")
	}
	m.mu.RLock()
	gen := m.gen
	m.mu.RUnlock()
	if gen == nil {
		return nil, fmt.Errorf("plugin %q not found", pluginID)
	}
	lp, ok := gen.plugins[pluginID]
	if !ok || !lp.enabled || lp.compiled == nil || lp.loadErr != "" {
		return nil, fmt.Errorf("plugin %q is not loaded", pluginID)
	}
	if _, ok := lp.actionMap[actionID]; !ok {
		return nil, fmt.Errorf("action %q not found on plugin %q", actionID, pluginID)
	}

	enabled, pCfg := m.servicePluginConfig(lp, req.Service)
	if !enabled {
		return nil, fmt.Errorf("plugin %q is disabled for service %q", pluginID, req.Service)
	}

	runID := newRunID()
	handler := newCapabilityHandler(lp.manifest, runID, lp.granted, m.deps)
	target := &EventTarget{
		Kind:        EntityService,
		Service:     req.Service,
		Environment: req.Environment,
		Version:     req.Version,
	}
	if req.Service == "" {
		target.Kind = "global"
	}

	resp, err := lp.compiled.Call(ctx, runID, GuestOpAction, ActionParams{
		RunID:       runID,
		Action:      actionID,
		Service:     req.Service,
		Environment: req.Environment,
		Version:     req.Version,
		Input:       req.Input,
		Config:      pCfg,
		User:        req.User,
	}, handler)
	if err != nil {
		m.emitTerminal(pluginID, runID, target, EventKindError, map[string]string{"error": err.Error()})
		return nil, err
	}
	if !resp.OK {
		errMsg := "action failed"
		if resp.Error != nil {
			errMsg = resp.Error.Message
		}
		m.emitTerminal(pluginID, runID, target, EventKindError, map[string]string{"error": errMsg})
		return &ActionInvokeResult{
			RunID:    runID,
			PluginID: pluginID,
			Action:   actionID,
			Status:   "error",
			Error:    errMsg,
		}, nil
	}

	var parsed ActionResult
	if len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, &parsed); err != nil {
			//fall back to returning raw result directly
			parsed.Result = resp.Result
		} else if len(parsed.Result) == 0 && parsed.Enrichment == nil && len(parsed.Extras) == 0 {
			parsed.Result = resp.Result
		}
	}

	if parsed.Enrichment != nil && parsed.Enrichment.EntityKind != "" && parsed.Enrichment.EntityKey != "" && len(parsed.Enrichment.Data) > 0 {
		m.extStore.Set(parsed.Enrichment.EntityKind, parsed.Enrichment.EntityKey, lp.manifest.ID, lp.manifest.Name, lp.manifest.Version, parsed.Enrichment.Data)
		m.emitTerminal(pluginID, runID, &EventTarget{
			Kind:        parsed.Enrichment.EntityKind,
			Service:     req.Service,
			Environment: req.Environment,
			Version:     req.Version,
			Key:         parsed.Enrichment.EntityKey,
		}, EventKindEnrichment, parsed.Enrichment.Data)
	}

	m.emitTerminal(pluginID, runID, target, EventKindCompleted, map[string]string{"status": "ok"})
	return &ActionInvokeResult{
		RunID:      runID,
		PluginID:   pluginID,
		Action:     actionID,
		Status:     "ok",
		Result:     parsed.Result,
		Enrichment: parsed.Enrichment,
	}, nil
}

// AttachServices enriches ServiceResponse slices from ExtStore; used by REST/MCP handlers.
func (m *Manager) AttachServicePlugins(serviceName string) ext.PluginMap {
	if m == nil {
		return nil
	}
	return m.extStore.GetAll(EntityService, ServiceEntityKey(serviceName))
}

func (m *Manager) AttachEnvironmentPlugins(serviceName, envName string) ext.PluginMap {
	if m == nil {
		return nil
	}
	return m.extStore.GetAll(EntityEnvironment, EnvEntityKey(serviceName, envName))
}

func (m *Manager) AttachVersionPlugins(serviceName, version string) ext.PluginMap {
	if m == nil {
		return nil
	}
	return m.extStore.GetAll(EntityVersion, VersionEntityKey(serviceName, version))
}

func (m *Manager) AttachDeploymentPlugins(serviceName, envName, commitSHA string) ext.PluginMap {
	if m == nil {
		return nil
	}
	return m.extStore.GetAll(EntityDeployment, DeploymentEntityKey(serviceName, envName, commitSHA))
}

func (m *Manager) AttachDiffPlugins(serviceName, fromVer, toVer string) ext.PluginMap {
	if m == nil {
		return nil
	}
	return m.extStore.GetAll(EntityDiff, DiffEntityKey(serviceName, fromVer, toVer))
}

// Close gracefully invokes teardown on loaded plugins and closes all runtimes.
func (m *Manager) Close(ctx context.Context) {
	if m == nil {
		return
	}
	m.mu.Lock()
	gen := m.gen
	m.gen = &generation{plugins: make(map[string]*loadedPlugin)}
	m.mu.Unlock()
	if gen != nil {
		m.closeGeneration(ctx, gen)
	}
}

func (m *Manager) closeGeneration(ctx context.Context, gen *generation) {
	for _, lp := range gen.ordered {
		if lp.compiled == nil {
			continue
		}
		_, _ = lp.compiled.Call(ctx, "teardown", GuestOpTeardown, nil, noopHostHandler{})
		_ = lp.compiled.Close(ctx)
	}
	for _, lp := range gen.plugins {
		if lp.compiled != nil {
			_ = lp.compiled.Close(ctx)
		}
	}
}

func (m *Manager) emitTerminal(pluginID, runID string, target *EventTarget, kind string, payload any) {
	if m.bus == nil {
		return
	}
	var raw json.RawMessage
	if payload != nil {
		if b, ok := payload.(json.RawMessage); ok {
			raw = b
		} else {
			raw, _ = json.Marshal(payload)
		}
	}
	m.bus.Publish(EventEnvelope{
		PluginID: pluginID,
		RunID:    runID,
		Target:   target,
		Kind:     kind,
		Payload:  raw,
	})
}

func newRunID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "run_" + hex.EncodeToString(b)
}
