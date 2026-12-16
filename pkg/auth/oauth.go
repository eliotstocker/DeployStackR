package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	OAuthAccessTokenPrefix  = "dsat_"
	OAuthRefreshTokenPrefix = "dsrt_"

	oauthCodeTTL    = 5 * time.Minute
	oauthPendingTTL = 10 * time.Minute
	oauthAccessTTL  = 24 * time.Hour
	oauthRefreshTTL = 30 * 24 * time.Hour

	cimdDefaultTTL   = 5 * time.Minute
	cimdMinTTL       = 1 * time.Minute
	cimdMaxTTL       = 1 * time.Hour
	cimdMaxBodyBytes = 64 << 10
	cimdCacheLimit   = 256
)

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// RequestOrigin determines the public scheme and host for the request without trusting Referer.
func RequestOrigin(r *http.Request) string {
	proto := ""
	if fwdProto := r.Header.Get("X-Forwarded-Proto"); fwdProto != "" {
		first := strings.ToLower(strings.TrimSpace(strings.Split(fwdProto, ",")[0]))
		if first == "https" || first == "http" {
			proto = first
		}
	}
	if proto == "" {
		if r.TLS != nil {
			proto = "https"
		} else {
			proto = "http"
		}
	}

	host := ""
	if fwdHost := r.Header.Get("X-Forwarded-Host"); fwdHost != "" {
		host = strings.TrimSpace(strings.Split(fwdHost, ",")[0])
	}
	if host == "" {
		host = r.Host
	}

	return fmt.Sprintf("%s://%s", proto, host)
}

