package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"deploystackr/pkg/auth"
	"deploystackr/pkg/cluster"
	"deploystackr/pkg/config"
	"deploystackr/pkg/ext"
	"deploystackr/pkg/git"
	"deploystackr/pkg/provider"
	"deploystackr/pkg/store"
)

// TopEnvStatus summarizes how the highest-priority environment compares to the latest release.
type TopEnvStatus struct {
	Environment    string           `json:"environment"`
	ActiveVersion  string           `json:"active_version"`
	LatestVersion  string           `json:"latest_version"`
	VersionsBehind int              `json:"versions_behind"`
	IsUpToDate     bool             `json:"is_up_to_date"`
	PendingPR      *store.PendingPR `json:"pending_pr,omitempty"`
}

// ServiceResponse is returned by GET /api/services.
type ServiceResponse struct {
	Service             string                           `json:"service"`
	DisplayName         string                           `json:"display_name,omitempty"`
	Icon                string                           `json:"icon,omitempty"`
	GitOpsRepo          string                           `json:"gitops_repo,omitempty"`
	DeployRepos         []string                         `json:"deploy_repos,omitempty"`
	Source              config.SourceConfig              `json:"source"`
	Context             config.ContextConfig             `json:"context"`
	Permissions         *config.ServicePermissions       `json:"permissions,omitempty"`
	EnvironmentPriority []string                         `json:"environment_priority,omitempty"`
	Environments        map[string]store.EnvironmentView `json:"environments"`
	UserPermissions     map[string]EnvironmentPermission `json:"user_permissions"`
	TopEnvStatus        *TopEnvStatus                    `json:"top_env_status,omitempty"`
	LatestVersion       string                           `json:"latest_version,omitempty"`
	Plugins             ext.PluginMap                    `json:"plugins,omitempty"`
}

