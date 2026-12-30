package apps

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fortrabbit/frbit-cli/internal/api"
	"github.com/spf13/cobra"
)

func youClient(t *testing.T, you string) *api.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/you" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(you))
	}))
	t.Cleanup(server.Close)
	client, err := api.NewClient(server.URL, "test-token", server.Client(), "frbit/test")
	if err != nil {
		t.Fatal(err)
	}
	return client
}

const (
	notInstalled  = `{"publicId":"pe-abc123","gitAppInstalled":false,"gitInstallationAccounts":[]}`
	installedAda  = `{"publicId":"pe-abc123","gitAppInstalled":true,"gitInstallationAccounts":["ada"]}`
	installedAcme = `{"publicId":"pe-abc123","gitAppInstalled":true,"gitInstallationAccounts":["ada","Acme"]}`
)

func TestGitAppHint(t *testing.T) {
	cases := []struct {
		you, repository, want string
	}{
		{notInstalled, "", "install the fortrabbit GitHub App, then connect a repository.\n  frbit git install"},
		{installedAda, "", ""},
		{notInstalled, "acme/site", "needs the fortrabbit GitHub App on acme. Install it:\n  frbit git install"},
		{installedAda, "acme/site", "Install it:\n  frbit git install --add"},
		{installedAcme, "acme/site", "can't access acme/site. Grant it access to the repository on GitHub: \"Manage on GitHub\" in\n  https://dash.example/you/git-apps"},
	}
	for _, tc := range cases {
		cmd := &cobra.Command{}
		cmd.SetContext(t.Context())
		hint := gitAppHint(cmd, youClient(t, tc.you), tc.repository, func() (string, error) { return "https://dash.example", nil })
		if (tc.want == "") != (hint == "") || !strings.Contains(hint, tc.want) {
			t.Fatalf("you=%s repository=%q hint = %q", tc.you, tc.repository, hint)
		}
	}
}

func TestRepositoryRefusedOnlyForTheRepository(t *testing.T) {
	cases := map[error]bool{
		&api.HTTPError{Status: http.StatusUnprocessableEntity, Message: "git: Cannot access or handle this repository."}: true,
		&api.HTTPError{Status: http.StatusUnprocessableEntity, Message: "Unprocessable Content\n  git: Cannot access or handle this repository.", Problem: &api.Problem{Title: "Unprocessable Content", Violations: []api.Violation{{PropertyPath: "git", Message: "Cannot access or handle this repository."}}}}: true,
		&api.HTTPError{Status: http.StatusUnprocessableEntity, Message: "Unprocessable Content\n  name: Taken.", Problem: &api.Problem{Title: "Unprocessable Content", Violations: []api.Violation{{PropertyPath: "name", Message: "Taken."}}}}:                                                                   false,
		&api.HTTPError{Status: http.StatusUnprocessableEntity, Message: `git: No git installation found for "acme".`}:                                                                                                                                                                                             true,
		&api.HTTPError{Status: http.StatusConflict, Message: "The fortrabbit GitHub App is not installed."}:                                                                                                                                                                                                       true,
		&api.HTTPError{Status: http.StatusConflict, Message: "GitHub is not connected. Install the GitHub App: https://dash.example/git/connect"}:                                                                                                                                                                 true,
		&api.HTTPError{Status: http.StatusUnprocessableEntity, Message: `region: Unknown region "mars".`}:                                                                                                                                                                                                         false,
		&api.HTTPError{Status: http.StatusNotFound, Message: "Team not found."}:                                                                                                                                                                                                                                   false,
		&api.HTTPError{Status: http.StatusConflict, Message: "The name is taken."}:                                                                                                                                                                                                                                false,
		errors.New("network"): false,
	}
	for err, want := range cases {
		if got := repositoryRefused(err); got != want {
			t.Errorf("repositoryRefused(%v) = %v", err, got)
		}
	}
}

func TestPayloadRepositoryReadsFlagsAndFile(t *testing.T) {
	cases := map[string]any{
		"acme/site": map[string]any{"initialEnvironment": map[string]any{"deployment": map[string]any{"git": map[string]any{"repository": "acme/site", "branch": "main"}}}},
		"":          map[string]any{"name": "site", "initialEnvironment": nil},
		"acme/file": json.RawMessage(`{"initialEnvironment":{"deployment":{"git":{"repository":"acme/file"}}}}`),
	}
	for want, payload := range cases {
		if got := payloadRepository(payload); got != want {
			t.Errorf("payloadRepository(%v) = %q", payload, got)
		}
	}
}

func TestHintedRefusalReplacesOnlyTheConflict(t *testing.T) {
	conflict := &api.HTTPError{Status: http.StatusConflict, Message: "GitHub is not connected."}
	invalid := &api.HTTPError{Status: http.StatusUnprocessableEntity, Message: "git: Cannot access or handle this repository."}

	got := hintedRefusal(conflict, "Install it")
	if got.Error() != "Install it" || !errors.Is(got, conflict) {
		t.Errorf("conflict = %q", got)
	}
	if got := hintedRefusal(invalid, "Install it"); got.Error() != invalid.Error()+"\nInstall it" || !errors.Is(got, invalid) {
		t.Errorf("invalid = %q", got)
	}
	if got := hintedRefusal(conflict, ""); got != error(conflict) {
		t.Errorf("without a hint = %q", got)
	}
}
