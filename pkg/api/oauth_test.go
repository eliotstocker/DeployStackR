package api

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"deploystackr/pkg/auth"
	"deploystackr/pkg/config"
	"deploystackr/pkg/deployer"
	"deploystackr/pkg/indexer"
	"deploystackr/pkg/store"
)

func newOAuthTestServer(t *testing.T, authCfg *config.AuthConfig, services map[string]*config.ServiceConfig) *Server {
	t.Helper()
	mockFS := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte("<!doctype html><html><body>DeployStackr Portal</body></html>"),
		},
	}
	cfg := &config.Config{
		Version:  "1",
		Auth:     authCfg,
		Services: services,
	}
	memStore := store.NewMemoryStore()
	scratchDir := t.TempDir()
	idx, err := indexer.NewIndexer(cfg, memStore, scratchDir)
	if err != nil {
		t.Fatalf("NewIndexer failed: %v", err)
	}
	dep := deployer.NewManager(cfg, memStore, idx, scratchDir)
	return NewServer(cfg, memStore, idx, dep, mockFS)
}

func pkceS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func startMockCIMDServer(t *testing.T, clientID string, redirectURIs []string) (*httptest.Server, *http.Client) {
	t.Helper()
	cimdSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "max-age=300")
		_ = json.NewEncoder(w).Encode(auth.CIMDDocument{
			ClientID:                clientID,
			ClientName:              "Test MCP Client",
			RedirectURIs:            redirectURIs,
			TokenEndpointAuthMethod: "none",
			GrantTypes:              []string{"authorization_code", "refresh_token"},
			ResponseTypes:           []string{"code"},
		})
	}))
	t.Cleanup(cimdSrv.Close)

	targetAddr := cimdSrv.Listener.Addr().String()
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, network, targetAddr)
			},
		},
	}
	return cimdSrv, client
}

func extractInputValue(htmlBody, name string) string {
	re := regexp.MustCompile(`name="` + regexp.QuoteMeta(name) + `" value="([^"]+)"`)
	m := re.FindStringSubmatch(htmlBody)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func assertListServicesCanDeploy(t *testing.T, body []byte, want bool) {
	t.Helper()
	var rpc struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		t.Fatalf("decode rpc response: %v (%s)", err, string(body))
	}
	if len(rpc.Result.Content) < 1 {
		t.Fatalf("missing tool content: %s", string(body))
	}
	var payload struct {
		Services []struct {
			Environments []struct {
				CanDeploy bool `json:"can_deploy"`
			} `json:"environments"`
		} `json:"services"`
	}
	if err := json.Unmarshal([]byte(rpc.Result.Content[0].Text), &payload); err != nil {
		t.Fatalf("decode list_services payload: %v (%s)", err, rpc.Result.Content[0].Text)
	}
	if len(payload.Services) < 1 || len(payload.Services[0].Environments) < 1 {
		t.Fatalf("unexpected list_services payload: %s", rpc.Result.Content[0].Text)
	}
	if payload.Services[0].Environments[0].CanDeploy != want {
		t.Fatalf("can_deploy = %v, want %v (%s)", payload.Services[0].Environments[0].CanDeploy, want, rpc.Result.Content[0].Text)
	}
}

func TestOAuthDiscoveryAndSPAExclusion(t *testing.T) {
	srv := newOAuthTestServer(t, &config.AuthConfig{
		Provider: "google",
		Google:   &config.OAuthProviderConfig{ClientID: "g-id", ClientSecret: "g-sec"},
	}, map[string]*config.ServiceConfig{})

	for _, tc := range []struct {
		path         string
		wantResource string
	}{
		{"/.well-known/oauth-protected-resource", "https://deploy.example.com/mcp"},
		{"/.well-known/oauth-protected-resource/mcp", "https://deploy.example.com/mcp"},
		{"/.well-known/oauth-protected-resource/api/mcp", "https://deploy.example.com/api/mcp"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Host = "deploy.example.com"
		req.Header.Set("X-Forwarded-Proto", "https")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, body=%s", tc.path, rec.Code, rec.Body.String())
		}
		var meta map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
			t.Fatalf("decode %s: %v", tc.path, err)
		}
		if meta["resource"] != tc.wantResource {
			t.Errorf("%s resource = %v, want %s", tc.path, meta["resource"], tc.wantResource)
		}
	}

	asReq := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
	asReq.Host = "deploy.example.com"
	asReq.Header.Set("X-Forwarded-Proto", "https")
	asRec := httptest.NewRecorder()
	srv.ServeHTTP(asRec, asReq)
	if asRec.Code != http.StatusOK {
		t.Fatalf("GET oauth-authorization-server = %d", asRec.Code)
	}
	var asMeta map[string]any
	if err := json.Unmarshal(asRec.Body.Bytes(), &asMeta); err != nil {
		t.Fatalf("decode oauth-authorization-server: %v", err)
	}
	if asMeta["client_id_metadata_document_supported"] != true {
		t.Fatalf("expected client_id_metadata_document_supported=true, got %v", asMeta["client_id_metadata_document_supported"])
	}
	if _, hasReg := asMeta["registration_endpoint"]; hasReg {
		t.Fatalf("expected no registration_endpoint for CIMD-only server, got %v", asMeta["registration_endpoint"])
	}

	unknownReq := httptest.NewRequest(http.MethodGet, "/.well-known/foo", nil)
	unknownRec := httptest.NewRecorder()
	srv.ServeHTTP(unknownRec, unknownReq)
	if unknownRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on /.well-known/foo, got %d", unknownRec.Code)
	}
}

