package root

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fortrabbit/frbit-cli/internal/cmdutil"
	"time"

	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/config"
	"github.com/fortrabbit/frbit-cli/internal/credentials"
	"github.com/fortrabbit/frbit-cli/internal/iostreams"
	"github.com/zalando/go-keyring"
)

type memoryConfigStore struct {
	config config.Config
}

func (s *memoryConfigStore) Load() (config.Config, error) { return s.config, nil }
func (s *memoryConfigStore) Save(value config.Config) error {
	s.config = value
	return nil
}

type memoryCredentialStore struct {
	tokens map[string]credentials.Credential
}

func (s *memoryCredentialStore) Get(profile string) (credentials.Credential, error) {
	token, ok := s.tokens[profile]
	if !ok {
		return credentials.Credential{}, credentials.ErrNotFound
	}
	return token, nil
}
func (s *memoryCredentialStore) Set(profile string, token credentials.Credential) error {
	s.tokens[profile] = token
	return nil
}
func (s *memoryCredentialStore) Delete(profile string) error {
	delete(s.tokens, profile)
	return nil
}

func TestAppsListRendersTable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/apps" {
			t.Fatalf("path = %s", request.URL.Path)
		}
		if request.Header.Get("Accept") != "application/ld+json" {
			t.Fatalf("accept = %q", request.Header.Get("Accept"))
		}
		if request.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("authorization = %q", request.Header.Get("Authorization"))
		}
		_, _ = writer.Write([]byte(`{"member":[{"publicId":"ap-abc123","name":"Store","description":"Example app","teams":["tm-abc123"],"trial":false,"updatedAt":"2026-01-02T00:00:00Z"}],"totalItems":23}`))
	}))
	defer server.Close()

	output := &bytes.Buffer{}
	factory := testFactory(output)
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(factory)
	command.SetArgs([]string{"--host", server.URL, "apps", "list"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}

	got := output.String()
	for _, expected := range []string{"ID", "TEAMS", "ap-abc123", "Store", "Example app", "tm-abc123", "Total: 23 apps"} {
		if !strings.Contains(got, expected) {
			t.Fatalf("output %q does not contain %q", got, expected)
		}
	}
}

func TestResourceListUsesSingularTotal(t *testing.T) {
	output := executeResourceList(t, "/v1/deployments", `[{"publicId":"dp-abc123"}]`, "deployments")
	if !strings.Contains(output, "Total: 1 deployment") {
		t.Fatalf("output %q does not contain singular total", output)
	}
}

func TestEmptyResourceListIncludesZeroTotal(t *testing.T) {
	output := executeResourceList(t, "/v1/apps", `[]`, "apps")
	for _, expected := range []string{"No apps found.", "Total: 0 apps"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("output %q does not contain %q", output, expected)
		}
	}
}

func TestAppsListJSONPreservesAPIResponse(t *testing.T) {
	const payload = `[{"publicId":"ap-abc123","name":"Store","trial":false}]`
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Accept") != "application/json" {
			t.Fatalf("accept = %q", request.Header.Get("Accept"))
		}
		_, _ = writer.Write([]byte(payload))
	}))
	defer server.Close()

	output := &bytes.Buffer{}
	factory := testFactory(output)
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(factory)
	command.SetArgs([]string{"--host", server.URL, "apps", "list", "--json"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(output.String()); got != payload {
		t.Fatalf("json output = %q, want %q", got, payload)
	}
}

func TestPublicReadCommandsUseExpectedEndpoints(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("authorization = %q", request.Header.Get("Authorization"))
		}
		switch request.URL.Path {
		case "/v1/environments":
			if got := request.URL.Query()["publicId[]"]; len(got) != 2 || got[0] != "en-abc123" || got[1] != "en-def456" {
				t.Fatalf("environment filter = %#v", got)
			}
			_, _ = writer.Write([]byte(`[{"publicId":"en-abc123","name":"production","softwareVersion":"12"}]`))
		case "/v1/apps":
			_, _ = writer.Write([]byte(`[]`))
		case "/v1/people/pn-abc123":
			_, _ = writer.Write([]byte(`{"publicId":"pn-abc123","name":"Ada","email":"ada@example.test","type":"developer"}`))
		case "/v1/deployments/dp-abc123/logs":
			_, _ = writer.Write([]byte(`{"logs":[{"time":"2026-01-01T00:00:00Z","log":"Build started"}]}`))
		default:
			t.Fatalf("unexpected path %q", request.URL.Path)
		}
	}))
	defer server.Close()

	for _, args := range [][]string{
		{"--host", server.URL, "environments", "list", "--id", "en-abc123", "--id", "en-def456"},
		{"--host", server.URL, "people", "get", "pn-abc123"},
		{"--host", server.URL, "deployments", "logs", "dp-abc123"},
	} {
		output := &bytes.Buffer{}
		factory := testFactory(output)
		t.Setenv("FRBIT_TOKEN", "test-token")
		command := NewCmdRoot(factory)
		command.SetArgs(args)
		if err := command.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if output.Len() == 0 {
			t.Fatalf("%v: no output", args)
		}
	}
}

func TestDeploymentsListSendsPageAndEnvironmentFilter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/deployments" {
			t.Fatalf("path = %q", request.URL.Path)
		}
		if got := request.URL.Query().Get("environment"); got != "en-abc123" {
			t.Fatalf("environment = %q", got)
		}
		if got := request.URL.Query().Get("page"); got != "2" {
			t.Fatalf("page = %q", got)
		}
		_, _ = writer.Write([]byte(`{"member":[{"publicId":"dp-abc123","environment":"en-abc123","createdAt":"2026-10-30T10:00:00+00:00"}],"totalItems":31}`))
	}))
	defer server.Close()

	output := &bytes.Buffer{}
	factory := testFactory(output)
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(factory)
	command.SetArgs([]string{"--host", server.URL, "deployments", "list", "--environment", "en-abc123", "--page", "2"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"CREATED", "dp-abc123", "Total: 31 deployments"} {
		if !strings.Contains(output.String(), expected) {
			t.Fatalf("output %q does not contain %q", output.String(), expected)
		}
	}
}

func TestDeploymentsListRejectsAnEmptyEnvironment(t *testing.T) {
	output := &bytes.Buffer{}
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(testFactory(output))
	command.SetArgs([]string{"--host", "http://127.0.0.1:1", "deployments", "list", "--environment", ""})
	if err := command.Execute(); err == nil || !strings.Contains(err.Error(), "--environment must not be empty") {
		t.Fatalf("error = %v", err)
	}
}

func TestDomainsListRendersEnvironmentRelationship(t *testing.T) {
	output := executeResourceList(t, "/v1/domains", `[{"publicId":"do-abc123","name":"example.test","type":"apex","environment":"en-abc123","isMain":true}]`, "domains")
	assertTableColumns(t, output, "ID", "NAME", "TYPE", "ENVIRONMENT", "MAIN", "UPDATED")
	for _, expected := range []string{"do-abc123", "example.test", "en-abc123"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("output %q does not contain %q", output, expected)
		}
	}
}

