package gitapp

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fortrabbit/frbit-cli/internal/api"
	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/iostreams"
	"github.com/fortrabbit/frbit-cli/internal/testutil"
	"github.com/spf13/cobra"
)

const (
	stepURL      = "https://dash.example/git/connect?provider=github&person=pe-abc123"
	installStep  = `{"step":"install_git_app","done":false,"instruction":"Install the fortrabbit GitHub App to deploy from a repository.","url":"` + stepURL + `"}`
	notInstalled = `{"publicId":"pe-abc123","email":"ada@example.com","gitAppInstalled":false,"gitUsername":null,"gitInstallationAccounts":[],"next":{"step":"ready","instruction":"Nothing open.","url":null},"optional":[` + installStep + `]}`
	installed    = `{"publicId":"pe-abc123","email":"ada@example.com","gitAppInstalled":true,"gitUsername":"ada","gitInstallationAccounts":["ada","acme"],"next":{"step":"ready","instruction":"Nothing open.","url":null},"optional":[]}`
	addedOrg     = `{"publicId":"pe-abc123","email":"ada@example.com","gitAppInstalled":true,"gitUsername":"ada","gitInstallationAccounts":["ada","acme","umbrella"],"optional":[]}`
	noInstalls   = `{"publicId":"pe-abc123","email":"ada@example.com","gitAppInstalled":false,"gitUsername":"ada","gitInstallationAccounts":[],"optional":[` + installStep + `]}`
	suspended    = `{"publicId":"pe-abc123","email":"ada@example.com","gitAppInstalled":false,"gitUsername":"ada","gitInstallationAccounts":[],"optional":[{"step":"install_git_app","done":false,"instruction":"Unsuspend the fortrabbit GitHub App on GitHub to deploy from a repository.","url":"https://dash.example/you/git-apps"}]}`
	noStep       = `{"publicId":"pe-abc123","email":"ada@example.com","gitAppInstalled":false,"gitInstallationAccounts":[],"optional":[]}`
)

