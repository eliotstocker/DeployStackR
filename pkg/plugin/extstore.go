package plugin

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"deploystackr/pkg/ext"
)

const (
	EntityService     = "service"
	EntityEnvironment = "environment"
	EntityVersion     = "version"
	EntityDeployment  = "deployment"
	EntityDiff        = "diff"

	DefaultMaxEntryBytes = 256 * 1024
	DefaultEntryTTL      = time.Hour
	DefaultMaxEntries    = 5000
)

type extStoreKey struct {
	kind     string
	key      string
	pluginID string
}

type extStoreEntry struct {
	data       ext.PluginData
	insertedAt time.Time
	seq        uint64
}

// ExtensionStore holds bounded, TTL-scoped, per-plugin enrichment data in memory.
type ExtensionStore struct {
	mu            sync.RWMutex
	entries       map[extStoreKey]extStoreEntry
	byEntity      map[string]map[string]map[string]struct{} // kind -> key -> set of pluginIDs
	maxEntryBytes int
	ttl           time.Duration
	maxEntries    int
	seqCounter    uint64
}

func NewExtensionStore(maxEntryBytes int, ttl time.Duration, maxEntries int) *ExtensionStore {
	if maxEntryBytes <= 0 {
		maxEntryBytes = DefaultMaxEntryBytes
	}
	if ttl <= 0 {
		ttl = DefaultEntryTTL
	}
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	}
	return &ExtensionStore{
		entries:       make(map[extStoreKey]extStoreEntry),
		byEntity:      make(map[string]map[string]map[string]struct{}),
		maxEntryBytes: maxEntryBytes,
		ttl:           ttl,
		maxEntries:    maxEntries,
	}
}

func ServiceEntityKey(service string) string {
	return service
}

func EnvEntityKey(service, env string) string {
	return service + "/" + env
}

func VersionEntityKey(service, version string) string {
	return service + "@" + version
}

func DeploymentEntityKey(service, env, commitSHA string) string {
	return service + "/" + env + "@" + commitSHA
}

func DiffEntityKey(service, fromVer, toVer string) string {
	return service + ":" + fromVer + ".." + toVer
}

// Set stores a plugin enrichment payload strictly under pluginID.
func (s *ExtensionStore) Set(kind, key, pluginID, pluginName, pluginVersion string, data json.RawMessage) bool {
	if s == nil || kind == "" || key == "" || pluginID == "" {
		return false
	}
	if len(data) > s.maxEntryBytes {
		return false
	}
	copied := make([]byte, len(data))
	copy(copied, data)

	s.put(kind, key, ext.PluginData{
		PluginID:      pluginID,
		PluginName:    pluginName,
		PluginVersion: pluginVersion,
		Status:        "ok",
		UpdatedAt:     time.Now().UTC(),
		Data:          copied,
	})
	return true
}

// SetStatus records a non-data status ("running", "error", "stale") under pluginID, preserving prior Data if available.
func (s *ExtensionStore) SetStatus(kind, key, pluginID, pluginName, pluginVersion, status, errMsg string) {
	if s == nil || kind == "" || key == "" || pluginID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	k := extStoreKey{kind: kind, key: key, pluginID: pluginID}
	var prevData json.RawMessage
	if existing, ok := s.entries[k]; ok && len(existing.data.Data) > 0 {
		prevData = existing.data.Data
	}
	s.putLocked(kind, key, ext.PluginData{
		PluginID:      pluginID,
		PluginName:    pluginName,
		PluginVersion: pluginVersion,
		Status:        status,
		UpdatedAt:     time.Now().UTC(),
		Error:         errMsg,
		Data:          prevData,
	})
}

func (s *ExtensionStore) put(kind, key string, entry ext.PluginData) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putLocked(kind, key, entry)
}

