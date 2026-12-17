package api

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"deploystackr/pkg/auth"
	"deploystackr/pkg/cluster"
	"deploystackr/pkg/config"
	"deploystackr/pkg/deployer"
	"deploystackr/pkg/indexer"
	"deploystackr/pkg/mcp"
	"deploystackr/pkg/plugin"
	"deploystackr/pkg/provider"
	"deploystackr/pkg/store"
	"deploystackr/pkg/version"
	"deploystackr/pkg/webhook"
)

const (
	releasePRsCacheTTL = 5 * time.Minute
	versionsCacheTTL   = 5 * time.Minute
	maxWebhookBodySize = 4 << 20
)

type cachedReleasePRs struct {
	data      map[string][]int
	expiresAt time.Time
}

type cachedVersionsEntry struct {
	versions  []provider.VersionInfo
	fetchedAt time.Time
}

// Server sets up HTTP routing and orchestrates API calls.
type Server struct {
	cfg            *config.Config
	store          *store.MemoryStore
	indexer        *indexer.Indexer
	deployer       *deployer.Manager
	dispatcher     *webhook.Dispatcher
	clusterChecker *cluster.Checker
	distFS         fs.FS
	authMgr        *auth.AuthManager
	mcpServer      *mcp.Server
	mux            *http.ServeMux
	enricher       *provider.ContextEnricher
	pluginMgr      *plugin.Manager

	releasePRsMu         sync.Mutex
	releasePRsCache      map[string]cachedReleasePRs
	serviceVersionsMu    sync.Mutex
	serviceVersionsCache map[string]cachedVersionsEntry
}

// NewServer initializes the API server with all subsystems.
func NewServer(cfg *config.Config, s *store.MemoryStore, idx *indexer.Indexer, dep *deployer.Manager, distFS fs.FS, pluginMgr ...*plugin.Manager) *Server {
	enricher := provider.NewContextEnricher()
	var pm *plugin.Manager
	if len(pluginMgr) > 0 {
		pm = pluginMgr[0]
	}
	srv := &Server{
		cfg:                  cfg,
		store:                s,
		indexer:              idx,
		deployer:             dep,
		dispatcher:           webhook.NewDispatcher(cfg),
		clusterChecker:       cluster.NewChecker(cfg.Cluster),
		distFS:               distFS,
		authMgr:              auth.NewAuthManager(cfg.Auth),
		mux:                  http.NewServeMux(),
		enricher:             enricher,
		pluginMgr:            pm,
		releasePRsCache:      make(map[string]cachedReleasePRs),
		serviceVersionsCache: make(map[string]cachedVersionsEntry),
	}
	srv.mcpServer = mcp.NewServer(mcp.Deps{
		Config:         cfg,
		Store:          s,
		Indexer:        idx,
		Deployer:       dep,
		Dispatcher:     srv.dispatcher,
		Auth:           srv.authMgr,
		ClusterChecker: func() *cluster.Checker { return srv.clusterChecker },
		Enricher:       enricher,
		Plugins:        pm,
	})
	srv.routes()
	return srv
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	//enable CORS for development (e.g. Vite dev server on localhost:5173)
	origin := r.Header.Get("Origin")
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Credentials", "true")
	} else {
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-GitHub-Token, X-Forwarded-User, Accept, Mcp-Session-Id, MCP-Protocol-Version")
	w.Header().Set("Access-Control-Expose-Headers", "WWW-Authenticate, Mcp-Session-Id")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}

	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("/healthz", s.handleHealth)
	s.mux.HandleFunc("/api/health", s.handleHealth)

	s.mux.HandleFunc("/api/auth/me", s.handleAuthMe)
	s.mux.HandleFunc("/api/auth/providers", s.handleAuthProviders)
	s.mux.HandleFunc("/api/auth/login/", s.handleAuthLogin)
	s.mux.HandleFunc("/api/auth/callback/", s.handleAuthCallback)
	s.mux.HandleFunc("/api/auth/logout", s.handleAuthLogout)

	s.mux.HandleFunc("/api/services", s.handleServices)
	s.mux.HandleFunc("/api/services/", s.handleServiceSubroutes)
	s.mux.HandleFunc("/api/plugins", s.handlePluginsList)
	s.mux.HandleFunc("/api/plugins/events", s.handlePluginEvents)
	s.mux.HandleFunc("/api/plugins/", s.handlePluginSubroutes)
	s.mux.HandleFunc("/badge/", s.handleBadge)
	s.mux.HandleFunc("/api/promote", s.handlePromote)
	s.mux.HandleFunc("/api/webhooks/release", s.handleWebhookRelease)
	s.mux.HandleFunc("/api/webhooks/pr", s.handleWebhookPR)
	s.mux.HandleFunc("/api/webhooks", s.handleWebhooksList)
	s.mux.HandleFunc("/api/webhook", s.handleWebhook)
	s.mux.HandleFunc("/.well-known/oauth-protected-resource", s.handleOAuthProtectedResource)
	s.mux.HandleFunc("/.well-known/oauth-protected-resource/", s.handleOAuthProtectedResource)
	s.mux.HandleFunc("/.well-known/oauth-authorization-server", s.handleOAuthAuthorizationServer)
	s.mux.HandleFunc("/oauth/authorize", s.handleOAuthAuthorize)
	s.mux.HandleFunc("/oauth/token", s.handleOAuthToken)

	s.mux.Handle("/mcp", s.mcpServer)
	s.mux.Handle("/api/mcp", s.mcpServer)

	if s.distFS != nil {
		fileServer := http.FileServer(http.FS(s.distFS))
		s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/mcp/") || strings.HasPrefix(r.URL.Path, "/.well-known/") || strings.HasPrefix(r.URL.Path, "/oauth/") {
				http.NotFound(w, r)
				return
			}

			path := strings.TrimPrefix(r.URL.Path, "/")
			if path == "" {
				path = "index.html"
			}

			f, err := s.distFS.Open(path)
			if err != nil {
				//fallback to index.html for SPA client-side routes
				indexBytes, err := fs.ReadFile(s.distFS, "index.html")
				if err != nil {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(indexBytes)
				return
			}
			f.Close()

			fileServer.ServeHTTP(w, r)
		})
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": version.Version,
	})
}

func extendWriteDeadline(w http.ResponseWriter, d time.Duration) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
