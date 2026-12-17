package plugin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"deploystackr/pkg/config"
	"deploystackr/pkg/git"
	"deploystackr/pkg/indexer"
	"deploystackr/pkg/store"
)

const (
	defaultGitMaxFileBytes  = 2 * 1024 * 1024
	defaultHTTPMaxRequests  = 20
	defaultHTTPMaxBodyBytes = 2 * 1024 * 1024
	defaultHTTPTimeout      = 10 * time.Second
)

// HostDeps supplies host subsystems to capability-gated plugin host calls.
type HostDeps struct {
	Config   *config.Config
	Indexer  *indexer.Indexer
	Store    *store.MemoryStore
	ExtStore *ExtensionStore
	Bus      *EventBus
	//HTTPClient is an optional test override; production uses SSRF-safe safeHTTPClient.
	HTTPClient *http.Client
}

// ResolveGrantedCapabilities computes the effective least-privilege intersection of manifest and server grants.
func ResolveGrantedCapabilities(declared CapabilitySpec, entry *config.PluginEntryConfig) CapabilitySpec {
	var out CapabilitySpec
	if entry == nil || entry.Capabilities == nil {
		return out
	}
	g := entry.Capabilities

	if declared.GitRead != nil && g.GitRead != nil && len(g.GitRead.Repos) > 0 {
		declSet := make(map[string]bool, len(declared.GitRead.Repos))
		for _, r := range declared.GitRead.Repos {
			declSet[strings.TrimSpace(r)] = true
		}
		var allowed []string
		for _, r := range g.GitRead.Repos {
			scope := strings.TrimSpace(r)
			if declSet[scope] && (scope == "context" || scope == "gitops") {
				allowed = append(allowed, scope)
			}
		}
		if len(allowed) > 0 {
			maxBytes := declared.GitRead.MaxFileBytes
			if maxBytes <= 0 {
				maxBytes = defaultGitMaxFileBytes
			}
			if g.GitRead.MaxFileBytes > 0 && g.GitRead.MaxFileBytes < maxBytes {
				maxBytes = g.GitRead.MaxFileBytes
			}
			out.GitRead = &GitReadCap{
				Repos:        allowed,
				MaxFileBytes: maxBytes,
			}
		}
	}

	if declared.UpstreamRead != nil && g.UpstreamRead != nil {
		oci := declared.UpstreamRead.OCIMetadata && g.UpstreamRead.OCIMetadata != nil && *g.UpstreamRead.OCIMetadata
		rel := declared.UpstreamRead.Releases && g.UpstreamRead.Releases != nil && *g.UpstreamRead.Releases
		if oci || rel {
			out.UpstreamRead = &UpstreamReadCap{
				OCIMetadata: oci,
				Releases:    rel,
			}
		}
	}

	if declared.HTTPEgress != nil && g.HTTPEgress != nil && len(g.HTTPEgress.AllowedHosts) > 0 {
		declHosts := make(map[string]bool, len(declared.HTTPEgress.AllowedHosts))
		for _, h := range declared.HTTPEgress.AllowedHosts {
			declHosts[strings.ToLower(strings.TrimSpace(h))] = true
		}
		var allowed []string
		for _, h := range g.HTTPEgress.AllowedHosts {
			host := strings.ToLower(strings.TrimSpace(h))
			if host != "" && declHosts[host] {
				allowed = append(allowed, host)
			}
		}
		if len(allowed) > 0 {
			maxReq := declared.HTTPEgress.MaxRequestsPerRun
			if maxReq <= 0 {
				maxReq = defaultHTTPMaxRequests
			}
			if g.HTTPEgress.MaxRequestsPerRun > 0 && g.HTTPEgress.MaxRequestsPerRun < maxReq {
				maxReq = g.HTTPEgress.MaxRequestsPerRun
			}
			out.HTTPEgress = &HTTPEgressCap{
				AllowedHosts:      allowed,
				MaxRequestsPerRun: maxReq,
			}
		}
	}

	if declared.MCPTools && g.MCPTools != nil && *g.MCPTools {
		out.MCPTools = true
	}

	return out
}

