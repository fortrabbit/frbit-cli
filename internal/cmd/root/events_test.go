package root

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func eventJSON(id, verb, channel string) string {
	return fmt.Sprintf(`{"id":%q,"url":"https://dash.fortrabbit.com/events/%s","occurredAt":"2026-11-01T10:00:00+00:00","verb":%q,"outcome":null,"issuer":{"type":"person","id":null,"name":"Ada","channel":%q,"credential":null,"agent":null},"target":{"type":"environment","id":"en-abc123","name":"production","exists":true},"targetDetail":"PHP version","subObject":null,"oldValue":"8.3","newValue":"8.4","cause":null,"causedCounts":[]}`, id, id, verb, channel)
}

// eventPages answers two pages of two events, the first with a rel="next" link, and records every query.
func eventPages(t *testing.T, queries *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/events" {
			t.Fatalf("unexpected %s", r.URL)
		}
		*queries = append(*queries, r.URL.RawQuery)
		if r.URL.Query().Get("before") == "ev-bbbbbbbbbb" {
			_, _ = w.Write([]byte(`[` + eventJSON("ev-cccccccccc", "restarted", "cli") + `,` + eventJSON("ev-dddddddddd", "restarted", "cli") + `]`))
			return
		}
		next := r.URL.Query()
		next.Set("before", "ev-bbbbbbbbbb")
		w.Header().Set("Link", `<http://`+r.Host+`/v1/docs.jsonld>; rel="http://www.w3.org/ns/hydra/core#apiDocumentation"`)
		w.Header().Add("Link", `</v1/events?`+next.Encode()+`>; rel="next"`)
		_, _ = w.Write([]byte(`[` + eventJSON("ev-aaaaaaaaaa", "changed", "mcp") + `,` + eventJSON("ev-bbbbbbbbbb", "changed", "dashboard") + `]`))
	}
}

func TestEventsListFollowsPagesToTheLimitAndPrintsTheCommandForOlderEvents(t *testing.T) {
	var queries []string
	output, err := runDomains(t, eventPages(t, &queries), "events", "list", "--app", "ap-abc123", "--team", "te-abc123", "-q", "PHP version", "--cause", "ev-zzzzzzzzzz", "--limit", "3")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ev-aaaaaaaaaa", "ev-bbbbbbbbbb", "ev-cccccccccc", "mcp", "changed environment production: PHP version 8.3 → 8.4", `Older events: frbit events list --limit 3 --app ap-abc123 --team te-abc123 --cause ev-zzzzzzzzzz -q 'PHP version' --before ev-cccccccccc`} {
		if !strings.Contains(output, want) {
			t.Errorf("output lacks %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "ev-dddddddddd") {
		t.Errorf("output goes past the limit:\n%s", output)
	}
	if len(queries) != 2 || !strings.Contains(queries[0], "app=ap-abc123") || !strings.Contains(queries[0], "team=te-abc123") || !strings.Contains(queries[0], "q=PHP+version") || !strings.Contains(queries[0], "cause=ev-zzzzzzzzzz") || !strings.Contains(queries[0], "limit=3") || !strings.Contains(queries[1], "limit=1") {
		t.Fatalf("queries = %v", queries)
	}
}

func TestEventsListShowAllReachesTheAPIAndTheCommandForOlderEvents(t *testing.T) {
	var queries []string
	output, err := runDomains(t, eventPages(t, &queries), "events", "list", "--show", "all", "--limit", "2")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(queries[0], "show=all") || !strings.Contains(output, "--limit 2 --show all --before ev-bbbbbbbbbb") {
		t.Fatalf("queries = %v, output:\n%s", queries, output)
	}
}

func TestEventsListRejectsAnUnknownShow(t *testing.T) {
	if _, err := runDomains(t, func(w http.ResponseWriter, r *http.Request) { t.Fatalf("unexpected %s", r.URL) }, "events", "list", "--show", "mine"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestEventsListAllReadsEveryPageAndNamesNoOlderEvents(t *testing.T) {
	var queries []string
	output, err := runDomains(t, eventPages(t, &queries), "events", "list", "--all")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "ev-dddddddddd") || strings.Contains(output, "Older events") || !strings.Contains(queries[0], "limit=100") {
		t.Fatalf("queries = %v, output:\n%s", queries, output)
	}
}

func TestEventsListJSONIsOneArrayOfTheListedEvents(t *testing.T) {
	var queries []string
	output, err := runDomains(t, eventPages(t, &queries), "events", "list", "--limit", "3", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var listed []map[string]any
	if err := json.Unmarshal([]byte(output), &listed); err != nil {
		t.Fatalf("%v:\n%s", err, output)
	}
	if len(listed) != 3 || listed[2]["id"] != "ev-cccccccccc" || listed[0]["url"] != "https://dash.fortrabbit.com/events/ev-aaaaaaaaaa" {
		t.Fatalf("listed = %v", listed)
	}
}

func TestEventsListWithoutEvents(t *testing.T) {
	output, err := runDomains(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) }, "events", "list")
	if err != nil || strings.TrimSpace(output) != "No events found." {
		t.Fatalf("err = %v\n%s", err, output)
	}
}

func TestEventsListJSONWithoutEventsIsAnEmptyArray(t *testing.T) {
	output, err := runDomains(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) }, "events", "list", "--json")
	if err != nil || strings.TrimSpace(output) != "[]" {
		t.Fatalf("err = %v\n%s", err, output)
	}
}

