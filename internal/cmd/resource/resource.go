// Package resource supplies the common read-only command shape used by the
// public API's resource collections.
package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/fortrabbit/frbit-cli/internal/api"
	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/cmdutil"
	"github.com/fortrabbit/frbit-cli/internal/iostreams"
	"github.com/spf13/cobra"
)

type Field struct {
	Header string
	Key    string
	// Format renders the value in a table; nil uses the default rendering.
	Format func(value any) string
}

// QueryFilter is a list flag sent as a query parameter of the same name.
type QueryFilter struct {
	Name      string
	Shorthand string
	Usage     string
	// Resolve turns the flag value, possibly empty, into the value sent; "" sends nothing.
	Resolve func(cmd *cobra.Command, client *api.Client, value string) (string, error)
}

// ClientFilter is a list flag applied after the fetch: it keeps resources whose Key field equals the flag value.
type ClientFilter struct {
	Name  string
	Usage string
	Key   string
}

type DeleteSpec struct {
	Warning string
}

type Spec struct {
	Use            string
	Aliases        []string
	Singular       string
	Path           string
	Short          string
	Fields         []Field
	SupportsPage   bool
	SupportsFilter bool
	QueryFilters   []QueryFilter
	ClientFilters  []ClientFilter
	NoGet          bool
	// Decorate adds values to the resources before the table is printed; --json prints the API response as is.
	Decorate func(cmd *cobra.Command, client *api.Client, resources []api.Resource)
	Logs     bool
	Delete   *DeleteSpec
}

func NewCmdGroup(factory *app.Factory, spec Spec) *cobra.Command {
	command := &cobra.Command{
		Use:     spec.Use,
		Aliases: spec.Aliases,
		Short:   spec.Short,
		Args:    cobra.NoArgs,
	}
	command.AddCommand(NewCmdList(factory, spec))
	if !spec.NoGet {
		command.AddCommand(newCmdGet(factory, spec))
	}
	if spec.Logs {
		command.AddCommand(newCmdLogs(factory, spec))
	}
	if spec.Delete != nil {
		command.AddCommand(newCmdDelete(factory, spec))
	}
	return command
}

func listShort(spec Spec) string {
	return "List " + spec.Use + " available to the authenticated person"
}

// NewCmdList builds the list command of spec on its own, for groups that name it differently.
func NewCmdList(factory *app.Factory, spec Spec) *cobra.Command {
	var page int
	var limit int
	var all bool
	var publicIDs []string
	var printJSON bool
	filterValues := make(map[string]*string, len(spec.QueryFilters))
	clientValues := make(map[string]*string, len(spec.ClientFilters))
	command := &cobra.Command{
		Use:   "list",
		Short: listShort(spec),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if spec.SupportsPage && page < 1 {
				return fmt.Errorf("--page must be at least 1")
			}
			if all && cmd.Flags().Changed("page") {
				return fmt.Errorf("--all cannot be combined with --page")
			}
			if all && cmd.Flags().Changed("limit") {
				return fmt.Errorf("--all cannot be combined with --limit")
			}
			if cmd.Flags().Changed("limit") && limit < 1 {
				return fmt.Errorf("--limit must be at least 1")
			}
			filters := make(map[string]string, len(filterValues))
			for name, value := range filterValues {
				if cmd.Flags().Changed(name) && *value == "" {
					return fmt.Errorf("--%s must not be empty", name)
				}
				filters[name] = *value
			}
			clientFiltered := false
			for _, filter := range spec.ClientFilters {
				if cmd.Flags().Changed(filter.Name) && *clientValues[filter.Name] == "" {
					return fmt.Errorf("--%s must not be empty", filter.Name)
				}
				if *clientValues[filter.Name] != "" {
					clientFiltered = true
				}
			}
			client, err := clientFor(cmd, factory)
			if err != nil {
				return err
			}
			for _, filter := range spec.QueryFilters {
				if filter.Resolve == nil {
					continue
				}
				if filters[filter.Name], err = filter.Resolve(cmd, client, filters[filter.Name]); err != nil {
					return err
				}
			}
			var response api.ResourcesResponse
			if all || limit > 0 {
				fetchLimit := limit
				if clientFiltered {
					fetchLimit = 0 // the limit applies to the filtered result
				}
				startPage := 0
				if cmd.Flags().Changed("page") {
					startPage = page
				}
				response, err = client.ListAll(cmd.Context(), "/v1"+spec.Path, api.ListQuery(startPage, publicIDs, filters), fetchLimit)
			} else {
				listResources := client.ListResourcesWithTotal
				if printJSON {
					listResources = client.ListResources
				}
				response, err = listResources(cmd.Context(), "/v1"+spec.Path, page, publicIDs, filters)
			}
			if err != nil {
				return err
			}
			filtered := clientFiltered
			for _, filter := range spec.ClientFilters {
				if value := *clientValues[filter.Name]; value != "" {
					response = keepMatching(response, filter.Key, value)
				}
			}
			if clientFiltered && limit > 0 && len(response.Resources) > limit {
				response.Resources = response.Resources[:limit]
				response.TotalItems = limit
			}
			if printJSON {
				raw := response.Raw
				if filtered {
					if raw, err = json.Marshal(response.Resources); err != nil {
						return err
					}
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s\n", raw)
				return err
			}
			if spec.Decorate != nil {
				spec.Decorate(cmd, client, response.Resources)
			}
			return writeResources(cmd.OutOrStdout(), response.Resources, response.TotalItems, spec)
		},
	}
	if spec.SupportsPage {
		command.Flags().IntVar(&page, "page", 1, "Page number")
	}
	command.Flags().IntVar(&limit, "limit", 0, "Return at most N "+resourceLabel(spec.Use)+", following further pages as needed")
	command.Flags().BoolVar(&all, "all", false, "Return every page")
	if spec.SupportsFilter {
		command.Flags().StringSliceVar(&publicIDs, "id", nil, "Filter by public ID (repeatable)")
	}
	for _, filter := range spec.QueryFilters {
		filterValues[filter.Name] = command.Flags().StringP(filter.Name, filter.Shorthand, "", filter.Usage)
	}
	for _, filter := range spec.ClientFilters {
		clientValues[filter.Name] = command.Flags().String(filter.Name, "", filter.Usage)
	}
	command.Flags().BoolVar(&printJSON, "json", false, "Print the API response as JSON")
	return command
}

