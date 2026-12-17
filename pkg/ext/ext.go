package ext

import (
	"encoding/json"
	"time"
)

// PluginData stores a single plugin's additive, read-only enrichment for an entity.
type PluginData struct {
	PluginID      string          `json:"plugin_id"`
	PluginName    string          `json:"plugin_name,omitempty"`
	PluginVersion string          `json:"plugin_version,omitempty"`
	Status        string          `json:"status"` // "ok" | "running" | "stale" | "error"
	UpdatedAt     time.Time       `json:"updated_at"`
	Error         string          `json:"error,omitempty"`
	Data          json.RawMessage `json:"data,omitempty"`
}

// PluginMap maps plugin IDs to their attributed enrichment data.
type PluginMap map[string]PluginData

// Clone returns a deep copy of the PluginMap including each entry's Data bytes.
func (m PluginMap) Clone() PluginMap {
	if len(m) < 1 {
		return nil
	}
	out := make(PluginMap, len(m))
	for k, v := range m {
		if len(v.Data) > 0 {
			cp := make([]byte, len(v.Data))
			copy(cp, v.Data)
			v.Data = cp
		}
		out[k] = v
	}
	return out
}
