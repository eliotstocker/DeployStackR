package api

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"deploystackr/pkg/auth"
	"deploystackr/pkg/version"
)

// EnvironmentPermission represents per-environment deployment capability for the user.
type EnvironmentPermission struct {
	CanDeploy bool   `json:"can_deploy"`
	Reason    string `json:"reason,omitempty"`
}

// AuthMeResponse represents current authentication session state.
type AuthMeResponse struct {
	Authenticated bool       `json:"authenticated"`
	User          *auth.User `json:"user,omitempty"`
}

// DevPersona represents an available persona in dev mode.
type DevPersona struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Description string `json:"description"`
}

// AuthProvidersResponse represents enabled login providers.
type AuthProvidersResponse struct {
	Providers         []string     `json:"providers"`
	ConnectedProvider string       `json:"connected_provider"`
	DevMode           bool         `json:"dev_mode"`
	Personas          []DevPersona `json:"personas,omitempty"`
	Version           string       `json:"version,omitempty"`
}

func isSafeReturnPath(p string) bool {
	return strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && !strings.HasPrefix(p, `/\`)
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	user := s.authMgr.GetUserFromSession(r)
	if user == nil {
		writeJSON(w, http.StatusOK, AuthMeResponse{Authenticated: false})
		return
	}

	userCopy := *user
	if s.cfg != nil {
		deployReposMap := make(map[string]bool)
		if s.cfg.GitOps.Repo != "" {
			deployReposMap[s.cfg.GitOps.Repo] = true
		}
		for _, svc := range s.cfg.Services {
			for _, env := range svc.Environments {
				if env.Repo != "" {
					deployReposMap[env.Repo] = true
				}
			}
		}
		deployRepos := make([]string, 0, len(deployReposMap))
		for repo := range deployReposMap {
			deployRepos = append(deployRepos, repo)
		}
		sort.Strings(deployRepos)
		userCopy.DeployRepos = deployRepos
	}

	writeJSON(w, http.StatusOK, AuthMeResponse{
		Authenticated: true,
		User:          &userCopy,
	})
}

func (s *Server) handleAuthProviders(w http.ResponseWriter, r *http.Request) {
	primary := s.authMgr.PrimaryProvider()
	if primary == "" {
		primary = "dev"
	}

	devMode := false
	var personas []DevPersona

	if _, ok := s.authMgr.GetProvider("dev"); ok {
		devMode = true
		personas = []DevPersona{
			{
				ID:          "dev_admin",
				Name:        "Alex Rivera",
				Role:        "Platform Admin",
				Description: "Member of org/devops, org/platform-team (Full Access)",
			},
			{
				ID:          "dev_billing",
				Name:        "Sarah Chen",
				Role:        "Billing Lead",
				Description: "Member of org/billing-team (Billing Service Access)",
			},
			{
				ID:          "dev_guest",
				Name:        "Guest Developer",
				Role:        "Viewer",
				Description: "Read-only viewer (No Deploy Access)",
			},
		}
	}

	writeJSON(w, http.StatusOK, AuthProvidersResponse{
		Providers:         []string{primary},
		ConnectedProvider: primary,
		DevMode:           devMode,
		Personas:          personas,
		Version:           version.Version,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	provName := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/auth/login/"))
	if provName == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider required"})
		return
	}

	p, ok := s.authMgr.GetProvider(provName)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("provider '%s' not found", provName)})
		return
	}

	state := r.URL.Query().Get("persona")
	if state == "" {
		state = "state"
	}

	returnTo := r.URL.Query().Get("return_to")
	if returnTo == "" {
		returnTo = r.URL.Query().Get("redirect")
	}

	if provName == "dev" {
		persona := state
		if persona == "" || persona == "state" {
			persona = "dev_admin"
		}
		user, _ := p.HandleCallback(r.Context(), persona, "")
		_, cookieVal := s.authMgr.CreateSession(user)
		setSessionCookie(w, cookieVal, 7*86400)

		if r.Header.Get("Accept") == "application/json" || r.URL.Query().Get("format") == "json" {
			writeJSON(w, http.StatusOK, AuthMeResponse{Authenticated: true, User: user})
			return
		}

		returnURL := "/"
		if isSafeReturnPath(returnTo) {
			returnURL = returnTo
		} else if ref := r.Header.Get("Referer"); ref != "" {
			if u, err := url.Parse(ref); err == nil && u.Host != "" {
				returnURL = fmt.Sprintf("%s://%s/", u.Scheme, u.Host)
			}
		}
		http.Redirect(w, r, returnURL, http.StatusTemporaryRedirect)
		return
	}

	if isSafeReturnPath(returnTo) {
		http.SetCookie(w, &http.Cookie{
			Name:     "deploystackr_return_to",
			Value:    returnTo,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   600,
		})
	}

	redirectURI := s.getRedirectURI(r, provName)
	http.Redirect(w, r, p.LoginURL(state, redirectURI), http.StatusTemporaryRedirect)
}

func (s *Server) handleAuthCallback(w http.ResponseWriter, r *http.Request) {
	provName := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/auth/callback/"))
	p, ok := s.authMgr.GetProvider(provName)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("provider '%s' not found", provName)})
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		errMsg := r.URL.Query().Get("error_description")
		if errMsg == "" {
			errMsg = r.URL.Query().Get("error")
		}
		if errMsg == "" {
			errMsg = "missing code parameter"
		}
		http.Redirect(w, r, "/?auth_error="+url.QueryEscape(errMsg), http.StatusTemporaryRedirect)
		return
	}

	redirectURI := s.getRedirectURI(r, provName)
	user, err := p.HandleCallback(r.Context(), code, redirectURI)
	if err != nil {
		log.Printf("[auth] callback error for provider %s: %v", provName, err)
		http.Redirect(w, r, "/?auth_error="+url.QueryEscape(err.Error()), http.StatusTemporaryRedirect)
		return
	}

	_, cookieVal := s.authMgr.CreateSession(user)
	setSessionCookie(w, cookieVal, 7*86400)

	returnURL := "/"
	if c, err := r.Cookie("deploystackr_return_to"); err == nil && isSafeReturnPath(c.Value) {
		returnURL = c.Value
		http.SetCookie(w, &http.Cookie{
			Name:     "deploystackr_return_to",
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
	} else if ref := r.Header.Get("Referer"); ref != "" {
		if u, err := url.Parse(ref); err == nil && u.Host != "" {
			returnURL = fmt.Sprintf("%s://%s/", u.Scheme, u.Host)
		}
	} else if fwdHost := r.Header.Get("X-Forwarded-Host"); fwdHost != "" {
		returnURL = fmt.Sprintf("http://%s/", fwdHost)
	}

	http.Redirect(w, r, returnURL, http.StatusTemporaryRedirect)
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.authMgr.DeleteSession(r)
	setSessionCookie(w, "", -1)
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged_out"})
}

func setSessionCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     "deploystackr_session",
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
}

func (s *Server) getRedirectURI(r *http.Request, provName string) string {
	proto := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		proto = "https"
	}
	host := r.Host
	if ref := r.Header.Get("Referer"); ref != "" {
		if u, err := url.Parse(ref); err == nil && u.Host != "" {
			host = u.Host
			proto = u.Scheme
		}
	} else if fwdHost := r.Header.Get("X-Forwarded-Host"); fwdHost != "" {
		host = fwdHost
	}
	return fmt.Sprintf("%s://%s/api/auth/callback/%s", proto, host, provName)
}
