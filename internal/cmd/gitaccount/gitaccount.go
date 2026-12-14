// Package gitaccount connects a Git account and lists the connected ones.
package gitaccount

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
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

const providerGitHub = "github"

var (
	pollInterval   = 3 * time.Second
	connectTimeout = 15 * time.Minute
)

// NewCmdConnect returns `git connect`.
func NewCmdConnect(factory *app.Factory) *cobra.Command {
	var noBrowser, add bool
	command := &cobra.Command{
		Use:   "connect [provider]",
		Short: "Install the fortrabbit GitHub App in the dashboard and wait for it",
		Long: `Install the fortrabbit GitHub App to deploy from repositories. The provider defaults to github,
the only one today.

Opens the dashboard install page in the browser unless --no-browser is set. The page connects
GitHub first when needed, then opens GitHub's install screen. The command waits up to 15 minutes
for the installation, then prints the GitHub user and the accounts and orgs the app is installed
on. With the app installed, it prints them right away; --add installs it on another account or org.`,
		Example:   "  frbit git connect\n  frbit git connect --add\n  frbit git connect github --no-browser",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{providerGitHub},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkProvider(args); err != nil {
				return err
			}
			return runConnect(cmd, factory, noBrowser, add)
		},
	}
	command.Flags().BoolVar(&noBrowser, "no-browser", false, "Print the URL without opening a browser")
	command.Flags().BoolVar(&add, "add", false, "Install the app on another GitHub account or org")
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

func runConnect(cmd *cobra.Command, factory *app.Factory, noBrowser, add bool) error {
	client, err := cmdutil.APIClient(cmd, factory)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	response, err := client.You(ctx)
	if err != nil {
		return err
	}
	you := response.You
	if you.GitAppInstalled && !add {
		return writeInstalled(out, you)
	}

	installURL, err := installPage(you, add)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "%s\nOpen this URL:\n%s\n\n", installInstruction(you, add), installURL); err != nil {
		return err
	}
	if !noBrowser && factory.OpenBrowser != nil {
		if err := factory.OpenBrowser(installURL); err != nil {
			_, _ = fmt.Fprintln(out, "Could not open a browser. Open the URL above to continue.")
		}
	}
	if _, err := fmt.Fprintf(out, "Waiting up to %d minutes for the fortrabbit GitHub App…\n", int(connectTimeout.Minutes())); err != nil {
		return err
	}

	before := you.GitInstallationAccounts
	installed, err := waitForInstallation(ctx, client, func(you api.You) bool {
		return you.GitAppInstalled && (!add || slices.ContainsFunc(you.GitInstallationAccounts, func(name string) bool { return !slices.Contains(before, name) }))
	})
	if err != nil {
		return err
	}
	return writeInstalled(out, installed)
}

// installPage is the dashboard page of the install_git_app step, which checks the person in the browser before it opens GitHub.
func installPage(you api.You, add bool) (string, error) {
	link := ""
	if step := you.OptionalStep(cmdutil.GitAppStep); step != nil {
		link = step.Link()
	}
	if link == "" {
		dashboardURL, err := config.DashboardURL()
		if err != nil {
			return "", err
		}
		link = dashboardURL + "/git/connect?" + url.Values{"provider": {providerGitHub}, "person": {you.PublicID}}.Encode()
	}
	if !add {
		return link, nil
	}
	parsed, err := url.Parse(link)
	if err != nil {
		return "", fmt.Errorf("read the install page URL: %w", err)
	}
	query := parsed.Query()
	query.Set("add", "1")
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func installInstruction(you api.You, add bool) string {
	if add {
		return "Install the fortrabbit GitHub App on another GitHub account or org."
	}
	if step := you.OptionalStep(cmdutil.GitAppStep); step != nil {
		if instruction := iostreams.StripControl(step.Instruction); instruction != "" {
			return instruction
		}
	}
	return cmdutil.GitAppInstruction + "."
}

func waitForInstallation(ctx context.Context, client *api.Client, done func(api.You) bool) (api.You, error) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	timer := time.NewTimer(pollInterval)
	defer timer.Stop()
	var lastErr error
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				timeout := fmt.Errorf("the fortrabbit GitHub App was not installed within %d minutes. An organization install may wait for an owner's approval, or the app went to a GitHub account the connected GitHub user can't reach; run frbit git connect again", int(connectTimeout.Minutes()))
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
		if done(response.You) {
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

func writeInstalled(out io.Writer, you api.You) error {
	if _, err := fmt.Fprint(out, connectedMessage(you.GitUsername)); err != nil {
		return err
	}
	names := make([]string, 0, len(you.GitInstallationAccounts))
	for _, name := range you.GitInstallationAccounts {
		names = append(names, iostreams.StripControl(name))
	}
	if len(names) == 0 {
		return nil
	}
	_, err := fmt.Fprintf(out, "The fortrabbit GitHub App is installed on: %s\n", strings.Join(names, ", "))
	return err
}
