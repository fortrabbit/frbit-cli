// Package gitapp installs the fortrabbit GitHub App and lists its installations.
package gitapp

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
	installTimeout = 15 * time.Minute
)

// NewCmdInstall returns `git install`.
func NewCmdInstall(factory *app.Factory) *cobra.Command {
	var noBrowser, add bool
	command := &cobra.Command{
		Use:   "install [provider]",
		Short: "Install the fortrabbit GitHub App in the dashboard and wait for it",
		Long: `Install the fortrabbit GitHub App to deploy from repositories. The provider defaults to github,
the only one today.

Opens the dashboard install page in the browser unless --no-browser is set. The page lets GitHub
authorize repository access first when needed, then opens GitHub's install screen. The command
waits up to 15 minutes for the installation, then prints the GitHub user and the accounts and orgs
the app is installed on. With the app installed, it prints them right away; --add installs it on
another account or org.`,
		Example:   "  frbit git install\n  frbit git install --add\n  frbit git install github --no-browser",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{providerGitHub},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkProvider(args); err != nil {
				return err
			}
			return runInstall(cmd, factory, noBrowser, add)
		},
	}
	command.Flags().BoolVar(&noBrowser, "no-browser", false, "Print the URL without opening a browser")
	command.Flags().BoolVar(&add, "add", false, "Install the app on another GitHub account or org")
	return command
}

// NewCmdInstallations returns `git installations`.
func NewCmdInstallations(factory *app.Factory) *cobra.Command {
	var printJSON bool
	command := &cobra.Command{
		Use:   "installations",
		Short: "List the GitHub accounts and orgs the fortrabbit GitHub App is installed on",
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
			list := installationsOf(you.You)
			out := cmd.OutOrStdout()
			if printJSON {
				return cmdutil.WriteJSONLine(out, list)
			}
			if len(list) == 0 {
				_, err := fmt.Fprintf(out, "The fortrabbit GitHub App is not installed. Install it with:\n  %s\n", cmdutil.GitInstallCommand)
				return err
			}
			rows := make([]api.Resource, 0, len(list))
			for _, installation := range list {
				rows = append(rows, api.Resource{"provider": installation.Provider, "account": installation.Account, "user": installation.User})
			}
			return resource.WriteResources(out, rows, len(rows), resource.Spec{
				Use: "installations", Singular: "installation",
				Fields: []resource.Field{{Header: "PROVIDER", Key: "provider"}, {Header: "INSTALLED ON", Key: "account"}, {Header: "GITHUB USER", Key: "user"}},
			})
		},
	}
	command.Flags().BoolVar(&printJSON, "json", false, "Print the installations as JSON")
	return command
}

type installation struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
	User     string `json:"user"`
}

// installationsOf lists the installations that are not suspended, the ones that give repository access.
func installationsOf(you api.You) []installation {
	list := make([]installation, 0, len(you.GitInstallationAccounts))
	for _, account := range you.GitInstallationAccounts {
		list = append(list, installation{Provider: providerGitHub, Account: account, User: you.GitUsername})
	}
	return list
}

func checkProvider(args []string) error {
	if len(args) == 0 || strings.EqualFold(args[0], providerGitHub) {
		return nil
	}
	return fmt.Errorf("unknown Git provider %q; the only provider is %s", args[0], providerGitHub)
}

func runInstall(cmd *cobra.Command, factory *app.Factory, noBrowser, add bool) error {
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
	if _, err := fmt.Fprintf(out, "Waiting up to %d minutes for the fortrabbit GitHub App…\n", int(installTimeout.Minutes())); err != nil {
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
// Adding an account always starts on the install page: the step's link may point at the suspended installations instead.
func installPage(you api.You, add bool) (string, error) {
	if step := you.OptionalStep(cmdutil.GitAppStep); step != nil && !add {
		if link := step.Link(); link != "" {
			return link, nil
		}
	}
	dashboardURL, err := config.DashboardURL()
	if err != nil {
		return "", err
	}
	query := url.Values{"provider": {providerGitHub}, "person": {you.PublicID}}
	if add {
		query.Set("add", "1")
	}
	return dashboardURL + "/git/connect?" + query.Encode(), nil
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
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	timer := time.NewTimer(pollInterval)
	defer timer.Stop()
	var lastErr error
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				timeout := fmt.Errorf("the fortrabbit GitHub App was not installed within %d minutes. An organization install may wait for an owner's approval, or the app went to a GitHub account the connected GitHub user can't reach; run "+cmdutil.GitInstallCommand+" again", int(installTimeout.Minutes()))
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

func userMessage(user string) string {
	if user = iostreams.StripControl(user); user != "" {
		return "GitHub user: " + user + "\n"
	}
	return ""
}

func writeInstalled(out io.Writer, you api.You) error {
	if _, err := fmt.Fprint(out, userMessage(you.GitUsername)); err != nil {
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