func TestPeopleListRendersTable(t *testing.T) {
	output := executeResourceList(t, "/v1/people", `[{"publicId":"pn-abc123","name":"Ada","email":"ada@example.test","type":"developer"}]`, "people")
	assertTableColumns(t, output, "ID", "NAME", "EMAIL", "TYPE")
	for _, expected := range []string{"pn-abc123", "Ada", "ada@example.test", "developer"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("output %q does not contain %q", output, expected)
		}
	}
}

func executeResourceList(t *testing.T, path string, payload string, resource string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != path {
			t.Fatalf("path = %q, want %q", request.URL.Path, path)
		}
		_, _ = writer.Write([]byte(payload))
	}))
	defer server.Close()

	t.Setenv("FRBIT_TOKEN", "test-token")
	output := &bytes.Buffer{}
	command := NewCmdRoot(testFactory(output))
	command.SetArgs([]string{"--host", server.URL, resource, "list"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	return output.String()
}

func assertTableColumns(t *testing.T, output string, expected ...string) {
	t.Helper()
	header, _, _ := strings.Cut(output, "\n")
	actual := strings.Fields(header)
	if fmt.Sprint(actual) != fmt.Sprint(expected) {
		t.Fatalf("columns = %v, want %v", actual, expected)
	}
}

func TestInteractiveCommandShowsUpdateNotice(t *testing.T) {
	output := &bytes.Buffer{}
	errorOutput := &bytes.Buffer{}
	factory := testFactory(output)
	factory.IOStreams.ErrOut = errorOutput
	factory.IOStreams.IsErrTTY = true
	factory.Version = "1.0.0"
	factory.CheckForUpdate = func(ctx context.Context, current string) (string, error) {
		if current != "1.0.0" {
			t.Fatalf("current = %q", current)
		}
		return "v1.1.0", nil
	}

	command := NewCmdRoot(factory)
	command.SetArgs([]string{"version"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := errorOutput.String(); !strings.Contains(got, "Update available: v1.0.0 → v1.1.0") {
		t.Fatalf("update output = %q", got)
	}
}

func TestRootRegistersAgentCommands(t *testing.T) {
	command := NewCmdRoot(testFactory(&bytes.Buffer{}))
	for _, arguments := range [][]string{
		{"setup", "agent"},
		{"mcp", "install"},
		{"mcp", "list"},
		{"mcp", "remove"},
		{"skills", "install"},
		{"skills", "update"},
		{"skills", "list"},
		{"skills", "remove"},
	} {
		found, remaining, err := command.Find(arguments)
		if err != nil {
			t.Fatalf("find %v: %v", arguments, err)
		}
		if found.Name() != arguments[len(arguments)-1] || len(remaining) != 0 {
			t.Fatalf("find %v returned command %q and remaining %#v", arguments, found.Name(), remaining)
		}
	}
}

func TestRootRegistersPublicWriteCommands(t *testing.T) {
	command := NewCmdRoot(testFactory(&bytes.Buffer{}))
	for _, arguments := range [][]string{
		{"apps", "create"},
		{"apps", "update"},
		{"apps", "delete"},
		{"environments", "create"},
		{"environments", "update"},
		{"environments", "delete"},
		{"environments", "variables", "get"},
		{"environments", "variables", "update"},
		{"environments", "restart"},
		{"environments", "deploy"},
		{"domains", "delete"},
		{"teams", "delete"},
		{"payment-methods", "delete"},
		{"ssh-keys", "add"},
		{"ssh-keys", "delete"},
	} {
		found, remaining, err := command.Find(arguments)
		if err != nil {
			t.Fatalf("find %v: %v", arguments, err)
		}
		if found.Name() != arguments[len(arguments)-1] || len(remaining) != 0 {
			t.Fatalf("find %v returned command %q and remaining %#v", arguments, found.Name(), remaining)
		}
	}
}

func TestDeleteCommandsUseExpectedEndpoints(t *testing.T) {
	for _, test := range []struct {
		resource string
		publicID string
		name     string
		warning  string
	}{
		{resource: "apps", publicID: "ap-abc123", name: "Store", warning: "All files and database contents will be erased."},
		{resource: "environments", publicID: "en-abc123", name: "production", warning: "All files and database contents will be erased"},
		{resource: "domains", publicID: "do-abc123", name: "example.test", warning: "The domain will no longer serve the environment."},
		{resource: "teams", publicID: "tm-abc123", name: "Developers", warning: "payment methods owned solely by it"},
		{resource: "payment-methods", publicID: "pm-abc123", name: "Company card", warning: "every app booked on it"},
	} {
		t.Run(test.resource, func(t *testing.T) {
			requests := 0
			path := "/v1/" + test.resource + "/" + test.publicID
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				requests++
				if request.URL.Path != path {
					t.Fatalf("path = %q, want %q", request.URL.Path, path)
				}
				switch requests {
				case 1:
					if request.Method != http.MethodGet {
						t.Fatalf("method = %s, want GET", request.Method)
					}
					_, _ = fmt.Fprintf(writer, `{"publicId":%q,"name":%q}`, test.publicID, test.name)
				case 2:
					if request.Method != http.MethodDelete {
						t.Fatalf("method = %s, want DELETE", request.Method)
					}
					writer.WriteHeader(http.StatusNoContent)
				default:
					t.Fatalf("unexpected request %d", requests)
				}
			}))
			defer server.Close()

			output, stderr := &bytes.Buffer{}, &bytes.Buffer{}
			t.Setenv("FRBIT_TOKEN", "test-token")
			factory := testFactory(output)
			factory.IOStreams.ErrOut = stderr
			command := NewCmdRoot(factory)
			command.SetArgs([]string{"--host", server.URL, test.resource, "delete", test.publicID, "--confirm", test.publicID})
			if err := command.Execute(); err != nil {
				t.Fatal(err)
			}
			if requests != 2 {
				t.Fatalf("requests = %d, want GET followed by DELETE", requests)
			}
			for _, expected := range []string{test.name, test.publicID, test.warning, "This cannot be undone."} {
				if !strings.Contains(stderr.String(), expected) {
					t.Fatalf("stderr %q does not contain %q", stderr.String(), expected)
				}
			}
			if !strings.Contains(output.String(), "Deleted") || strings.Contains(output.String(), "This cannot be undone.") {
				t.Fatalf("output %q", output.String())
			}
		})
	}
}

func TestDeleteAbortsWhenInteractiveConfirmationDoesNotMatch(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests++
		if request.Method == http.MethodDelete {
			t.Fatal("DELETE request was sent after mismatched confirmation")
		}
		_, _ = writer.Write([]byte(`{"publicId":"ap-abc123","name":"Store"}`))
	}))
	defer server.Close()

	output, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	factory := testFactory(output)
	factory.IOStreams.ErrOut = stderr
	factory.IOStreams.In = strings.NewReader("ap-wrong1\n")
	factory.IOStreams.IsTTY = true
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(factory)
	command.SetArgs([]string{"--host", server.URL, "apps", "delete", "ap-abc123"})
	if err := command.Execute(); !errors.Is(err, cmdutil.ErrAborted) {
		t.Fatal(err)
	}
	if requests != 1 || output.Len() != 0 || !strings.Contains(stderr.String(), "Type ap-abc123 to confirm:") || !strings.Contains(stderr.String(), "Aborted.") {
		t.Fatalf("requests = %d, output = %q, stderr = %q", requests, output.String(), stderr.String())
	}
}

