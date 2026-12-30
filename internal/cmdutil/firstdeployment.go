package cmdutil

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/fortrabbit/frbit-cli/internal/api"
	"github.com/fortrabbit/frbit-cli/internal/iostreams"
)

type deploymentRequest struct {
	Deployment struct {
		StartFirstDeployment bool `json:"startFirstDeployment"`
	} `json:"deployment"`
}

// StartsDeployment reports whether the create payload of an app or an environment, from the flags or --file, asks for the first deployment.
func StartsDeployment(payload any) bool {
	var body struct {
		deploymentRequest
		InitialEnvironment deploymentRequest `json:"initialEnvironment"`
	}
	if raw, err := json.Marshal(payload); err == nil {
		_ = json.Unmarshal(raw, &body)
	}
	return body.Deployment.StartFirstDeployment || body.InitialEnvironment.Deployment.StartFirstDeployment
}

// WriteFirstDeployment names the deployment a create started, or says that none started. The create response has no deployment ID, so it is looked up; a failed lookup points to the list, since the create itself succeeded.
func WriteFirstDeployment(ctx context.Context, client *api.Client, out io.Writer, environmentID string) error {
	out = iostreams.Stripper(out)
	if environmentID == "" {
		_, err := fmt.Fprint(out, "\nCheck the first deployment:\n  frbit deployments list\n")
		return err
	}
	response, err := client.ListResources(ctx, "/v1/deployments", 0, nil, map[string]string{"environment": environmentID})
	if err != nil {
		_, err = fmt.Fprintf(out, "\nCould not look up the first deployment. Check it:\n  frbit deployments list -e %s\n", environmentID)
		return err
	}
	if len(response.Resources) == 0 {
		_, err = fmt.Fprintf(out, "\nNo deployment started. Start one:\n  frbit environments deploy %s\n", environmentID)
		return err
	}
	deployment := response.Resources[0]
	_, err = fmt.Fprintf(out, "\nDeployment: %v (%v)\n  frbit deployments logs %v --follow\n", deployment["publicId"], deployment["status"], deployment["publicId"])
	return err
}