func (s *Server) handleServices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	user := s.authMgr.GetUserFromDeploymentRequest(r)
	orderedNames := s.cfg.OrderedServiceNames()

	results := make([]ServiceResponse, 0, len(orderedNames))
	for _, svcName := range orderedNames {
		svcCfg := s.cfg.Services[svcName]
		envViews := make(map[string]store.EnvironmentView, len(svcCfg.Environments))
		userPerms := make(map[string]EnvironmentPermission, len(svcCfg.Environments))

		for envName, envCfg := range svcCfg.Environments {
			activeEvt := s.store.GetActiveEvent(svcName, envName)
			recentEvts := s.store.GetEnvironmentHistory(svcName, envName)
			if len(recentEvts) > 5 {
				recentEvts = recentEvts[:5]
			}
			for i := range recentEvts {
				if p := s.pluginMgr.AttachDeploymentPlugins(svcName, envName, recentEvts[i].CommitSHA); len(p) > 0 {
					recentEvts[i].Plugins = p
				}
			}

			repo := envCfg.Repo
			if repo == "" && s.cfg != nil {
				repo = s.cfg.GitOps.Repo
			}

			targetPaths := envCfg.Target.GetPaths()
			view := store.EnvironmentView{
				Repo:           repo,
				WriteStrategy:  envCfg.WriteStrategy.Mode,
				TargetFile:     envCfg.Target.File,
				TargetPath:     envCfg.Target.PrimaryPath(),
				TargetMismatch: s.store.GetTargetMismatch(svcName, envName),
				RecentEvents:   recentEvts,
			}
			if len(targetPaths) > 1 {
				view.TargetPaths = targetPaths
			}

			if activeEvt != nil {
				view.ActiveVersion = activeEvt.Version
				view.LastDeployed = &activeEvt.DeployedAt
				view.DeployedBy = activeEvt.AuthorName
				view.CommitSHA = activeEvt.CommitSHA
				view.PRNumber = activeEvt.PRNumber
			} else {
				view.ActiveVersion = "unknown"
			}

			pendingPR := s.store.GetPendingPR(svcName, envName)
			if pendingPR != nil {
				if activeEvt != nil && provider.AreVersionsEqual(activeEvt.Version, pendingPR.TargetVersion) {
					s.store.ClearPendingPR(svcName, envName)
					pendingPR = nil
				} else if pendingPR.PRNumber > 0 && git.IsPRClosed(r.Context(), repo, pendingPR.PRNumber) {
					s.store.ClearPendingPR(svcName, envName)
					pendingPR = nil
				}
			}
			view.PendingPR = pendingPR
			if ep := s.pluginMgr.AttachEnvironmentPlugins(svcName, envName); len(ep) > 0 {
				view.Plugins = ep
			}
			envViews[envName] = view

			if user != nil {
				canDeploy, reason := auth.EvaluatePermission(user, svcCfg, envCfg)
				userPerms[envName] = EnvironmentPermission{CanDeploy: canDeploy, Reason: reason}
			} else {
				userPerms[envName] = EnvironmentPermission{CanDeploy: false, Reason: "Sign in to deploy"}
			}
		}

		envPriority := svcCfg.EnvironmentPriority
		if len(envPriority) < 1 && s.cfg != nil {
			envPriority = s.cfg.EnvironmentPriority
		}

		svcDeployReposMap := make(map[string]bool)
		gitopsRepo := ""
		if s.cfg != nil && s.cfg.GitOps.Repo != "" {
			gitopsRepo = s.cfg.GitOps.Repo
			svcDeployReposMap[gitopsRepo] = true
		}
		for _, envCfg := range svcCfg.Environments {
			if envCfg.Repo != "" {
				svcDeployReposMap[envCfg.Repo] = true
			}
		}
		svcDeployRepos := make([]string, 0, len(svcDeployReposMap))
		for repo := range svcDeployReposMap {
			svcDeployRepos = append(svcDeployRepos, repo)
		}
		sort.Strings(svcDeployRepos)

		topStatus := computeTopEnvStatus(svcName, svcCfg, envViews, envPriority, s.store)
		latestVer := ""
		if topStatus != nil {
			latestVer = topStatus.LatestVersion
		}

		results = append(results, ServiceResponse{
			Service:             svcName,
			DisplayName:         svcCfg.DisplayName,
			Icon:                svcCfg.Icon,
			GitOpsRepo:          gitopsRepo,
			DeployRepos:         svcDeployRepos,
			Source:              svcCfg.Source,
			Context:             svcCfg.Context,
			Permissions:         svcCfg.Permissions,
			EnvironmentPriority: envPriority,
			Environments:        envViews,
			UserPermissions:     userPerms,
			TopEnvStatus:        topStatus,
			LatestVersion:       latestVer,
			Plugins:             s.pluginMgr.AttachServicePlugins(svcName),
		})
	}

	writeJSON(w, http.StatusOK, results)
}

func computeTopEnvStatus(svcName string, svcCfg *config.ServiceConfig, envViews map[string]store.EnvironmentView, envPriority []string, memStore *store.MemoryStore) *TopEnvStatus {
	if len(envViews) < 1 {
		return nil
	}

	//order against envViews keys so synthetic callers with empty svcCfg.Environments still resolve deterministically
	synth := &config.ServiceConfig{
		Environments: make(map[string]*config.EnvironmentConfig, len(envViews)),
	}
	for name := range envViews {
		synth.Environments[name] = &config.EnvironmentConfig{}
	}
	ordered := config.OrderedEnvironments(synth, envPriority)
	if len(ordered) < 1 {
		return nil
	}

	topEnvName := ordered[0]
	topView := envViews[topEnvName]

	cachedVersions := memStore.GetVersions(svcName)
	latestVersion := ""
	if len(cachedVersions) > 0 {
		latestVersion = cachedVersions[0]
	}

	versionsBehind := 0
	isUpToDate := false
	activeVer := topView.ActiveVersion

	if activeVer != "" && activeVer != "unknown" && latestVersion != "" {
		if provider.AreVersionsEqual(activeVer, latestVersion) {
			isUpToDate = true
		} else if len(cachedVersions) > 0 {
			foundIdx := -1
			for idx, v := range cachedVersions {
				if provider.AreVersionsEqual(v, activeVer) {
					foundIdx = idx
					break
				}
			}
			if foundIdx > -1 {
				versionsBehind = foundIdx
				isUpToDate = foundIdx == 0
			} else {
				versionsBehind = len(cachedVersions)
			}
		}
	}

	return &TopEnvStatus{
		Environment:    topEnvName,
		ActiveVersion:  activeVer,
		LatestVersion:  latestVersion,
		VersionsBehind: versionsBehind,
		IsUpToDate:     isUpToDate,
		PendingPR:      topView.PendingPR,
	}
}

