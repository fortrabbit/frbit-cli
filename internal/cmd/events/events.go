// Package events builds the events command group: what changed on apps, environments, teams, payment methods and people, and who changed it.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"text/tabwriter"

	"github.com/fortrabbit/frbit-cli/internal/api"
	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/cmd/resource"
	"github.com/fortrabbit/frbit-cli/internal/cmdutil"
	"github.com/fortrabbit/frbit-cli/internal/iostreams"
	"github.com/fortrabbit/frbit-cli/internal/link"
	"github.com/spf13/cobra"
)

// maxPageSize is the largest page GET /v1/events returns.
const maxPageSize = 100

const maxCellTextLength = 40

// maxPages stops a server whose next links never end.
const maxPages = 1000

type event struct {
	ID           string  `json:"id"`
	URL          string  `json:"url"`
	OccurredAt   string  `json:"occurredAt"`
	Verb         string  `json:"verb"`
	Section      *string `json:"section"`
	Outcome      *string `json:"outcome"`
	Issuer       issuer  `json:"issuer"`
	App          *object `json:"app"`
	Target       object  `json:"target"`
	TargetDetail *string `json:"targetDetail"`
	SubObject    *object `json:"subObject"`
	OldValue     *string `json:"oldValue"`
	NewValue     *string `json:"newValue"`
	CausedCounts []count `json:"causedCounts"`
}

type issuer struct {
	Type       string  `json:"type"`
	Name       *string `json:"name"`
	Channel    string  `json:"channel"`
	Credential *string `json:"credential"`
	Agent      *string `json:"agent"`
}

type count struct {
	Count int `json:"count"`
}

type object struct {
	Type string  `json:"type"`
	Name *string `json:"name"`
}

func NewCmdEvents(factory *app.Factory) *cobra.Command {
	command := &cobra.Command{Use: "events", Short: "Show what changed and who changed it", Args: cobra.NoArgs}
	command.AddCommand(newCmdList(factory), newCmdGet(factory))
	return command
}

func newCmdList(factory *app.Factory) *cobra.Command {
	var appID, environment, teamID, search, cause, before, show string
	var limit int
	var all, printJSON bool
	command := &cobra.Command{
		Use:   "list",
		Short: "List events, newest first",
		Long:  "List what changed on your apps, environments, teams and payment methods, and what you changed, newest first: who changed it and through which channel (dashboard, api, cli, mcp or git; system, autoscaling or backfill for the platform; ehoro for fortrabbit staff). An event caused by another one is listed under its cause, and --cause <event> lists the events it caused; `frbit events get <event>` shows it with its link to the dashboard.\n\n--show all adds every event of the apps you pay for or reach through a team.\n\nWithout --all, it prints the newest --limit events and the command for the older ones. --environment takes an ID, a label from .fortrabbit/environments.yml, or app/environment by name.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if all && cmd.Flags().Changed("limit") {
				return errors.New("--all cannot be combined with --limit")
			}
			if show != "yours" && show != "all" {
				return errors.New("--show must be yours or all")
			}
			if limit < 1 {
				return errors.New("--limit must be at least 1")
			}
			for name, value := range map[string]string{"app": appID, "environment": environment, "team": teamID, "query": search, "cause": cause, "before": before} {
				if cmd.Flags().Changed(name) && strings.TrimSpace(value) == "" {
					return fmt.Errorf("--%s must not be empty", name)
				}
			}
			client, err := cmdutil.APIClient(cmd, factory)
			if err != nil {
				return err
			}
			query := url.Values{}
			for name, value := range map[string]string{"app": appID, "team": teamID, "q": search, "cause": cause, "before": before} {
				if value != "" {
					query.Set(name, value)
				}
			}
			if cmd.Flags().Changed("show") {
				query.Set("show", show)
			}
			if environment != "" {
				env, err := link.ReadEnvironment(cmd, client, environment)
				if err != nil {
					return err
				}
				query.Set("environment", env)
			}
			if all {
				limit = 0
			}
			listed, raw, older, err := fetch(cmd.Context(), client, query, limit)
			if err != nil {
				return err
			}
			if printJSON {
				return resource.WriteRaw(cmd, raw)
			}
			commandPath := cmd.CommandPath()
			if cmd.Flags().Changed("limit") {
				commandPath += fmt.Sprintf(" --limit %d", limit)
			}
			return write(cmd.OutOrStdout(), listed, older, commandPath, query)
		},
	}
	command.Flags().StringVar(&appID, "app", "", "Only events of this app and its environments, domains and SSH keys, an app ID")
	command.Flags().StringVar(&environment, "environment", "", "Only events of this environment and its domains and SSH keys")
	command.Flags().StringVar(&teamID, "team", "", "Only events of this team, a team ID")
	command.Flags().StringVarP(&search, "query", "q", "", "Search names, issuers and what changed, such as \"PHP version\"; an event ID finds that event")
	command.Flags().StringVar(&cause, "cause", "", "Only the events caused by this event, the ones its (+N caused) counts")
	command.Flags().StringVar(&show, "show", "yours", "yours, or all to add every event of the apps you pay for or reach through a team")
	command.Flags().StringVar(&before, "before", "", "Start after this event, the cursor the previous list printed")
	command.Flags().IntVar(&limit, "limit", 20, "Return at most N events, following further pages as needed")
	command.Flags().BoolVar(&all, "all", false, "Return every page")
	command.Flags().BoolVar(&printJSON, "json", false, "Print the events as JSON")
	return command
}

