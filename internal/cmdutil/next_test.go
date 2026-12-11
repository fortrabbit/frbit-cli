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

func TestWriteNextNamesTheCommandForConnectGit(t *testing.T) {
	url := "https://dash.example/you/settings"
	cases := map[string]string{
		ConnectGitStep:       "Next: Connect GitHub to deploy from a repository.\n  frbit git connect\n",
		"add_payment_method": "Next: Do it\n  https://dash.example/you/settings\n",
	}
	for step, want := range cases {
		var out bytes.Buffer
		if err := WriteNext(&out, &api.Step{Step: step, Instruction: "Do it", URL: &url}); err != nil || out.String() != want {
			t.Errorf("WriteNext(%s) = %q, %v; want %q", step, out.String(), err, want)
		}
	}
	var out bytes.Buffer
	if err := WriteNext(&out, &api.Step{Step: ConnectGitStep}); err != nil || !strings.Contains(out.String(), "frbit git connect") {
		t.Errorf("WriteNext without instruction = %q, %v", out.String(), err)
	}
}