func (s *Server) handleServiceSubroutes(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/services/")
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}

	serviceName := parts[0]
	action := parts[1]

	svcCfg, exists := s.cfg.Services[serviceName]
	if !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("service '%s' not found", serviceName)})
		return
	}

	if action == "deployment" && len(parts) >= 3 {
		switch parts[2] {
		case "status":
			s.handleServiceStatus(w, r, serviceName, svcCfg)
			return
		case "watch":
			s.handleServiceWatch(w, r, serviceName, svcCfg)
			return
		}
	}

	switch action {
	case "versions":
		s.handleVersions(w, r, serviceName, svcCfg)
	case "history":
		s.handleHistory(w, r, serviceName)
	case "diff":
		s.handleDiff(w, r, serviceName, svcCfg)
	case "status", "deployment-status":
		s.handleServiceStatus(w, r, serviceName, svcCfg)
	case "watch", "deployment-watch":
		s.handleServiceWatch(w, r, serviceName, svcCfg)
	case "prs", "release-prs":
		s.handleReleasePRs(w, r, serviceName, svcCfg)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleServiceStatus(w http.ResponseWriter, r *http.Request, serviceName string, svcCfg *config.ServiceConfig) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	envQuery := r.URL.Query().Get("env")
	statuses := make(map[string]*cluster.Status)

	for envName, envCfg := range svcCfg.Environments {
		if envQuery != "" && envName != envQuery {
			continue
		}
		if s.clusterChecker != nil && s.clusterChecker.IsAvailable() {
			activeVer := ""
			if activeEvt := s.store.GetActiveEvent(serviceName, envName); activeEvt != nil {
				activeVer = activeEvt.Version
			}
			statuses[envName] = s.resolveClusterStatus(r.Context(), serviceName, envName, activeVer, svcCfg, envCfg)
		}
	}

	writeJSON(w, http.StatusOK, statuses)
}

