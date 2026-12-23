package cmdutil

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fortrabbit/frbit-cli/internal/api"
)

func TestStartsDeploymentReadsFlagsAndFile(t *testing.T) {
	cases := []struct {
		payload any
		want    bool
	}{
		{map[string]any{"deployment": map[string]any{"startFirstDeployment": true}}, true},
		{map[string]any{"initialEnvironment": map[string]any{"deployment": map[string]any{"startFirstDeployment": true}}}, true},
		{json.RawMessage(`{"initialEnvironment":{"deployment":{"startFirstDeployment":true}}}`), true},
		{map[string]any{"deployment": map[string]any{"git": map[string]any{"branch": "main"}}}, false},
		{map[string]any{"name": "store", "deployment": nil, "initialEnvironment": nil}, false},
	}
	for _, tc := range cases {
		if got := StartsDeployment(tc.payload); got != tc.want {
			t.Errorf("StartsDeployment(%v) = %v", tc.payload, got)
		}
	}
}

func TestWriteFirstDeployment(t *testing.T) {
	cases := map[string]struct {
		status            int
		body, environment string
		want              string
	}{
		"started":       {200, `[{"publicId":"dp-abc123","status":"pending"}]`, "en-abc123", "\nDeployment: dp-abc123 (pending)\n  frbit deployments logs dp-abc123 --follow\n"},
		"failed":        {200, `[{"publicId":"dp-abc123","status":"failed"}]`, "en-abc123", "\nDeployment: dp-abc123 (failed)\n  frbit deployments logs dp-abc123 --follow\n"},
		"escape codes":  {200, `[{"publicId":"dp-abc123","status":"pen\u001bding"}]`, "en-abc123", "\nDeployment: dp-abc123 (pending)\n  frbit deployments logs dp-abc123 --follow\n"},
		"none":          {200, `[]`, "en-abc123", "\nNo deployment started. Start one:\n  frbit environments deploy en-abc123\n"},
		"lookup failed": {403, `{}`, "en-abc123", "\nCould not look up the first deployment. Check it:\n  frbit deployments list -e en-abc123\n"},
		"no ID":         {200, `[]`, "", "\nCheck the first deployment:\n  frbit deployments list\n"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/deployments" || r.URL.Query().Get("environment") != tc.environment {
					t.Errorf("request = %s", r.URL)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client, err := api.NewClient(server.URL, "test-token", server.Client(), "frbit/test")
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := WriteFirstDeployment(t.Context(), client, &out, tc.environment); err != nil || out.String() != tc.want {
				t.Fatalf("%v, output = %q", err, out.String())
			}
		})
	}
}
