package environments

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fortrabbit/frbit-cli/internal/cmd/resource"
)

// deployAPI starts dp-abc123, which is building on the first poll and in the final status after it.
func deployAPI(final string) func(request, http.ResponseWriter) {
	polls := 0
	return func(r request, w http.ResponseWriter) {
		switch r.method + " " + r.path {
		case "POST /v1/environments/en-a1b2c3/deployments":
			echo(w, 201, `{"publicId":"dp-abc123","status":"pending"}`)
		case "GET /v1/deployments/dp-abc123":
			polls++
			status := "building"
			if polls > 1 {
				status = final
			}
			echo(w, 200, `{"publicId":"dp-abc123","status":"`+status+`"}`)
		case "GET /v1/deployments/dp-abc123/logs":
			if polls > 1 {
				echo(w, 200, `{"ready":true,"logs":[{"time":"t1","log":"build"},{"time":"t2","log":"done"}]}`)
				return
			}
			echo(w, 200, `{"ready":false,"logs":[{"time":"t1","log":"build"}]}`)
		default:
			echo(w, 404, `{"title":"unexpected request"}`)
		}
	}
}

func fastPolls(t *testing.T) {
	t.Helper()
	before := resource.LogsPollInterval
	resource.LogsPollInterval = time.Millisecond
	t.Cleanup(func() { resource.LogsPollInterval = before })
}

func TestDeployFollowPrintsTheLog(t *testing.T) {
	fastPolls(t)
	for name, tc := range map[string]struct {
		flags []string
		want  string
	}{
		"text": {[]string{"--follow"}, "t1\tbuild\nt2\tdone\n"},
		"json": {[]string{"--follow", "--json"}, `{"log":"build","time":"t1"}` + "\n" + `{"log":"done","time":"t2"}` + "\n"},
	} {
		t.Run(name, func(t *testing.T) {
			out, stderr, _, err := runStreams(t, context.Background(), "", deployAPI("succeeded"), append([]string{"deploy", "en-a1b2c3"}, tc.flags...)...)
			if err != nil || out != tc.want || !strings.Contains(stderr, "Deployment: dp-abc123\n") {
				t.Fatalf("err=%v out=%q stderr=%q", err, out, stderr)
			}
		})
	}
}

func TestDeployFollowFailsUnlessTheDeploymentSucceeded(t *testing.T) {
	fastPolls(t)
	for _, status := range []string{"failed", "canceled", "unknown"} {
		t.Run(status, func(t *testing.T) {
			out, _, _, err := runStreams(t, context.Background(), "", deployAPI(status), "deploy", "en-a1b2c3", "--follow")
			if err == nil || !strings.Contains(err.Error(), "dp-abc123") || !strings.Contains(err.Error(), status) || !strings.Contains(out, "done") {
				t.Fatalf("err=%v out=%q", err, out)
			}
		})
	}
}

func TestDeployFollowInterruptedIsNotASuccess(t *testing.T) {
	fastPolls(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api := deployAPI("succeeded")
	_, _, _, err := runStreams(t, ctx, "", func(r request, w http.ResponseWriter) {
		if r.method == "GET" {
			cancel()
		}
		api(r, w)
	}, "deploy", "en-a1b2c3", "--follow")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestDeployFollowNeedsADeploymentID(t *testing.T) {
	_, _, seen, err := runStreams(t, context.Background(), "", func(_ request, w http.ResponseWriter) {
		echo(w, 201, `{"status":"pending"}`)
	}, "deploy", "en-a1b2c3", "--follow")
	if err == nil || !strings.Contains(err.Error(), "frbit deployments list") || len(seen) != 1 {
		t.Fatalf("err=%v seen=%+v", err, seen)
	}
}
