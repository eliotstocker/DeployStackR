package config

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config represents the root declarative configuration for DeployStackr.
type Config struct {
	Version             string                    `yaml:"version" json:"version"`
	GitOps              GitOpsConfig              `yaml:"gitops" json:"gitops"`
	Auth                *AuthConfig               `yaml:"auth,omitempty" json:"auth,omitempty"`
	Cluster             *ClusterConfig            `yaml:"cluster,omitempty" json:"cluster,omitempty"`
	Plugins             *PluginsConfig            `yaml:"plugins,omitempty" json:"plugins,omitempty"`
	EnvironmentPriority []string                  `yaml:"environment_priority,omitempty" json:"environment_priority,omitempty"`
	Webhooks            []WebhookConfig           `yaml:"webhooks,omitempty" json:"webhooks,omitempty"`
	Services            map[string]*ServiceConfig `yaml:"services" json:"services"`
	ServiceOrder        []string                  `yaml:"-" json:"-"`
	inRepoServices      map[string]bool
}

// PluginsConfig defines server-level plugin directory, resource defaults, and installed plugin grants.
type PluginsConfig struct {
	Dir       string                        `yaml:"dir,omitempty" json:"dir,omitempty"`
	Defaults  *PluginDefaults               `yaml:"defaults,omitempty" json:"defaults,omitempty"`
	Installed map[string]*PluginEntryConfig `yaml:"installed,omitempty" json:"installed,omitempty"`
}

// PluginDefaults defines host-wide resource limits applied across plugins.
type PluginDefaults struct {
	MaxMemoryMB    int `yaml:"max_memory_mb,omitempty" json:"max_memory_mb,omitempty"`
	TimeoutSeconds int `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
	MaxConcurrency int `yaml:"max_concurrency,omitempty" json:"max_concurrency,omitempty"`
}

// PluginEntryConfig configures an installed plugin's enablement, capability grants, and settings.
type PluginEntryConfig struct {
	Enabled      *bool                   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Capabilities *PluginCapabilityGrants `yaml:"capabilities,omitempty" json:"capabilities,omitempty"`
	Config       map[string]any          `yaml:"config,omitempty" json:"config,omitempty"`
}

// PluginCapabilityGrants specifies explicit host-granted capabilities for a plugin.
type PluginCapabilityGrants struct {
	GitRead      *PluginGitReadGrant      `yaml:"git_read,omitempty" json:"git_read,omitempty"`
	UpstreamRead *PluginUpstreamReadGrant `yaml:"upstream_read,omitempty" json:"upstream_read,omitempty"`
	HTTPEgress   *PluginHTTPEgressGrant   `yaml:"http_egress,omitempty" json:"http_egress,omitempty"`
	MCPTools     *bool                    `yaml:"mcp_tools,omitempty" json:"mcp_tools,omitempty"`
}

type PluginGitReadGrant struct {
	Repos        []string `yaml:"repos,omitempty" json:"repos,omitempty"`
	MaxFileBytes int      `yaml:"max_file_bytes,omitempty" json:"max_file_bytes,omitempty"`
}

type PluginUpstreamReadGrant struct {
	OCIMetadata *bool `yaml:"oci_metadata,omitempty" json:"oci_metadata,omitempty"`
	Releases    *bool `yaml:"releases,omitempty" json:"releases,omitempty"`
}

type PluginHTTPEgressGrant struct {
	AllowedHosts      []string `yaml:"allowed_hosts,omitempty" json:"allowed_hosts,omitempty"`
	MaxRequestsPerRun int      `yaml:"max_requests_per_run,omitempty" json:"max_requests_per_run,omitempty"`
}

// ServicePluginOverride configures non-privileged per-service plugin toggles and settings in .deploystackr.yaml.
type ServicePluginOverride struct {
	Enabled *bool          `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Config  map[string]any `yaml:"config,omitempty" json:"config,omitempty"`
}

