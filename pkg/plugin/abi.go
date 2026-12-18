package plugin

import (
	"encoding/json"

	"deploystackr/pkg/ext"
)

const (
	HostModuleName = "deploystackr_v1"
	ABIVersionV1   = "v1"
)

// Guest op names sent via ds_call.
const (
	GuestOpHandshake      = "handshake"
	GuestOpManifest       = "manifest"
	GuestOpInit           = "init"
	GuestOpEnrichService  = "enrich.service"
	GuestOpEnrichVersions = "enrich.versions"
	GuestOpEnrichDiff     = "enrich.diff"
	GuestOpAction         = "action"
	GuestOpTeardown       = "teardown"
)

// Host op names sent via host_call.
const (
	HostOpLog          = "log"
	HostOpEventEmit    = "event.emit"
	HostOpGitReadFile  = "git.read_file"
	HostOpGitListTree  = "git.list_tree"
	HostOpUpstreamMeta = "upstream.meta"
	HostOpHTTPRequest  = "http.request"
	HostOpGetData      = "plugin.get_data"
	HostOpCacheGet     = "cache.get"
	HostOpCacheSet     = "cache.set"
	HostOpCacheDelete  = "cache.delete"
	HostOpIsCancelled  = "is_cancelled"
)

type ABIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type GuestRequest struct {
	Op     string          `json:"op"`
	Params json.RawMessage `json:"params,omitempty"`
}

type GuestResponse struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *ABIError       `json:"error,omitempty"`
}

type HostRequest struct {
	Op     string          `json:"op"`
	Params json.RawMessage `json:"params,omitempty"`
}

type HostResponse struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *ABIError       `json:"error,omitempty"`
}

type HandshakeParams struct {
	HostVersion  string   `json:"host_version"`
	SupportedABI []string `json:"supported_abi"`
	SupportedOps []string `json:"supported_ops"`
}

type HandshakeResult struct {
	ABIVersion string `json:"abi_version"`
}

type InitParams struct {
	PluginID            string         `json:"plugin_id"`
	Config              map[string]any `json:"config,omitempty"`
	GrantedCapabilities CapabilitySpec `json:"granted_capabilities"`
	SupportedOps        []string       `json:"supported_ops"`
}

type EnrichServiceParams struct {
	RunID   string          `json:"run_id"`
	Service json.RawMessage `json:"service"`
	Config  map[string]any  `json:"config,omitempty"`
}

type EnrichServiceResult struct {
	Service      json.RawMessage            `json:"service,omitempty"`
	Environments map[string]json.RawMessage `json:"environments,omitempty"`
}

type EnrichVersionsParams struct {
	RunID    string          `json:"run_id"`
	Service  json.RawMessage `json:"service"`
	Versions json.RawMessage `json:"versions"`
	Config   map[string]any  `json:"config,omitempty"`
}

type EnrichVersionsResult struct {
	Versions map[string]json.RawMessage `json:"versions,omitempty"`
}

type EnrichDiffParams struct {
	RunID   string          `json:"run_id"`
	Service string          `json:"service"`
	Diff    json.RawMessage `json:"diff"`
	Config  map[string]any  `json:"config,omitempty"`
}

type EnrichDiffResult struct {
	Data json.RawMessage `json:"data,omitempty"`
}

type ActionParams struct {
	RunID       string          `json:"run_id"`
	Action      string          `json:"action"`
	Service     string          `json:"service,omitempty"`
	Environment string          `json:"environment,omitempty"`
	Version     string          `json:"version,omitempty"`
	Input       json.RawMessage `json:"input,omitempty"`
	Config      map[string]any  `json:"config,omitempty"`
	User        *ActionUserInfo `json:"user,omitempty"`
}

type ActionUserInfo struct {
	Username string `json:"username"`
	Name     string `json:"name,omitempty"`
	Email    string `json:"email,omitempty"`
}

type ActionResult struct {
	Result     json.RawMessage            `json:"result,omitempty"`
	Enrichment *ActionEnrichmentTarget    `json:"enrichment,omitempty"`
	Extras     map[string]json.RawMessage `json:"extras,omitempty"`
}

type ActionEnrichmentTarget struct {
	EntityKind string          `json:"entity_kind"` // "service" | "environment" | "version" | "deployment" | "diff"
	EntityKey  string          `json:"entity_key"`
	Data       json.RawMessage `json:"data"`
}

// GetDataParams requests read-only data owned by another plugin.
type GetDataParams struct {
	EntityKind string `json:"entity_kind"`
	EntityKey  string `json:"entity_key"`
	PluginID   string `json:"plugin_id"`
}

type GetDataResult struct {
	Found bool            `json:"found"`
	Entry *ext.PluginData `json:"entry,omitempty"`
}

type CacheGetParams struct {
	Key string `json:"key"`
}

type CacheGetResult struct {
	Hit   bool            `json:"hit"`
	Value json.RawMessage `json:"value,omitempty"`
}

type CacheSetParams struct {
	Key        string          `json:"key"`
	Value      json.RawMessage `json:"value"`
	TTLSeconds int             `json:"ttl_seconds,omitempty"`
}

type CacheSetResult struct {
	Stored     bool `json:"stored"`
	TTLSeconds int  `json:"ttl_seconds"`
}

type CacheDeleteParams struct {
	Key string `json:"key"`
}

type CacheDeleteResult struct {
	Deleted bool `json:"deleted"`
}

type HTTPRequestParams struct {
	Method          string            `json:"method,omitempty"`
	URL             string            `json:"url"`
	Headers         map[string]string `json:"headers,omitempty"`
	Body            string            `json:"body,omitempty"`
	Cacheable       bool              `json:"cacheable,omitempty"`
	CacheTTLSeconds int               `json:"cache_ttl_seconds,omitempty"`
}

type HTTPRequestResult struct {
	Status   int               `json:"status"`
	Headers  map[string]string `json:"headers,omitempty"`
	Encoding string            `json:"encoding"`
	Body     string            `json:"body"`
	Cached   bool              `json:"cached,omitempty"`
}

func unpackPtrLen(v uint64) (uint32, uint32) {
	return uint32(v >> 32), uint32(v & 0xffffffff)
}
