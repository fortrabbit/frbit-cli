// Package gitaccount connects a Git account and lists the connected ones.
package gitaccount

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/fortrabbit/frbit-cli/internal/api"
	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/cmd/resource"
	"github.com/fortrabbit/frbit-cli/internal/cmdutil"
	"github.com/fortrabbit/frbit-cli/internal/config"
	"github.com/fortrabbit/frbit-cli/internal/iostreams"
	"github.com/spf13/cobra"
)

const (
	providerGitHub = "github"
	installURL     = "https://github.com/apps/fortrabbit/installations/new"
)

var (
	pollInterval   = 3 * time.Second
	connectTimeout = 15 * time.Minute
)

// NewCmdConnect returns `git connect`.
func NewCmdConnect(factory *app.Factory) *cobra.Command {
	var noBrowser bool
	command := &cobra.Command{
		Use:   "connect [provider]",
		Short: "Connect GitHub in the dashboard and wait for it",
		Long: `Connect a Git account to deploy from its repositories. The provider defaults to github,
the only one today.

Opens the dashboard page with Add GitHub in the browser unless --no-browser is set, waits up to
15 minutes for the connection, then prints the GitHub user and the accounts and orgs the
fortrabbit GitHub App is installed on. With GitHub already connected, it prints them right away.`,
		Example:   "  frbit git connect\n  frbit git connect github --no-browser",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{providerGitHub},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkProvider(args); err != nil {
				return err
			}
			return runConnect(cmd, factory, noBrowser)
		},
	}
	command.Flags().BoolVar(&noBrowser, "no-browser", false, "Print the URL without opening a browser")
	return command
}

// NewCmdAccounts returns `git accounts`.
func NewCmdAccounts(factory *app.Factory) *cobra.Command {
	var printJSON bool
	command := &cobra.Command{
		Use:   "accounts",
		Short: "List connected Git accounts and where the fortrabbit GitHub App is installed",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := cmdutil.APIClient(cmd, factory)
			if err != nil {
				return err
			}
			you, err := client.You(cmd.Context())
			if err != nil {
				return err
			}
			accounts := accountsOf(you.You)
			out := cmd.OutOrStdout()
			if printJSON {
				return cmdutil.WriteJSONLine(out, accounts)
			}
			if len(accounts) == 0 {
				_, err := fmt.Fprint(out, "No Git account connected. Connect GitHub with:\n  frbit git connect\n")
				return err
			}
			rows := make([]api.Resource, 0, len(accounts))
			for _, account := range accounts {
				rows = append(rows, api.Resource{"provider": account.Provider, "user": account.User, "installations": strings.Join(account.Installations, ", ")})
			}
			return resource.WriteResources(out, rows, len(rows), resource.Spec{
				Use: "Git accounts", Singular: "Git account",
				Fields: []resource.Field{{Header: "PROVIDER", Key: "provider"}, {Header: "USER", Key: "user"}, {Header: "INSTALLED ON", Key: "installations"}},
			})
		},
	}
	command.Flags().BoolVar(&printJSON, "json", false, "Print the accounts as JSON")
	return command
}

type account struct {
	Provider      string   `json:"provider"`
	User          string   `json:"user"`
	Installations []string `json:"installations"`
}

func accountsOf(you api.You) []account {
	if !you.GitAccountConnected {
		return []account{}
	}
	installations := you.GitInstallationAccounts
	if installations == nil {
		installations = []string{}
	}
	return []account{{Provider: providerGitHub, User: you.GitUsername, Installations: installations}}
}

func checkProvider(args []string) error {
	if len(args) == 0 || strings.EqualFold(args[0], providerGitHub) {
		return nil
	}
	return fmt.Errorf("unknown Git provider %q; the only provider is %s", args[0], providerGitHub)
}

