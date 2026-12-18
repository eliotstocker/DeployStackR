package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"deploystackr/pkg/ast"
	"deploystackr/pkg/config"
	"deploystackr/pkg/git"
	"deploystackr/pkg/provider"
	"deploystackr/pkg/store"
)

// Indexer manages ephemeral clones and ingests Git history into the in-memory store.
type Indexer struct {
	cfg              *config.Config
	store            *store.MemoryStore
	scratchDir       string
	mu               sync.Mutex
	onConfigReload   func(*config.Config)
	onServiceIndexed func(context.Context, string)
}

// SetOnConfigReload registers a hook invoked after in-repo .deploystackr.yaml changes are synced.
func (idx *Indexer) SetOnConfigReload(fn func(*config.Config)) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.onConfigReload = fn
}

// SetOnServiceIndexed registers a hook invoked after a service's environments are indexed.
func (idx *Indexer) SetOnServiceIndexed(fn func(context.Context, string)) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.onServiceIndexed = fn
}

// NewIndexer creates an Indexer instance with a designated scratch directory for bare clones.
func NewIndexer(cfg *config.Config, s *store.MemoryStore, scratchDir string) (*Indexer, error) {
	if scratchDir == "" {
		scratchDir = filepath.Join(os.TempDir(), "deploystackr_clones")
	}
	if err := os.MkdirAll(scratchDir, 0755); err != nil {
		return nil, fmt.Errorf("create scratch directory: %w", err)
	}

	return &Indexer{
		cfg:        cfg,
		store:      s,
		scratchDir: scratchDir,
	}, nil
}

// ReindexAll scans all services and environments defined in config and updates the in-memory store.
func (idx *Indexer) ReindexAll(ctx context.Context) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	// Check if the GitOps repository contains in-repo configuration (.deploystackr.yaml)
	idx.discoverInRepoConfig(ctx)

	for svcName, svcCfg := range idx.cfg.Services {
		for envName, envCfg := range svcCfg.Environments {
			if err := idx.indexEnvironment(ctx, svcName, envName, envCfg); err != nil {
				log.Printf("[indexer] Warning: failed to index %s/%s: %v", svcName, envName, err)
			}
		}
		if idx.onServiceIndexed != nil {
			idx.onServiceIndexed(ctx, svcName)
		}
	}

	// Discover and reconcile open promotion PRs across repos
	idx.discoverOpenPRs(ctx)

	// Refresh upstream candidate versions concurrently so Release Health has latest_version
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for svcName, svcCfg := range idx.cfg.Services {
		if svcCfg == nil || strings.TrimSpace(svcCfg.Source.Repository) == "" {
			continue
		}
		wg.Add(1)
		go func(name string, cfg *config.ServiceConfig) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			idx.refreshServiceVersions(ctx, name, cfg)
		}(svcName, svcCfg)
	}
	wg.Wait()

	return nil
}

