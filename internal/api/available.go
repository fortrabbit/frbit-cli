package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	endpointListPath    = "/v1/docs.json"
	endpointListTimeout = 2 * time.Second
)

// NotAvailableError means this API host does not have the endpoint, so a command can ship before its API.
type NotAvailableError struct{ Host string }

func (e *NotAvailableError) Error() string {
	return "this command is not available on " + e.Host + " (yet)"
}

// ProblemJSON is the problem document for --json; its type tells a missing endpoint from a missing resource.
func (e *NotAvailableError) ProblemJSON() []byte {
	body, _ := json.Marshal(map[string]any{"type": "endpoint-not-available", "title": "Not available", "status": http.StatusNotFound, "detail": e.Error()})
	return body
}

// explainNotFound turns a 404 into a NotAvailableError when the API does not list the endpoint.
func (c Client) explainNotFound(ctx context.Context, path string, err error) error {
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != http.StatusNotFound {
		return err
	}
	endpoints := c.endpoints(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(endpoints) == 0 {
		return err
	}
	for endpoint := range endpoints {
		if matchesEndpoint(endpoint, path) {
			return err
		}
	}
	return &NotAvailableError{Host: c.baseURL.Host}
}

// endpoints reads the public endpoint list; nil when it cannot be read.
func (c Client) endpoints(ctx context.Context) map[string]json.RawMessage {
	ctx, cancel := context.WithTimeout(ctx, endpointListTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL.ResolveReference(&url.URL{Path: endpointListPath}).String(), nil)
	if err != nil {
		return nil
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", c.userAgent)
	response, err := c.http.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil
	}
	var list struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 10<<20)).Decode(&list) != nil {
		return nil
	}
	return list.Paths
}

// matchesEndpoint compares a path with a template such as /v1/apps/{publicId}.
func matchesEndpoint(template, path string) bool {
	want, got := strings.Split(template, "/"), strings.Split(path, "/")
	if len(want) != len(got) {
		return false
	}
	for i, segment := range want {
		if segment != got[i] && !strings.HasPrefix(segment, "{") {
			return false
		}
	}
	return true
}
