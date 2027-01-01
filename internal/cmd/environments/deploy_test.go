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

func TestDeployFollowSurvivesServerErrors(t *testing.T) {
	fastPolls(t)
	for _, code := range []int{500, 502, 504} {
		api, failed := deployAPI("succeeded"), false
		out, _, _, err := runStreams(t, context.Background(), "", func(r request, w http.ResponseWriter) {
			if r.method == "GET" && !failed {
				failed = true
				echo(w, code, `{"title":"down"}`)
				return
			}
			api(r, w)
		}, "deploy", "en-a1b2c3", "--follow")
		if err != nil || out != "t1\tbuild\nt2\tdone\n" {
			t.Fatalf("%d: err=%v out=%q", code, err, out)
		}
	}
}

func TestDeployFollowReturnsTheStatusWhenTheLogStaysUnavailable(t *testing.T) {
	fastPolls(t)
	before := resource.LogsGrace
	resource.LogsGrace = 20 * time.Millisecond
	t.Cleanup(func() { resource.LogsGrace = before })
	for name, logs := range map[string]func(http.ResponseWriter){
		"log request fails": func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "30")
			echo(w, 503, `{"title":"down"}`)
		},
		"log never ready": func(w http.ResponseWriter) { echo(w, 200, `{"ready":false,"logs":[]}`) },
	} {
		for status, succeeds := range map[string]bool{"succeeded": true, "unknown": false} {
			t.Run(name+" "+status, func(t *testing.T) {
				api := deployAPI(status)
				_, stderr, _, err := runStreams(t, context.Background(), "", func(r request, w http.ResponseWriter) {
					if strings.HasSuffix(r.path, "/logs") {
						logs(w)
						return
					}
					if r.method == "GET" {
						echo(w, 200, `{"status":"`+status+`"}`)
						return
					}
					api(r, w)
				}, "deploy", "en-a1b2c3", "--follow")
				if (err == nil) != succeeds || !strings.Contains(stderr, "its log is not complete") {
					t.Fatalf("err=%v stderr=%q", err, stderr)
				}
			})
		}
	}
}

func TestDeployFollowGivesUpWithoutAStatus(t *testing.T) {
	fastPolls(t)
	before := resource.FollowErrorLimit
	resource.FollowErrorLimit = 20 * time.Millisecond
	t.Cleanup(func() { resource.FollowErrorLimit = before })
	api := deployAPI("succeeded")
	_, _, _, err := runStreams(t, context.Background(), "", func(r request, w http.ResponseWriter) {
		if r.method == "GET" {
			echo(w, 502, `{"title":"down"}`)
			return
		}
		api(r, w)
	}, "deploy", "en-a1b2c3", "--follow")
	if err == nil || !strings.Contains(err.Error(), "dp-abc123, which may still be running") {
		t.Fatalf("err = %v", err)
	}
}

func TestDeployIsRepeatedOnceAfterARateLimit(t *testing.T) {
	posts := 0
	_, _, _, err := runStreams(t, context.Background(), "", func(_ request, w http.ResponseWriter) {
		posts++
		if posts == 1 {
			w.Header().Set("Retry-After", "1")
			echo(w, 429, `{"title":"slow down"}`)
			return
		}
		echo(w, 201, `{"publicId":"dp-abc123","status":"pending"}`)
	}, "deploy", "en-a1b2c3")
	if err != nil || posts != 2 {
		t.Fatalf("err=%v posts=%d", err, posts)
	}
}

func TestDeployFollowKeepsTheResultWhenTheLogIsRefused(t *testing.T) {
	fastPolls(t)
	for status, succeeds := range map[string]bool{"succeeded": true, "failed": false} {
		_, stderr, _, err := runStreams(t, context.Background(), "", func(r request, w http.ResponseWriter) {
			if strings.HasSuffix(r.path, "/logs") {
				echo(w, 403, `{"title":"no access"}`)
				return
			}
			echo(w, 200, `{"publicId":"dp-abc123","status":"`+status+`"}`)
		}, "deploy", "en-a1b2c3", "--follow")
		if (err == nil) != succeeds || !strings.Contains(stderr, "its log could not be read") {
			t.Fatalf("%s: err=%v stderr=%q", status, err, stderr)
		}
	}
}