// SupportedHostOps returns the host ops available under granted capabilities.
func SupportedHostOps(granted CapabilitySpec) []string {
	ops := []string{HostOpLog, HostOpEventEmit, HostOpGetData, HostOpIsCancelled}
	if granted.GitRead != nil && len(granted.GitRead.Repos) > 0 {
		ops = append(ops, HostOpGitReadFile, HostOpGitListTree)
	}
	if granted.UpstreamRead != nil && (granted.UpstreamRead.OCIMetadata || granted.UpstreamRead.Releases) {
		ops = append(ops, HostOpUpstreamMeta)
	}
	if granted.HTTPEgress != nil && len(granted.HTTPEgress.AllowedHosts) > 0 {
		ops = append(ops, HostOpHTTPRequest)
	}
	return ops
}

type capabilityHandler struct {
	pluginID      string
	pluginName    string
	pluginVersion string
	runID         string
	granted       CapabilitySpec
	deps          HostDeps
	httpReqs      atomic.Int32
}

func newCapabilityHandler(m *Manifest, runID string, granted CapabilitySpec, deps HostDeps) *capabilityHandler {
	return &capabilityHandler{
		pluginID:      m.ID,
		pluginName:    m.Name,
		pluginVersion: m.Version,
		runID:         runID,
		granted:       granted,
		deps:          deps,
	}
}

func (h *capabilityHandler) Handle(ctx context.Context, reqBytes []byte) []byte {
	var req HostRequest
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		return marshalHostErr("ERR_BAD_REQUEST", "invalid host_call json: "+err.Error())
	}

	switch req.Op {
	case HostOpLog:
		return h.handleLog(req.Params)
	case HostOpIsCancelled:
		return marshalHostOK(map[string]bool{"cancelled": ctx.Err() != nil})
	case HostOpEventEmit:
		return h.handleEventEmit(req.Params)
	case HostOpGetData:
		return h.handleGetData(req.Params)
	case HostOpGitReadFile:
		return h.handleGitReadFile(ctx, req.Params)
	case HostOpGitListTree:
		return h.handleGitListTree(ctx, req.Params)
	case HostOpUpstreamMeta:
		return h.handleUpstreamMeta(req.Params)
	case HostOpHTTPRequest:
		return h.handleHTTPRequest(ctx, req.Params)
	default:
		return marshalHostErr("ERR_UNKNOWN_OP", fmt.Sprintf("unsupported host op %q", req.Op))
	}
}

func (h *capabilityHandler) handleLog(raw json.RawMessage) []byte {
	var p struct {
		Level   string `json:"level"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalHostErr("ERR_BAD_REQUEST", err.Error())
	}
	level := strings.ToUpper(strings.TrimSpace(p.Level))
	if level == "" {
		level = "INFO"
	}
	log.Printf("[plugin:%s] [%s] %s", h.pluginID, level, p.Message)
	return marshalHostOK(map[string]bool{"logged": true})
}

func (h *capabilityHandler) handleEventEmit(raw json.RawMessage) []byte {
	if len(raw) > MaxEventPayloadBytes {
		return marshalHostErr("ERR_TOO_LARGE", "event payload exceeds 64KB limit")
	}

	var p struct {
		Kind    string          `json:"kind"`
		Target  *EventTarget    `json:"target,omitempty"`
		Payload json.RawMessage `json:"payload,omitempty"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalHostErr("ERR_BAD_REQUEST", err.Error())
	}

	kind := strings.TrimSpace(p.Kind)
	if kind == "" {
		kind = EventKindProgress
	}

	if kind == EventKindEnrichment && h.deps.ExtStore != nil && p.Target != nil {
		entityKey := resolveTargetEntityKey(p.Target)
		if entityKey != "" && len(p.Payload) > 0 {
			//always enforce caller's verified pluginID regardless of payload contents
			if !h.deps.ExtStore.Set(p.Target.Kind, entityKey, h.pluginID, h.pluginName, h.pluginVersion, p.Payload) {
				return marshalHostErr("ERR_TOO_LARGE", "enrichment payload exceeds store entry limit")
			}
		}
	}

	if h.deps.Bus != nil {
		ok := h.deps.Bus.Publish(EventEnvelope{
			PluginID: h.pluginID,
			RunID:    h.runID,
			Target:   p.Target,
			Kind:     kind,
			Payload:  p.Payload,
		})
		if !ok {
			return marshalHostErr("ERR_RATE_LIMITED", "event emission rate limit exceeded")
		}
	}

	return marshalHostOK(map[string]bool{"emitted": true})
}

func resolveTargetEntityKey(t *EventTarget) string {
	if t == nil {
		return ""
	}
	if t.Key != "" {
		return t.Key
	}
	switch t.Kind {
	case EntityService:
		return ServiceEntityKey(t.Service)
	case EntityEnvironment:
		return EnvEntityKey(t.Service, t.Environment)
	case EntityVersion:
		return VersionEntityKey(t.Service, t.Version)
	default:
		return ""
	}
}

