package cmdutil

import (
	"fmt"
	"io"
	"strings"

	"github.com/fortrabbit/frbit-cli/internal/api"
	"github.com/fortrabbit/frbit-cli/internal/iostreams"
)

// GitAppStep is the server's optional step while no fortrabbit GitHub App installation is active.
const GitAppStep = "install_git_app"

// GitAppInstruction stands in when the server sends the step without an instruction.
const GitAppInstruction = "Install the fortrabbit GitHub App to deploy from a repository"

// GitInstallCommand completes the GitHub App step.
const GitInstallCommand = "frbit git install"

// GitHubProvider is the Git provider the CLI supports.
const GitHubProvider = "github"

// GitProvider reads the optional provider argument: empty without one, an error for anything but github.
func GitProvider(args []string) (string, error) {
	if len(args) == 0 {
		return "", nil
	}
	if !strings.EqualFold(args[0], GitHubProvider) {
		return "", fmt.Errorf("unknown Git provider %q; the only provider is %s", args[0], GitHubProvider)
	}
	return GitHubProvider, nil
}

// WriteNextSteps prints the server's next setup step and, while it is open, the GitHub App step.
func WriteNextSteps(writer io.Writer, you api.You) error {
	if err := WriteNext(writer, you.Next); err != nil {
		return err
	}
	return WriteOpenStep(writer, you, GitAppStep, GitAppInstruction, GitInstallCommand)
}

// WriteNext prints the server's hint for the next setup step, if there is one.
func WriteNext(writer io.Writer, next *api.Step) error {
	if next == nil || next.Instruction == "" {
		return nil
	}
	if _, err := fmt.Fprintf(writer, "Next: %s\n", iostreams.StripControl(next.Instruction)); err != nil {
		return err
	}
	if next.URL != nil && *next.URL != "" {
		_, err := fmt.Fprintf(writer, "  %s\n", iostreams.StripControl(*next.URL))
		return err
	}
	return nil
}

// WriteOpenStep prints the optional step named name while it is open and not already the next step; fallback stands in for a missing instruction, command is the frbit command that completes it.
func WriteOpenStep(writer io.Writer, you api.You, name, fallback, command string) error {
	step := you.OptionalStep(name)
	if step == nil || step.Done || (you.Next != nil && you.Next.Step == name) {
		return nil
	}
	instruction := iostreams.StripControl(step.Instruction)
	if instruction == "" {
		instruction = fallback
	}
	if _, err := fmt.Fprintf(writer, "Optional: %s\n", instruction); err != nil {
		return err
	}
	if command != "" {
		if _, err := fmt.Fprintf(writer, "  %s\n", command); err != nil {
			return err
		}
	}
	if link := step.Link(); link != "" {
		_, err := fmt.Fprintf(writer, "  %s\n", link)
		return err
	}
	return nil
}