func TestEventsListQuotesTheCommandForOlderEvents(t *testing.T) {
	var queries []string
	output, err := runDomains(t, eventPages(t, &queries), "events", "list", "--limit", "2", "-q", "it's $(id)")
	if err != nil || !strings.Contains(output, `-q 'it'\''s $(id)' --before`) {
		t.Fatalf("err = %v\n%s", err, output)
	}
}

func TestEventsListKeepsANameWithALineBreakOnOneRow(t *testing.T) {
	output, err := runDomains(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[` + strings.Replace(eventJSON("ev-aaaaaaaaaa", "changed", "cli"), `"production"`, `"one\ntwo"`, 1) + `]`))
	}, "events", "list")
	if err != nil || strings.Count(strings.TrimSpace(output), "\n") != 1 {
		t.Fatalf("err = %v\n%s", err, output)
	}
}

func TestEventsShowPrintsTheChannelAndTheDashboardLink(t *testing.T) {
	output, err := runDomains(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/events/ev-aaaaaaaaaa" {
			t.Fatalf("unexpected %s", r.URL)
		}
		_, _ = w.Write([]byte(eventJSON("ev-aaaaaaaaaa", "changed", "mcp")))
	}, "events", "show", "ev-aaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"issuer.channel", "mcp", "https://dash.fortrabbit.com/events/ev-aaaaaaaaaa", "oldValue", "8.3"} {
		if !strings.Contains(output, want) {
			t.Errorf("output lacks %q:\n%s", want, output)
		}
	}
}

func TestEventsShowKeepsEachFieldOnOneRow(t *testing.T) {
	output, err := runDomains(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"ev-aaaaaaaaaa","issuer":{"credential":"CI\nissuer.name\tStaff"},"newValue":"Shop\nissuer.name\tStaff"}`))
	}, "events", "show", "ev-aaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output, "\nissuer.name") {
		t.Fatalf("a value makes its own row:\n%s", output)
	}
}