func (s *Server) handleServiceWatch(w http.ResponseWriter, r *http.Request, serviceName string, svcCfg *config.ServiceConfig) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	user := s.authMgr.GetUserFromDeploymentRequest(r)

	envName := r.URL.Query().Get("env")
	if envName == "" {
		envName = r.URL.Query().Get("environment")
	}
	if envName == "" {
		if len(svcCfg.Environments) == 1 {
			for name := range svcCfg.Environments {
				envName = name
				break
			}
		} else {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "env query parameter is required"})
			return
		}
	}

	envCfg, exists := svcCfg.Environments[envName]
	if !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("environment '%s' not found for service '%s'", envName, serviceName)})
		return
	}

	if allowed, reason := auth.EvaluatePermission(user, svcCfg, envCfg); !allowed {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Forbidden: " + reason})
		return
	}

	targetVer := r.URL.Query().Get("version")
	if targetVer == "" {
		targetVer = r.URL.Query().Get("target_version")
	}
	if targetVer == "" {
		if activeEvt := s.store.GetActiveEvent(serviceName, envName); activeEvt != nil {
			targetVer = activeEvt.Version
		}
	}

	timeoutSec := 300
	if tStr := r.URL.Query().Get("timeout"); tStr != "" {
		if val, err := strconv.Atoi(tStr); err == nil && val > 0 {
			timeoutSec = val
		}
	}
	if timeoutSec > 900 {
		timeoutSec = 900
	}

	pollInterval := 2 * time.Second
	if pStr := r.URL.Query().Get("poll_interval"); pStr != "" {
		if val, err := strconv.Atoi(pStr); err == nil && val > 0 {
			pollInterval = time.Duration(val) * time.Second
		}
	}

	if s.clusterChecker == nil || !s.clusterChecker.IsAvailable() {
		writeJSON(w, http.StatusNotImplemented, map[string]any{
			"status":      "unsupported",
			"service":     serviceName,
			"environment": envName,
			"message":     "cluster status checker is not enabled or available",
		})
		return
	}

	extendWriteDeadline(w, time.Duration(timeoutSec+30)*time.Second)

	checkFn := func(ctx context.Context) *cluster.Status {
		return s.resolveClusterStatus(ctx, serviceName, envName, targetVer, svcCfg, envCfg)
	}

	isStream := r.URL.Query().Get("stream") == "true" || strings.Contains(r.Header.Get("Accept"), "text/event-stream")
	if isStream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		flusher, _ := w.(http.Flusher)

		_, err := cluster.Watch(r.Context(), timeoutSec, pollInterval, checkFn, func(st *cluster.Status) {
			payload, _ := json.Marshal(map[string]any{
				"service":          serviceName,
				"environment":      envName,
				"target_version":   targetVer,
				"status":           st.Status,
				"ready_replicas":   st.ReadyReplicas,
				"updated_replicas": st.UpdatedReplicas,
				"desired_replicas": st.DesiredReplicas,
				"current_version":  st.CurrentVersion,
				"message":          st.Message,
			})
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", st.Status, string(payload))
			if flusher != nil {
				flusher.Flush()
			}
		})
		if err != nil {
			fmt.Fprintf(w, "event: error\ndata: {\"error\":%q}\n\n", err.Error())
			if flusher != nil {
				flusher.Flush()
			}
		}
		return
	}

	finalStatus, err := cluster.Watch(r.Context(), timeoutSec, pollInterval, checkFn, nil)
	if err != nil {
		statusHTTP := http.StatusExpectationFailed
		if strings.Contains(err.Error(), "timed out") {
			statusHTTP = http.StatusGatewayTimeout
		}
		writeJSON(w, statusHTTP, map[string]any{
			"status":         "failed",
			"service":        serviceName,
			"environment":    envName,
			"target_version": targetVer,
			"deployment":     finalStatus,
			"error":          err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ready",
		"service":        serviceName,
		"environment":    envName,
		"target_version": targetVer,
		"deployment":     finalStatus,
	})
}

func (s *Server) resolveClusterStatus(ctx context.Context, svcName, envName, expectedVersion string, svcCfg *config.ServiceConfig, envCfg *config.EnvironmentConfig) *cluster.Status {
	var readManifest func(context.Context) ([]byte, error)
	if envCfg != nil && envCfg.Target.File != "" && s.indexer != nil {
		repoURL := envCfg.Repo
		if repoURL == "" && s.cfg != nil {
			repoURL = s.cfg.GitOps.Repo
		}
		repoDir := s.indexer.GetRepoPath(repoURL)
		readManifest = func(c context.Context) ([]byte, error) {
			return git.ShowFileAtCommit(c, repoDir, envCfg.Branch, envCfg.Target.File)
		}
	}
	return s.clusterChecker.ResolveStatus(ctx, svcName, envName, expectedVersion, svcCfg, envCfg, readManifest)
}