// discoverInRepoConfig inspects the root of the GitOps repository for .deploystackr.yaml and overlays services.
func (idx *Indexer) discoverInRepoConfig(ctx context.Context) {
	repoURL := idx.cfg.GitOps.Repo
	if repoURL == "" {
		return
	}
	branch := idx.cfg.GitOps.Branch
	if branch == "" {
		branch = "main"
	}

	repoDir := idx.GetRepoPath(repoURL)
	if err := git.CloneOrFetch(ctx, repoURL, branch, repoDir, true); err != nil {
		log.Printf("[indexer] Warning: failed to fetch GitOps repo for in-repo config discovery: %v", err)
		return
	}

	candidates := []string{
		".deploystackr.yaml",
		".deploystackr.yml",
		"deploystackr.yaml",
		"deploystackr.yml",
	}
	if idx.cfg.GitOps.ConfigFile != "" {
		candidates = append([]string{idx.cfg.GitOps.ConfigFile}, candidates...)
	}

	var configData []byte
	var foundFile string

	// 1. If repoURL is a local directory, try reading directly from working tree
	if fi, err := os.Stat(repoURL); err == nil && fi.IsDir() {
		for _, file := range candidates {
			p := filepath.Join(repoURL, file)
			if data, err := os.ReadFile(p); err == nil {
				configData = data
				foundFile = file
				break
			}
		}
	}

	// 2. If not found locally, query git repository branch
	if configData == nil {
		for _, file := range candidates {
			data, err := git.ShowFileAtCommit(ctx, repoDir, branch, file)
			if err == nil && len(data) > 0 {
				configData = data
				foundFile = file
				break
			}
		}
	}

	if configData == nil {
		return
	}

	inRepoCfg, err := config.Parse(configData)
	if err != nil {
		log.Printf("[indexer] Warning: found in-repo config %s but failed to parse: %v", foundFile, err)
		return
	}

	removed := idx.cfg.SyncInRepoServices(inRepoCfg.Services, inRepoCfg.ServiceOrder...)
	for _, svc := range removed {
		idx.store.DeleteService(svc)
		log.Printf("[indexer] Pruned removed service '%s' from catalog", svc)
	}

	if len(inRepoCfg.Services) > 0 {
		log.Printf("[indexer] Discovered and synced %d service(s) from in-repo GitOps config (%s)", len(inRepoCfg.Services), foundFile)
	}

	if len(inRepoCfg.Webhooks) > 0 {
		idx.cfg.Webhooks = inRepoCfg.Webhooks
	}

	if len(inRepoCfg.EnvironmentPriority) > 0 {
		idx.cfg.EnvironmentPriority = inRepoCfg.EnvironmentPriority
	}

	//apply non-privileged per-plugin config overrides from in-repo config without altering capabilities
	if inRepoCfg.Plugins != nil && len(inRepoCfg.Plugins.Installed) > 0 && idx.cfg.Plugins != nil {
		for pid, inEntry := range inRepoCfg.Plugins.Installed {
			if inEntry == nil {
				continue
			}
			if idx.cfg.Plugins.Installed == nil {
				idx.cfg.Plugins.Installed = make(map[string]*config.PluginEntryConfig)
			}
			existing := idx.cfg.Plugins.Installed[pid]
			if existing == nil {
				existing = &config.PluginEntryConfig{}
				idx.cfg.Plugins.Installed[pid] = existing
			}
			if inEntry.Enabled != nil {
				existing.Enabled = inEntry.Enabled
			}
			if len(inEntry.Config) > 0 {
				if existing.Config == nil {
					existing.Config = make(map[string]any, len(inEntry.Config))
				}
				for k, v := range inEntry.Config {
					existing.Config[k] = v
				}
			}
		}
	}

	if idx.onConfigReload != nil {
		idx.onConfigReload(idx.cfg)
	}
}

// ReindexService re-indexes all environments for a single service.
func (idx *Indexer) ReindexService(ctx context.Context, serviceName string) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	svcCfg, ok := idx.cfg.Services[serviceName]
	if !ok {
		return fmt.Errorf("service not found in config: %s", serviceName)
	}

	for envName, envCfg := range svcCfg.Environments {
		if err := idx.indexEnvironment(ctx, serviceName, envName, envCfg); err != nil {
			log.Printf("[indexer] Warning: failed to index %s/%s: %v", serviceName, envName, err)
		}
	}
	idx.refreshServiceVersions(ctx, serviceName, svcCfg)
	if idx.onServiceIndexed != nil {
		idx.onServiceIndexed(ctx, serviceName)
	}
	return nil
}

