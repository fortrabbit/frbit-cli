package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func endpointClient(t *testing.T, docsStatus int, docs string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == endpointListPath {
			if request.Header.Get("Authorization") != "" {
				t.Error("the public endpoint list was requested with the token")
			}
			writer.WriteHeader(docsStatus)
			_, _ = writer.Write([]byte(docs))
			return
		}
		writer.Header().Set("Content-Type", "application/problem+json")
		writer.WriteHeader(http.StatusNotFound)
		_, _ = writer.Write([]byte(`{"type":"about:blank","title":"Not Found","status":404,"detail":"Resource not found"}`))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, "test-token", server.Client(), "frbit/test")
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestNotFoundOnAnUnlistedEndpointIsNotAvailable(t *testing.T) {
	const docs = `{"paths":{"/v1/apps":{},"/v1/apps/{publicId}":{}}}`
	for _, path := range []string{"/v1/events", "/v1/events/ev-a1b2c3d4e5", "/v1/apps/ap-abc123/events"} {
		client := endpointClient(t, http.StatusOK, docs)
		_, err := client.GetResource(context.Background(), path)
		var missing *NotAvailableError
		if !errors.As(err, &missing) {
			t.Fatalf("%s: error = %v, want NotAvailableError", path, err)
		}
		if want := "this command is not available on " + client.baseURL.Host + " (yet)"; err.Error() != want {
			t.Fatalf("%s: error = %q, want %q", path, err, want)
		}
	}
}

func TestNotFoundStaysNotFound(t *testing.T) {
	for name, test := range map[string]struct {
		status int
		docs   string
	}{
		"listed endpoint":  {http.StatusOK, `{"paths":{"/v1/apps/{publicId}":{}}}`},
		"list unavailable": {http.StatusInternalServerError, `{"paths":{"/v1/you":{}}}`},
		"no JSON":          {http.StatusOK, `<html>`},
		"no paths":         {http.StatusOK, `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := endpointClient(t, test.status, test.docs).GetResource(context.Background(), "/v1/apps/ap-abc123")
			var httpErr *HTTPError
			if !errors.As(err, &httpErr) || !strings.Contains(err.Error(), "HTTP 404: Not Found: Resource not found") {
				t.Fatalf("error = %v, want the 404 of the API", err)
			}
		})
	}
}

func TestCancellationDuringTheEndpointListIsNotANotFound(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == endpointListPath {
			cancel()
			return
		}
		writer.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "test-token", server.Client(), "frbit/test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.GetResource(ctx, "/v1/events"); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
