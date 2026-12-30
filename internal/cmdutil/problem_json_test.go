package cmdutil

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/fortrabbit/frbit-cli/internal/api"
	"github.com/spf13/cobra"
)

func TestWriteProblemJSONNamesAnEndpointThatIsNotAvailable(t *testing.T) {
	command := &cobra.Command{}
	command.Flags().Bool("json", true, "")
	var out bytes.Buffer
	if !WriteProblemJSON(command, &api.NotAvailableError{Host: "api.example.com"}, &out) {
		t.Fatal("nothing written")
	}
	var problem api.Problem
	if err := json.Unmarshal(out.Bytes(), &problem); err != nil {
		t.Fatal(err)
	}
	if problem.Type != "endpoint-not-available" || problem.Status != 404 || problem.Detail != "this command is not available on api.example.com (yet)" {
		t.Fatalf("problem = %#v", problem)
	}
}
