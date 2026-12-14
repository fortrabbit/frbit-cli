package apps

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fortrabbit/frbit-cli/internal/api"
	"github.com/spf13/cobra"
)

func youClient(t *testing.T, installed bool) *api.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/you" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if installed {
			_, _ = w.Write([]byte(`{"publicId":"pe-abc123","gitAppInstalled":true,"gitInstallationAccounts":["ada"]}`))
			return
		}
		_, _ = w.Write([]byte(`{"publicId":"pe-abc123","gitAppInstalled":false,"gitInstallationAccounts":[]}`))
	}))
	t.Cleanup(server.Close)
	client, err := api.NewClient(server.URL, "test-token", server.Client(), "frbit/test")
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestGitAppNudgeOnlyWithoutInstallationAndRepository(t *testing.T) {
	cases := []struct {
		installed  bool
		repository string
		want       string
	}{
		{false, "", "frbit git install\n"},
		{true, "", ""},
		{false, "acme/site", ""},
	}
	for _, tc := range cases {
		out := &bytes.Buffer{}
		cmd := &cobra.Command{}
		cmd.SetContext(t.Context())
		cmd.SetOut(out)
		if err := writeGitAppNudge(cmd, youClient(t, tc.installed), tc.repository); err != nil {
			t.Fatal(err)
		}
		if (tc.want == "") != (out.Len() == 0) || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("installed=%v repository=%q output = %q", tc.installed, tc.repository, out.String())
		}
	}
}

func TestRepositoryHintNamesTheInstall(t *testing.T) {
	notFound := &api.HTTPError{Status: http.StatusNotFound, Message: "not found"}
	cases := []struct {
		installed bool
		err       error
		want      string
	}{
		{false, notFound, "Install it on acme:\n  frbit git install"},
		{true, notFound, "frbit git install --add"},
		{false, &api.HTTPError{Status: http.StatusConflict}, "frbit git install"},
		{false, &api.HTTPError{Status: http.StatusUnprocessableEntity}, ""},
	}
	for _, tc := range cases {
		cmd := &cobra.Command{}
		cmd.SetContext(t.Context())
		err := withRepositoryHint(cmd, youClient(t, tc.installed), "acme/site", tc.err)
		if tc.want == "" && err != tc.err {
			t.Fatalf("err = %v, want it unchanged", err)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("installed=%v err = %v", tc.installed, err)
		}
	}
	if err := withRepositoryHint(&cobra.Command{}, nil, "", notFound); err != notFound {
		t.Fatalf("without --repository err = %v", err)
	}
}
