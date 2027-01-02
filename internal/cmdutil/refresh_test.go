package cmdutil

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/credentials"
)

type refreshStore struct{ credential credentials.Credential }

func (s *refreshStore) Get(string) (credentials.Credential, error) { return s.credential, nil }

func (s *refreshStore) Set(_ string, credential credentials.Credential) error {
	s.credential = credential
	return nil
}

func (s *refreshStore) Delete(string) error { return nil }

func TestRefreshSendsTheUserAgent(t *testing.T) {
	agents := map[string]string{}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		agents[request.URL.Path] = request.Header.Get("User-Agent")
		switch request.URL.Path {
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"issuer":                 server.URL,
				"authorization_endpoint": server.URL + "/oauth2/authorize",
				"token_endpoint":         server.URL + "/oauth2/token",
				"scopes_supported":       []string{"api"},
			})
		case "/oauth2/token":
			_, _ = writer.Write([]byte(`{"access_token":"at-2","token_type":"Bearer","expires_in":3600,"refresh_token":"rt-2"}`))
		default:
			_, _ = writer.Write([]byte(`{}`))
		}
	}))
	defer server.Close()
	previous := agentGetenv
	agentGetenv = func(name string) string { return map[string]string{"CLAUDECODE": "1"}[name] }
	defer func() { agentGetenv = previous }()

	expired := credentials.Credential{Kind: credentials.KindOAuth, AccessToken: "at-1", RefreshToken: "rt-1", Issuer: server.URL, ExpiresAt: time.Now().Add(-time.Hour)}
	factory := &app.Factory{HTTPClient: server.Client(), Version: "1.2.3", CredentialStore: &refreshStore{expired}, CredentialLockPath: filepath.Join(t.TempDir(), "credentials.lock")}
	client, err := CredentialClient(factory, server.URL, app.DefaultProfile, expired)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.You(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/.well-known/oauth-authorization-server", "/oauth2/token", "/v1/you"} {
		if got := agents[path]; got != "frbit/1.2.3 agent/claude-code" {
			t.Errorf("%s: User-Agent = %q", path, got)
		}
	}
}