func runConnect(cmd *cobra.Command, factory *app.Factory, noBrowser bool) error {
	client, err := cmdutil.APIClient(cmd, factory)
	if err != nil {
		return err
	}
	dashboardURL, err := config.DashboardURL()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	response, err := client.You(ctx)
	if err != nil {
		return err
	}
	if response.You.GitAccountConnected {
		if _, err := fmt.Fprint(out, connectedMessage(response.You.GitUsername)); err != nil {
			return err
		}
		return writeInstallations(out, response.You, dashboardURL)
	}

	connectURL := dashboardURL + "/you/settings"
	if next := response.You.Next; next != nil && next.Step == cmdutil.ConnectGitStep {
		if link := (api.OptionalStep{URL: next.URL}).Link(); link != "" {
			connectURL = link
		}
	}
	if _, err := fmt.Fprintf(out, "Open this URL and choose Add GitHub:\n%s\n\n", connectURL); err != nil {
		return err
	}
	if !noBrowser && factory.OpenBrowser != nil {
		if err := factory.OpenBrowser(connectURL); err != nil {
			_, _ = fmt.Fprintln(out, "Could not open a browser. Open the URL above to continue.")
		}
	}
	if _, err := fmt.Fprintf(out, "Waiting up to %d minutes for the GitHub connection…\n", int(connectTimeout.Minutes())); err != nil {
		return err
	}

	you, err := waitForConnection(ctx, client)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprint(out, connectedMessage(you.GitUsername)); err != nil {
		return err
	}
	return writeInstallations(out, you, dashboardURL)
}

func waitForConnection(ctx context.Context, client *api.Client) (api.You, error) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	timer := time.NewTimer(pollInterval)
	defer timer.Stop()
	var lastErr error
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				timeout := fmt.Errorf("GitHub was not connected within %d minutes; run frbit git connect again", int(connectTimeout.Minutes()))
				if lastErr != nil {
					return api.You{}, fmt.Errorf("%w (last check failed: %v)", timeout, lastErr)
				}
				return api.You{}, timeout
			}
			return api.You{}, ctx.Err()
		case <-timer.C:
		}
		response, err := client.You(ctx)
		if err != nil {
			if ctx.Err() != nil {
				continue
			}
			delay, ok := retryDelay(err)
			if !ok {
				return api.You{}, err
			}
			lastErr = err
			timer.Reset(delay)
			continue
		}
		if response.You.GitAccountConnected {
			return response.You, nil
		}
		lastErr = nil
		timer.Reset(pollInterval)
	}
}

// retryDelay keeps the wait going through network failures, rate limits and gateway errors, honouring Retry-After; anything else ends it.
func retryDelay(err error) (time.Duration, bool) {
	if httpErr, ok := errors.AsType[*api.HTTPError](err); ok && (httpErr.Status == http.StatusBadGateway || httpErr.Status == http.StatusGatewayTimeout) {
		return pollInterval, true
	}
	delay, ok := api.TransientDelay(err, pollInterval)
	return max(delay, pollInterval), ok
}

func connectedMessage(user string) string {
	if user = iostreams.StripControl(user); user != "" {
		return "GitHub is connected as " + user + ".\n"
	}
	return "GitHub is connected.\n"
}

func writeInstallations(out io.Writer, you api.You, dashboardURL string) error {
	if len(you.GitInstallationAccounts) > 0 {
		names := make([]string, 0, len(you.GitInstallationAccounts))
		for _, name := range you.GitInstallationAccounts {
			names = append(names, iostreams.StripControl(name))
		}
		_, err := fmt.Fprintf(out, "The fortrabbit GitHub App is installed on: %s\n", strings.Join(names, ", "))
		return err
	}
	if _, err := fmt.Fprintln(out, "The fortrabbit GitHub App is not installed on any GitHub account or org yet. Install it to deploy from a repository."); err != nil {
		return err
	}
	// Other dashboards, such as the dev cluster's, pair with another GitHub App.
	if dashboardURL == config.DefaultDashboardURL {
		_, err := fmt.Fprintf(out, "  %s\n", installURL)
		return err
	}
	return nil
}