func TestDeleteRequiresConfirmationInNonInteractiveUse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
	}))
	defer server.Close()

	for _, arguments := range [][]string{
		{"apps", "delete", "ap-abc123"},
		{"apps", "delete", "ap-abc123", "--confirm", "ap-wrong1"},
	} {
		output := &bytes.Buffer{}
		command := NewCmdRoot(testFactory(output))
		command.SetArgs(append([]string{"--host", server.URL}, arguments...))
		err := command.Execute()
		if err == nil || !strings.Contains(err.Error(), "confirm") {
			t.Fatalf("%v error = %v, want confirmation error", arguments, err)
		}
	}
}

func TestAppWriteCommandsSendExpectedPayloads(t *testing.T) {
	requests := 0
	server := httptest.NewServer(answerDryRun(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v1/deployments" {
			_, _ = writer.Write([]byte(`[{"publicId":"dp-abc123","status":"pending"}]`))
			return
		}
		requests++
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("decode request %d: %v", requests, err)
		}
		switch requests {
		case 1:
			if request.Method != http.MethodPost || request.URL.Path != "/v1/apps" {
				t.Fatalf("request = %s %s", request.Method, request.URL.Path)
			}
			initial, _ := body["initialEnvironment"].(map[string]any)
			deployment, _ := initial["deployment"].(map[string]any)
			git, _ := deployment["git"].(map[string]any)
			if body["name"] != "store" || body["region"] != "eu-w1a" || git["repository"] != "acme/store" || deployment["startFirstDeployment"] != true {
				t.Fatalf("create payload = %#v", body)
			}
			writer.WriteHeader(http.StatusCreated)
			_, _ = writer.Write([]byte(`{"publicId":"ap-abc123","name":"store","environments":["en-abc123"],"skippedCloudDomain":{"label":"store","reason":"taken"}}`))
		case 2:
			if request.Method != http.MethodPatch || request.URL.Path != "/v1/apps/ap-abc123" {
				t.Fatalf("request = %s %s", request.Method, request.URL.Path)
			}
			if request.Header.Get("Content-Type") != "application/merge-patch+json" || body["name"] != "shop" {
				t.Fatalf("update payload = %#v", body)
			}
			_, _ = writer.Write([]byte(`{"publicId":"ap-abc123","name":"shop"}`))
		default:
			t.Fatalf("unexpected request %d", requests)
		}
	}))
	defer server.Close()

	for _, args := range [][]string{
		{"--host", server.URL, "apps", "create", "--name", "store", "--region", "eu-w1a", "--repository", "acme/store", "--branch", "main", "--deploy"},
		{"--host", server.URL, "apps", "update", "ap-abc123", "--name", "shop"},
	} {
		output := &bytes.Buffer{}
		factory := testFactory(output)
		t.Setenv("FRBIT_TOKEN", "test-token")
		command := NewCmdRoot(factory)
		command.SetArgs(args)
		if err := command.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(output.String(), "ap-abc123") {
			t.Fatalf("%v output = %q", args, output.String())
		}
		if created := args[3] == "create"; created != strings.Contains(output.String(), "frbit deployments logs dp-abc123") {
			t.Fatalf("%v output = %q", args, output.String())
		}
	}
}

func TestEnvironmentWriteCommandsUseExpectedEndpoints(t *testing.T) {
	requests := 0
	server := httptest.NewServer(answerDryRun(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v1/deployments" {
			_, _ = writer.Write([]byte(`[{"publicId":"dp-abc123","status":"pending"}]`))
			return
		}
		requests++
		switch requests {
		case 1:
			if request.Method != http.MethodPost || request.URL.Path != "/v1/environments" {
				t.Fatalf("request = %s %s", request.Method, request.URL.Path)
			}
			var body map[string]any
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			deployment, _ := body["deployment"].(map[string]any)
			git, _ := deployment["git"].(map[string]any)
			if body["appId"] != "ap-abc123" || body["name"] != "staging" || body["autoscaling"] != false || git["branch"] != "main" || deployment["startFirstDeployment"] != true {
				t.Fatalf("create payload = %#v", body)
			}
			writer.WriteHeader(http.StatusCreated)
			_, _ = writer.Write([]byte(`{"publicId":"en-abc123","name":"staging"}`))
		case 2:
			if request.Method != http.MethodPatch || request.URL.Path != "/v1/environments/en-abc123" {
				t.Fatalf("request = %s %s", request.Method, request.URL.Path)
			}
			_, _ = writer.Write([]byte(`{"publicId":"en-abc123","name":"preview"}`))
		case 3:
			if request.Method != http.MethodGet || request.URL.Path != "/v1/environments/en-abc123/environment-variables" {
				t.Fatalf("request = %s %s", request.Method, request.URL.Path)
			}
			_, _ = writer.Write([]byte(`{"custom":[{"name":"APP_ENV","value":"staging"}],"platform":[]}`))
		case 4:
			if request.Method != http.MethodPatch || request.URL.Path != "/v1/environments/en-abc123/environment-variables" {
				t.Fatalf("request = %s %s", request.Method, request.URL.Path)
			}
			var body map[string]any
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			set, _ := body["set"].(map[string]any)
			if set["APP_ENV"] != "production" {
				t.Fatalf("variables payload = %#v", body)
			}
			_, _ = writer.Write([]byte(`{"custom":[{"name":"APP_ENV","value":"production"}],"platform":[]}`))
		case 5:
			if request.Method != http.MethodPost || request.URL.Path != "/v1/environments/en-abc123/restart" {
				t.Fatalf("request = %s %s", request.Method, request.URL.Path)
			}
			writer.WriteHeader(http.StatusAccepted)
		case 6:
			if request.Method != http.MethodPost || request.URL.Path != "/v1/environments/en-abc123/deployments" {
				t.Fatalf("request = %s %s", request.Method, request.URL.Path)
			}
			writer.WriteHeader(http.StatusCreated)
			_, _ = writer.Write([]byte(`{"publicId":"de-abc123","environment":"en-abc123","status":"pending"}`))
		default:
			t.Fatalf("unexpected request %d", requests)
		}
	}))
	defer server.Close()

	commands := [][]string{
		{"environments", "create", "--app", "ap-abc123", "--name", "staging", "--component", "php=sm", "--autoscaling=false", "--branch", "main", "--deploy"},
		{"environments", "update", "en-abc123", "--name", "preview"},
		{"environments", "variables", "get", "en-abc123"},
		{"environments", "variables", "update", "en-abc123", "--set", "APP_ENV=production"},
		{"environments", "restart", "en-abc123"},
		{"environments", "deploy", "en-abc123"},
	}
	for _, arguments := range commands {
		output := &bytes.Buffer{}
		factory := testFactory(output)
		t.Setenv("FRBIT_TOKEN", "test-token")
		command := NewCmdRoot(factory)
		command.SetArgs(append([]string{"--host", server.URL}, arguments...))
		if err := command.Execute(); err != nil {
			t.Fatalf("%v: %v", arguments, err)
		}
		if output.Len() == 0 {
			t.Fatalf("%v: no output", arguments)
		}
		if created := arguments[1] == "create"; created != strings.Contains(output.String(), "frbit deployments logs dp-abc123") {
			t.Fatalf("%v output = %q", arguments, output.String())
		}
	}
}