func (h *capabilityHandler) handleGetData(raw json.RawMessage) []byte {
	var p GetDataParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalHostErr("ERR_BAD_REQUEST", err.Error())
	}
	if h.deps.ExtStore == nil {
		return marshalHostOK(GetDataResult{Found: false})
	}
	entry, ok := h.deps.ExtStore.Get(p.EntityKind, p.EntityKey, p.PluginID)
	if !ok {
		return marshalHostOK(GetDataResult{Found: false})
	}
	return marshalHostOK(GetDataResult{Found: true, Entry: entry})
}

var (
	gitCloneLocksMu sync.Mutex
	gitCloneLocks   = make(map[string]*sync.Mutex)
)

func repoCloneMutex(repoDir string) *sync.Mutex {
	gitCloneLocksMu.Lock()
	defer gitCloneLocksMu.Unlock()
	m, ok := gitCloneLocks[repoDir]
	if !ok {
		m = &sync.Mutex{}
		gitCloneLocks[repoDir] = m
	}
	return m
}

func normalizeCloneURL(repoURL string) string {
	u := strings.TrimSpace(repoURL)
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "git@") ||
		strings.HasPrefix(u, "/") || strings.HasPrefix(u, "./") || strings.HasPrefix(u, "../") {
		return u
	}
	if _, err := os.Stat(u); err == nil {
		return u
	}
	return "https://github.com/" + strings.TrimSuffix(u, ".git") + ".git"
}