func (s *ExtensionStore) putLocked(kind, key string, entry ext.PluginData) {
	now := time.Now()
	s.pruneExpiredLocked(now)

	k := extStoreKey{kind: kind, key: key, pluginID: entry.PluginID}
	if _, exists := s.entries[k]; !exists && len(s.entries) >= s.maxEntries {
		s.evictOldestLocked()
	}

	s.seqCounter++
	s.entries[k] = extStoreEntry{
		data:       entry,
		insertedAt: now,
		seq:        s.seqCounter,
	}

	if s.byEntity[kind] == nil {
		s.byEntity[kind] = make(map[string]map[string]struct{})
	}
	if s.byEntity[kind][key] == nil {
		s.byEntity[kind][key] = make(map[string]struct{})
	}
	s.byEntity[kind][key][entry.PluginID] = struct{}{}
}

// Get retrieves a single plugin's enrichment for an entity.
func (s *ExtensionStore) Get(kind, key, pluginID string) (*ext.PluginData, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	k := extStoreKey{kind: kind, key: key, pluginID: pluginID}
	ent, ok := s.entries[k]
	if !ok || time.Since(ent.insertedAt) > s.ttl {
		return nil, false
	}
	cp := ent.data
	if len(ent.data.Data) > 0 {
		buf := make([]byte, len(ent.data.Data))
		copy(buf, ent.data.Data)
		cp.Data = buf
	}
	return &cp, true
}

// GetAll returns a cloned PluginMap of all non-expired enrichments for an entity.
func (s *ExtensionStore) GetAll(kind, key string) ext.PluginMap {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	plugins := s.byEntity[kind][key]
	if len(plugins) < 1 {
		return nil
	}
	now := time.Now()
	var out ext.PluginMap
	for pid := range plugins {
		ent, ok := s.entries[extStoreKey{kind: kind, key: key, pluginID: pid}]
		if !ok || now.Sub(ent.insertedAt) > s.ttl {
			continue
		}
		if out == nil {
			out = make(ext.PluginMap, len(plugins))
		}
		cp := ent.data
		if len(ent.data.Data) > 0 {
			buf := make([]byte, len(ent.data.Data))
			copy(buf, ent.data.Data)
			cp.Data = buf
		}
		out[pid] = cp
	}
	return out
}

// DeletePlugin purges all cached enrichments belonging to a plugin.
func (s *ExtensionStore) DeletePlugin(pluginID string) {
	if s == nil || pluginID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.entries {
		if k.pluginID == pluginID {
			s.deleteKeyLocked(k)
		}
	}
}

// DeleteService purges all cached enrichments tied to a service name.
func (s *ExtensionStore) DeleteService(serviceName string) {
	if s == nil || serviceName == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.entries {
		if k.key == serviceName ||
			strings.HasPrefix(k.key, serviceName+"/") ||
			strings.HasPrefix(k.key, serviceName+"@") ||
			strings.HasPrefix(k.key, serviceName+":") {
			s.deleteKeyLocked(k)
		}
	}
}

func (s *ExtensionStore) deleteKeyLocked(k extStoreKey) {
	delete(s.entries, k)
	if byKey := s.byEntity[k.kind]; byKey != nil {
		if pids := byKey[k.key]; pids != nil {
			delete(pids, k.pluginID)
			if len(pids) < 1 {
				delete(byKey, k.key)
			}
		}
		if len(byKey) < 1 {
			delete(s.byEntity, k.kind)
		}
	}
}

func (s *ExtensionStore) pruneExpiredLocked(now time.Time) {
	for k, ent := range s.entries {
		if now.Sub(ent.insertedAt) > s.ttl {
			s.deleteKeyLocked(k)
		}
	}
}

func (s *ExtensionStore) evictOldestLocked() {
	var oldestKey extStoreKey
	var oldestSeq uint64
	first := true
	for k, ent := range s.entries {
		if first || ent.seq < oldestSeq {
			oldestKey = k
			oldestSeq = ent.seq
			first = false
		}
	}
	if !first {
		s.deleteKeyLocked(oldestKey)
	}
}