func keepMatching(response api.ResourcesResponse, key string, value string) api.ResourcesResponse {
	kept := make([]api.Resource, 0, len(response.Resources))
	for _, item := range response.Resources {
		if resourceValue(item[key]) == value {
			kept = append(kept, item)
		}
	}
	response.Resources = kept
	response.TotalItems = len(kept)
	return response
}

func newCmdGet(factory *app.Factory, spec Spec) *cobra.Command {
	var printJSON bool
	command := &cobra.Command{
		Use:   "get <public-id>",
		Short: "Get " + articleFor(spec.Singular) + " " + spec.Singular,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFor(cmd, factory)
			if err != nil {
				return err
			}
			response, err := client.GetResource(cmd.Context(), "/v1"+spec.Path+"/"+url.PathEscape(args[0]))
			if err != nil {
				return err
			}
			if printJSON {
				return WriteRaw(cmd, response.Raw)
			}
			return writeResource(cmd.OutOrStdout(), response.Resource)
		},
	}
	command.Flags().BoolVar(&printJSON, "json", false, "Print the API response as JSON")
	return command
}

// LogsPollInterval is the wait between polls of logs --follow; tests replace it.
var LogsPollInterval = 2 * time.Second

// LogsGrace is how long a follow waits for the log of a deployment that ended; tests replace it.
// The API holds back a log without an end marker, such as one over its line limit, for two minutes and caches that answer for ten seconds.
var LogsGrace = 150 * time.Second

// FollowErrorLimit is how long a follow goes on without reading the deployment's status; tests replace it.
var FollowErrorLimit = 5 * time.Minute

// maxFollowWait caps the Retry-After a follow waits out between two polls.
const maxFollowWait = time.Minute

// finalDeploymentStates end a deployment; anything else is still running.
var finalDeploymentStates = map[string]bool{"succeeded": true, "failed": true, "canceled": true, "unknown": true}

func newCmdLogs(factory *app.Factory, spec Spec) *cobra.Command {
	var printJSON, follow bool
	command := &cobra.Command{
		Use:   "logs <public-id>",
		Short: "Get deployment logs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFor(cmd, factory)
			if err != nil {
				return err
			}
			if follow {
				_, err := FollowDeploymentLogs(cmd.Context(), client, cmd.OutOrStdout(), cmd.ErrOrStderr(), args[0], printJSON)
				return err
			}
			response, err := client.GetResource(cmd.Context(), "/v1"+spec.Path+"/"+url.PathEscape(args[0])+"/logs")
			if err != nil {
				return err
			}
			if printJSON {
				return WriteRaw(cmd, response.Raw)
			}
			return writeLogs(cmd.OutOrStdout(), response.Resource)
		},
	}
	command.Flags().BoolVar(&follow, "follow", false, "Keep polling and print new lines until the deployment reaches a final state")
	command.Flags().BoolVar(&printJSON, "json", false, "Print the API response as JSON (one object per line with --follow)")
	return command
}