func (h *capabilityHandler) resolveGitRepo(ctx context.Context, scope, service, envName string) (string, string, error) {
	if h.granted.GitRead == nil || len(h.granted.GitRead.Repos) < 1 {
		return "", "", fmt.Errorf("git_read capability not granted")
	}
	allowed := false
	for _, s := range h.granted.GitRead.Repos {
		if s == scope {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", "", fmt.Errorf("git_read scope %q not granted", scope)
	}
	if h.deps.Indexer == nil || h.deps.Config == nil {
		return "", "", fmt.Errorf("git indexer unavailable")
	}

	var repoURL string
	var tagPrefix string
	if scope == "gitops" {
		repoURL = h.deps.Config.GitOps.Repo
		if service != "" {
			if svcCfg, ok := h.deps.Config.Services[service]; ok && svcCfg != nil && envName != "" {
				if envCfg, ok := svcCfg.Environments[envName]; ok && envCfg != nil && envCfg.Repo != "" {
					repoURL = envCfg.Repo
				}
			}
		}
	} else if scope == "context" {
		if service == "" {
			return "", "", fmt.Errorf("service is required for context scope")
		}
		svcCfg, ok := h.deps.Config.Services[service]
		if !ok || svcCfg == nil {
			return "", "", fmt.Errorf("service %q not found", service)
		}
		repoURL = strings.TrimSpace(svcCfg.Context.Repo)
		tagPrefix = svcCfg.Context.GetTagPrefix()
	} else {
		return "", "", fmt.Errorf("unsupported git scope %q", scope)
	}

	if repoURL == "" {
		return "", "", fmt.Errorf("no repository configured for scope %q", scope)
	}

	repoDir := h.deps.Indexer.GetRepoPath(repoURL)
	if _, err := os.Stat(repoDir); os.IsNotExist(err) {
		mu := repoCloneMutex(repoDir)
		mu.Lock()
		_, statErr := os.Stat(repoDir)
		if os.IsNotExist(statErr) {
			cloneURL := normalizeCloneURL(repoURL)
			if err := git.CloneOrFetch(ctx, cloneURL, "", repoDir, true); err != nil {
				mu.Unlock()
				return "", "", fmt.Errorf("lazy clone %s: %w", repoURL, err)
			}
		}
		mu.Unlock()
	}

	return repoDir, tagPrefix, nil
}

func (h *capabilityHandler) handleGitReadFile(ctx context.Context, raw json.RawMessage) []byte {
	var p struct {
		Scope       string `json:"scope"`
		Service     string `json:"service"`
		Environment string `json:"environment,omitempty"`
		Ref         string `json:"ref"`
		Path        string `json:"path"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalHostErr("ERR_BAD_REQUEST", err.Error())
	}

	repoDir, tagPrefix, err := h.resolveGitRepo(ctx, p.Scope, p.Service, p.Environment)
	if err != nil {
		return marshalHostErr("ERR_DENIED", err.Error())
	}

	ref := p.Ref
	if ref == "" {
		ref = "HEAD"
	}
	resolved := git.ResolveRef(ctx, repoDir, ref, tagPrefix)
	if resolved == "" {
		return marshalHostErr("ERR_INVALID_REF", "invalid git ref")
	}

	content, err := git.ShowFileAtCommit(ctx, repoDir, resolved, p.Path)
	if err != nil {
		return marshalHostErr("ERR_NOT_FOUND", err.Error())
	}

	maxBytes := defaultGitMaxFileBytes
	if h.granted.GitRead != nil && h.granted.GitRead.MaxFileBytes > 0 {
		maxBytes = h.granted.GitRead.MaxFileBytes
	}
	if len(content) > maxBytes {
		return marshalHostErr("ERR_TOO_LARGE", fmt.Sprintf("file size %d exceeds max_file_bytes %d", len(content), maxBytes))
	}

	encoding := "utf8"
	outStr := string(content)
	if !utf8.Valid(content) {
		encoding = "base64"
		outStr = base64.StdEncoding.EncodeToString(content)
	}

	return marshalHostOK(map[string]any{
		"ref":      resolved,
		"path":     p.Path,
		"encoding": encoding,
		"content":  outStr,
		"size":     len(content),
	})
}

func (h *capabilityHandler) handleGitListTree(ctx context.Context, raw json.RawMessage) []byte {
	var p struct {
		Scope       string `json:"scope"`
		Service     string `json:"service"`
		Environment string `json:"environment,omitempty"`
		Ref         string `json:"ref"`
		Prefix      string `json:"prefix,omitempty"`
		MaxEntries  int    `json:"max_entries,omitempty"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalHostErr("ERR_BAD_REQUEST", err.Error())
	}

	repoDir, tagPrefix, err := h.resolveGitRepo(ctx, p.Scope, p.Service, p.Environment)
	if err != nil {
		return marshalHostErr("ERR_DENIED", err.Error())
	}

	ref := p.Ref
	if ref == "" {
		ref = "HEAD"
	}
	resolved := git.ResolveRef(ctx, repoDir, ref, tagPrefix)
	if resolved == "" {
		return marshalHostErr("ERR_INVALID_REF", "invalid git ref")
	}

	maxEntries := p.MaxEntries
	if maxEntries <= 0 || maxEntries > 2000 {
		maxEntries = 2000
	}

	entries, err := git.ListTreeAtCommit(ctx, repoDir, resolved, p.Prefix, maxEntries)
	if err != nil {
		return marshalHostErr("ERR_GIT", err.Error())
	}

	return marshalHostOK(map[string]any{
		"ref":     resolved,
		"entries": entries,
	})
}

func (h *capabilityHandler) handleUpstreamMeta(raw json.RawMessage) []byte {
	if h.granted.UpstreamRead == nil || (!h.granted.UpstreamRead.OCIMetadata && !h.granted.UpstreamRead.Releases) {
		return marshalHostErr("ERR_DENIED", "upstream_read capability not granted")
	}

	var p struct {
		Service string `json:"service"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalHostErr("ERR_BAD_REQUEST", err.Error())
	}
	if h.deps.Config == nil {
		return marshalHostErr("ERR_UNAVAILABLE", "config unavailable")
	}
	svcCfg, ok := h.deps.Config.Services[p.Service]
	if !ok || svcCfg == nil {
		return marshalHostErr("ERR_NOT_FOUND", fmt.Sprintf("service %q not found", p.Service))
	}

	var versions []string
	if h.deps.Store != nil {
		versions = h.deps.Store.GetVersions(p.Service)
	}
	return marshalHostOK(map[string]any{
		"service":  p.Service,
		"source":   svcCfg.Source,
		"context":  svcCfg.Context,
		"versions": versions,
	})
}

func (h *capabilityHandler) handleHTTPRequest(ctx context.Context, raw json.RawMessage) []byte {
	if h.granted.HTTPEgress == nil || len(h.granted.HTTPEgress.AllowedHosts) < 1 {
		return marshalHostErr("ERR_DENIED", "http_egress capability not granted")
	}

	var p struct {
		Method  string            `json:"method"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers,omitempty"`
		Body    string            `json:"body,omitempty"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalHostErr("ERR_BAD_REQUEST", err.Error())
	}

	method := strings.ToUpper(strings.TrimSpace(p.Method))
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodPost && method != http.MethodHead {
		return marshalHostErr("ERR_BAD_REQUEST", fmt.Sprintf("unsupported HTTP method %q", method))
	}

	parsedURL, err := url.Parse(strings.TrimSpace(p.URL))
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Hostname() == "" {
		return marshalHostErr("ERR_BAD_REQUEST", "invalid HTTP(S) URL")
	}

	targetHost := strings.ToLower(parsedURL.Hostname())
	hostAllowed := false
	for _, allowed := range h.granted.HTTPEgress.AllowedHosts {
		if strings.ToLower(strings.TrimSpace(allowed)) == targetHost {
			hostAllowed = true
			break
		}
	}
	if !hostAllowed {
		return marshalHostErr("ERR_DENIED", fmt.Sprintf("host %q not in http_egress allowed_hosts", targetHost))
	}

	//reject literal private/loopback/link-local IPs immediately before dialing
	if ip := net.ParseIP(targetHost); ip != nil && isBlockedIP(ip) {
		return marshalHostErr("ERR_SSRF_BLOCKED", fmt.Sprintf("blocked private/local IP %s", targetHost))
	}

	maxReqs := h.granted.HTTPEgress.MaxRequestsPerRun
	if maxReqs <= 0 {
		maxReqs = defaultHTTPMaxRequests
	}
	if int(h.httpReqs.Add(1)) > maxReqs {
		return marshalHostErr("ERR_RATE_LIMITED", fmt.Sprintf("exceeded max_requests_per_run (%d)", maxReqs))
	}

	reqCtx, cancel := context.WithTimeout(ctx, defaultHTTPTimeout)
	defer cancel()

	var bodyReader io.Reader
	if p.Body != "" {
		bodyReader = strings.NewReader(p.Body)
	}
	httpReq, err := http.NewRequestWithContext(reqCtx, method, parsedURL.String(), bodyReader)
	if err != nil {
		return marshalHostErr("ERR_BAD_REQUEST", err.Error())
	}
	for k, v := range p.Headers {
		if strings.EqualFold(k, "Host") {
			continue
		}
		httpReq.Header.Set(k, v)
	}

	client := h.deps.HTTPClient
	if client == nil {
		client = newSafeHTTPClient()
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		if strings.Contains(err.Error(), "blocked IP") {
			return marshalHostErr("ERR_SSRF_BLOCKED", err.Error())
		}
		return marshalHostErr("ERR_HTTP", err.Error())
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, defaultHTTPMaxBodyBytes+1))
	if err != nil {
		return marshalHostErr("ERR_HTTP", err.Error())
	}
	if len(respBody) > defaultHTTPMaxBodyBytes {
		return marshalHostErr("ERR_TOO_LARGE", "http response exceeds 2MB limit")
	}

	encoding := "utf8"
	bodyOut := string(respBody)
	if !utf8.Valid(respBody) {
		encoding = "base64"
		bodyOut = base64.StdEncoding.EncodeToString(respBody)
	}

	respHeaders := make(map[string]string)
	for k, vals := range resp.Header {
		if len(vals) > 0 {
			respHeaders[k] = vals[0]
		}
	}

	return marshalHostOK(map[string]any{
		"status":   resp.StatusCode,
		"headers":  respHeaders,
		"encoding": encoding,
		"body":     bodyOut,
	})
}

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	//explicitly block cloud metadata 169.254.0.0/16 & CGNAT 100.64.0.0/10
	if ip4 := ip.To4(); ip4 != nil {
		if ip4[0] == 169 && ip4[1] == 254 {
			return true
		}
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
	}
	return false
}

func newSafeHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) < 1 {
				return nil, fmt.Errorf("dns lookup failed for %s: %w", host, err)
			}
			for _, ipAddr := range ips {
				if isBlockedIP(ipAddr.IP) {
					return nil, fmt.Errorf("blocked IP %s for host %s", ipAddr.IP.String(), host)
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	return &http.Client{
		Timeout:   defaultHTTPTimeout,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func marshalHostOK(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		return marshalHostErr("ERR_INTERNAL", err.Error())
	}
	b, _ := json.Marshal(HostResponse{OK: true, Result: raw})
	return b
}

func marshalHostErr(code, msg string) []byte {
	b, _ := json.Marshal(HostResponse{
		OK:    false,
		Error: &ABIError{Code: code, Message: msg},
	})
	return b
}