func newCmdGet(factory *app.Factory) *cobra.Command {
	var printJSON bool
	command := &cobra.Command{
		Use:     "get <event>",
		Aliases: []string{"show"},
		Short:   "Get an event with its values, issuer, channel and dashboard link",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := cmdutil.APIClient(cmd, factory)
			if err != nil {
				return err
			}
			response, err := client.GetResource(cmd.Context(), "/v1/events/"+url.PathEscape(args[0]))
			if err != nil {
				return err
			}
			return resource.Write(cmd, response, printJSON)
		},
	}
	command.Flags().BoolVar(&printJSON, "json", false, "Print the API response as JSON")
	return command
}

// fetch reads up to limit events, or all with 0, following rel="next". It returns them, a JSON array of them,
// and the ID to pass as --before for older events, empty when none are left.
func fetch(ctx context.Context, client *api.Client, query url.Values, limit int) ([]event, []byte, string, error) {
	listed := []event{}
	rawEvents := []json.RawMessage{}
	path := "/v1/events"
	query.Set("limit", fmt.Sprint(pageSize(limit)))
	for count := 0; ; count++ {
		if count >= maxPages {
			return nil, nil, "", fmt.Errorf("stopped after %d pages", maxPages)
		}
		body, links, err := client.GetWithLinks(ctx, path, query)
		if err != nil {
			return nil, nil, "", err
		}
		var page []event
		var rawPage []json.RawMessage
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, nil, "", fmt.Errorf("decode events: %w", err)
		}
		if err := json.Unmarshal(body, &rawPage); err != nil {
			return nil, nil, "", fmt.Errorf("decode events: %w", err)
		}
		listed = append(listed, page...)
		rawEvents = append(rawEvents, rawPage...)
		next := api.LinkRel(links, "next")
		if limit > 0 && len(listed) >= limit {
			hasOlder := len(listed) > limit || next != ""
			listed, rawEvents = listed[:limit], rawEvents[:limit]
			raw, err := json.Marshal(rawEvents)
			if err != nil || !hasOlder {
				return listed, raw, "", err
			}
			return listed, raw, listed[limit-1].ID, nil
		}
		if next == "" || len(page) == 0 {
			raw, err := json.Marshal(rawEvents)
			return listed, raw, "", err
		}
		if path, query, err = client.ResolveLink(next); err != nil {
			return nil, nil, "", err
		}
		if limit > 0 {
			query.Set("limit", fmt.Sprint(pageSize(limit-len(listed))))
		}
	}
}

func pageSize(limit int) int {
	if limit < 1 || limit > maxPageSize {
		return maxPageSize
	}
	return limit
}