// FollowDeploymentLogs prints each log line once and stops when the deployment is final and its logs are complete, or LogsGrace after it ended.
// It returns the final status, also next to an error when only the log could not be read, or "" when ctx ended first. Transient errors wait and retry, for at most FollowErrorLimit without a status.
func FollowDeploymentLogs(ctx context.Context, client *api.Client, out, errOut io.Writer, publicID string, asJSON bool) (string, error) {
	path := "/v1/deployments/" + url.PathEscape(publicID)
	printed := 0
	announced := false
	lastStatus := time.Now()
	var ended time.Time
	for {
		status, complete, err := pollDeploymentLogs(ctx, client, out, path, &printed, asJSON)
		if ctx.Err() != nil {
			return "", nil
		}
		final := finalDeploymentStates[status]
		if final && complete {
			return status, nil
		}
		if status != "" {
			lastStatus = time.Now()
		}
		if final && ended.IsZero() {
			ended = time.Now()
		}
		wait := LogsPollInterval
		if err != nil {
			delay, transient := followDelay(err)
			if !transient || time.Since(lastStatus) > FollowErrorLimit {
				if !final {
					status = ""
				}
				return status, err
			}
			wait = min(delay, maxFollowWait)
		} else if !announced && printed == 0 {
			announced = true
			_, _ = fmt.Fprintln(errOut, "waiting for logs…")
		}
		if final {
			remaining := LogsGrace - time.Since(ended)
			if remaining <= 0 {
				_, _ = fmt.Fprintf(errOut, "the deployment ended (%s), but its log is not complete; try later: frbit deployments logs %s\n", status, iostreams.StripControl(publicID))
				return status, nil
			}
			wait = min(wait, remaining)
		}
		select {
		case <-ctx.Done():
			return "", nil
		case <-time.After(wait):
		}
	}
}

// outputError is a failed write of the log, which no retry heals.
type outputError struct{ error }

func (e outputError) Unwrap() error { return e.error }

// followDelay is api.TransientDelay that also waits out a 5xx: the follow only reads.
func followDelay(err error) (time.Duration, bool) {
	if errors.As(err, new(outputError)) {
		return 0, false
	}
	var httpErr *api.HTTPError
	if errors.As(err, &httpErr) && httpErr.Status >= 500 && httpErr.Status != 503 {
		return LogsPollInterval, true
	}
	return api.TransientDelay(err, LogsPollInterval)
}

// pollDeploymentLogs prints the new lines. It returns the status, also when only the logs failed, and whether the logs are complete.
func pollDeploymentLogs(ctx context.Context, client *api.Client, out io.Writer, path string, printed *int, asJSON bool) (string, bool, error) {
	deployment, err := client.GetResource(ctx, path)
	if err != nil {
		return "", false, err
	}
	status := strings.ToLower(resourceValue(deployment.Resource["status"]))
	response, err := client.GetResource(ctx, path+"/logs")
	if err != nil {
		return status, false, err
	}
	logs, _ := response.Resource["logs"].([]any)
	// The API returns lines in chronological order and only appends, so a count marks what was printed.
	if len(logs) > *printed {
		if err := writeLogLines(out, logs[*printed:], asJSON); err != nil {
			return status, false, outputError{err}
		}
		*printed = len(logs)
	}
	ready, _ := response.Resource["ready"].(bool)
	return status, ready, nil
}

