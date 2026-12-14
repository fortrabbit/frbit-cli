package login

import (
	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/cmdutil"
	"github.com/spf13/cobra"
)

const signupHelp = `Sign up for fortrabbit in the browser and store the credential like frbit auth login.

Without a provider, it is the same as frbit auth login. With github, the browser opens GitHub's
"Authorize fortrabbit" screen right away. Signing up does not install the fortrabbit GitHub App:
run frbit git install for that.`

func NewCmdSignup(factory *app.Factory, runF func(*Options) error) *cobra.Command {
	command, options := newCmd(factory, runF)
	command.Use = "signup [provider]"
	command.Short = "Sign up for fortrabbit in the browser, with GitHub if named"
	command.Long = signupHelp
	command.Example = "  frbit auth signup github\n  frbit auth signup github --json\n  frbit auth signup"
	command.Args = cobra.MaximumNArgs(1)
	command.ValidArgs = []string{cmdutil.GitHubProvider}
	run := command.RunE
	command.RunE = func(cmd *cobra.Command, args []string) error {
		provider, err := cmdutil.GitProvider(args)
		if err != nil {
			return err
		}
		options.Provider = provider
		return run(cmd, args)
	}
	return command
}