func run(t *testing.T, responses []string, opened *[]string, args ...string) (string, int, error) {
	t.Helper()
	t.Setenv("FRBIT_TOKEN", "test-token")
	var calls atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/oauth-authorization-server" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 server.URL,
				"authorization_endpoint": server.URL + "/oauth2/authorize",
				"token_endpoint":         server.URL + "/oauth2/token",
				"revocation_endpoint":    server.URL + "/oauth2/revoke",
				"scopes_supported":       []string{"mcp", "api"},
				"dashboard_url":          "https://dash.example",
			})
			return
		}
		if r.URL.Path != "/v1/you" {
			t.Errorf("path = %s", r.URL.Path)
		}
		index := min(int(calls.Add(1))-1, len(responses)-1)
		if responses[index] == "garbage" {
			_, _ = w.Write([]byte("<html>"))
			return
		}
		if status, ok := strings.CutPrefix(responses[index], "status:"); ok {
			code := map[string]int{"502": http.StatusBadGateway, "403": http.StatusForbidden}[status]
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"message":"nope"}`))
			return
		}
		_, _ = w.Write([]byte(responses[index]))
	}))
	t.Cleanup(server.Close)
	output := &bytes.Buffer{}
	factory := &app.Factory{
		IOStreams:       iostreams.IOStreams{In: strings.NewReader(""), Out: output, ErrOut: &bytes.Buffer{}},
		ConfigStore:     testutil.ConfigStore{},
		CredentialStore: testutil.CredentialStore{},
		HTTPClient:      &http.Client{},
		Version:         "test",
		OpenBrowser: func(url string) error {
			*opened = append(*opened, url)
			return nil
		},
	}
	root := &cobra.Command{Use: "frbit", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("host", "", "")
	root.PersistentFlags().String("profile", app.DefaultProfile, "")
	root.SetOut(output)
	root.SetErr(&bytes.Buffer{})
	git := &cobra.Command{Use: "git"}
	git.AddCommand(NewCmdInstall(factory), NewCmdInstallations(factory))
	root.AddCommand(git)
	root.SetArgs(append([]string{"--host", server.URL}, args...))
	err := root.Execute()
	return output.String(), int(calls.Load()), err
}

func fastPolling(t *testing.T, timeout time.Duration) {
	t.Helper()
	interval, limit := pollInterval, installTimeout
	pollInterval, installTimeout = time.Millisecond, timeout
	t.Cleanup(func() { pollInterval, installTimeout = interval, limit })
}

func TestInstallOpensTheStepURLAndWaits(t *testing.T) {
	fastPolling(t, time.Minute)
	var opened []string
	out, calls, err := run(t, []string{notInstalled, noInstalls, installed}, &opened, "git", "install")
	if err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != stepURL {
		t.Fatalf("opened = %v", opened)
	}
	if calls != 3 {
		t.Fatalf("calls = %d", calls)
	}
	for _, want := range []string{"Install the fortrabbit GitHub App to deploy from a repository.\n", stepURL + "\n", "GitHub user: ada\n", "installed on: ada, acme\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q lacks %q", out, want)
		}
	}
}

func TestInstallNoBrowserPrintsTheURLOnly(t *testing.T) {
	fastPolling(t, time.Minute)
	var opened []string
	out, _, err := run(t, []string{noInstalls, installed}, &opened, "git", "install", "GitHub", "--no-browser")
	if err != nil {
		t.Fatal(err)
	}
	if len(opened) != 0 || !strings.Contains(out, stepURL) {
		t.Fatalf("opened = %v, output = %q", opened, out)
	}
}

func TestInstallWhenInstalledPrintsTheAccountWithoutBrowser(t *testing.T) {
	var opened []string
	out, calls, err := run(t, []string{installed}, &opened, "git", "install")
	if err != nil {
		t.Fatal(err)
	}
	if len(opened) != 0 || calls != 1 {
		t.Fatalf("opened = %v, calls = %d", opened, calls)
	}
	if !strings.Contains(out, "GitHub user: ada\n") || !strings.Contains(out, "installed on: ada, acme\n") {
		t.Fatalf("output = %q", out)
	}
}

func TestInstallAddWaitsForAnotherInstallation(t *testing.T) {
	fastPolling(t, time.Minute)
	var opened []string
	out, calls, err := run(t, []string{installed, installed, addedOrg}, &opened, "git", "install", "--add")
	if err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || !strings.HasSuffix(opened[0], "/git/connect?add=1&person=pe-abc123&provider=github") || calls != 3 {
		t.Fatalf("opened = %v, calls = %d", opened, calls)
	}
	if !strings.Contains(out, "installed on: ada, acme, umbrella\n") {
		t.Fatalf("output = %q", out)
	}
}

func TestInstallNamesTheUnsuspendStep(t *testing.T) {
	fastPolling(t, time.Minute)
	var opened []string
	out, _, err := run(t, []string{suspended, installed}, &opened, "git", "install")
	if err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != "https://dash.example/you/git-apps" || !strings.Contains(out, "Unsuspend the fortrabbit GitHub App") {
		t.Fatalf("opened = %v, output = %q", opened, out)
	}
}

func TestInstallAddStartsOnTheInstallPageWhenSuspended(t *testing.T) {
	fastPolling(t, time.Minute)
	var opened []string
	_, _, err := run(t, []string{suspended, addedOrg}, &opened, "git", "install", "--add")
	if err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || !strings.HasSuffix(opened[0], "/git/connect?add=1&person=pe-abc123&provider=github") {
		t.Fatalf("opened = %v", opened)
	}
}

func TestInstallFallsBackToTheDashboardInstallPage(t *testing.T) {
	fastPolling(t, time.Minute)
	var opened []string
	_, _, err := run(t, []string{noStep, installed}, &opened, "git", "install")
	if err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || !strings.HasSuffix(opened[0], "/git/connect?person=pe-abc123&provider=github") {
		t.Fatalf("opened = %v", opened)
	}
}

func TestInstallTimesOut(t *testing.T) {
	fastPolling(t, 20*time.Millisecond)
	var opened []string
	_, _, err := run(t, []string{notInstalled}, &opened, "git", "install", "--no-browser")
	if err == nil || !strings.Contains(err.Error(), "owner's approval") || !strings.Contains(err.Error(), "run frbit git install again") {
		t.Fatalf("err = %v", err)
	}
}

func TestInstallRefusesOtherProviders(t *testing.T) {
	var opened []string
	_, calls, err := run(t, []string{installed}, &opened, "git", "install", "gitlab")
	if err == nil || !strings.Contains(err.Error(), `unknown Git provider "gitlab"`) || calls != 0 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}

func TestInstallationsTable(t *testing.T) {
	var opened []string
	out, _, err := run(t, []string{installed}, &opened, "git", "installations")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PROVIDER", "INSTALLED ON", "GITHUB USER", "acme", "Total: 2 installations\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q lacks %q", out, want)
		}
	}
}

func TestInstallationsJSON(t *testing.T) {
	var opened []string
	for raw, want := range map[string]string{
		installed:    `[{"provider":"github","account":"ada","user":"ada"},{"provider":"github","account":"acme","user":"ada"}]`,
		noInstalls:   `[]`,
		notInstalled: `[]`,
	} {
		out, _, err := run(t, []string{raw}, &opened, "git", "installations", "--json")
		if err != nil {
			t.Fatal(err)
		}
		var decoded any
		if err := json.Unmarshal([]byte(out), &decoded); err != nil || strings.TrimSpace(out) != want {
			t.Fatalf("output = %q, want %q (%v)", out, want, err)
		}
	}
}

func TestInstallationsWithoutInstallation(t *testing.T) {
	var opened []string
	out, _, err := run(t, []string{notInstalled}, &opened, "git", "installations")
	if err != nil || !strings.Contains(out, "frbit git install\n") {
		t.Fatalf("output = %q, err = %v", out, err)
	}
}

func TestInstallKeepsWaitingThroughServerErrors(t *testing.T) {
	fastPolling(t, time.Minute)
	var opened []string
	out, calls, err := run(t, []string{notInstalled, "status:502", installed}, &opened, "git", "install", "--no-browser")
	if err != nil || calls != 3 || !strings.Contains(out, "GitHub user: ada") {
		t.Fatalf("output = %q, calls = %d, err = %v", out, calls, err)
	}
}

func TestInstallStopsOnAClientError(t *testing.T) {
	fastPolling(t, time.Minute)
	var opened []string
	_, calls, err := run(t, []string{notInstalled, "status:403", installed}, &opened, "git", "install", "--no-browser")
	if err == nil || calls != 2 {
		t.Fatalf("calls = %d, err = %v", calls, err)
	}
}

func TestInstallStopsOnAnUnreadableAnswer(t *testing.T) {
	fastPolling(t, time.Minute)
	var opened []string
	_, calls, err := run(t, []string{notInstalled, "garbage", installed}, &opened, "git", "install", "--no-browser")
	if err == nil || calls != 2 {
		t.Fatalf("calls = %d, err = %v", calls, err)
	}
}

func TestRetryDelayHonoursRetryAfter(t *testing.T) {
	cases := []struct {
		err   error
		delay time.Duration
		ok    bool
	}{
		{&api.HTTPError{Status: http.StatusTooManyRequests, RetryAfter: time.Minute}, time.Minute, true},
		{&api.HTTPError{Status: http.StatusServiceUnavailable}, pollInterval, true},
		{&api.HTTPError{Status: http.StatusBadGateway}, pollInterval, true},
		{&api.HTTPError{Status: http.StatusForbidden}, 0, false},
		{errors.New("decode /v1/you response: invalid character"), 0, false},
	}
	for _, c := range cases {
		delay, ok := retryDelay(c.err)
		if ok != c.ok || (ok && delay != c.delay) {
			t.Errorf("retryDelay(%v) = %s, %v; want %s, %v", c.err, delay, ok, c.delay, c.ok)
		}
	}
}