func newCmdDelete(factory *app.Factory, spec Spec) *cobra.Command {
	var confirmation string
	command := &cobra.Command{
		Use:   "delete <public-id>",
		Short: "Delete " + articleFor(spec.Singular) + " " + spec.Singular,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			publicID := args[0]
			if err := cmdutil.CheckDestructive(factory, "deletion", publicID, confirmation); err != nil {
				return err
			}

			client, err := clientFor(cmd, factory)
			if err != nil {
				return err
			}
			response, err := client.GetResource(cmd.Context(), "/v1"+spec.Path+"/"+url.PathEscape(publicID))
			if err != nil {
				return err
			}
			if err := writeDeleteWarning(cmd.ErrOrStderr(), spec, response.Resource, publicID); err != nil {
				return err
			}

			confirmed, err := cmdutil.ConfirmDestructiveContext(cmd.Context(), factory, cmd.ErrOrStderr(), "deletion", publicID, confirmation, "")
			if err != nil {
				return err
			}
			if !confirmed {
				return cmdutil.Aborted(cmd.ErrOrStderr())
			}

			if err := client.DeleteResource(cmd.Context(), "/v1"+spec.Path+"/"+url.PathEscape(publicID)); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Deleted %s %s.\n", spec.Singular, publicID)
			return err
		},
	}
	command.Flags().StringVar(&confirmation, "confirm", "", "Confirm by repeating the ID to delete")
	return command
}

func writeDeleteWarning(output io.Writer, spec Spec, resource api.Resource, publicID string) error {
	label := spec.Singular
	if label != "" {
		label = strings.ToUpper(label[:1]) + label[1:]
	}
	name, _ := resource["name"].(string)
	name = iostreams.StripControl(name)
	if name == "" {
		if _, err := fmt.Fprintf(output, "%s: %s\n\n", label, publicID); err != nil {
			return err
		}
	} else if _, err := fmt.Fprintf(output, "%s: %s (%s)\n\n", label, name, publicID); err != nil {
		return err
	}
	_, err := fmt.Fprintf(output, "WARNING: %s This cannot be undone.\n\n", spec.Delete.Warning)
	return err
}

func articleFor(singular string) string {
	if singular != "" && strings.ContainsAny(strings.ToLower(singular[:1]), "aeiou") {
		return "an"
	}
	return "a"
}

// AddPageFlags binds --limit and --all for ListPaged to a list command without --page.
func AddPageFlags(command *cobra.Command, noun string, limit *int, all *bool) {
	command.Flags().IntVar(limit, "limit", 0, "Return at most N "+noun+", following further pages as needed")
	command.Flags().BoolVar(all, "all", false, "Return every page")
}

// ListPaged returns the first page of path with the query filters, or with --all or --limit the resources of further pages too.
// With withTotal the first page alone carries the total of every page; --json then still prints the API response as is.
func ListPaged(cmd *cobra.Command, client *api.Client, path string, filters map[string]string, limit int, all, withTotal bool) (api.ResourcesResponse, error) {
	if all && cmd.Flags().Changed("limit") {
		return api.ResourcesResponse{}, fmt.Errorf("--all cannot be combined with --limit")
	}
	if cmd.Flags().Changed("limit") && limit < 1 {
		return api.ResourcesResponse{}, fmt.Errorf("--limit must be at least 1")
	}
	if all || limit > 0 {
		return client.ListAll(cmd.Context(), path, api.ListQuery(0, nil, filters), limit)
	}
	if withTotal {
		return client.ListResourcesWithTotal(cmd.Context(), path, 0, nil, filters)
	}
	return client.ListResources(cmd.Context(), path, 0, nil, filters)
}

func clientFor(command *cobra.Command, factory *app.Factory) (*api.Client, error) {
	return cmdutil.APIClient(command, factory)
}

// WriteResources prints resources as the table of spec followed by the total line.
func WriteResources(output io.Writer, resources []api.Resource, totalItems int, spec Spec) error {
	return writeResources(output, resources, totalItems, spec)
}

// Write prints the API response with printJSON, else the resource as a table.
func Write(cmd *cobra.Command, response api.ResourceResponse, printJSON bool) error {
	if printJSON {
		return WriteRaw(cmd, response.Raw)
	}
	return WriteResource(cmd.OutOrStdout(), response.Resource)
}

// WriteRaw prints an API response body on its own line.
func WriteRaw(cmd *cobra.Command, raw []byte) error {
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\n", raw)
	return err
}

func WriteResource(output io.Writer, value api.Resource) error {
	return writeResource(output, value)
}