func TestCIMDSSRFAndLoopbackPortMatching(t *testing.T) {
	srv := newOAuthTestServer(t, &config.AuthConfig{
		Provider: "google",
		Google:   &config.OAuthProviderConfig{ClientID: "g-id", ClientSecret: "g-sec"},
	}, map[string]*config.ServiceConfig{})

	blockedIDs := []string{
		"http://client.example.com/oauth/client.json",
		"https://client.example.com/",
		"https://client.example.com",
		"https://client.example.com/a/../b/client.json",
		"https://127.0.0.1/client.json",
		"https://169.254.169.254/latest/meta-data",
		"https://10.0.0.1/client.json",
		"https://[::1]/client.json",
	}
	for _, cid := range blockedIDs {
		if _, err := srv.authMgr.OAuth().ResolveCIMDClient(context.Background(), cid); err == nil {
			t.Errorf("expected CIMD rejection for %q", cid)
		}
	}

	registered := []string{"http://127.0.0.1/callback", "http://localhost/callback"}
	if !auth.MatchRedirectURI(registered, "http://127.0.0.1:54321/callback") {
		t.Errorf("expected dynamic port on 127.0.0.1 to match")
	}
	if !auth.MatchRedirectURI(registered, "http://localhost:9999/callback") {
		t.Errorf("expected dynamic port on localhost to match")
	}
	if auth.MatchRedirectURI(registered, "http://127.0.0.1:54321/other") {
		t.Errorf("expected mismatched path on 127.0.0.1 to fail")
	}
	if auth.MatchRedirectURI(registered, "http://evil.example.com:54321/callback") {
		t.Errorf("expected non-loopback host to fail")
	}
}

