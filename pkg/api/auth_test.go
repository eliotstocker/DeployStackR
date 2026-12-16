package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"deploystackr/pkg/auth"
	"deploystackr/pkg/config"
)

type stubOAuthProvider struct {
	name                string
	loginRedirectURI    string
	callbackRedirectURI string
}

func (s *stubOAuthProvider) Name() string {
	return s.name
}

func (s *stubOAuthProvider) LoginURL(state, redirectURI string) string {
	s.loginRedirectURI = redirectURI
	vals := url.Values{}
	vals.Set("redirect_uri", redirectURI)
	vals.Set("state", state)
	return "https://github.com/login/oauth/authorize?" + vals.Encode()
}

func (s *stubOAuthProvider) HandleCallback(ctx context.Context, code, redirectURI string) (*auth.User, error) {
	s.callbackRedirectURI = redirectURI
	return &auth.User{
		ID:       "1",
		Username: "alice",
		Name:     "Alice",
		Email:    "alice@example.com",
		Provider: s.name,
	}, nil
}

func TestAuthLoginAndCallbackRedirectURI(t *testing.T) {
	srv := NewServer(&config.Config{}, nil, nil, nil, nil)
	stub := &stubOAuthProvider{name: "github"}
	srv.authMgr.RegisterProvider(stub)

	t.Run("https reverse proxy ignores cross-origin Referer on callback", func(t *testing.T) {
		stub.loginRedirectURI = ""
		stub.callbackRedirectURI = ""

		loginReq := httptest.NewRequest(http.MethodGet, "/api/auth/login/github", nil)
		loginReq.Host = "deploy.example.com"
		loginReq.Header.Set("X-Forwarded-Proto", "https, http")
		loginReq.Header.Set("Referer", "https://deploy.example.com/")
		loginRec := httptest.NewRecorder()
		srv.mux.ServeHTTP(loginRec, loginReq)

		if loginRec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("expected 307 from login, got %d", loginRec.Code)
		}
		wantRedirectURI := "https://deploy.example.com/api/auth/callback/github"
		if stub.loginRedirectURI != wantRedirectURI {
			t.Fatalf("login redirectURI = %q, want %q", stub.loginRedirectURI, wantRedirectURI)
		}

		cbReq := httptest.NewRequest(http.MethodGet, "/api/auth/callback/github?code=abc123&state=state", nil)
		cbReq.Host = "deploy.example.com"
		cbReq.Header.Set("X-Forwarded-Proto", "https, http")
		cbReq.Header.Set("Referer", "https://github.com/")
		cbRec := httptest.NewRecorder()
		srv.mux.ServeHTTP(cbRec, cbReq)

		if cbRec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("expected 307 from callback, got %d", cbRec.Code)
		}
		if stub.callbackRedirectURI != wantRedirectURI {
			t.Fatalf("callback redirectURI = %q, want %q", stub.callbackRedirectURI, wantRedirectURI)
		}
		if loc := cbRec.Header().Get("Location"); loc != "/" {
			t.Fatalf("callback Location = %q, want %q", loc, "/")
		}
	})

	t.Run("X-Forwarded-Host without Referer or return cookie redirects to root", func(t *testing.T) {
		stub.callbackRedirectURI = ""

		cbReq := httptest.NewRequest(http.MethodGet, "/api/auth/callback/github?code=abc123", nil)
		cbReq.Host = "127.0.0.1:8080"
		cbReq.Header.Set("X-Forwarded-Host", "deploy.example.com")
		cbReq.Header.Set("X-Forwarded-Proto", "https")
		cbRec := httptest.NewRecorder()
		srv.mux.ServeHTTP(cbRec, cbReq)

		if cbRec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("expected 307 from callback, got %d", cbRec.Code)
		}
		wantRedirectURI := "https://deploy.example.com/api/auth/callback/github"
		if stub.callbackRedirectURI != wantRedirectURI {
			t.Fatalf("callback redirectURI = %q, want %q", stub.callbackRedirectURI, wantRedirectURI)
		}
		if loc := cbRec.Header().Get("Location"); loc != "/" {
			t.Fatalf("callback Location = %q, want %q", loc, "/")
		}
	})

	t.Run("safe return_to cookie preserved regardless of Referer", func(t *testing.T) {
		cbReq := httptest.NewRequest(http.MethodGet, "/api/auth/callback/github?code=abc123", nil)
		cbReq.Host = "deploy.example.com"
		cbReq.Header.Set("X-Forwarded-Proto", "https")
		cbReq.Header.Set("Referer", "https://github.com/")
		cbReq.AddCookie(&http.Cookie{Name: "deploystackr_return_to", Value: "/billing-service"})
		cbRec := httptest.NewRecorder()
		srv.mux.ServeHTTP(cbRec, cbReq)

		if cbRec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("expected 307 from callback, got %d", cbRec.Code)
		}
		if loc := cbRec.Header().Get("Location"); loc != "/billing-service" {
			t.Fatalf("callback Location = %q, want %q", loc, "/billing-service")
		}
	})
}