func writeResources(output io.Writer, resources []api.Resource, totalItems int, spec Spec) error {
	if len(resources) == 0 {
		if _, err := fmt.Fprintln(output, "No "+resourceLabel(spec.Use)+" found."); err != nil {
			return err
		}
	} else {
		table := tabwriter.NewWriter(iostreams.Stripper(output), 0, 4, 2, ' ', 0)
		for index, field := range spec.Fields {
			if index > 0 {
				_, _ = fmt.Fprint(table, "\t")
			}
			if _, err := fmt.Fprint(table, field.Header); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(table); err != nil {
			return err
		}
		for _, resource := range resources {
			for index, field := range spec.Fields {
				if index > 0 {
					_, _ = fmt.Fprint(table, "\t")
				}
				value := resourceValue(resource[field.Key])
				if field.Format != nil {
					value = field.Format(resource[field.Key])
				}
				if _, err := fmt.Fprint(table, value); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintln(table); err != nil {
				return err
			}
		}
		if err := table.Flush(); err != nil {
			return err
		}
	}

	label := resourceLabel(spec.Use)
	if totalItems == 1 {
		label = spec.Singular
	}
	_, err := fmt.Fprintf(output, "\nTotal: %d %s\n", totalItems, label)
	return err
}

func resourceLabel(value string) string {
	return strings.ReplaceAll(value, "-", " ")
}

func writeResource(output io.Writer, resource api.Resource) error {
	keys := make([]string, 0, len(resource))
	for key := range resource {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	table := tabwriter.NewWriter(iostreams.Stripper(output), 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(table, "FIELD\tVALUE"); err != nil {
		return err
	}
	for _, key := range keys {
		if nested, ok := resource[key].(map[string]any); ok && len(nested) > 0 {
			if err := writeNested(table, key, nested); err != nil {
				return err
			}
			continue
		}
		if _, err := fmt.Fprintf(table, "%s\t%s\n", key, iostreams.SingleLine(resourceValue(resource[key]))); err != nil {
			return err
		}
	}
	return table.Flush()
}

// writeNested prints an object as one dotted row per field, e.g. deployment.trigger.
func writeNested(table io.Writer, prefix string, nested map[string]any) error {
	keys := make([]string, 0, len(nested))
	for key := range nested {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, err := fmt.Fprintf(table, "%s.%s\t%s\n", prefix, key, iostreams.SingleLine(resourceValue(nested[key]))); err != nil {
			return err
		}
	}
	return nil
}

func writeLogs(output io.Writer, resource api.Resource) error {
	logs, ok := resource["logs"].([]any)
	if !ok || len(logs) == 0 {
		message := "No deployment logs found."
		if ready, known := resource["ready"].(bool); known && !ready {
			message = "Deployment logs are still being collected. Try again shortly or use --follow."
		}
		_, err := fmt.Fprintln(output, message)
		return err
	}
	return writeLogLines(output, logs, false)
}

func writeLogLines(output io.Writer, logs []any, asJSON bool) error {
	for _, value := range logs {
		entry, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if asJSON {
			raw, err := json.Marshal(entry)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(output, "%s\n", raw); err != nil {
				return err
			}
			continue
		}
		if _, err := fmt.Fprintf(output, "%s\t%s\n", iostreams.StripControl(resourceValue(entry["time"])), iostreams.StripControl(resourceValue(entry["log"]))); err != nil {
			return err
		}
	}
	return nil
}

func resourceValue(value any) string {
	if value == nil {
		return ""
	}
	switch value := value.(type) {
	case string:
		return value
	case []any:
		parts := make([]string, 0, len(value))
		for _, item := range value {
			parts = append(parts, resourceValue(item))
		}
		return strings.Join(parts, ",")
	case map[string]any:
		if flat, ok := flatObject(value); ok {
			return flat
		}
		encoded, err := json.Marshal(value)
		if err == nil {
			return string(encoded)
		}
		return fmt.Sprint(value)
	default:
		encoded, err := json.Marshal(value)
		if err == nil {
			return string(encoded)
		}
		return fmt.Sprint(value)
	}
}

// periodOrder puts retention periods in calendar order; other keys sort alphabetically after them.
var periodOrder = map[string]int{"daily": 1, "weekly": 2, "monthly": 3, "yearly": 4}

// flatObject renders an object of plain values as "daily 7, weekly 4"; it reports false when a value is itself an object or a list.
func flatObject(value map[string]any) (string, bool) {
	if len(value) == 0 {
		return "", false
	}
	keys := make([]string, 0, len(value))
	for key, item := range value {
		switch item.(type) {
		case map[string]any, []any:
			return "", false
		}
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		rankI, rankJ := periodOrder[keys[i]], periodOrder[keys[j]]
		if rankI != rankJ && rankI != 0 && rankJ != 0 {
			return rankI < rankJ
		}
		if (rankI == 0) != (rankJ == 0) {
			return rankI != 0
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+" "+resourceValue(value[key]))
	}
	return strings.Join(parts, ", "), true
}