func TestCreateReadsCompleteJSONPayloadFromStdin(t *testing.T) {
	const payload = `{"name":"store","region":"eu-w1a","teamId":null,"softwareTemplateName":"general-php","initialEnvironment":{"components":{"php":"sm"}},"paymentMethodId":null}`
	server := httptest.NewServer(answerDryRun(func(writer http.ResponseWriter, request *http.Request) {
		body := &bytes.Buffer{}
		_, _ = body.ReadFrom(request.Body)
		if body.String() != payload {
			t.Fatalf("body = %q, want %q", body.String(), payload)
		}
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"publicId":"ap-abc123","name":"store"}`))
	}))
	defer server.Close()

	output := &bytes.Buffer{}
	factory := testFactory(output)
	factory.IOStreams.In = strings.NewReader(payload)
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(factory)
	command.SetArgs([]string{"--host", server.URL, "apps", "create", "--file", "-"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
}

func TestCompletionHelpListsAllShells(t *testing.T) {
	output := &bytes.Buffer{}
	command := NewCmdRoot(testFactory(output))
	command.SetArgs([]string{"completion", "--help"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, shell := range []string{"bash", "fish", "powershell", "zsh", "install"} {
		if !strings.Contains(output.String(), shell) {
			t.Errorf("help = %q, does not contain %q", output.String(), shell)
		}
	}
}

func TestCompletionGeneratorsIncludeInstallHint(t *testing.T) {
	tests := []struct {
		shell  string
		script string
	}{
		{"bash", "_frbit"},
		{"fish", "complete -c frbit"},
		{"powershell", "Register-ArgumentCompleter"},
		{"zsh", "#compdef frbit"},
	}
	for _, test := range tests {
		output := &bytes.Buffer{}
		command := NewCmdRoot(testFactory(output))
		command.SetArgs([]string{"completion", test.shell})
		if err := command.Execute(); err != nil {
			t.Fatalf("completion %s: %v", test.shell, err)
		}
		want := "# To install this completion, run: frbit completion install " + test.shell + "\n\n"
		if got := output.String(); !strings.HasPrefix(got, want) {
			t.Errorf("%s output = %q, want prefix %q", test.shell, got, want)
		}
		if got := output.String(); !strings.Contains(got, test.script) {
			t.Errorf("%s output = %q, want generated script containing %q", test.shell, got, test.script)
		}
		wantSuffix := "\n# To install this completion, run: frbit completion install " + test.shell + "\n"
		if got := output.String(); !strings.HasSuffix(got, wantSuffix) {
			t.Errorf("%s output = %q, want suffix %q", test.shell, got, wantSuffix)
		}
	}
}

func TestCompletionInstallWritesAndActivatesShellCompletions(t *testing.T) {
	home := t.TempDir()
	dataHome := filepath.Join(home, "data")
	configHome := filepath.Join(home, "config")
	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", home)
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("XDG_CONFIG_HOME", configHome)

	tests := []struct {
		shell          string
		completionPath string
		completionText string
		activationPath string
	}{
		{"bash", filepath.Join(dataHome, "bash-completion", "completions", "frbit"), "_frbit", ""},
		{"fish", filepath.Join(configHome, "fish", "completions", "frbit.fish"), "complete -c frbit", ""},
		{"powershell", filepath.Join(configHome, "frbit", "completion.ps1"), "Register-ArgumentCompleter", powerShellProfilePath(home)},
		{"zsh", filepath.Join(home, ".zfunc", "_frbit"), "#compdef frbit", filepath.Join(home, ".zshrc")},
	}
	for _, test := range tests {
		output := &bytes.Buffer{}
		command := NewCmdRoot(testFactory(output))
		command.SetArgs([]string{"completion", "install", test.shell})
		if err := command.Execute(); err != nil {
			t.Fatalf("install %s: %v", test.shell, err)
		}
		completion, err := os.ReadFile(test.completionPath)
		if err != nil {
			t.Fatalf("read %s completion: %v", test.shell, err)
		}
		if !strings.Contains(string(completion), test.completionText) {
			t.Errorf("%s completion = %q, want %q", test.shell, completion, test.completionText)
		}
		if test.activationPath == "" {
			continue
		}
		activation, err := os.ReadFile(test.activationPath)
		if err != nil {
			t.Fatalf("read %s activation: %v", test.shell, err)
		}
		if got := strings.Count(string(activation), zshCompletionMarker); got != 1 {
			t.Errorf("%s activation marker count = %d, want 1", test.shell, got)
		}
		if err := command.Execute(); err != nil {
			t.Fatalf("reinstall %s: %v", test.shell, err)
		}
		activation, err = os.ReadFile(test.activationPath)
		if err != nil {
			t.Fatalf("read %s activation after reinstall: %v", test.shell, err)
		}
		if got := strings.Count(string(activation), zshCompletionMarker); got != 1 {
			t.Errorf("%s activation marker count after reinstall = %d, want 1", test.shell, got)
		}
	}
}

func testFactory(output *bytes.Buffer) *app.Factory {
	return &app.Factory{
		IOStreams:       iostreams.IOStreams{In: strings.NewReader(""), Out: output, ErrOut: &bytes.Buffer{}, IsTTY: false},
		ConfigStore:     &memoryConfigStore{},
		CredentialStore: &memoryCredentialStore{tokens: map[string]credentials.Credential{}},
		HTTPClient:      &http.Client{},
		Version:         "test",
		Commit:          "test",
		Date:            "test",
	}
}

func youServer(t *testing.T, bearer string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer "+bearer {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch request.URL.Path {
		case "/v1/apps":
			_, _ = writer.Write([]byte(`[]`))
		case "/v1/you":
			_, _ = writer.Write([]byte(`{"publicId":"pe-abc123","email":"ada@example.com","next":{"step":"ready","instruction":"Nothing open: create an app or deploy.","url":null},"optional":[{"step":"install_git_app","done":false,"instruction":"Install the fortrabbit GitHub App to deploy from a repository.","url":null}]}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestLegacyKeychainTokenStillAuthenticates(t *testing.T) {
	keyring.MockInit()
	if err := keyring.Set("frbit-cli", app.DefaultProfile, "frbit-at-legacy"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FRBIT_TOKEN", "")
	server := youServer(t, "frbit-at-legacy")
	output := &bytes.Buffer{}
	factory := testFactory(output)
	factory.CredentialStore = credentials.KeyringStore{}

	for _, args := range [][]string{{"apps", "list"}, {"auth", "status"}} {
		command := NewCmdRoot(factory)
		command.SetArgs(append([]string{"--host", server.URL}, args...))
		if err := command.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	for _, expected := range []string{"Credential: API token", "Account: ada@example.com", "Optional: Install the fortrabbit GitHub App to deploy from a repository.\n  frbit git install\n"} {
		if !strings.Contains(output.String(), expected) {
			t.Fatalf("output %q does not contain %q", output.String(), expected)
		}
	}
}

func TestAuthStatusJSONReportsOAuthCredential(t *testing.T) {
	t.Setenv("FRBIT_TOKEN", "")
	server := youServer(t, "frbit-mcp-at-1")
	output := &bytes.Buffer{}
	factory := testFactory(output)
	expiresAt := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	factory.CredentialStore = &memoryCredentialStore{tokens: map[string]credentials.Credential{
		app.DefaultProfile: {Kind: credentials.KindOAuth, AccessToken: "frbit-mcp-at-1", RefreshToken: "frbit-mcp-rt-1", ExpiresAt: expiresAt, Issuer: server.URL},
	}}
	factory.CredentialLockPath = filepath.Join(t.TempDir(), "credentials.lock")

	command := NewCmdRoot(factory)
	command.SetArgs([]string{"--host", server.URL, "auth", "status", "--json"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	var status struct {
		Status, Profile, Host, Kind string
		ExpiresAt                   time.Time
		Next                        struct{ Step string }
	}
	if err := json.Unmarshal(output.Bytes(), &status); err != nil {
		t.Fatalf("decode %q: %v", output.String(), err)
	}
	if status.Status != "signed_in" || status.Profile != app.DefaultProfile || status.Host != server.URL || status.Kind != credentials.KindOAuth || !status.ExpiresAt.Equal(expiresAt) || status.Next.Step != "ready" {
		t.Fatalf("status = %#v", status)
	}
}

func TestOAuthCredentialIsNotSentToAnotherHost(t *testing.T) {
	t.Setenv("FRBIT_TOKEN", "")
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		called = true
		writer.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	output := &bytes.Buffer{}
	factory := testFactory(output)
	factory.CredentialStore = &memoryCredentialStore{tokens: map[string]credentials.Credential{
		app.DefaultProfile: {Kind: credentials.KindOAuth, AccessToken: "frbit-mcp-at-1", RefreshToken: "frbit-mcp-rt-1", ExpiresAt: time.Now().Add(-time.Minute), Issuer: "https://api.fortrabbit.com"},
	}}
	factory.CredentialLockPath = filepath.Join(t.TempDir(), "credentials.lock")

	for _, args := range [][]string{{"apps", "list"}, {"auth", "status"}} {
		command := NewCmdRoot(factory)
		command.SetArgs(append([]string{"--host", server.URL}, args...))
		err := command.Execute()
		if err == nil || !strings.Contains(err.Error(), "run `frbit auth login` for that host") {
			t.Fatalf("%v error = %v", args, err)
		}
	}
	if called {
		t.Fatal("the OAuth credential was sent to a host other than its issuer")
	}
}

func TestAuthStatusJSONReportsSignedOut(t *testing.T) {
	t.Setenv("FRBIT_TOKEN", "")
	output := &bytes.Buffer{}
	command := NewCmdRoot(testFactory(output))
	command.SetArgs([]string{"--host", "https://api.fortrabbit.com", "auth", "status", "--json"})
	if err := command.Execute(); err != nil {
		t.Fatalf("status error = %v", err)
	}
	if strings.TrimSpace(output.String()) != `{"status":"signed_out"}` {
		t.Fatalf("output = %q", output.String())
	}
}

func TestAuthStatusJSONReportsErrors(t *testing.T) {
	t.Setenv("FRBIT_TOKEN", "frbit-at-revoked")
	server := youServer(t, "frbit-at-valid")
	output := &bytes.Buffer{}
	command := NewCmdRoot(testFactory(output))
	command.SetArgs([]string{"--host", server.URL, "auth", "status", "--json"})
	err := command.Execute()
	if err == nil {
		t.Fatal("status succeeded with a rejected token")
	}
	var line struct{ Status, Error string }
	if decodeErr := json.Unmarshal(output.Bytes(), &line); decodeErr != nil || line.Status != "error" || line.Error != err.Error() {
		t.Fatalf("output = %q (%v)", output.String(), decodeErr)
	}
}

func TestCreateCommandsLeaveCloudDomainToTheAPIUnlessOptedOut(t *testing.T) {
	for _, test := range []struct {
		name     string
		args     []string
		optedOut bool
	}{
		{name: "environment derives", args: []string{"environments", "create", "--app", "ap-abc123", "--name", "staging"}},
		{name: "environment opts out", args: []string{"environments", "create", "--app", "ap-abc123", "--name", "staging", "--no-cloud-domain"}, optedOut: true},
		{name: "app derives", args: []string{"apps", "create", "--name", "store", "--region", "eu-w1a", "--component", "php=sm"}},
		{name: "app opts out", args: []string{"apps", "create", "--name", "store", "--region", "eu-w1a", "--no-cloud-domain"}, optedOut: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(answerDryRun(func(writer http.ResponseWriter, request *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				fields := body
				if initial, ok := body["initialEnvironment"].(map[string]any); ok {
					fields = initial
				}
				cloudDomain, sent := fields["cloudDomain"]
				if sent != test.optedOut || cloudDomain != nil {
					t.Fatalf("cloudDomain sent = %v with value %#v, want sent = %v with null", sent, cloudDomain, test.optedOut)
				}
				writer.WriteHeader(http.StatusCreated)
				_, _ = writer.Write([]byte(`{"publicId":"en-abc123","name":"staging"}`))
			}))
			defer server.Close()

			t.Setenv("FRBIT_TOKEN", "test-token")
			command := NewCmdRoot(testFactory(&bytes.Buffer{}))
			command.SetArgs(append([]string{"--host", server.URL}, test.args...))
			if err := command.Execute(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type dryRunCall struct {
	method, path, idempotencyKey string
	dryRun                       bool
}

func billingServer(t *testing.T, pricing string, calls *[]dryRunCall) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet && request.URL.Path == "/v1/you" {
			_, _ = writer.Write([]byte(`{"publicId":"pe-abc123","gitAppInstalled":true}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(request.Body).Decode(&body)
		dryRun, _ := body["dryRun"].(bool)
		*calls = append(*calls, dryRunCall{request.Method, request.URL.Path, request.Header.Get("Idempotency-Key"), dryRun})
		if dryRun {
			_, _ = writer.Write([]byte(pricing))
			return
		}
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"publicId":"ap-abc123","name":"store"}`))
	}))
	t.Cleanup(server.Close)
	return server
}

const billedPricing = `{"pricing":{"monthlyPriceInCents":2400,"currency":"EUR","billed":true,"trialEndsAt":null,"components":[{"slug":"php","size":"sm","priceInCents":1200},{"slug":"storage","size":"xs","priceInCents":1200}]}}`

func runAppsCreate(t *testing.T, server *httptest.Server, tty bool, input string, extra ...string) (*bytes.Buffer, error) {
	t.Helper()
	output := &bytes.Buffer{}
	factory := testFactory(output)
	errOut := &bytes.Buffer{}
	factory.IOStreams.ErrOut = errOut
	factory.IOStreams.IsTTY = tty
	factory.IOStreams.In = strings.NewReader(input)
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(factory)
	command.SetOut(output)
	command.SetErr(errOut)
	command.SetArgs(append([]string{"--host", server.URL, "apps", "create", "--name", "store", "--region", "eu-w1a"}, extra...))
	err := command.Execute()
	return errOut, err
}

func TestAppsCreateShowsPriceAndAsks(t *testing.T) {
	var calls []dryRunCall
	server := billingServer(t, billedPricing, &calls)
	errOut, err := runAppsCreate(t, server, true, "y\n", "--payment-method", "pm-abc123")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Monthly price: 24.00 EUR", "pm-abc123", "Create and start billing? [y/N]"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr = %q, missing %q", errOut.String(), want)
		}
	}
	if len(calls) != 2 || !calls[0].dryRun || calls[1].dryRun {
		t.Fatalf("calls = %#v", calls)
	}

	calls = nil
	if _, err := runAppsCreate(t, server, true, "n\n"); !errors.Is(err, cmdutil.ErrAborted) {
		t.Fatal(err)
	}
	if len(calls) != 1 || !calls[0].dryRun {
		t.Fatalf("declined: calls = %#v", calls)
	}
}

func TestAppsCreateWithoutTTYRequiresYes(t *testing.T) {
	var calls []dryRunCall
	server := billingServer(t, billedPricing, &calls)
	_, err := runAppsCreate(t, server, false, "")
	if err == nil || !strings.Contains(err.Error(), "billed change needs --yes") {
		t.Fatalf("err = %v", err)
	}
	if len(calls) != 1 || !calls[0].dryRun {
		t.Fatalf("calls = %#v", calls)
	}

	calls = nil
	if _, err := runAppsCreate(t, server, false, "", "--yes"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[1].dryRun {
		t.Fatalf("calls = %#v", calls)
	}
}

func TestAppsCreateTrialSkipsQuestion(t *testing.T) {
	var calls []dryRunCall
	server := billingServer(t, `{"pricing":{"monthlyPriceInCents":0,"currency":"EUR","billed":false,"trialEndsAt":"2026-11-14T10:30:00+00:00","components":[]}}`, &calls)
	if _, err := runAppsCreate(t, server, false, ""); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[1].dryRun {
		t.Fatalf("calls = %#v", calls)
	}
}

func TestDryRunSendsNoIdempotencyKey(t *testing.T) {
	var calls []dryRunCall
	server := billingServer(t, billedPricing, &calls)
	if _, err := runAppsCreate(t, server, false, "", "--yes"); err != nil {
		t.Fatal(err)
	}
	if calls[0].idempotencyKey != "" {
		t.Fatalf("dry run sent Idempotency-Key %q", calls[0].idempotencyKey)
	}
	if calls[1].idempotencyKey == "" {
		t.Fatal("real create sent no Idempotency-Key")
	}
}

// answerDryRun serves create dry runs with a trial price and passes everything else to next.
func answerDryRun(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet && request.URL.Path == "/v1/you" {
			_, _ = writer.Write([]byte(`{"publicId":"pe-abc123","gitAppInstalled":true}`))
			return
		}
		raw, _ := io.ReadAll(request.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if dryRun, _ := body["dryRun"].(bool); dryRun {
			_, _ = writer.Write([]byte(`{"pricing":{"monthlyPriceInCents":0,"currency":"EUR","billed":false,"trialEndsAt":null,"components":[]}}`))
			return
		}
		request.Body = io.NopCloser(bytes.NewReader(raw))
		next(writer, request)
	}
}

func TestAppsCreateRefusesWithoutPrice(t *testing.T) {
	for name, pricing := range map[string]string{
		"empty":       `{}`,
		"non-numeric": `{"pricing":{"monthlyPriceInCents":"24","currency":"EUR","billed":true}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var calls []dryRunCall
			server := billingServer(t, pricing, &calls)
			_, err := runAppsCreate(t, server, false, "", "--yes")
			if err == nil || !strings.Contains(err.Error(), "dry run returned no price; refusing to continue") {
				t.Fatalf("err = %v", err)
			}
			if len(calls) != 1 || !calls[0].dryRun {
				t.Fatalf("calls = %#v", calls)
			}
		})
	}
}

func TestAppsCreateUnbilledPriceDependsOnTrial(t *testing.T) {
	var calls []dryRunCall
	trial := billingServer(t, `{"pricing":{"monthlyPriceInCents":2400,"currency":"EUR","billed":false,"trialEndsAt":"2026-11-14T10:30:00+00:00","components":[]}}`, &calls)
	if _, err := runAppsCreate(t, trial, false, ""); err != nil {
		t.Fatalf("trial: %v", err)
	}
	if len(calls) != 2 || calls[1].dryRun {
		t.Fatalf("trial calls = %#v", calls)
	}

	calls = nil
	noTrial := billingServer(t, `{"pricing":{"monthlyPriceInCents":2400,"currency":"EUR","billed":false,"trialEndsAt":null,"components":[]}}`, &calls)
	_, err := runAppsCreate(t, noTrial, false, "")
	if err == nil || !strings.Contains(err.Error(), "billed change needs --yes") {
		t.Fatalf("no trial: err = %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("no trial calls = %#v", calls)
	}
}

func TestAppsCreateJSONKeepsStdoutForTheResponse(t *testing.T) {
	var calls []dryRunCall
	server := billingServer(t, billedPricing, &calls)
	output := &bytes.Buffer{}
	errOut := &bytes.Buffer{}
	factory := testFactory(output)
	factory.IOStreams.ErrOut = errOut
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(factory)
	command.SetOut(output)
	command.SetErr(errOut)
	command.SetArgs([]string{"--host", server.URL, "apps", "create", "--name", "store", "--region", "eu-w1a", "--yes", "--json"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(output.String()); got != `{"publicId":"ap-abc123","name":"store"}` {
		t.Fatalf("stdout = %q", got)
	}
	if !strings.Contains(errOut.String(), "Monthly price: 24.00 EUR") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func runEnvironmentsUpdate(t *testing.T, args ...string) map[string]any {
	t.Helper()
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPatch || request.URL.Path != "/v1/environments/en-abc123" {
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
		if err := json.NewDecoder(request.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		_, _ = writer.Write([]byte(`{"publicId":"en-abc123","rootPath":"public","deployment":{"strategy":"replace","trigger":"push","cachedDirectories":["vendor"],"managedByDeployFile":false}}`))
	}))
	defer server.Close()
	output := &bytes.Buffer{}
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(testFactory(output))
	command.SetArgs(append([]string{"--host", server.URL, "environments", "update", "en-abc123"}, args...))
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"rootPath", "public", "deployment.strategy", "replace", "deployment.cachedDirectories", "vendor"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("output missing %q: %q", want, output.String())
		}
	}
	return got
}

func TestEnvironmentsUpdateSendsRootPath(t *testing.T) {
	got := runEnvironmentsUpdate(t, "--root-path", "public")
	if got["rootPath"] != "public" || len(got) != 1 {
		t.Fatalf("payload = %#v", got)
	}
	got = runEnvironmentsUpdate(t, "--root-path", "")
	if v, ok := got["rootPath"]; !ok || v != "" {
		t.Fatalf("empty root path payload = %#v", got)
	}
}

func TestEnvironmentsUpdateDeploymentFlags(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		key  string
		want any
	}{
		"strategy":                 {[]string{"--strategy", "merge"}, "strategy", "merge"},
		"exclude-pattern":          {[]string{"--exclude-pattern", "/storage", "--exclude-pattern", "/node_modules"}, "excludePatterns", []any{"/storage", "/node_modules"}},
		"clear-exclude-patterns":   {[]string{"--clear-exclude-patterns"}, "excludePatterns", nil},
		"replace-pattern":          {[]string{"--replace-pattern", "/vendor"}, "replacePatterns", []any{"/vendor"}},
		"clear-replace-patterns":   {[]string{"--clear-replace-patterns"}, "replacePatterns", nil},
		"cached-directory":         {[]string{"--cached-directory", "vendor"}, "cachedDirectories", []any{"vendor"}},
		"clear-cached-directories": {[]string{"--clear-cached-directories"}, "cachedDirectories", nil},
		"trigger":                  {[]string{"--trigger", "manual"}, "trigger", "manual"},
		"permission":               {[]string{"--permission", "connectedDevelopers"}, "permission", "connectedDevelopers"},
		"node-version":             {[]string{"--node-version", "24"}, "nodeVersion", "24"},
		"deploy-hook":              {[]string{"--deploy-hook"}, "deployHook", true},
		"deploy-hook-off":          {[]string{"--deploy-hook=false"}, "deployHook", false},
	} {
		t.Run(name, func(t *testing.T) {
			got := runEnvironmentsUpdate(t, tc.args...)
			deployment, _ := got["deployment"].(map[string]any)
			value, present := deployment[tc.key]
			if !present || len(deployment) != 1 || len(got) != 1 || !reflect.DeepEqual(value, tc.want) {
				t.Fatalf("payload = %#v, want deployment.%s = %#v", got, tc.key, tc.want)
			}
		})
	}
}

func TestEnvironmentsUpdateRejectsConflictingListFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--exclude-pattern", "/a", "--clear-exclude-patterns"},
	} {
		output := &bytes.Buffer{}
		t.Setenv("FRBIT_TOKEN", "test-token")
		command := NewCmdRoot(testFactory(output))
		command.SetArgs(append([]string{"--host", "http://127.0.0.1:1", "environments", "update", "en-abc123"}, args...))
		if err := command.Execute(); err == nil {
			t.Fatalf("%v: want error", args)
		}
	}
}

func TestAppsCreatePutsRootPathInInitialEnvironment(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(answerDryRun(func(writer http.ResponseWriter, request *http.Request) {
		_ = json.NewDecoder(request.Body).Decode(&got)
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"publicId":"ap-abc123"}`))
	}))
	defer server.Close()
	if _, err := runAppsCreate(t, server, false, "", "--root-path", "public", "--yes"); err != nil {
		t.Fatal(err)
	}
	initial, _ := got["initialEnvironment"].(map[string]any)
	if initial["rootPath"] != "public" {
		t.Fatalf("payload = %#v", got)
	}
}

func TestAppsCreateSendsTheSoftwareTemplateName(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(answerDryRun(func(writer http.ResponseWriter, request *http.Request) {
		_ = json.NewDecoder(request.Body).Decode(&got)
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"publicId":"ap-abc123"}`))
	}))
	defer server.Close()
	if _, err := runAppsCreate(t, server, false, "", "--software", "laravel", "--yes"); err != nil {
		t.Fatal(err)
	}
	if got["softwareTemplateName"] != "laravel" {
		t.Fatalf("payload = %#v", got)
	}
	if _, sent := got["softwarePresetName"]; sent {
		t.Fatalf("payload still sends softwarePresetName: %#v", got)
	}
}

func TestAppsCreateSendsTheComponentPreset(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(answerDryRun(func(writer http.ResponseWriter, request *http.Request) {
		_ = json.NewDecoder(request.Body).Decode(&got)
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"publicId":"ap-abc123"}`))
	}))
	defer server.Close()
	if _, err := runAppsCreate(t, server, false, "", "--preset", "web-app-2", "--component", "php=lg", "--yes"); err != nil {
		t.Fatal(err)
	}
	initial, _ := got["initialEnvironment"].(map[string]any)
	components, _ := initial["components"].(map[string]any)
	if initial["componentPreset"] != "web-app-2" || components["php"] != "lg" {
		t.Fatalf("payload = %#v", got)
	}
}

