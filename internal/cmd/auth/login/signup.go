package login

import (
	"fmt"
	"strings"

	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/cmdutil"
	"github.com/spf13/cobra"
)

const providerGitHub = "github"

const signupHelp = `Sign up for fortrabbit in the browser and store the credential like frbit auth login.

Without a provider, it is the same as frbit auth login: the sign-in page also creates accounts.
With github, the browser opens GitHub's "Authorize fortrabbit" screen right away. GitHub returns to
the dashboard, which creates the account, or signs in an account that already logs in with that
GitHub user. After the consent page, the done page offers the fortrabbit GitHub App install, which
frbit git install also starts.`

func NewCmdSignup(factory *app.Factory, runF func(*Options) error) *cobra.Command {
	options := &Options{Factory: factory}
	command := &cobra.Command{
		Annotations: map[string]string{cmdutil.OwnJSONErrors: "true"},
		Use:         "signup [provider]",
		Short:       "Sign up for fortrabbit in the browser, with GitHub if named",
		Long:        signupHelp,
		Example:     "  frbit auth signup github\n  frbit auth signup github --json\n  frbit auth signup",
		Args:        cobra.MaximumNArgs(1),
		ValidArgs:   []string{providerGitHub},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				if !strings.EqualFold(args[0], providerGitHub) {
					return fmt.Errorf("unknown sign-up provider %q; the only provider is %s", args[0], providerGitHub)
				}
				options.Provider = providerGitHub
			}
			options.Command = cmd
			if runF != nil {
				return runF(options)
			}
			return run(options)
		},
	}
	command.Flags().BoolVar(&options.NoBrowser, "no-browser", false, "Print the sign-up URL without opening a browser")
	command.Flags().BoolVar(&options.JSON, "json", false, "Print the sign-up URL, the confirmation code and the result as JSON lines")
	command.Flags().StringVar(&options.Name, "name", "", "Suggest a name for the new account")
	return command
}