func TestGoogleMCPOAuthEndToEnd(t *testing.T) {
	clientID := "https://client.example.test/oauth/client-metadata.json"
	redirectURI := "http://127.0.0.1:54321/callback"
	_, cimdHTTPClient := startMockCIMDServer(t, clientID, []string{"http://127.0.0.1/callback"})

	srv := newOAuthTestServer(t, &config.AuthConfig{
		Provider: "google",
		Google:   &config.OAuthProviderConfig{ClientID: "g-id", ClientSecret: "g-sec"},
	}, map[string]*config.ServiceConfig{
		"billing-service": {
			DisplayName: "Billing Service",
			Context:     config.ContextConfig{Repo: "org/billing-service"},
			Permissions: &config.ServicePermissions{
				GoogleGroups: []string{"all@acme.dev"},
			},
			Environments: map[string]*config.EnvironmentConfig{
				"production": {Branch: "main"},
			},
		},
	})
	srv.authMgr.OAuth().SetCIMDHTTPClient(cimdHTTPClient)

	//1. Unauthenticated POST /mcp returns 401 with WWW-Authenticate resource_metadata
	unauthReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	unauthReq.Host = "deploy.example.com"
	unauthReq.Header.Set("X-Forwarded-Proto", "https")
	unauthRec := httptest.NewRecorder()
	srv.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated /mcp, got %d", unauthRec.Code)
	}
	wwwAuth := unauthRec.Header().Get("WWW-Authenticate")
	if !strings.Contains(wwwAuth, `resource_metadata="https://deploy.example.com/.well-known/oauth-protected-resource/mcp"`) {
		t.Fatalf("unexpected WWW-Authenticate header: %s", wwwAuth)
	}

	//2. Authorize without session redirects to /api/auth/login/google?return_to=...
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk-12345"
	authURL := "/oauth/authorize?client_id=" + url.QueryEscape(clientID) +
		"&redirect_uri=" + url.QueryEscape(redirectURI) +
		"&response_type=code&code_challenge=" + url.QueryEscape(pkceS256(verifier)) +
		"&code_challenge_method=S256&state=xyz123"
	authReq := httptest.NewRequest(http.MethodGet, authURL, nil)
	authRec := httptest.NewRecorder()
	srv.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusFound {
		t.Fatalf("expected 302 to login, got %d: %s", authRec.Code, authRec.Body.String())
	}
	loginLoc := authRec.Header().Get("Location")
	if !strings.HasPrefix(loginLoc, "/api/auth/login/google?return_to=") {
		t.Fatalf("unexpected login redirect: %s", loginLoc)
	}
	parsedLogin, _ := url.Parse(loginLoc)
	returnTo := parsedLogin.Query().Get("return_to")

	//3. Signed-in Google user lands back on return_to consent screen
	_, sessionCookieVal := srv.authMgr.CreateSession(&auth.User{
		ID:       "google:123",
		Username: "alice",
		Name:     "Alice Smith",
		Email:    "alice@acme.dev",
		Provider: "google",
		Groups:   []string{"all@acme.dev", "team@acme.dev"},
	})

	consentReq := httptest.NewRequest(http.MethodGet, returnTo, nil)
	consentReq.AddCookie(&http.Cookie{Name: "deploystackr_session", Value: sessionCookieVal})
	consentRec := httptest.NewRecorder()
	srv.ServeHTTP(consentRec, consentReq)
	if consentRec.Code != http.StatusOK {
		t.Fatalf("expected 200 consent page, got %d: %s", consentRec.Code, consentRec.Body.String())
	}
	if consentRec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("expected X-Frame-Options: DENY")
	}
	bodyStr := consentRec.Body.String()
	if !strings.Contains(bodyStr, "Test MCP Client") || !strings.Contains(bodyStr, "alice@acme.dev") {
		t.Fatalf("consent page missing client or user info: %s", bodyStr)
	}
	csrfToken := extractInputValue(bodyStr, "csrf")
	reqID := extractInputValue(bodyStr, "req")
	if csrfToken == "" || reqID == "" {
		t.Fatalf("missing csrf or req hidden inputs in consent HTML")
	}

	var csrfCookie *http.Cookie
	for _, c := range consentRec.Result().Cookies() {
		if c.Name == oauthCSRFCookieName {
			csrfCookie = c
		}
	}
	if csrfCookie == nil {
		t.Fatalf("expected CSRF cookie on consent response")
	}

	//4. Approve consent and exchange with wrong PKCE verifier (single-use check)
	approveForm := url.Values{"req": {reqID}, "csrf": {csrfToken}, "decision": {"approve"}}
	approveReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(approveForm.Encode()))
	approveReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	approveReq.AddCookie(&http.Cookie{Name: "deploystackr_session", Value: sessionCookieVal})
	approveReq.AddCookie(csrfCookie)
	approveRec := httptest.NewRecorder()
	srv.ServeHTTP(approveRec, approveReq)
	if approveRec.Code != http.StatusFound {
		t.Fatalf("expected 302 callback redirect, got %d: %s", approveRec.Code, approveRec.Body.String())
	}
	cbURL, _ := url.Parse(approveRec.Header().Get("Location"))
	badCode := cbURL.Query().Get("code")
	if badCode == "" || cbURL.Query().Get("state") != "xyz123" {
		t.Fatalf("unexpected callback URL: %s", cbURL.String())
	}

	badTokForm := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {badCode},
		"client_id":     {clientID},
		"redirect_uri":  {redirectURI},
		"code_verifier": {"wrong-verifier-value-that-is-at-least-43-characters-long"},
	}
	badTokReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(badTokForm.Encode()))
	badTokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badTokRec := httptest.NewRecorder()
	srv.ServeHTTP(badTokRec, badTokReq)
	if badTokRec.Code != http.StatusBadRequest || !strings.Contains(badTokRec.Body.String(), "invalid_grant") {
		t.Fatalf("expected 400 invalid_grant on bad PKCE, got %d: %s", badTokRec.Code, badTokRec.Body.String())
	}

	//Replay of same code with valid verifier must also fail
	replayForm := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {badCode},
		"client_id":     {clientID},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	replayReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(replayForm.Encode()))
	replayReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	replayRec := httptest.NewRecorder()
	srv.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusBadRequest {
		t.Fatalf("expected consumed code replay to fail, got %d", replayRec.Code)
	}

	//5. Full valid flow while already signed in
	auth2Req := httptest.NewRequest(http.MethodGet, authURL, nil)
	auth2Req.AddCookie(&http.Cookie{Name: "deploystackr_session", Value: sessionCookieVal})
	auth2Rec := httptest.NewRecorder()
	srv.ServeHTTP(auth2Rec, auth2Req)
	if auth2Rec.Code != http.StatusOK {
		t.Fatalf("expected direct consent page when signed in, got %d", auth2Rec.Code)
	}
	reqID2 := extractInputValue(auth2Rec.Body.String(), "req")
	csrf2 := extractInputValue(auth2Rec.Body.String(), "csrf")
	var csrfCookie2 *http.Cookie
	for _, c := range auth2Rec.Result().Cookies() {
		if c.Name == oauthCSRFCookieName {
			csrfCookie2 = c
		}
	}

	approve2Req := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(url.Values{"req": {reqID2}, "csrf": {csrf2}, "decision": {"approve"}}.Encode()))
	approve2Req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	approve2Req.AddCookie(&http.Cookie{Name: "deploystackr_session", Value: sessionCookieVal})
	approve2Req.AddCookie(csrfCookie2)
	approve2Rec := httptest.NewRecorder()
	srv.ServeHTTP(approve2Rec, approve2Req)
	cbURL2, _ := url.Parse(approve2Rec.Header().Get("Location"))
	goodCode := cbURL2.Query().Get("code")

	tokForm := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {goodCode},
		"client_id":     {clientID},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	tokReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokForm.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokRec := httptest.NewRecorder()
	srv.ServeHTTP(tokRec, tokReq)
	if tokRec.Code != http.StatusOK {
		t.Fatalf("expected 200 token response, got %d: %s", tokRec.Code, tokRec.Body.String())
	}
	var tokResp auth.OAuthTokenResponse
	if err := json.Unmarshal(tokRec.Body.Bytes(), &tokResp); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if !strings.HasPrefix(tokResp.AccessToken, auth.OAuthAccessTokenPrefix) || !strings.HasPrefix(tokResp.RefreshToken, auth.OAuthRefreshTokenPrefix) {
		t.Fatalf("unexpected token prefixes: %+v", tokResp)
	}

	//6. Authenticated MCP call with Google OAuth token shows can_deploy=true
	mcpReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_services","arguments":{}}}`))
	mcpReq.Header.Set("Authorization", "Bearer "+tokResp.AccessToken)
	mcpRec := httptest.NewRecorder()
	srv.ServeHTTP(mcpRec, mcpReq)
	if mcpRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on list_services, got %d: %s", mcpRec.Code, mcpRec.Body.String())
	}
	assertListServicesCanDeploy(t, mcpRec.Body.Bytes(), true)

	//7. Refresh token rotation
	refForm := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokResp.RefreshToken},
		"client_id":     {clientID},
	}
	refReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(refForm.Encode()))
	refReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	refRec := httptest.NewRecorder()
	srv.ServeHTTP(refRec, refReq)
	if refRec.Code != http.StatusOK {
		t.Fatalf("expected 200 refresh response, got %d: %s", refRec.Code, refRec.Body.String())
	}
	var refResp auth.OAuthTokenResponse
	_ = json.Unmarshal(refRec.Body.Bytes(), &refResp)
	if refResp.AccessToken == "" || refResp.RefreshToken == tokResp.RefreshToken {
		t.Fatalf("expected rotated tokens on refresh, got %+v", refResp)
	}

	//Old refresh token must be rejected
	oldRefReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(refForm.Encode()))
	oldRefReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	oldRefRec := httptest.NewRecorder()
	srv.ServeHTTP(oldRefRec, oldRefReq)
	if oldRefRec.Code != http.StatusBadRequest {
		t.Fatalf("expected old refresh token reuse to fail, got %d", oldRefRec.Code)
	}

	//New access token works on /mcp
	mcp2Req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"initialize"}`))
	mcp2Req.Header.Set("Authorization", "Bearer "+refResp.AccessToken)
	mcp2Rec := httptest.NewRecorder()
	srv.ServeHTTP(mcp2Rec, mcp2Req)
	if mcp2Rec.Code != http.StatusOK {
		t.Fatalf("expected new access token to work, got %d", mcp2Rec.Code)
	}

	//8. Stale dsat_ token returns 401 with invalid_token
	staleReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":4,"method":"initialize"}`))
	staleReq.Header.Set("Authorization", "Bearer dsat_nonexistenttoken")
	staleRec := httptest.NewRecorder()
	srv.ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusUnauthorized || !strings.Contains(staleRec.Header().Get("WWW-Authenticate"), `error="invalid_token"`) {
		t.Fatalf("expected 401 invalid_token for stale dsat_, got %d (%s)", staleRec.Code, staleRec.Header().Get("WWW-Authenticate"))
	}

	//9. Google auth rejects GitHub PAT on /mcp
	srv.authMgr.CacheUserToken("ghp_dummy", &auth.User{ID: "github:1", Username: "gh"}, time.Hour)
	patReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":5,"method":"initialize"}`))
	patReq.Header.Set("Authorization", "Bearer ghp_dummy")
	patRec := httptest.NewRecorder()
	srv.ServeHTTP(patRec, patReq)
	if patRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for GitHub PAT when Google auth is active, got %d", patRec.Code)
	}

	//10. Deny flow redirects with access_denied
	auth3Req := httptest.NewRequest(http.MethodGet, authURL, nil)
	auth3Req.AddCookie(&http.Cookie{Name: "deploystackr_session", Value: sessionCookieVal})
	auth3Rec := httptest.NewRecorder()
	srv.ServeHTTP(auth3Rec, auth3Req)
	reqID3 := extractInputValue(auth3Rec.Body.String(), "req")
	csrf3 := extractInputValue(auth3Rec.Body.String(), "csrf")
	var csrfCookie3 *http.Cookie
	for _, c := range auth3Rec.Result().Cookies() {
		if c.Name == oauthCSRFCookieName {
			csrfCookie3 = c
		}
	}
	denyReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(url.Values{"req": {reqID3}, "csrf": {csrf3}, "decision": {"deny"}}.Encode()))
	denyReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	denyReq.AddCookie(&http.Cookie{Name: "deploystackr_session", Value: sessionCookieVal})
	denyReq.AddCookie(csrfCookie3)
	denyRec := httptest.NewRecorder()
	srv.ServeHTTP(denyRec, denyReq)
	if denyRec.Code != http.StatusFound || !strings.Contains(denyRec.Header().Get("Location"), "error=access_denied") {
		t.Fatalf("expected access_denied redirect, got %d (%s)", denyRec.Code, denyRec.Header().Get("Location"))
	}
}

