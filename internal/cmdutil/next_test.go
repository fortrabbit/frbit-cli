package cmdutil

import (
	"bytes"
	"strings"
	"testing"

	"github.com/fortrabbit/frbit-cli/internal/api"
)

func TestWriteOpenStepFallsBackAndStripsControl(t *testing.T) {
	url := "https://dash.example/ssh"
	cases := map[string]string{
		"":                 "Optional: Add an SSH key\n  frbit ssh-keys add\n  https://dash.example/ssh\n",
		"Add a key\x1b[2J": "Optional: Add a key[2J\n  frbit ssh-keys add\n  https://dash.example/ssh\n",
	}
	for instruction, want := range cases {
		var out bytes.Buffer
		you := api.You{Optional: []api.OptionalStep{{Step: "add_ssh_key", Instruction: instruction, URL: &url}}}
		if err := WriteOpenStep(&out, you, "add_ssh_key", "Add an SSH key", "frbit ssh-keys add"); err != nil || out.String() != want {
			t.Errorf("WriteOpenStep(%q) = %q, %v; want %q", instruction, out.String(), err, want)
		}
	}
}

func TestWriteNextPrintsTheInstructionAndURL(t *testing.T) {
	url := "https://dash.example/pay"
	var out bytes.Buffer
	if err := WriteNext(&out, &api.Step{Step: "add_payment_method", Instruction: "Do it", URL: &url}); err != nil || out.String() != "Next: Do it\n  https://dash.example/pay\n" {
		t.Errorf("WriteNext = %q, %v", out.String(), err)
	}
}

func TestWriteOpenStepNamesGitConnectForTheGitAppStep(t *testing.T) {
	url := "https://dash.example/git/connect?provider=github"
	var out bytes.Buffer
	you := api.You{Optional: []api.OptionalStep{{Step: GitAppStep, URL: &url}}}
	if err := WriteOpenStep(&out, you, GitAppStep, GitAppInstruction, GitInstallCommand); err != nil || !strings.Contains(out.String(), "Optional: "+GitAppInstruction+"\n  frbit git install\n") {
		t.Errorf("WriteOpenStep = %q, %v", out.String(), err)
	}
}