func (idx *Indexer) refreshServiceVersions(ctx context.Context, serviceName string, svcCfg *config.ServiceConfig) {
	if svcCfg == nil || strings.TrimSpace(svcCfg.Source.Repository) == "" {
		return
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	prov := provider.NewProvider(svcCfg.Source)
	versions, err := prov.GetVersions(reqCtx)
	if err != nil {
		log.Printf("[indexer] Warning: failed to fetch versions for %s: %v", serviceName, err)
		return
	}
	if len(versions) == 0 {
		return
	}

	versions = provider.DeduplicateVersionsByDigest(versions)
	verStrs := make([]string, 0, len(versions))
	for _, v := range versions {
		verStrs = append(verStrs, v.Version)
	}
	idx.store.SetVersions(serviceName, verStrs)
}

// GetRepoPath returns the local path to the bare clone for a given repository URL.
func (idx *Indexer) GetRepoPath(repoURL string) string {
	h := sha256.Sum256([]byte(repoURL))
	repoHash := hex.EncodeToString(h[:8])
	base := filepath.Base(repoURL)
	return filepath.Join(idx.scratchDir, fmt.Sprintf("%s-%s.git", base, repoHash))
}

func (idx *Indexer) indexEnvironment(ctx context.Context, serviceName, envName string, envCfg *config.EnvironmentConfig) error {
	repoURL := envCfg.Repo
	if repoURL == "" {
		repoURL = idx.cfg.GitOps.Repo
	}
	if repoURL == "" {
		return fmt.Errorf("no repo configured for %s/%s", serviceName, envName)
	}

	repoDir := idx.GetRepoPath(repoURL)

	// Clone or fetch the bare repository
	if err := git.CloneOrFetch(ctx, repoURL, envCfg.Branch, repoDir, true); err != nil {
		return fmt.Errorf("clone or fetch %s: %w", repoURL, err)
	}

	paths := envCfg.Target.GetPaths()
	if len(paths) < 1 {
		return nil
	}
	primaryPath := paths[0]

	// Retrieve commits modifying target file
	commits, err := git.LogFileCommits(ctx, repoDir, envCfg.Branch, envCfg.Target.File)
	if err != nil {
		return fmt.Errorf("log file commits: %w", err)
	}

	if len(commits) == 0 {
		idx.store.SetTargetMismatch(serviceName, envName, nil)
		return nil
	}

	// Commits are newest to oldest. Process oldest to newest to detect changes.
	type rawEvent struct {
		version string
		commit  git.CommitInfo
	}

	var rawEvents []rawEvent
	lastVal := ""
	var latestContent []byte

	for i := len(commits) - 1; i >= 0; i-- {
		c := commits[i]
		content, err := git.ShowFileAtCommit(ctx, repoDir, c.SHA, envCfg.Target.File)
		if err != nil {
			continue
		}
		if i == 0 {
			latestContent = content
		}

		val, err := ast.ExtractValue(content, envCfg.Target.File, primaryPath)
		if err != nil {
			continue
		}

		val = sanitizeVersion(val)
		if val != "" && val != lastVal {
			rawEvents = append(rawEvents, rawEvent{
				version: val,
				commit:  c,
			})
			lastVal = val
		}
	}

	if len(latestContent) > 0 {
		idx.store.SetTargetMismatch(serviceName, envName, evaluateTargetAlignment(latestContent, envCfg.Target.File, paths))
	} else {
		idx.store.SetTargetMismatch(serviceName, envName, nil)
	}

	if len(rawEvents) == 0 {
		return nil
	}

	// Build final DeploymentEvent list in reverse chronological order (newest first)
	total := len(rawEvents)
	events := make([]store.DeploymentEvent, 0, total)

	for i := total - 1; i >= 0; i-- {
		rev := rawEvents[i]
		event := store.DeploymentEvent{
			Service:       serviceName,
			Environment:   envName,
			Version:       rev.version,
			CommitSHA:     rev.commit.SHA,
			CommitMessage: rev.commit.Subject,
			AuthorName:    rev.commit.AuthorName,
			AuthorEmail:   rev.commit.AuthorEmail,
			PRNumber:      rev.commit.PRNumber,
			DeployedAt:    rev.commit.Timestamp,
		}

		if i == total-1 {
			// Latest active version
			event.IsActive = true
			event.RetiredAt = nil
			event.ActiveDuration = formatDuration(time.Since(event.DeployedAt))
		} else {
			// Superseded by newer event (which was at i+1 in rawEvents)
			supersededBy := rawEvents[i+1]
			retTime := supersededBy.commit.Timestamp
			event.RetiredAt = &retTime
			event.IsActive = false
			event.ActiveDuration = formatDuration(retTime.Sub(event.DeployedAt))
		}

		events = append(events, event)
	}

	idx.store.SetEvents(serviceName, envName, events)
	return nil
}

// formatDuration formats a duration into human-readable shorthand e.g. "3d 4h" or "45m".
func formatDuration(d time.Duration) string {
	if d < 0 {
		return "0m"
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	minutes := int(d.Minutes()) % 60

	if days > 0 {
		if hours > 0 {
			return fmt.Sprintf("%dd %dh", days, hours)
		}
		return fmt.Sprintf("%dd", days)
	}
	if hours > 0 {
		if minutes > 0 {
			return fmt.Sprintf("%dh %dm", hours, minutes)
		}
		return fmt.Sprintf("%dh", hours)
	}
	if minutes > 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	return "< 1m"
}

// sanitizeVersion trims quotes or whitespace from extracted strings.
func sanitizeVersion(v string) string {
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1]
	}
	return v
}