func TestGitHubAuthSupportsPATAlongsideOAuth(t *testing.T) {
	srv := newOAuthTestServer(t, &config.AuthConfig{
		Provider: "github",
		GitHub:   &config.OAuthProviderConfig{ClientID: "gh-id", ClientSecret: "gh-sec"},
	}, map[string]*config.ServiceConfig{
		"api-svc": {
			Permissions: &config.ServicePermissions{GitHubTeams: []string{"org/devops"}},
			Environments: map[string]*config.EnvironmentConfig{
				"prod": {Branch: "main"},
			},
		},
	})

	if !srv.authMgr.MCPOAuthEnabled() {
		t.Fatalf("expected MCPOAuthEnabled=true for GitHub provider")
	}

	//Unauthenticated POST /mcp returns 401 challenge
	unauthReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	unauthRec := httptest.NewRecorder()
	srv.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when unauthenticated on GitHub provider, got %d", unauthRec.Code)
	}

	//Valid GitHub PAT continues working
	srv.authMgr.CacheUserToken("ghp_valid_pat", &auth.User{
		ID:       "github:42",
		Username: "octocat",
		Provider: "github",
		Teams:    []string{"org/devops"},
	}, time.Hour)
	patReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_services","arguments":{}}}`))
	patReq.Header.Set("Authorization", "Bearer ghp_valid_pat")
	patRec := httptest.NewRecorder()
	srv.ServeHTTP(patRec, patReq)
	if patRec.Code != http.StatusOK {
		t.Fatalf("expected GitHub PAT to succeed on /mcp, got %d: %s", patRec.Code, patRec.Body.String())
	}
	assertListServicesCanDeploy(t, patRec.Body.Bytes(), true)
}
