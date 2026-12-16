package provider

import (
	"context"
	"strings"
	"sync"
	"time"

	"deploystackr/pkg/config"
)

const contextCacheTTL = 5 * time.Minute

type contextCacheEntry struct {
	versions  []VersionInfo
	expiresAt time.Time
}

// ContextEnricher fetches and caches GitHub release notes/timestamps to enrich OCI or Git tag candidates.
type ContextEnricher struct {
	mu    sync.Mutex
	cache map[string]contextCacheEntry
}

// NewContextEnricher initializes a context metadata enricher with a bounded TTL cache.
func NewContextEnricher() *ContextEnricher {
	return &ContextEnricher{
		cache: make(map[string]contextCacheEntry),
	}
}

// Enrich overlays missing descriptions, changelogs, release timestamps, and prerelease flags from context releases.
func (ce *ContextEnricher) Enrich(ctx context.Context, versions []VersionInfo, svcCfg *config.ServiceConfig, forceRefresh ...bool) {
	if ce == nil || svcCfg == nil || len(versions) < 1 {
		return
	}
	contextRepo := strings.TrimSpace(svcCfg.Context.Repo)
	if !isGitHubContextRepo(contextRepo) {
		return
	}
	tagPrefix := svcCfg.Context.GetTagPrefix()
	force := len(forceRefresh) > 0 && forceRefresh[0]

	ce.mu.Lock()
	entry, found := ce.cache[contextRepo]
	ce.mu.Unlock()

	var ctxVersions []VersionInfo
	if found && !force && time.Now().Before(entry.expiresAt) {
		ctxVersions = entry.versions
	} else {
		enrichCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		ctxProv := NewProvider(config.SourceConfig{
			Type:       "github_releases",
			Repository: contextRepo,
			TrimPrefix: tagPrefix,
		})
		fetched, err := ctxProv.GetVersions(enrichCtx)
		cancel()
		if err == nil && len(fetched) > 0 {
			ctxVersions = fetched
			ce.mu.Lock()
			ce.cache[contextRepo] = contextCacheEntry{
				versions:  ctxVersions,
				expiresAt: time.Now().Add(contextCacheTTL),
			}
			ce.mu.Unlock()
		} else if found {
			//fall back to stale cache if upstream fails
			ctxVersions = entry.versions
		}
	}

	if len(ctxVersions) < 1 {
		return
	}

	relMap := make(map[string]VersionInfo, len(ctxVersions)*2)
	for _, cv := range ctxVersions {
		relMap[cv.Version] = cv
		relMap[strings.TrimPrefix(cv.Version, "v")] = cv
		if tagPrefix != "" {
			relMap[strings.TrimPrefix(cv.Version, tagPrefix)] = cv
		}
	}

	for i := range versions {
		v := &versions[i]
		cleanV := strings.TrimPrefix(v.Version, "v")
		match, ok := relMap[v.Version]
		if !ok {
			match, ok = relMap[cleanV]
		}
		if !ok && tagPrefix != "" {
			match, ok = relMap[tagPrefix+v.Version]
		}
		if !ok {
			continue
		}
		if v.Description == "" {
			v.Description = match.Description
		}
		if v.Changelog == "" {
			v.Changelog = match.Changelog
		}
		if v.ReleasedAt == nil {
			v.ReleasedAt = match.ReleasedAt
		}
		v.Prerelease = v.Prerelease || match.Prerelease
	}
}

func isGitHubContextRepo(repo string) bool {
	if repo == "" {
		return false
	}
	if strings.Contains(repo, "github.com") {
		return true
	}
	if strings.HasPrefix(repo, "/") || strings.HasPrefix(repo, "./") || strings.HasPrefix(repo, "../") {
		return false
	}
	if strings.Contains(repo, "://") || strings.Contains(repo, ":") || strings.Contains(repo, "gitlab") {
		return false
	}
	return strings.Count(repo, "/") == 1
}

// ExtractVersionTag strips image registry/repository prefixes, digest suffixes, and leading "v".
func ExtractVersionTag(v string) string {
	v = strings.TrimSpace(v)
	if idx := strings.LastIndex(v, ":"); idx != -1 {
		v = v[idx+1:]
	}
	if idx := strings.Index(v, "@"); idx != -1 {
		v = v[:idx]
	}
	return strings.TrimPrefix(v, "v")
}

// AreVersionsEqual compares two version or image-tag strings across formats.
func AreVersionsEqual(v1, v2 string) bool {
	if v1 == v2 {
		return true
	}
	t1 := ExtractVersionTag(v1)
	t2 := ExtractVersionTag(v2)
	if t1 != "" && t1 == t2 {
		return true
	}
	if (v1 != "" && strings.HasSuffix(v1, ":"+v2)) || (v2 != "" && strings.HasSuffix(v2, ":"+v1)) {
		return true
	}
	return false
}