func evaluateTargetAlignment(content []byte, filename string, paths []string) *store.TargetMismatch {
	if len(paths) < 1 {
		return nil
	}

	var allValues []store.TargetValue
	for _, p := range paths {
		vals, err := ast.ExtractValues(content, filename, p)
		if err != nil || len(vals) < 1 {
			allValues = append(allValues, store.TargetValue{
				Path:  p,
				Value: "<missing>",
			})
			continue
		}
		for idx, v := range vals {
			clean := sanitizeVersion(v)
			label := p
			if len(vals) > 1 {
				label = fmt.Sprintf("%s[%d]", p, idx)
			}
			allValues = append(allValues, store.TargetValue{
				Path:  label,
				Value: clean,
			})
		}
	}

	if len(allValues) <= 1 {
		return nil
	}

	expectedNorm := normalizeTargetTag(allValues[0].Value)
	misaligned := allValues[0].Value == "<missing>"
	if !misaligned {
		for _, tv := range allValues[1:] {
			if tv.Value == "<missing>" || normalizeTargetTag(tv.Value) != expectedNorm {
				misaligned = true
				break
			}
		}
	}
	if !misaligned {
		return nil
	}

	return &store.TargetMismatch{
		Expected: allValues[0].Value,
		Values:   allValues,
	}
}

func normalizeTargetTag(val string) string {
	v := strings.TrimSpace(val)
	if idx := strings.Index(v, "@"); idx > -1 {
		v = v[:idx]
	}
	slashIdx := strings.LastIndex(v, "/")
	if colonIdx := strings.LastIndex(v, ":"); colonIdx > -1 && colonIdx > slashIdx {
		v = v[colonIdx+1:]
	}
	return strings.TrimPrefix(v, "v")
}