func TestEnvironmentsCreateSendsTheComponentPresetOnlyWhenGiven(t *testing.T) {
	for _, preset := range []string{"web-app-2", ""} {
		var got map[string]any
		server := httptest.NewServer(answerDryRun(func(writer http.ResponseWriter, request *http.Request) {
			_ = json.NewDecoder(request.Body).Decode(&got)
			writer.WriteHeader(http.StatusCreated)
			_, _ = writer.Write([]byte(`{"publicId":"en-abc123"}`))
		}))
		t.Setenv("FRBIT_TOKEN", "test-token")
		args := []string{"--host", server.URL, "environments", "create", "--app", "ap-abc123", "--name", "staging", "--yes"}
		if preset != "" {
			args = append(args, "--preset", preset)
		}
		command := NewCmdRoot(testFactory(&bytes.Buffer{}))
		command.SetArgs(args)
		if err := command.Execute(); err != nil {
			t.Fatal(err)
		}
		server.Close()
		sent, present := got["componentPreset"]
		if (preset != "") != present || (present && sent != preset) {
			t.Fatalf("preset %q, payload = %#v", preset, got)
		}
	}
}

func TestCreatePresetCannotBeCombinedWithFile(t *testing.T) {
	for _, args := range [][]string{
		{"apps", "create", "--file", "-", "--preset", "web-app-2"},
		{"environments", "create", "--file", "-", "--preset", "web-app-2"},
	} {
		t.Setenv("FRBIT_TOKEN", "test-token")
		command := NewCmdRoot(testFactory(&bytes.Buffer{}))
		command.SetArgs(append([]string{"--host", "http://127.0.0.1:1"}, args...))
		err := command.Execute()
		if err == nil || !strings.Contains(err.Error(), "--file cannot be combined") {
			t.Fatalf("%v: err = %v", args, err)
		}
	}
}

