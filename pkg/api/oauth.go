package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"

	"deploystackr/pkg/auth"
)

const oauthCSRFCookieName = "deploystackr_oauth_csrf"

type oauthConsentView struct {
	ReqID        string
	CSRFToken    string
	ClientName   string
	ClientHost   string
	RedirectHost string
	Scope        string
	UserDisplay  string
	UserEmail    string
	Provider     string
}

type oauthErrorView struct {
	Title   string
	Message string
}

var oauthConsentTmpl = template.Must(template.New("oauth_consent").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Authorize MCP Access - DeployStackr</title>
  <style>
    :root { color-scheme: light dark; }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      min-height: 100vh;
      display: flex;
      align-items: center;
      justify-content: center;
      padding: 20px;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
      background: #f8fafc;
      color: #0f172a;
    }
    @media (prefers-color-scheme: dark) {
      body { background: #0b1120; color: #f8fafc; }
      .card { background: #111827 !important; border-color: rgba(255,255,255,0.12) !important; }
      .meta { background: rgba(255,255,255,0.04) !important; border-color: rgba(255,255,255,0.08) !important; }
      .muted { color: #94a3b8 !important; }
      .btn-deny { background: rgba(255,255,255,0.06) !important; color: #e2e8f0 !important; border-color: rgba(255,255,255,0.14) !important; }
    }
    .card {
      width: 100%;
      max-width: 440px;
      background: #ffffff;
      border: 1px solid rgba(15, 23, 42, 0.1);
      border-radius: 16px;
      padding: 24px;
      box-shadow: 0 20px 50px rgba(15, 23, 42, 0.12);
    }
    h1 { margin: 0 0 8px; font-size: 1.2rem; font-weight: 700; }
    p { margin: 0; line-height: 1.5; font-size: 0.92rem; }
    .muted { color: #475569; font-size: 0.85rem; }
    .meta {
      margin: 18px 0;
      padding: 12px 14px;
      border-radius: 10px;
      background: #f1f5f9;
      border: 1px solid rgba(15, 23, 42, 0.08);
      font-size: 0.84rem;
      display: grid;
      gap: 6px;
    }
    .row { display: flex; justify-content: space-between; gap: 12px; }
    .label { font-weight: 600; }
    .val { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; word-break: break-all; text-align: right; }
    .actions { display: flex; gap: 10px; margin-top: 20px; }
    button {
      flex: 1;
      padding: 10px 14px;
      border-radius: 10px;
      font-size: 0.9rem;
      font-weight: 600;
      cursor: pointer;
      border: 1px solid transparent;
    }
    .btn-approve { background: #2563eb; color: #ffffff; }
    .btn-approve:hover { background: #1d4ed8; }
    .btn-deny { background: #ffffff; color: #334155; border-color: rgba(15, 23, 42, 0.16); }
  </style>
</head>
<body>
  <main class="card">
    <h1>Authorize MCP Access</h1>
    <p><strong>{{.ClientName}}</strong> is requesting MCP access to DeployStackr on your behalf.</p>
    <div class="meta">
      <div class="row"><span class="label">Client Host</span><span class="val">{{.ClientHost}}</span></div>
      <div class="row"><span class="label">Redirect Target</span><span class="val">{{.RedirectHost}}</span></div>
      <div class="row"><span class="label">Scope</span><span class="val">{{.Scope}}</span></div>
      <div class="row"><span class="label">Signed in as</span><span class="val">{{.UserDisplay}}{{if .UserEmail}} ({{.UserEmail}}){{end}}</span></div>
      <div class="row"><span class="label">Provider</span><span class="val">{{.Provider}}</span></div>
    </div>
    <p class="muted">Approving allows this MCP client to inspect services and trigger promotions using your permissions.</p>
    <form method="post" action="/oauth/authorize" class="actions">
      <input type="hidden" name="req" value="{{.ReqID}}">
      <input type="hidden" name="csrf" value="{{.CSRFToken}}">
      <button type="submit" name="decision" value="deny" class="btn-deny">Deny</button>
      <button type="submit" name="decision" value="approve" class="btn-approve">Approve &amp; Continue</button>
    </form>
  </main>
</body>
</html>`))

var oauthErrorTmpl = template.Must(template.New("oauth_error").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>{{.Title}} - DeployStackr</title>
  <style>
    :root { color-scheme: light dark; }
    body {
      margin: 0;
      min-height: 100vh;
      display: flex;
      align-items: center;
      justify-content: center;
      padding: 20px;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
      background: #f8fafc;
      color: #0f172a;
    }
    @media (prefers-color-scheme: dark) {
      body { background: #0b1120; color: #f8fafc; }
      .card { background: #111827 !important; border-color: rgba(255,255,255,0.12) !important; }
    }
    .card {
      width: 100%;
      max-width: 440px;
      background: #ffffff;
      border: 1px solid rgba(15, 23, 42, 0.1);
      border-radius: 16px;
      padding: 24px;
    }
    h1 { margin: 0 0 8px; font-size: 1.1rem; }
    p { margin: 0; font-size: 0.92rem; line-height: 1.5; color: #64748b; }
  </style>
</head>
<body>
  <main class="card">
    <h1>{{.Title}}</h1>
    <p>{{.Message}}</p>
  </main>
</body>
</html>`))

func (s *Server) handleOAuthProtectedResource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	sub := strings.TrimPrefix(r.URL.Path, "/.well-known/oauth-protected-resource")
	resourcePath := ""
	switch sub {
	case "", "/":
		resourcePath = "/mcp"
	case "/mcp", "/api/mcp":
		resourcePath = sub
	default:
		http.NotFound(w, r)
		return
	}

	origin := auth.RequestOrigin(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 origin + resourcePath,
		"authorization_servers":    []string{origin},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         []string{"mcp"},
	})
}

func (s *Server) handleOAuthAuthorizationServer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	origin := auth.RequestOrigin(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                origin,
		"authorization_endpoint":                origin + "/oauth/authorize",
		"token_endpoint":                        origin + "/oauth/token",
		"client_id_metadata_document_supported": true,
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                      []string{"mcp"},
	})
}

func (s *Server) handleOAuthAuthorize(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleOAuthAuthorizeGet(w, r)
	case http.MethodPost:
		s.handleOAuthAuthorizePost(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleOAuthAuthorizeGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if reqID := strings.TrimSpace(q.Get("req")); reqID != "" {
		pending := s.authMgr.OAuth().GetPendingOAuth(reqID)
		if pending == nil {
			renderOAuthError(w, http.StatusBadRequest, "Authorization Request Expired", "This authorization request is invalid or has expired. Please restart login from your MCP client.")
			return
		}
		user := s.authMgr.GetUserFromSession(r)
		if user == nil {
			renderOAuthError(w, http.StatusUnauthorized, "Authentication Required", "Your login session was not found. Please retry authorization from your MCP client.")
			return
		}
		s.renderOAuthConsent(w, r, pending, user)
		return
	}

	clientID := strings.TrimSpace(q.Get("client_id"))
	redirectURI := strings.TrimSpace(q.Get("redirect_uri"))
	responseType := strings.TrimSpace(q.Get("response_type"))
	codeChallenge := strings.TrimSpace(q.Get("code_challenge"))
	codeChallengeMethod := strings.TrimSpace(q.Get("code_challenge_method"))
	state := q.Get("state")
	scope := strings.TrimSpace(q.Get("scope"))
	resource := strings.TrimSpace(q.Get("resource"))

	client, err := s.authMgr.OAuth().ResolveCIMDClient(r.Context(), clientID)
	if err != nil {
		var oauthErr *auth.OAuthError
		msg := "Invalid client_id metadata document."
		if errors.As(err, &oauthErr) && oauthErr.Description != "" {
			msg = oauthErr.Description
		}
		renderOAuthError(w, http.StatusBadRequest, "Invalid Client", msg)
		return
	}

	if redirectURI == "" || !auth.MatchRedirectURI(client.RedirectURIs, redirectURI) {
		renderOAuthError(w, http.StatusBadRequest, "Invalid Redirect URI", "The requested redirect_uri is not allowed by this client's metadata document.")
		return
	}

	if responseType != "code" {
		redirectOAuthError(w, r, redirectURI, "unsupported_response_type", "response_type must be code", state)
		return
	}
	if codeChallenge == "" || codeChallengeMethod != "S256" {
		redirectOAuthError(w, r, redirectURI, "invalid_request", "PKCE with code_challenge_method=S256 is required", state)
		return
	}
	if resource != "" && !isValidMCPResource(r, resource) {
		redirectOAuthError(w, r, redirectURI, "invalid_target", "resource does not match this DeployStackr MCP server", state)
		return
	}

	if scope == "" {
		scope = "mcp"
	}

	pending := s.authMgr.OAuth().CreatePendingOAuth(auth.OAuthPendingRequest{
		ClientID:      client.ClientID,
		ClientName:    client.ClientName,
		RedirectURI:   redirectURI,
		State:         state,
		Scope:         scope,
		CodeChallenge: codeChallenge,
		Resource:      resource,
	})

	user := s.authMgr.GetUserFromSession(r)
	if user == nil {
		provider := s.authMgr.PrimaryProvider()
		returnTo := "/oauth/authorize?req=" + pending.ID
		loginURL := "/api/auth/login/" + url.PathEscape(provider) + "?return_to=" + url.QueryEscape(returnTo)
		http.Redirect(w, r, loginURL, http.StatusFound)
		return
	}

	s.renderOAuthConsent(w, r, pending, user)
}

func (s *Server) handleOAuthAuthorizePost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		renderOAuthError(w, http.StatusBadRequest, "Invalid Request", "Could not parse authorization form.")
		return
	}

	reqID := strings.TrimSpace(r.FormValue("req"))
	csrf := strings.TrimSpace(r.FormValue("csrf"))
	decision := strings.TrimSpace(r.FormValue("decision"))

	user := s.authMgr.GetUserFromSession(r)
	if user == nil {
		renderOAuthError(w, http.StatusUnauthorized, "Authentication Required", "Your session expired. Please retry authorization from your MCP client.")
		return
	}

	csrfCookie, err := r.Cookie(oauthCSRFCookieName)
	if err != nil || csrf == "" || subtle.ConstantTimeCompare([]byte(csrfCookie.Value), []byte(csrf)) != 1 {
		renderOAuthError(w, http.StatusForbidden, "Invalid CSRF Token", "Authorization confirmation failed security validation. Please retry.")
		return
	}

	pending := s.authMgr.OAuth().ConsumePendingOAuth(reqID)
	if pending == nil || subtle.ConstantTimeCompare([]byte(pending.CSRFToken), []byte(csrf)) != 1 {
		renderOAuthError(w, http.StatusBadRequest, "Authorization Request Expired", "This authorization request is invalid or has already been used.")
		return
	}

	setOAuthCSRFCookie(w, r, "", -1)

	if decision != "approve" {
		redirectOAuthError(w, r, pending.RedirectURI, "access_denied", "user denied access", pending.State)
		return
	}

	code := s.authMgr.OAuth().IssueOAuthCode(pending, user)
	u, err := url.Parse(pending.RedirectURI)
	if err != nil {
		renderOAuthError(w, http.StatusBadRequest, "Invalid Redirect URI", "Could not build redirect response.")
		return
	}
	q := u.Query()
	q.Set("code", code)
	if pending.State != "" {
		q.Set("state", pending.State)
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *Server) handleOAuthToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	params, err := parseOAuthTokenParams(w, r)
	if err != nil {
		writeOAuthTokenError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	grantType := strings.TrimSpace(params["grant_type"])
	var resp *auth.OAuthTokenResponse

	switch grantType {
	case "authorization_code":
		resp, err = s.authMgr.OAuth().ExchangeOAuthCode(
			strings.TrimSpace(params["code"]),
			strings.TrimSpace(params["client_id"]),
			strings.TrimSpace(params["redirect_uri"]),
			strings.TrimSpace(params["code_verifier"]),
			strings.TrimSpace(params["resource"]),
		)
	case "refresh_token":
		resp, err = s.authMgr.OAuth().RefreshOAuthToken(
			strings.TrimSpace(params["refresh_token"]),
			strings.TrimSpace(params["client_id"]),
		)
	default:
		writeOAuthTokenError(w, http.StatusBadRequest, "unsupported_grant_type", "supported grant types: authorization_code, refresh_token")
		return
	}

	if err != nil {
		var oauthErr *auth.OAuthError
		if errors.As(err, &oauthErr) {
			writeOAuthTokenError(w, http.StatusBadRequest, oauthErr.Code, oauthErr.Description)
			return
		}
		writeOAuthTokenError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

func parseOAuthTokenParams(w http.ResponseWriter, r *http.Request) (map[string]string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "application/json") {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		var raw map[string]string
		if err := json.Unmarshal(body, &raw); err != nil {
			return nil, errors.New("invalid JSON token request")
		}
		return raw, nil
	}

	if err := r.ParseForm(); err != nil {
		return nil, errors.New("invalid form-encoded token request")
	}
	out := make(map[string]string, len(r.PostForm))
	for k, vals := range r.PostForm {
		if len(vals) > 0 {
			out[k] = vals[0]
		}
	}
	return out, nil
}

func (s *Server) renderOAuthConsent(w http.ResponseWriter, r *http.Request, pending *auth.OAuthPendingRequest, user *auth.User) {
	setOAuthCSRFCookie(w, r, pending.CSRFToken, 600)
	setSecurityHeaders(w)

	clientHost := pending.ClientID
	if u, err := url.Parse(pending.ClientID); err == nil && u.Host != "" {
		clientHost = u.Host
	}
	redirectHost := pending.RedirectURI
	if u, err := url.Parse(pending.RedirectURI); err == nil && u.Scheme != "" {
		if u.Host != "" {
			redirectHost = u.Scheme + "://" + u.Host
		} else {
			redirectHost = u.Scheme + ":"
		}
	}

	userDisplay := user.Name
	if userDisplay == "" {
		userDisplay = user.Username
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = oauthConsentTmpl.Execute(w, oauthConsentView{
		ReqID:        pending.ID,
		CSRFToken:    pending.CSRFToken,
		ClientName:   pending.ClientName,
		ClientHost:   clientHost,
		RedirectHost: redirectHost,
		Scope:        pending.Scope,
		UserDisplay:  userDisplay,
		UserEmail:    user.Email,
		Provider:     user.Provider,
	})
}

func renderOAuthError(w http.ResponseWriter, status int, title, message string) {
	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = oauthErrorTmpl.Execute(w, oauthErrorView{Title: title, Message: message})
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.Header().Set("Cache-Control", "no-store")
}

func setOAuthCSRFCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     oauthCSRFCookieName,
		Value:    value,
		Path:     "/oauth/authorize",
		HttpOnly: true,
		Secure:   strings.HasPrefix(auth.RequestOrigin(r), "https://"),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
}

func redirectOAuthError(w http.ResponseWriter, r *http.Request, redirectURI, code, desc, state string) {
	u, err := url.Parse(redirectURI)
	if err != nil {
		renderOAuthError(w, http.StatusBadRequest, "Invalid Redirect URI", desc)
		return
	}
	q := u.Query()
	q.Set("error", code)
	if desc != "" {
		q.Set("error_description", desc)
	}
	if state != "" {
		q.Set("state", state)
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func isValidMCPResource(r *http.Request, resource string) bool {
	resURL, err := url.Parse(resource)
	if err != nil || resURL.Scheme == "" || resURL.Host == "" {
		return false
	}
	origin := strings.ToLower(resURL.Scheme + "://" + resURL.Host)
	if origin != strings.ToLower(auth.RequestOrigin(r)) {
		return false
	}
	p := strings.TrimSuffix(resURL.Path, "/")
	return p == "" || p == "/mcp" || p == "/api/mcp"
}

func writeOAuthTokenError(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{
		"error":             code,
		"error_description": desc,
	})
}