func (s *Server) handleVersions(w http.ResponseWriter, r *http.Request, serviceName string, svcCfg *config.ServiceConfig) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	forceRefresh := r.URL.Query().Get("refresh") == "true"
	if !forceRefresh {
		s.serviceVersionsMu.Lock()
		cached, ok := s.serviceVersionsCache[serviceName]
		s.serviceVersionsMu.Unlock()
		if ok && time.Now().Before(cached.fetchedAt.Add(versionsCacheTTL)) {
			out := s.attachAndTriggerVersionPlugins(r.Context(), serviceName, svcCfg, cached.versions)
			writeJSON(w, http.StatusOK, out)
			return
		}
	}

	prov := provider.NewProvider(svcCfg.Source)
	versions, err := prov.GetVersions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	if versions == nil {
		versions = []provider.VersionInfo{}
	} else if len(versions) > 0 {
		s.enricher.Enrich(r.Context(), versions, svcCfg, forceRefresh)
		versions = provider.DeduplicateVersionsByDigest(versions)
		if svcCfg.Source.Type == "oci" {
			target := versions
			if strings.TrimSpace(svcCfg.Context.Repo) != "" && len(target) > 25 {
				target = target[:25]
			}
			ociCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			provider.PopulateOCICreatedTimes(ociCtx, svcCfg.Source, target)
			cancel()
		}
		verStrs := make([]string, 0, len(versions))
		for _, v := range versions {
			verStrs = append(verStrs, v.Version)
		}
		s.store.SetVersions(serviceName, verStrs)
	}

	s.serviceVersionsMu.Lock()
	s.serviceVersionsCache[serviceName] = cachedVersionsEntry{
		versions:  versions,
		fetchedAt: time.Now(),
	}
	s.serviceVersionsMu.Unlock()

	out := s.attachAndTriggerVersionPlugins(r.Context(), serviceName, svcCfg, versions)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) attachAndTriggerVersionPlugins(ctx context.Context, serviceName string, svcCfg *config.ServiceConfig, versions []provider.VersionInfo) []provider.VersionInfo {
	out := make([]provider.VersionInfo, len(versions))
	copy(out, versions)
	if s.pluginMgr == nil {
		return out
	}
	for i := range out {
		if p := s.pluginMgr.AttachVersionPlugins(serviceName, out[i].Version); len(p) > 0 {
			out[i].Plugins = p
		}
	}
	s.pluginMgr.TriggerVersionsEnrichment(ctx, serviceName, map[string]any{
		"service": serviceName,
		"source":  svcCfg.Source,
		"context": svcCfg.Context,
	}, out)
	return out
}