func TestEnvironmentsCreateSendsRootPath(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(answerDryRun(func(writer http.ResponseWriter, request *http.Request) {
		_ = json.NewDecoder(request.Body).Decode(&got)
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"publicId":"en-abc123"}`))
	}))
	defer server.Close()
	output := &bytes.Buffer{}
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(testFactory(output))
	command.SetArgs([]string{"--host", server.URL, "environments", "create", "--app", "ap-abc123", "--name", "staging", "--root-path", "public", "--yes"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if got["rootPath"] != "public" {
		t.Fatalf("payload = %#v", got)
	}
}

func runCreateDryRun(t *testing.T, server *httptest.Server, args ...string) (string, string, error) {
	t.Helper()
	output := &bytes.Buffer{}
	factory := testFactory(output)
	errOut := &bytes.Buffer{}
	factory.IOStreams.ErrOut = errOut
	factory.IOStreams.In = strings.NewReader(`{"name":"store","region":"eu-w1a"}`)
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(factory)
	command.SetOut(output)
	command.SetErr(errOut)
	command.SetArgs(append([]string{"--host", server.URL}, args...))
	err := command.Execute()
	return output.String(), errOut.String(), err
}

const trialPricing = `{"pricing":{"monthlyPriceInCents":2400,"currency":"EUR","billed":false,"trialEndsAt":"2026-11-14T10:30:00+00:00","components":[]}}`

func TestCreateDryRunCreatesNothing(t *testing.T) {
	for _, args := range [][]string{
		{"apps", "create", "--name", "store", "--region", "eu-w1a", "--dry-run"},
		{"apps", "create", "--file", "-", "--dry-run"},
		{"environments", "create", "--app", "ap-abc123", "--name", "staging", "--dry-run"},
	} {
		for name, pricing := range map[string]string{"billed": billedPricing, "trial": trialPricing} {
			var calls []dryRunCall
			server := billingServer(t, pricing, &calls)
			stdout, _, err := runCreateDryRun(t, server, args...)
			if err != nil {
				t.Fatalf("%v %s: %v", args, name, err)
			}
			if len(calls) != 1 || !calls[0].dryRun || calls[0].method != http.MethodPost || calls[0].idempotencyKey != "" {
				t.Fatalf("%v %s: calls = %#v", args, name, calls)
			}
			want := "Monthly price: 24.00 EUR\nPayment method: default payment method\nDry run: nothing was created.\n"
			if name == "trial" {
				want = "would be created as a trial at no cost until 2026-11-14T10:30:00+00:00; after the trial: 24.00 EUR/month.\nDry run: nothing was created.\n"
			}
			if !strings.HasSuffix(stdout, want) {
				t.Fatalf("%v %s: stdout = %q", args, name, stdout)
			}
		}
	}
	var calls []dryRunCall
	server := billingServer(t, billedPricing, &calls)
	stdout, _, err := runCreateDryRun(t, server, "apps", "create", "--name", "store", "--region", "eu-w1a", "--dry-run", "--json")
	if err != nil || strings.TrimSpace(stdout) != billedPricing || len(calls) != 1 {
		t.Fatalf("json: %q, %v, %#v", stdout, err, calls)
	}
}

func TestRestartPrintsJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/v1/environments/en-abc123/restart" {
			t.Fatalf("request = %s %s", request.Method, request.URL.Path)
		}
		writer.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	output := &bytes.Buffer{}
	factory := testFactory(output)
	t.Setenv("FRBIT_TOKEN", "test-token")
	command := NewCmdRoot(factory)
	command.SetArgs([]string{"--host", server.URL, "environments", "restart", "en-abc123", "--json"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(output.String()); got != `{"environment":"en-abc123","restart":"requested"}` {
		t.Fatalf("output = %q", got)
	}
}

func TestExitErrorBecomesTheExitCode(t *testing.T) {
	if code := exitCodeFor(fmt.Errorf("run: %w", &cmdutil.ExitError{Code: 7})); code != 7 {
		t.Fatalf("exit code = %d, want 7", code)
	}
	if code := exitCodeFor(errors.New("other")); code != -1 {
		t.Fatalf("other error code = %d, want -1", code)
	}
}

func TestEnvironmentArgPosition(t *testing.T) {
	cases := map[string]int{
		"get [environment]":                                 0,
		"push <file> [environment]":                         1,
		"ssh [environment] [-- command...]":                 0,
		"create <environment> --description D --port N[-M]": 0,
		"delete <firewall-rule-id>":                         -1,
		"list":                                              -1,
	}
	for use, want := range cases {
		if got := environmentArg(use); got != want {
			t.Errorf("environmentArg(%q) = %d, want %d", use, got, want)
		}
	}
}

func TestCompletionOffersEnvironmentNames(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		switch request.URL.Path {
		case "/v1/apps":
			_, _ = writer.Write([]byte(`[{"publicId":"ap-shop11","name":"shop","environments":["en-shop11","en-shop22"]},{"publicId":"ap-blog11","name":"blog","environments":["en-blog11"]}]`))
		case "/v1/environments":
			_, _ = writer.Write([]byte(`[{"publicId":"en-shop11","name":"main"},{"publicId":"en-shop22","name":"staging"},{"publicId":"en-blog11","name":"main"}]`))
		default:
			t.Errorf("unexpected path %q", request.URL.Path)
		}
	}))
	defer server.Close()
	t.Setenv("FRBIT_TOKEN", "test-token")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	previous := completionHost
	completionHost = func(host string) bool { return host == server.URL }
	t.Cleanup(func() { completionHost = previous })
	complete := func(args ...string) string {
		t.Helper()
		output := &bytes.Buffer{}
		command := NewCmdRoot(testFactory(output))
		command.SetArgs(append([]string{"__complete", "--host", server.URL}, args...))
		if err := command.Execute(); err != nil {
			t.Fatal(err)
		}
		return output.String()
	}
	if got := complete("ssh", "sh"); got != "shop/main\ten-shop11\nshop/staging\ten-shop22\n:4\n" {
		t.Fatalf("ssh:\n%s", got)
	}
	if got := complete("files", "pull", "-e", "bl"); got != "blog/main\ten-blog11\n:4\n" {
		t.Fatalf("files -e:\n%s", got)
	}
	if got := complete("db", "push", "dump.sql", "en-b"); got != "en-blog11\tblog/main\n:4\n" {
		t.Fatalf("db push:\n%s", got)
	}
	if got := complete("db", "push", ""); strings.Contains(got, "shop/") || !strings.HasSuffix(got, ":0\n") {
		t.Fatalf("db push completed the file argument:\n%s", got)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d, want 2: the cache answers after the first completion", requests.Load())
	}
}

func TestCompletionStaysQuietWithoutAPI(t *testing.T) {
	t.Setenv("FRBIT_TOKEN", "test-token")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	output := &bytes.Buffer{}
	command := NewCmdRoot(testFactory(output))
	command.SetArgs([]string{"__complete", "--host", "http://127.0.0.1:1", "ssh", ""})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != ":4\n" {
		t.Fatalf("output:\n%s", got)
	}
}

func TestCompletionSkipsOtherHosts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the token went to a host that is not the default")
	}))
	defer server.Close()
	t.Setenv("FRBIT_TOKEN", "test-token")
	t.Setenv("HOME", t.TempDir())
	t.Chdir(t.TempDir())
	output := &bytes.Buffer{}
	command := NewCmdRoot(testFactory(output))
	command.SetArgs([]string{"__complete", "--host", server.URL, "ssh", ""})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != ":4\n" {
		t.Fatalf("output:\n%s", got)
	}
}