type CIMDDocument struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name,omitempty"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method,omitempty"`
	GrantTypes              []string `json:"grant_types,omitempty"`
	ResponseTypes           []string `json:"response_types,omitempty"`
}

type OAuthPendingRequest struct {
	ID            string
	ClientID      string
	ClientName    string
	RedirectURI   string
	State         string
	Scope         string
	CodeChallenge string
	Resource      string
	CSRFToken     string
	ExpiresAt     time.Time
}

type OAuthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

type OAuthError struct {
	Code        string
	Description string
	Err         error
}

func (e *OAuthError) Error() string {
	if e.Description != "" {
		return e.Code + ": " + e.Description
	}
	return e.Code
}

func (e *OAuthError) Unwrap() error {
	return e.Err
}

type cimdCacheEntry struct {
	doc       CIMDDocument
	expiresAt time.Time
}

type oauthAuthCode struct {
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	Scope         string
	Resource      string
	User          *User
	ExpiresAt     time.Time
}

type oauthTokenRecord struct {
	ClientID  string
	Scope     string
	Resource  string
	User      *User
	ExpiresAt time.Time
}

type OAuthStore struct {
	mu            sync.RWMutex
	httpClient    *http.Client
	cimdCache     map[string]cimdCacheEntry
	pending       map[string]*OAuthPendingRequest
	codes         map[string]*oauthAuthCode
	accessTokens  map[string]*oauthTokenRecord
	refreshTokens map[string]*oauthTokenRecord
}

func newOAuthStore() *OAuthStore {
	return &OAuthStore{
		httpClient:    newSafeCIMDClient(),
		cimdCache:     make(map[string]cimdCacheEntry),
		pending:       make(map[string]*OAuthPendingRequest),
		codes:         make(map[string]*oauthAuthCode),
		accessTokens:  make(map[string]*oauthTokenRecord),
		refreshTokens: make(map[string]*oauthTokenRecord),
	}
}

// SetCIMDHTTPClient overrides the HTTP client used to fetch CIMD documents (for testing).
func (s *OAuthStore) SetCIMDHTTPClient(c *http.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c == nil {
		s.httpClient = newSafeCIMDClient()
		return
	}
	s.httpClient = c
}

func ValidateCIMDClientID(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, &OAuthError{Code: "invalid_client", Description: "client_id is required"}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, &OAuthError{Code: "invalid_client", Description: "invalid client_id URL", Err: err}
	}
	if u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, &OAuthError{Code: "invalid_client", Description: "client_id must be an https URL without userinfo or fragment"}
	}
	if u.Path == "" || u.Path == "/" {
		return nil, &OAuthError{Code: "invalid_client", Description: "client_id URL must include a non-root path"}
	}
	if hasDotSegment(u.Path) || (u.RawPath != "" && hasDotSegment(u.RawPath)) {
		return nil, &OAuthError{Code: "invalid_client", Description: "client_id URL must not contain dot segments"}
	}
	if addr, err := netip.ParseAddr(u.Hostname()); err == nil && isBlockedIP(addr) {
		return nil, &OAuthError{Code: "invalid_client", Description: "client_id host IP is not permitted"}
	}
	return u, nil
}

func hasDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

func isBlockedIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	return !addr.IsValid() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		cgnatPrefix.Contains(addr)
}

func newSafeCIMDClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			if len(ips) < 1 {
				return nil, errors.New("no IP addresses resolved for CIMD host")
			}
			for _, ip := range ips {
				if isBlockedIP(ip) {
					return nil, fmt.Errorf("blocked IP address %s for CIMD host", ip.String())
				}
			}
			var lastErr error
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func isLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost")
}

func MatchRedirectURI(registered []string, requested string) bool {
	if requested == "" || strings.Contains(requested, "#") {
		return false
	}
	reqURL, err := url.Parse(requested)
	if err != nil || reqURL.Scheme == "" || reqURL.Fragment != "" {
		return false
	}
	scheme := strings.ToLower(reqURL.Scheme)
	if scheme == "javascript" || scheme == "data" || scheme == "vbscript" || scheme == "file" {
		return false
	}

	for _, reg := range registered {
		if reg == requested {
			return true
		}
		regURL, err := url.Parse(reg)
		if err != nil {
			continue
		}
		//RFC 8252 section 7.3 allows dynamic ports on loopback redirects
		if strings.EqualFold(regURL.Scheme, "http") &&
			scheme == "http" &&
			isLoopbackHost(regURL.Hostname()) &&
			strings.EqualFold(regURL.Hostname(), reqURL.Hostname()) &&
			regURL.Path == reqURL.Path &&
			regURL.RawQuery == reqURL.RawQuery {
			return true
		}
	}
	return false
}

func (s *OAuthStore) ResolveCIMDClient(ctx context.Context, clientID string) (*CIMDDocument, error) {
	parsedURL, err := ValidateCIMDClientID(clientID)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	s.mu.RLock()
	if entry, ok := s.cimdCache[clientID]; ok && now.Before(entry.expiresAt) {
		doc := cloneCIMDDocument(entry.doc)
		s.mu.RUnlock()
		return &doc, nil
	}
	client := s.httpClient
	s.mu.RUnlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, clientID, nil)
	if err != nil {
		return nil, &OAuthError{Code: "invalid_client", Description: "failed to build CIMD request", Err: err}
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, &OAuthError{Code: "invalid_client", Description: "failed to fetch client metadata document", Err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &OAuthError{Code: "invalid_client", Description: fmt.Sprintf("client metadata document returned HTTP %d", resp.StatusCode)}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, cimdMaxBodyBytes+1))
	if err != nil {
		return nil, &OAuthError{Code: "invalid_client", Description: "failed to read client metadata document", Err: err}
	}
	if len(body) > cimdMaxBodyBytes {
		return nil, &OAuthError{Code: "invalid_client", Description: "client metadata document exceeds maximum size"}
	}

	var doc CIMDDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, &OAuthError{Code: "invalid_client", Description: "invalid client metadata JSON", Err: err}
	}
	if doc.ClientID != clientID {
		return nil, &OAuthError{Code: "invalid_client", Description: "client_id in metadata document does not match requested client_id"}
	}
	if len(doc.RedirectURIs) < 1 {
		return nil, &OAuthError{Code: "invalid_client", Description: "client metadata document must declare at least one redirect_uri"}
	}
	if doc.TokenEndpointAuthMethod != "" && doc.TokenEndpointAuthMethod != "none" {
		return nil, &OAuthError{Code: "invalid_client", Description: "unsupported token_endpoint_auth_method in client metadata"}
	}
	if strings.TrimSpace(doc.ClientName) == "" {
		doc.ClientName = parsedURL.Host
	}

	ttl, cacheable := parseCIMDCacheTTL(resp.Header.Get("Cache-Control"))
	if cacheable {
		s.mu.Lock()
		now = time.Now()
		for k, entry := range s.cimdCache {
			if !now.Before(entry.expiresAt) {
				delete(s.cimdCache, k)
			}
		}
		if len(s.cimdCache) >= cimdCacheLimit {
			for k := range s.cimdCache {
				delete(s.cimdCache, k)
				if len(s.cimdCache) < cimdCacheLimit {
					break
				}
			}
		}
		s.cimdCache[clientID] = cimdCacheEntry{
			doc:       cloneCIMDDocument(doc),
			expiresAt: now.Add(ttl),
		}
		s.mu.Unlock()
	}

	out := cloneCIMDDocument(doc)
	return &out, nil
}

func parseCIMDCacheTTL(header string) (time.Duration, bool) {
	if header == "" {
		return cimdDefaultTTL, true
	}
	ttl := cimdDefaultTTL
	for _, part := range strings.Split(header, ",") {
		directive := strings.ToLower(strings.TrimSpace(part))
		if directive == "no-store" {
			return 0, false
		}
		if strings.HasPrefix(directive, "max-age=") {
			raw := strings.TrimPrefix(directive, "max-age=")
			raw = strings.Trim(raw, "\"")
			if secs, err := strconv.Atoi(raw); err == nil {
				if secs <= 0 {
					return 0, false
				}
				ttl = time.Duration(secs) * time.Second
				if ttl < cimdMinTTL {
					ttl = cimdMinTTL
				} else if ttl > cimdMaxTTL {
					ttl = cimdMaxTTL
				}
			}
		}
	}
	return ttl, true
}

func cloneCIMDDocument(doc CIMDDocument) CIMDDocument {
	out := doc
	if doc.RedirectURIs != nil {
		out.RedirectURIs = append([]string(nil), doc.RedirectURIs...)
	}
	if doc.GrantTypes != nil {
		out.GrantTypes = append([]string(nil), doc.GrantTypes...)
	}
	if doc.ResponseTypes != nil {
		out.ResponseTypes = append([]string(nil), doc.ResponseTypes...)
	}
	return out
}

func (s *OAuthStore) CreatePendingOAuth(req OAuthPendingRequest) *OAuthPendingRequest {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	for id, existing := range s.pending {
		if !now.Before(existing.ExpiresAt) {
			delete(s.pending, id)
		}
	}

	req.ID = randomHex(24)
	req.CSRFToken = randomHex(24)
	req.ExpiresAt = now.Add(oauthPendingTTL)

	stored := req
	s.pending[req.ID] = &stored
	copyOut := stored
	return &copyOut
}

func (s *OAuthStore) GetPendingOAuth(id string) *OAuthPendingRequest {
	s.mu.RLock()
	defer s.mu.RUnlock()

	p, ok := s.pending[id]
	if !ok || !time.Now().Before(p.ExpiresAt) {
		return nil
	}
	copyOut := *p
	return &copyOut
}

func (s *OAuthStore) ConsumePendingOAuth(id string) *OAuthPendingRequest {
	s.mu.Lock()
	defer s.mu.Unlock()

	p, ok := s.pending[id]
	if !ok {
		return nil
	}
	delete(s.pending, id)
	if !time.Now().Before(p.ExpiresAt) {
		return nil
	}
	copyOut := *p
	return &copyOut
}

func (s *OAuthStore) IssueOAuthCode(pending *OAuthPendingRequest, user *User) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	for k, existing := range s.codes {
		if !now.Before(existing.ExpiresAt) {
			delete(s.codes, k)
		}
	}

	code := randomHex(24)
	s.codes[code] = &oauthAuthCode{
		ClientID:      pending.ClientID,
		RedirectURI:   pending.RedirectURI,
		CodeChallenge: pending.CodeChallenge,
		Scope:         pending.Scope,
		Resource:      pending.Resource,
		User:          cloneUser(user),
		ExpiresAt:     now.Add(oauthCodeTTL),
	}
	return code
}

func (s *OAuthStore) ExchangeOAuthCode(code, clientID, redirectURI, codeVerifier, resource string) (*OAuthTokenResponse, error) {
	if code == "" || clientID == "" || redirectURI == "" || codeVerifier == "" {
		return nil, &OAuthError{Code: "invalid_request", Description: "code, client_id, redirect_uri, and code_verifier are required"}
	}

	s.mu.Lock()
	rec, ok := s.codes[code]
	if ok {
		//single-use code even if validation fails
		delete(s.codes, code)
	}
	s.mu.Unlock()

	now := time.Now()
	if !ok || !now.Before(rec.ExpiresAt) {
		return nil, &OAuthError{Code: "invalid_grant", Description: "authorization code is invalid or expired"}
	}
	if rec.ClientID != clientID {
		return nil, &OAuthError{Code: "invalid_grant", Description: "client_id does not match authorization code"}
	}
	if rec.RedirectURI != redirectURI {
		return nil, &OAuthError{Code: "invalid_grant", Description: "redirect_uri does not match authorization request"}
	}
	if resource != "" && rec.Resource != "" && resource != rec.Resource {
		return nil, &OAuthError{Code: "invalid_grant", Description: "resource does not match authorization request"}
	}
	if !verifyPKCES256(codeVerifier, rec.CodeChallenge) {
		return nil, &OAuthError{Code: "invalid_grant", Description: "PKCE code_verifier verification failed"}
	}

	return s.mintTokenPair(rec.ClientID, rec.Scope, rec.Resource, rec.User), nil
}

func (s *OAuthStore) RefreshOAuthToken(refreshToken, clientID string) (*OAuthTokenResponse, error) {
	if refreshToken == "" {
		return nil, &OAuthError{Code: "invalid_request", Description: "refresh_token is required"}
	}

	s.mu.Lock()
	rec, ok := s.refreshTokens[refreshToken]
	if ok {
		//rotate refresh token on every use
		delete(s.refreshTokens, refreshToken)
	}
	s.mu.Unlock()

	if !ok || !time.Now().Before(rec.ExpiresAt) {
		return nil, &OAuthError{Code: "invalid_grant", Description: "refresh token is invalid or expired"}
	}
	if clientID != "" && rec.ClientID != clientID {
		return nil, &OAuthError{Code: "invalid_grant", Description: "client_id does not match refresh token"}
	}

	return s.mintTokenPair(rec.ClientID, rec.Scope, rec.Resource, rec.User), nil
}

func (s *OAuthStore) ResolveAccessToken(token string) *User {
	if !strings.HasPrefix(token, OAuthAccessTokenPrefix) {
		return nil
	}

	s.mu.RLock()
	rec, ok := s.accessTokens[token]
	s.mu.RUnlock()

	if !ok || !time.Now().Before(rec.ExpiresAt) {
		return nil
	}
	return cloneUser(rec.User)
}

func (s *OAuthStore) mintTokenPair(clientID, scope, resource string, user *User) *OAuthTokenResponse {
	now := time.Now()
	accessToken := OAuthAccessTokenPrefix + randomHex(32)
	refreshToken := OAuthRefreshTokenPrefix + randomHex(32)

	u := cloneUser(user)
	s.mu.Lock()
	for k, existing := range s.accessTokens {
		if !now.Before(existing.ExpiresAt) {
			delete(s.accessTokens, k)
		}
	}
	for k, existing := range s.refreshTokens {
		if !now.Before(existing.ExpiresAt) {
			delete(s.refreshTokens, k)
		}
	}
	s.accessTokens[accessToken] = &oauthTokenRecord{
		ClientID:  clientID,
		Scope:     scope,
		Resource:  resource,
		User:      u,
		ExpiresAt: now.Add(oauthAccessTTL),
	}
	s.refreshTokens[refreshToken] = &oauthTokenRecord{
		ClientID:  clientID,
		Scope:     scope,
		Resource:  resource,
		User:      u,
		ExpiresAt: now.Add(oauthRefreshTTL),
	}
	s.mu.Unlock()

	return &OAuthTokenResponse{
		AccessToken:  accessToken,
		TokenType:    "Bearer",
		ExpiresIn:    int64(oauthAccessTTL.Seconds()),
		RefreshToken: refreshToken,
		Scope:        scope,
	}
}

func verifyPKCES256(verifier, expectedChallenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 || expectedChallenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(expectedChallenge)) == 1
}

func randomHex(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func cloneUser(u *User) *User {
	if u == nil {
		return nil
	}
	cp := *u
	if u.Teams != nil {
		cp.Teams = append([]string(nil), u.Teams...)
	}
	if u.Groups != nil {
		cp.Groups = append([]string(nil), u.Groups...)
	}
	if u.DeployRepos != nil {
		cp.DeployRepos = append([]string(nil), u.DeployRepos...)
	}
	if u.Repos != nil {
		cp.Repos = make(map[string]string, len(u.Repos))
		for k, v := range u.Repos {
			cp.Repos[k] = v
		}
	}
	return &cp
}