// ClusterConfig defines cluster status check settings.
type ClusterConfig struct {
	Enabled          bool   `yaml:"enabled" json:"enabled"`
	DefaultNamespace string `yaml:"default_namespace,omitempty" json:"default_namespace,omitempty"`
	KubeAPIServer    string `yaml:"kube_api_server,omitempty" json:"kube_api_server,omitempty"`
	Token            string `yaml:"token,omitempty" json:"token,omitempty"`
	CAFile           string `yaml:"ca_file,omitempty" json:"ca_file,omitempty"`
}

// StatusCheckConfig specifies cluster status lookup rules for a service or environment.
type StatusCheckConfig struct {
	Enabled    *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Namespace  string `yaml:"namespace,omitempty" json:"namespace,omitempty"`
	Deployment string `yaml:"deployment,omitempty" json:"deployment,omitempty"`
}

// WebhookConfig defines an outgoing webhook subscription with target endpoint and payload template.
type WebhookConfig struct {
	Event    string            `yaml:"event" json:"event"`                           // e.g. "deployment_requested", "deployment_completed", "new_version_available", "pr_merged", "*"
	Endpoint string            `yaml:"endpoint,omitempty" json:"endpoint,omitempty"` // Target URL
	URL      string            `yaml:"url,omitempty" json:"url,omitempty"`           // Alias for endpoint
	Method   string            `yaml:"method,omitempty" json:"method,omitempty"`     // Default "POST"
	Headers  map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`   // Custom headers
	Payload  string            `yaml:"payload,omitempty" json:"payload,omitempty"`   // Custom body template (Go template syntax)
}

// AuthConfig defines OAuth2 credentials and dev mode toggles.
type AuthConfig struct {
	Provider string               `yaml:"provider,omitempty" json:"provider,omitempty"` // "github", "google", or "dev"
	DevMode  bool                 `yaml:"dev_mode,omitempty" json:"dev_mode,omitempty"`
	MCPOAuth *bool                `yaml:"mcp_oauth,omitempty" json:"mcp_oauth,omitempty"`
	GitHub   *OAuthProviderConfig `yaml:"github,omitempty" json:"github,omitempty"`
	Google   *OAuthProviderConfig `yaml:"google,omitempty" json:"google,omitempty"`
}

// OAuthProviderConfig holds client ID and secret for an OAuth provider.
type OAuthProviderConfig struct {
	ClientID     string `yaml:"client_id" json:"client_id"`
	ClientSecret string `yaml:"client_secret" json:"client_secret"`
}

// ServicePermissions defines role-based and group-based access control rules.
type ServicePermissions struct {
	GitHubTeams       []string `yaml:"github_teams,omitempty" json:"github_teams,omitempty"`
	GoogleGroups      []string `yaml:"google_groups,omitempty" json:"google_groups,omitempty"`
	RequireRepoAccess string   `yaml:"require_repo_access,omitempty" json:"require_repo_access,omitempty"` // "read", "write", "admin"
}

// GitOpsConfig defines the default GitOps repository settings.
type GitOpsConfig struct {
	Repo       string `yaml:"repo" json:"repo"`
	Branch     string `yaml:"branch" json:"branch"`
	ConfigFile string `yaml:"config_file,omitempty" json:"config_file,omitempty"` // In-repo config filename, defaults to .deploystackr.yaml
}

// ServiceConfig defines upstream artifacts, context, and environment targets for a service.
type ServiceConfig struct {
	DisplayName         string                            `yaml:"display_name,omitempty" json:"display_name,omitempty"`
	Icon                string                            `yaml:"icon,omitempty" json:"icon,omitempty"`
	Source              SourceConfig                      `yaml:"source" json:"source"`
	Context             ContextConfig                     `yaml:"context" json:"context"`
	Permissions         *ServicePermissions               `yaml:"permissions,omitempty" json:"permissions,omitempty"`
	EnvironmentPriority []string                          `yaml:"environment_priority,omitempty" json:"environment_priority,omitempty"`
	Webhooks            []WebhookConfig                   `yaml:"webhooks,omitempty" json:"webhooks,omitempty"`
	StatusCheck         *StatusCheckConfig                `yaml:"status_check,omitempty" json:"status_check,omitempty"`
	Plugins             map[string]*ServicePluginOverride `yaml:"plugins,omitempty" json:"plugins,omitempty"`
	Environments        map[string]*EnvironmentConfig     `yaml:"environments" json:"environments"`
}

// SourceConfig configures discovery of upstream deployable artifacts.
type SourceConfig struct {
	Type       string `yaml:"type" json:"type"`                                   // "oci", "github_releases", "git_tags"
	Repository string `yaml:"repository" json:"repository"`                       // e.g. "ghcr.io/org/billing-service"
	Filter     string `yaml:"filter" json:"filter"`                               // SemVer regex filter
	TrimPrefix string `yaml:"trim_prefix,omitempty" json:"trim_prefix,omitempty"` // Optional prefix to trim from discovered versions (e.g. "v")
}

// ContextConfig configures source code context for diffing and release notes.
type ContextConfig struct {
	Repo              string `yaml:"repo" json:"repo"`
	ChangelogStrategy string `yaml:"changelog_strategy" json:"changelog_strategy"`
	TagPrefix         string `yaml:"tag_prefix,omitempty" json:"tag_prefix,omitempty"`
	Prefix            string `yaml:"prefix,omitempty" json:"prefix,omitempty"`
}

func (c ContextConfig) GetTagPrefix() string {
	if c.TagPrefix != "" {
		return c.TagPrefix
	}
	return c.Prefix
}

// EnvironmentConfig defines how an environment is targeted and mutated.
type EnvironmentConfig struct {
	Repo          string              `yaml:"repo,omitempty" json:"repo,omitempty"` // Multi-repo override
	Branch        string              `yaml:"branch" json:"branch"`
	Target        TargetConfig        `yaml:"target" json:"target"`
	WriteStrategy WriteStrategy       `yaml:"write_strategy" json:"write_strategy"`
	Permissions   *ServicePermissions `yaml:"permissions,omitempty" json:"permissions,omitempty"`
	StatusCheck   *StatusCheckConfig  `yaml:"status_check,omitempty" json:"status_check,omitempty"`
}

// TargetConfig specifies the file and path selector(s) to mutate.
type TargetConfig struct {
	File  string   `yaml:"file" json:"file"`
	Path  string   `yaml:"path,omitempty" json:"path,omitempty"`   // e.g. "$.image.tag" or "$.spec.template.spec.containers[0].image"
	Paths []string `yaml:"paths,omitempty" json:"paths,omitempty"` // optional multiple path selectors within the same file
}

// GetPaths returns unique trimmed non-empty target paths, keeping Path first when set.
func (t TargetConfig) GetPaths() []string {
	var out []string
	seen := make(map[string]bool)
	add := func(raw string) {
		p := strings.TrimSpace(raw)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	add(t.Path)
	for _, p := range t.Paths {
		add(p)
	}
	return out
}

// PrimaryPath returns the first configured target path, or empty string if none.
func (t TargetConfig) PrimaryPath() string {
	paths := t.GetPaths()
	if len(paths) < 1 {
		return ""
	}
	return paths[0]
}

// WriteStrategy specifies whether promotions are direct commits or Pull Requests.
type WriteStrategy struct {
	Mode          string `yaml:"mode" json:"mode"` // "direct" | "pull_request"
	CommitMessage string `yaml:"commit_message,omitempty" json:"commit_message,omitempty"`
	Title         string `yaml:"title,omitempty" json:"title,omitempty"`
	Body          string `yaml:"body,omitempty" json:"body,omitempty"`
}

// Load loads and parses the configuration file from a local path or HTTP(S) URL.
func Load(pathOrURL string) (*Config, error) {
	if strings.HasPrefix(pathOrURL, "http://") || strings.HasPrefix(pathOrURL, "https://") {
		return LoadRemote(pathOrURL)
	}

	data, err := os.ReadFile(pathOrURL)
	if err != nil {
		return nil, fmt.Errorf("read config file: %w", err)
	}
	return Parse(data)
}

// HTTPClient is the client used by LoadRemote (can be mocked in tests).
var HTTPClient = &http.Client{Timeout: 15 * time.Second}

// LoadRemote fetches and parses configuration from an HTTP(S) URL (e.g. GitHub raw URL).
func LoadRemote(url string) (*Config, error) {
	client := HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("create http request for config: %w", err)
	}

	// Support GITHUB_TOKEN (or mounted token files) or GIT_TOKEN for private repos
	if token := GetGitHubToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	} else if token := os.Getenv("GIT_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch remote config from %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch remote config failed with status: %d %s", resp.StatusCode, resp.Status)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read remote config body: %w", err)
	}

	return Parse(data)
}

// extractServiceOrder inspects the raw YAML mapping to retain original service declaration order.
func extractServiceOrder(data []byte) []string {
	var node yaml.Node
	if err := yaml.Unmarshal(data, &node); err != nil {
		return nil
	}
	root := &node
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		root = root.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(root.Content)-1; i += 2 {
		if root.Content[i].Value == "services" {
			svcMap := root.Content[i+1]
			if svcMap.Kind == yaml.MappingNode {
				order := make([]string, 0, len(svcMap.Content)/2)
				for j := 0; j < len(svcMap.Content)-1; j += 2 {
					order = append(order, svcMap.Content[j].Value)
				}
				return order
			}
		}
	}
	return nil
}

// Parse decodes raw YAML bytes and applies environment overrides and defaults.
func Parse(data []byte) (*Config, error) {
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config yaml: %w", err)
	}

	if cfg.Services == nil {
		cfg.Services = make(map[string]*ServiceConfig)
	}

	cfg.ServiceOrder = extractServiceOrder(data)
	seen := make(map[string]bool)
	for _, name := range cfg.ServiceOrder {
		seen[name] = true
	}
	var extra []string
	for name := range cfg.Services {
		if !seen[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	cfg.ServiceOrder = append(cfg.ServiceOrder, extra...)

	cfg.ApplyEnvOverrides()

	normalizeWebhook := func(w *WebhookConfig) {
		if w.Endpoint == "" && w.URL != "" {
			w.Endpoint = w.URL
		}
		if w.Method == "" {
			w.Method = "POST"
		}
	}
	for i := range cfg.Webhooks {
		normalizeWebhook(&cfg.Webhooks[i])
	}

	// Apply default GitOps repo/branch to environments if not specified
	for _, svc := range cfg.Services {
		for i := range svc.Webhooks {
			normalizeWebhook(&svc.Webhooks[i])
		}
		for _, env := range svc.Environments {
			if env.Repo == "" {
				env.Repo = cfg.GitOps.Repo
			}
			if env.Branch == "" {
				env.Branch = cfg.GitOps.Branch
			}
			if env.Branch == "" {
				env.Branch = "main"
			}
			if env.WriteStrategy.Mode == "" {
				env.WriteStrategy.Mode = "direct"
			}
		}
	}

	return &cfg, nil
}

// MergeServices overlays newly discovered services into the active config while preserving ordering.
func (c *Config) MergeServices(newServices map[string]*ServiceConfig, order ...string) {
	if c.Services == nil {
		c.Services = make(map[string]*ServiceConfig)
	}

	normalizeEnv := func(svc *ServiceConfig) {
		for _, env := range svc.Environments {
			if env.Repo == "" {
				env.Repo = c.GitOps.Repo
			}
			if env.Branch == "" {
				env.Branch = c.GitOps.Branch
			}
			if env.Branch == "" {
				env.Branch = "main"
			}
			if env.WriteStrategy.Mode == "" {
				env.WriteStrategy.Mode = "direct"
			}
		}
	}

	for _, name := range order {
		if svc, ok := newServices[name]; ok {
			normalizeEnv(svc)
			c.Services[name] = svc
			c.appendServiceOrder(name)
		}
	}

	var remaining []string
	for name := range newServices {
		found := false
		for _, ord := range order {
			if ord == name {
				found = true
				break
			}
		}
		if !found {
			remaining = append(remaining, name)
		}
	}
	sort.Strings(remaining)
	for _, name := range remaining {
		svc := newServices[name]
		normalizeEnv(svc)
		c.Services[name] = svc
		c.appendServiceOrder(name)
	}
}

// SyncInRepoServices updates services discovered from an in-repo config, overlaying new/updated
// definitions and returning the names of any previously discovered in-repo services that were removed.
func (c *Config) SyncInRepoServices(newServices map[string]*ServiceConfig, order ...string) []string {
	if c.Services == nil {
		c.Services = make(map[string]*ServiceConfig)
	}
	if c.inRepoServices == nil {
		c.inRepoServices = make(map[string]bool)
	}

	var removed []string
	for prev := range c.inRepoServices {
		if _, exists := newServices[prev]; !exists {
			delete(c.Services, prev)
			c.removeServiceOrder(prev)
			removed = append(removed, prev)
		}
	}

	c.inRepoServices = make(map[string]bool, len(newServices))
	for name := range newServices {
		c.inRepoServices[name] = true
	}

	c.MergeServices(newServices, order...)
	return removed
}

func (c *Config) removeServiceOrder(name string) {
	newOrder := make([]string, 0, len(c.ServiceOrder))
	for _, existing := range c.ServiceOrder {
		if existing != name {
			newOrder = append(newOrder, existing)
		}
	}
	c.ServiceOrder = newOrder
}

func (c *Config) appendServiceOrder(name string) {
	for _, existing := range c.ServiceOrder {
		if existing == name {
			return
		}
	}
	c.ServiceOrder = append(c.ServiceOrder, name)
}

// OrderedServiceNames returns configured service keys in YAML declaration order followed by remaining sorted names.
func (c *Config) OrderedServiceNames() []string {
	if c == nil || len(c.Services) < 1 {
		return nil
	}
	ordered := make([]string, 0, len(c.Services))
	seen := make(map[string]bool, len(c.Services))
	for _, name := range c.ServiceOrder {
		if _, ok := c.Services[name]; ok && !seen[name] {
			ordered = append(ordered, name)
			seen[name] = true
		}
	}
	var remaining []string
	for name := range c.Services {
		if !seen[name] {
			remaining = append(remaining, name)
		}
	}
	sort.Strings(remaining)
	ordered = append(ordered, remaining...)
	return ordered
}

// OrderedEnvironments returns environment names ordered by explicit priority then tier (prod -> preprod -> staging -> dev -> other).
func OrderedEnvironments(svcCfg *ServiceConfig, globalPriority []string) []string {
	if svcCfg == nil || len(svcCfg.Environments) < 1 {
		return nil
	}

	priority := svcCfg.EnvironmentPriority
	if len(priority) < 1 {
		priority = globalPriority
	}

	allKeys := make([]string, 0, len(svcCfg.Environments))
	for name := range svcCfg.Environments {
		allKeys = append(allKeys, name)
	}
	sort.Strings(allKeys)

	ordered := make([]string, 0, len(allKeys))
	seen := make(map[string]bool, len(allKeys))

	for _, p := range priority {
		target := strings.TrimSpace(p)
		for _, name := range allKeys {
			if !seen[name] && strings.EqualFold(strings.TrimSpace(name), target) {
				ordered = append(ordered, name)
				seen[name] = true
				break
			}
		}
	}

	var remaining []string
	for _, name := range allKeys {
		if !seen[name] {
			remaining = append(remaining, name)
		}
	}
	sort.SliceStable(remaining, func(i, j int) bool {
		ri, rj := envTierRank(remaining[i]), envTierRank(remaining[j])
		if ri != rj {
			return ri < rj
		}
		return remaining[i] < remaining[j]
	})

	ordered = append(ordered, remaining...)
	return ordered
}

func envTierRank(name string) int {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.Contains(lower, "preview"):
		return 4
	case strings.Contains(lower, "pre") || strings.Contains(lower, "canary") || strings.Contains(lower, "uat"):
		return 2
	case strings.Contains(lower, "prod") || strings.Contains(lower, "live") || lower == "main" || lower == "release":
		return 1
	case strings.Contains(lower, "stag") || strings.Contains(lower, "qa") || strings.Contains(lower, "test"):
		return 3
	case strings.Contains(lower, "dev") || strings.Contains(lower, "sandbox") || strings.Contains(lower, "local"):
		return 4
	default:
		return 5
	}
}

// ApplyEnvOverrides applies OAuth, auth mode, and cluster status environment overrides.
func (cfg *Config) ApplyEnvOverrides() {
	if cfg.Auth == nil {
		cfg.Auth = &AuthConfig{}
	}

	if ghID := ReadSecretOrEnv("GITHUB_CLIENT_ID", "GITHUB_CLIENT_ID_FILE"); ghID != "" {
		if cfg.Auth.GitHub == nil {
			cfg.Auth.GitHub = &OAuthProviderConfig{}
		}
		cfg.Auth.GitHub.ClientID = ghID
	}
	if ghSecret := ReadSecretOrEnv("GITHUB_CLIENT_SECRET", "GITHUB_CLIENT_SECRET_FILE"); ghSecret != "" {
		if cfg.Auth.GitHub == nil {
			cfg.Auth.GitHub = &OAuthProviderConfig{}
		}
		cfg.Auth.GitHub.ClientSecret = ghSecret
	}

	if gID := ReadSecretOrEnv("GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_ID_FILE"); gID != "" {
		if cfg.Auth.Google == nil {
			cfg.Auth.Google = &OAuthProviderConfig{}
		}
		cfg.Auth.Google.ClientID = gID
	}
	if gSecret := ReadSecretOrEnv("GOOGLE_CLIENT_SECRET", "GOOGLE_CLIENT_SECRET_FILE"); gSecret != "" {
		if cfg.Auth.Google == nil {
			cfg.Auth.Google = &OAuthProviderConfig{}
		}
		cfg.Auth.Google.ClientSecret = gSecret
	}

	if prov := os.Getenv("AUTH_PROVIDER"); prov != "" {
		cfg.Auth.Provider = prov
	}

	if os.Getenv("AUTH_DEV_MODE") == "true" || os.Getenv("DEV_MODE") == "true" {
		cfg.Auth.DevMode = true
	}

	if v := strings.ToLower(strings.TrimSpace(os.Getenv("MCP_OAUTH_ENABLED"))); v == "true" {
		enabled := true
		cfg.Auth.MCPOAuth = &enabled
	} else if v == "false" {
		disabled := false
		cfg.Auth.MCPOAuth = &disabled
	}

	if cfg.Cluster != nil {
		if os.Getenv("CLUSTER_STATUS_ENABLED") == "true" {
			cfg.Cluster.Enabled = true
		} else if os.Getenv("CLUSTER_STATUS_ENABLED") == "false" {
			cfg.Cluster.Enabled = false
		}
		if cfg.Cluster.DefaultNamespace == "" {
			cfg.Cluster.DefaultNamespace = "default"
		}
		if cfg.Cluster.KubeAPIServer == "" {
			if apiServer := os.Getenv("KUBERNETES_API_SERVER"); apiServer != "" {
				cfg.Cluster.KubeAPIServer = apiServer
			}
		}
	} else if os.Getenv("CLUSTER_STATUS_ENABLED") == "true" {
		cfg.Cluster = &ClusterConfig{
			Enabled:          true,
			DefaultNamespace: "default",
			KubeAPIServer:    os.Getenv("KUBERNETES_API_SERVER"),
		}
	}

	if rawPlugins := strings.TrimSpace(ReadSecretOrEnv("PLUGINS_CONFIG", "PLUGINS_CONFIG_FILE")); rawPlugins != "" {
		var envPlugins PluginsConfig
		if err := yaml.Unmarshal([]byte(rawPlugins), &envPlugins); err != nil {
			log.Printf("[config] Warning: failed to parse PLUGINS_CONFIG: %v", err)
		} else {
			if cfg.Plugins == nil {
				cfg.Plugins = &PluginsConfig{}
			}
			mergePluginsConfig(cfg.Plugins, &envPlugins)
		}
	}

	if pluginsDir := strings.TrimSpace(os.Getenv("PLUGINS_DIR")); pluginsDir != "" {
		if cfg.Plugins == nil {
			cfg.Plugins = &PluginsConfig{}
		}
		cfg.Plugins.Dir = pluginsDir
	}
}

func mergePluginsConfig(dst, src *PluginsConfig) {
	if dst == nil || src == nil {
		return
	}
	if dir := strings.TrimSpace(src.Dir); dir != "" {
		dst.Dir = dir
	}
	if src.Defaults != nil {
		if dst.Defaults == nil {
			dst.Defaults = &PluginDefaults{}
		}
		if src.Defaults.MaxMemoryMB > 0 {
			dst.Defaults.MaxMemoryMB = src.Defaults.MaxMemoryMB
		}
		if src.Defaults.TimeoutSeconds > 0 {
			dst.Defaults.TimeoutSeconds = src.Defaults.TimeoutSeconds
		}
		if src.Defaults.MaxConcurrency > 0 {
			dst.Defaults.MaxConcurrency = src.Defaults.MaxConcurrency
		}
	}
	if len(src.Installed) > 0 {
		if dst.Installed == nil {
			dst.Installed = make(map[string]*PluginEntryConfig, len(src.Installed))
		}
		for id, srcEntry := range src.Installed {
			if srcEntry == nil {
				continue
			}
			dstEntry := dst.Installed[id]
			if dstEntry == nil {
				dstEntry = &PluginEntryConfig{}
				dst.Installed[id] = dstEntry
			}
			if srcEntry.Enabled != nil {
				v := *srcEntry.Enabled
				dstEntry.Enabled = &v
			}
			if srcEntry.Capabilities != nil {
				if dstEntry.Capabilities == nil {
					dstEntry.Capabilities = &PluginCapabilityGrants{}
				}
				mergeCapabilityGrants(dstEntry.Capabilities, srcEntry.Capabilities)
			}
			if len(srcEntry.Config) > 0 {
				if dstEntry.Config == nil {
					dstEntry.Config = make(map[string]any, len(srcEntry.Config))
				}
				for k, v := range srcEntry.Config {
					dstEntry.Config[k] = v
				}
			}
		}
	}
}

func mergeCapabilityGrants(dst, src *PluginCapabilityGrants) {
	if src.GitRead != nil {
		if dst.GitRead == nil {
			dst.GitRead = &PluginGitReadGrant{}
		}
		if src.GitRead.Repos != nil {
			repos := make([]string, len(src.GitRead.Repos))
			copy(repos, src.GitRead.Repos)
			dst.GitRead.Repos = repos
		}
		if src.GitRead.MaxFileBytes > 0 {
			dst.GitRead.MaxFileBytes = src.GitRead.MaxFileBytes
		}
	}
	if src.UpstreamRead != nil {
		if dst.UpstreamRead == nil {
			dst.UpstreamRead = &PluginUpstreamReadGrant{}
		}
		if src.UpstreamRead.OCIMetadata != nil {
			v := *src.UpstreamRead.OCIMetadata
			dst.UpstreamRead.OCIMetadata = &v
		}
		if src.UpstreamRead.Releases != nil {
			v := *src.UpstreamRead.Releases
			dst.UpstreamRead.Releases = &v
		}
	}
	if src.HTTPEgress != nil {
		if dst.HTTPEgress == nil {
			dst.HTTPEgress = &PluginHTTPEgressGrant{}
		}
		if src.HTTPEgress.AllowedHosts != nil {
			hosts := make([]string, len(src.HTTPEgress.AllowedHosts))
			copy(hosts, src.HTTPEgress.AllowedHosts)
			dst.HTTPEgress.AllowedHosts = hosts
		}
		if src.HTTPEgress.MaxRequestsPerRun > 0 {
			dst.HTTPEgress.MaxRequestsPerRun = src.HTTPEgress.MaxRequestsPerRun
		}
	}
	if src.MCPTools != nil {
		v := *src.MCPTools
		dst.MCPTools = &v
	}
}