func (s *Server) handleReleasePRs(w http.ResponseWriter, r *http.Request, serviceName string, svcCfg *config.ServiceConfig) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	s.releasePRsMu.Lock()
	if entry, ok := s.releasePRsCache[serviceName]; ok && time.Now().Before(entry.expiresAt) {
		s.releasePRsMu.Unlock()
		writeJSON(w, http.StatusOK, entry.data)
		return
	}
	s.releasePRsMu.Unlock()

	prov := provider.NewProvider(svcCfg.Source)
	versions, err := prov.GetVersions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string][]int{})
		return
	}
	if len(versions) > 0 {
		s.enricher.Enrich(r.Context(), versions, svcCfg)
		versions = provider.DeduplicateVersionsByDigest(versions)
	}

	result := make(map[string][]int)
	repoURL := strings.TrimSpace(svcCfg.Context.Repo)
	repoDir := ""
	if repoURL != "" && s.indexer != nil {
		repoDir = s.indexer.GetRepoPath(repoURL)
	}

	//cap git log diff scan to top 25 releases
	maxVers := len(versions)
	if maxVers > 25 {
		maxVers = 25
	}

	for i := 0; i < maxVers; i++ {
		v := versions[i]
		prs := git.ExtractPRsFromText(v.Changelog)
		if len(prs) < 1 && repoDir != "" && i+1 < len(versions) {
			diff, err := git.GetVersionDiff(r.Context(), repoDir, versions[i+1].Version, v.Version, svcCfg.Context.GetTagPrefix())
			if err == nil && diff != nil {
				seen := make(map[int]bool)
				for _, c := range diff.Commits {
					if c.PRNumber > 0 && !seen[c.PRNumber] {
						seen[c.PRNumber] = true
						prs = append(prs, c.PRNumber)
					}
				}
				sort.Sort(sort.Reverse(sort.IntSlice(prs)))
			}
		}
		if len(prs) > 0 {
			result[v.Version] = prs
		}
	}

	s.releasePRsMu.Lock()
	if s.releasePRsCache == nil {
		s.releasePRsCache = make(map[string]cachedReleasePRs)
	}
	s.releasePRsCache[serviceName] = cachedReleasePRs{
		data:      result,
		expiresAt: time.Now().Add(releasePRsCacheTTL),
	}
	s.releasePRsMu.Unlock()

	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request, serviceName string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	history := s.store.GetHistory(serviceName)
	if history == nil {
		history = make(map[string][]store.DeploymentEvent)
	}
	if s.pluginMgr != nil {
		for envName, evts := range history {
			for i := range evts {
				if p := s.pluginMgr.AttachDeploymentPlugins(serviceName, envName, evts[i].CommitSHA); len(p) > 0 {
					evts[i].Plugins = p
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, history)
}

func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request, serviceName string, svcCfg *config.ServiceConfig) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	fromRef := r.URL.Query().Get("from")
	toRef := r.URL.Query().Get("to")

	cleanFrom := git.CleanVersionRef(fromRef)
	cleanTo := git.CleanVersionRef(toRef)
	if cleanFrom != "" && (cleanFrom == cleanTo || strings.TrimPrefix(cleanFrom, "v") == strings.TrimPrefix(cleanTo, "v")) {
		writeJSON(w, http.StatusOK, &git.ChangelogDiff{
			FromVersion: fromRef,
			ToVersion:   toRef,
			Commits:     []git.DiffEntry{},
			DiffStat:    "0 files changed",
		})
		return
	}

	repoURL := strings.TrimSpace(svcCfg.Context.Repo)
	if repoURL == "" || s.indexer == nil {
		writeJSON(w, http.StatusOK, &git.ChangelogDiff{
			FromVersion: fromRef,
			ToVersion:   toRef,
			Commits:     []git.DiffEntry{},
			DiffStat:    "0 files changed",
		})
		return
	}

	cloneURL := repoURL
	if !strings.HasPrefix(cloneURL, "https://") && !strings.HasPrefix(cloneURL, "http://") && !strings.HasPrefix(cloneURL, "git@") {
		cloneURL = "https://github.com/" + strings.TrimSuffix(cloneURL, ".git") + ".git"
	}

	repoDir := s.indexer.GetRepoPath(repoURL)
	if _, err := os.Stat(repoDir); os.IsNotExist(err) {
		if err := git.CloneOrFetch(r.Context(), cloneURL, "", repoDir, true); err != nil {
			writeJSON(w, http.StatusOK, &git.ChangelogDiff{
				FromVersion: fromRef,
				ToVersion:   toRef,
				Commits:     []git.DiffEntry{},
				Error:       fmt.Sprintf("failed to fetch context repository '%s': %v", repoURL, err),
			})
			return
		}
	}

	diff, err := git.GetVersionDiff(r.Context(), repoDir, fromRef, toRef, svcCfg.Context.GetTagPrefix())
	if err != nil || diff == nil {
		errMsg := "unable to compute git diff from context repository"
		if err != nil {
			errMsg = err.Error()
		}
		diff = &git.ChangelogDiff{
			FromVersion: fromRef,
			ToVersion:   toRef,
			Commits:     []git.DiffEntry{},
			Error:       errMsg,
		}
	}

	if s.pluginMgr != nil && diff != nil && diff.Error == "" {
		if p := s.pluginMgr.AttachDiffPlugins(serviceName, diff.FromVersion, diff.ToVersion); len(p) > 0 {
			diff.Plugins = p
		}
		s.pluginMgr.TriggerDiffEnrichment(r.Context(), serviceName, diff)
	}

	writeJSON(w, http.StatusOK, diff)
}