// discoverOpenPRs queries GitOps and deployment repositories for open pull requests and recovers/reconciles them in the store.
func (idx *Indexer) discoverOpenPRs(ctx context.Context) {
	token := config.GetGitHubToken()
	if token == "" {
		return
	}

	repoMap := make(map[string]bool)
	if idx.cfg.GitOps.Repo != "" {
		repoMap[idx.cfg.GitOps.Repo] = true
	}
	for _, svcCfg := range idx.cfg.Services {
		for _, envCfg := range svcCfg.Environments {
			if envCfg.Repo != "" {
				repoMap[envCfg.Repo] = true
			}
		}
	}

	openPRsByNumber := make(map[int]bool)
	checkedRepos := make(map[string]bool)

	for repoURL := range repoMap {
		if !strings.Contains(repoURL, "github.com") {
			continue
		}
		cleanRepo := git.CleanRepoSlug(repoURL)

		apiURL := fmt.Sprintf("https://api.github.com/repos/%s/pulls?state=open&per_page=50", cleanRepo)
		req, err := http.NewRequestWithContext(ctx, "GET", apiURL, nil)
		if err != nil {
			continue
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/vnd.github.v3+json")

		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			log.Printf("[indexer] Warning: failed to fetch open PRs from %s: %v", cleanRepo, err)
			continue
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			continue
		}

		var ghPRs []struct {
			Number    int       `json:"number"`
			HTMLURL   string    `json:"html_url"`
			Title     string    `json:"title"`
			CreatedAt time.Time `json:"created_at"`
			User      struct {
				Login string `json:"login"`
			} `json:"user"`
			Head struct {
				Ref string `json:"ref"`
			} `json:"head"`
			Base struct {
				Ref string `json:"ref"`
			} `json:"base"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&ghPRs); err != nil {
			resp.Body.Close()
			continue
		}
		resp.Body.Close()
		checkedRepos[repoURL] = true

		for _, ghPR := range ghPRs {
			headRef := ghPR.Head.Ref
			if !strings.HasPrefix(headRef, "promote/") {
				continue
			}
			openPRsByNumber[ghPR.Number] = true

			// Match to service
			var matchedSvc string
			var targetVersion string
			for svcName := range idx.cfg.Services {
				prefix := "promote/" + svcName + "-"
				if strings.HasPrefix(headRef, prefix) {
					matchedSvc = svcName
					rest := strings.TrimPrefix(headRef, prefix)
					if lastDash := strings.LastIndex(rest, "-"); lastDash > 0 {
						targetVersion = rest[:lastDash]
					} else {
						targetVersion = rest
					}
					break
				}
			}

			if matchedSvc == "" {
				continue
			}

			svcCfg := idx.cfg.Services[matchedSvc]
			if svcCfg == nil || len(svcCfg.Environments) == 0 {
				continue
			}

			// Find matching environment by branch
			var matchedEnv string
			for envName, envCfg := range svcCfg.Environments {
				if envCfg.Branch == ghPR.Base.Ref {
					matchedEnv = envName
					break
				}
			}
			if matchedEnv == "" {
				for envName := range svcCfg.Environments {
					matchedEnv = envName
					break
				}
			}

			if matchedEnv == "" {
				continue
			}

			user := ghPR.User.Login
			if user == "" {
				user = "DeployStackr"
			}

			idx.store.SetPendingPR(matchedSvc, matchedEnv, &store.PendingPR{
				Service:       matchedSvc,
				Environment:   matchedEnv,
				TargetVersion: targetVersion,
				Branch:        headRef,
				PRNumber:      ghPR.Number,
				PRURL:         ghPR.HTMLURL,
				User:          user,
				CreatedAt:     ghPR.CreatedAt,
			})
		}
	}

	// Reconcile store pending PRs only for repos whose GitHub query succeeded
	allPending := idx.store.GetAllPendingPRs()
	for _, p := range allPending {
		targetRepo := idx.cfg.GitOps.Repo
		if svcCfg, ok := idx.cfg.Services[p.Service]; ok && svcCfg != nil {
			if envCfg, ok := svcCfg.Environments[p.Environment]; ok && envCfg != nil && envCfg.Repo != "" {
				targetRepo = envCfg.Repo
			}
		}
		if p.PRNumber > 0 && checkedRepos[targetRepo] && !openPRsByNumber[p.PRNumber] {
			log.Printf("[indexer] Clearing stale pending PR #%d for %s/%s (no longer open on GitHub)", p.PRNumber, p.Service, p.Environment)
			idx.store.ClearPendingPR(p.Service, p.Environment)
		}
	}
}