func write(out io.Writer, listed []event, older, commandPath string, query url.Values) error {
	if len(listed) == 0 {
		_, err := fmt.Fprintln(out, "No events found.")
		return err
	}
	table := tabwriter.NewWriter(iostreams.Stripper(out), 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(table, "TIME\tID\tISSUER\tVIA\tAPP\tEVENT"); err != nil {
		return err
	}
	for _, listedEvent := range listed {
		if _, err := fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", listedEvent.OccurredAt, listedEvent.ID, iostreams.SingleLine(issuerName(listedEvent.Issuer)), iostreams.SingleLine(via(listedEvent.Issuer)), iostreams.SingleLine(appName(listedEvent.App)), iostreams.SingleLine(summary(listedEvent))); err != nil {
			return err
		}
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if older == "" {
		return nil
	}
	_, err := fmt.Fprintf(out, "\nOlder events: %s\n", olderCommand(commandPath, query, older))
	return err
}

// summary reads like the dashboard list: "changed environment production: PHP version 8.3 → 8.4".
func summary(listedEvent event) string {
	parts := []string{listedEvent.Verb, strings.ReplaceAll(listedEvent.Target.Type, "_", " ")}
	if listedEvent.Target.Name != nil {
		parts = append(parts, *listedEvent.Target.Name)
	}
	text := strings.Join(parts, " ")
	namesSubObject := listedEvent.SubObject != nil && listedEvent.SubObject.Name != nil
	if namesSubObject {
		text += " " + strings.ReplaceAll(listedEvent.SubObject.Type, "_", " ") + " " + *listedEvent.SubObject.Name
	}
	if listedEvent.TargetDetail != nil {
		text += ": " + *listedEvent.TargetDetail
	} else if listedEvent.Verb == "changed" && listedEvent.Section != nil && !namesSubObject {
		text += ": " + sectionName(*listedEvent.Section)
	}
	if listedEvent.OldValue != nil || listedEvent.NewValue != nil {
		text += " " + shorten(valueOrDash(listedEvent.OldValue)) + " → " + shorten(valueOrDash(listedEvent.NewValue))
	}
	if listedEvent.Outcome != nil {
		text += " (" + *listedEvent.Outcome + ")"
	}
	caused := 0
	for _, causedCount := range listedEvent.CausedCounts {
		caused += causedCount.Count
	}
	if caused > 0 {
		text += fmt.Sprintf(" (+%d caused)", caused)
	}
	return text
}

// issuerName calls the platform fortrabbit, like the dashboard.
func issuerName(eventIssuer issuer) string {
	if eventIssuer.Type == "system" {
		return "fortrabbit"
	}
	if eventIssuer.Name != nil && *eventIssuer.Name != "" {
		return *eventIssuer.Name
	}
	return eventIssuer.Type
}

// via follows the dashboard: the channel, the name of an API token or connected app in brackets, then the agent: "api (CI deploy)", "mcp (Zed)", "cli with codex".
func via(eventIssuer issuer) string {
	text := eventIssuer.Channel
	credential, agent := valueOrEmpty(eventIssuer.Credential), valueOrEmpty(eventIssuer.Agent)
	if credential != "" && (eventIssuer.Channel == "api" || (eventIssuer.Channel == "mcp" && agent == "")) {
		text += " (" + shorten(credential) + ")"
	}
	if agent != "" {
		text += " with " + agent
	}
	return text
}

// shorten keeps one long name or value from widening the column for every row.
func shorten(text string) string {
	characters := []rune(text)
	if len(characters) <= maxCellTextLength {
		return text
	}
	return string(characters[:maxCellTextLength-1]) + "…"
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func appName(eventApp *object) string {
	if eventApp == nil || eventApp.Name == nil {
		return ""
	}
	return *eventApp.Name
}

func sectionName(section string) string {
	if section == "env_vars" {
		return "ENV vars"
	}
	return strings.ReplaceAll(section, "_", " ")
}

func valueOrDash(value *string) string {
	if value == nil || *value == "" {
		return "-"
	}
	return *value
}

func olderCommand(commandPath string, query url.Values, older string) string {
	words := []string{commandPath}
	for _, name := range []string{"show", "app", "environment", "team", "cause"} {
		if value := query.Get(name); value != "" {
			words = append(words, "--"+name, shellQuote(value))
		}
	}
	if value := query.Get("q"); value != "" {
		words = append(words, "-q", shellQuote(value))
	}
	return strings.Join(append(words, "--before", older), " ")
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// shellQuote keeps a printed command safe to paste.
func shellQuote(value string) string {
	if shellSafe.MatchString(value) {
		return value
	}
	return "'" + strings.ReplaceAll(iostreams.SingleLine(value), "'", `'\''`) + "'"
}