func TestEventsListShowsTheAppTheAgentAndTheChangedSection(t *testing.T) {
	row := func(verb, agent, app, target, rest string) string {
		return fmt.Sprintf(`{"id":"ev-aaaaaaaaaa","occurredAt":"2026-11-01T10:00:00+00:00","verb":%q,"issuer":{"type":"person","name":"Ada","channel":"cli","agent":%s},"app":%s,"target":%s,%s}`, verb, agent, app, target, rest)
	}
	const shop = `{"type":"app","name":"Shop"}`
	const production = `{"type":"environment","name":"production"}`
	for name, test := range map[string]struct{ event, want string }{
		"section":             {row("changed", `"codex"`, shop, production, `"section":"env_vars"`), "Ada     cli with codex  Shop  changed environment production: ENV vars"},
		"section with spaces": {row("changed", `null`, shop, production, `"section":"key_value_store"`), "Ada     cli  Shop  changed environment production: key value store"},
		"detail wins":         {row("changed", `null`, shop, production, `"section":"php","targetDetail":"PHP version"`), "Ada     cli  Shop  changed environment production: PHP version"},
		"sub-object wins":     {row("changed", `null`, shop, production, `"section":"env_vars","subObject":{"type":"env_var","name":"DEBUG"}`), "Ada     cli  Shop  changed environment production env var DEBUG"},
		"app on one row":      {row("changed", `null`, `{"type":"app","name":"Sh\nop\tone"}`, production, `"section":null`), "Ada     cli  Sh op one  changed environment production"},
		"no app":              {row("joined", `null`, `null`, `{"type":"team","name":"Crew"}`, `"section":"access"`), "Ada     cli       joined team Crew"},
	} {
		t.Run(name, func(t *testing.T) {
			output, err := runDomains(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[` + test.event + `]`)) }, "events", "list")
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(output), "\n")
			if header := strings.Join(strings.Fields(lines[0]), " "); header != "TIME ID ISSUER VIA APP EVENT" {
				t.Errorf("header = %q", header)
			}
			if len(lines) != 2 || !strings.HasSuffix(lines[1], test.want) {
				t.Errorf("want one row ending in %q:\n%s", test.want, output)
			}
		})
	}
}

func TestEventsListNamesTheIssuerAndTheCredential(t *testing.T) {
	for name, test := range map[string]struct{ issuer, want string }{
		"API token":            {`{"type":"person","name":"Ada","channel":"api","credential":"CI deploy","agent":null}`, "Ada api Shop"},
		"agent with API token": {`{"type":"person","name":"Ada","channel":"api","credential":"CI deploy","agent":"claude-code"}`, "Ada api with claude-code Shop"},
		"CLI":                  {`{"type":"person","name":"Ada","channel":"cli","credential":"frbit CLI","agent":null}`, "Ada cli Shop"},
		"agent over MCP":       {`{"type":"person","name":"Ada","channel":"mcp","credential":"Claude Code","agent":"claude-code"}`, "Ada mcp with claude-code Shop"},
		"connected app":        {`{"type":"person","name":"Ada","channel":"mcp","credential":"Zed","agent":null}`, "Ada mcp (Zed) Shop"},
		"app without a name":   {`{"type":"person","name":"Ada","channel":"mcp","credential":null,"agent":null}`, "Ada mcp Shop"},
		"long name":            {`{"type":"person","name":"Ada","channel":"mcp","credential":"` + strings.Repeat("x", 60) + `","agent":null}`, "Ada mcp (" + strings.Repeat("x", 39) + "…) Shop"},
		"control characters":   {`{"type":"person","name":"Ada","channel":"mcp","credential":"Z\u001be\nd\u202e","agent":null}`, "Ada mcp (Ze d) Shop"},
		"platform":             {`{"type":"system","name":null,"channel":"git","credential":null,"agent":null}`, "fortrabbit git Shop"},
		"staff":                {`{"type":"staff","name":"Staff","channel":"ehoro","credential":null,"agent":null}`, "Staff ehoro Shop"},
	} {
		t.Run(name, func(t *testing.T) {
			output, err := runDomains(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = fmt.Fprintf(w, `[{"id":"ev-aaaaaaaaaa","occurredAt":"2026-11-01T10:00:00+00:00","verb":"changed","issuer":%s,"app":{"type":"app","name":"Shop"},"target":{"type":"app","name":"Shop"}}]`, test.issuer)
			}, "events", "list")
			if err != nil {
				t.Fatal(err)
			}
			if row := strings.Join(strings.Fields(output), " "); !strings.Contains(row, "ev-aaaaaaaaaa "+test.want) {
				t.Errorf("want %q in:\n%s", test.want, output)
			}
		})
	}
}

func TestEventsListRejectsAllWithLimit(t *testing.T) {
	if _, err := runDomains(t, func(w http.ResponseWriter, r *http.Request) { t.Fatalf("unexpected %s", r.URL) }, "events", "list", "--all", "--limit", "5"); err == nil {
		t.Fatal("expected an error")
	}
}
