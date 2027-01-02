package files

import (
	"bytes"
	"context"
	"errors"
	"github.com/fortrabbit/frbit-cli/internal/testutil"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fortrabbit/frbit-cli/internal/cmdutil"

	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/iostreams"
	"github.com/fortrabbit/frbit-cli/internal/sshexec"
	"github.com/spf13/cobra"
)

type exitError int

func (e exitError) Error() string { return "exit status" }
func (e exitError) ExitCode() int { return int(e) }

// fakeRunner records the sync call.
type fakeRunner struct {
	syncs  [][]string
	err    error
	errs   []error
	stderr string
	onSync func()
}

func (f *fakeRunner) Run(_ context.Context, name string, args []string, _ io.Reader, stdout, stderr io.Writer) error {
	if name != "rsync" {
		return errors.New("not rsync: " + name)
	}
	f.syncs = append(f.syncs, args)
	_, _ = io.WriteString(stderr, f.stderr)
	if f.onSync != nil {
		f.onSync()
	}
	if len(f.errs) >= len(f.syncs) {
		return f.errs[len(f.syncs)-1]
	}
	return f.err
}

type invocation struct {
	runner   sshexec.Runner
	check    func(string) error
	ctx      context.Context
	stdin    io.Reader
	tty      bool
	env      string
	requests *[]string
	args     []string
}

func execute(t *testing.T, dir string, in invocation) (string, string, error) {
	t.Helper()
	t.Setenv("FRBIT_TOKEN", "test-token")
	t.Setenv("FORTRABBIT_ENVIRONMENT", "")
	t.Chdir(dir)
	previousRunner, previousCheck := runner, checkTool
	runner, checkTool = in.runner, in.check
	if checkTool == nil {
		checkTool = func(string) error { return nil }
	}
	t.Cleanup(func() { runner, checkTool = previousRunner, previousCheck })
	body := in.env
	if body == "" {
		body = `{"publicId":"en-abc123","sshHost":"en-abc123@ssh.us-e1a.frbit.app","git":{"branch":null,"directory":null}}`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if in.requests != nil {
			*in.requests = append(*in.requests, r.Method+" "+r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/environments/en-abc123" {
			_, _ = w.Write([]byte(body))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"detail":"not found"}`))
	}))
	t.Cleanup(server.Close)
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	stdin := in.stdin
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	factory := &app.Factory{
		IOStreams:       iostreams.IOStreams{In: stdin, Out: stdout, ErrOut: stderr, IsTTY: in.tty},
		ConfigStore:     testutil.ConfigStore{},
		CredentialStore: testutil.CredentialStore{},
		HTTPClient:      &http.Client{},
		Version:         "test",
	}
	root := &cobra.Command{Use: "frbit", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("host", "", "")
	root.PersistentFlags().String("profile", app.DefaultProfile, "")
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.AddCommand(NewCmdFiles(factory))
	root.SetArgs(append([]string{"--host", server.URL}, in.args...))
	ctx := in.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	err := root.ExecuteContext(ctx)
	return stdout.String(), stderr.String(), err
}

func TestFilesPullBuildsRsyncArgs(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"files", "pull", "--environment", "en-abc123", "--confirm", "en-abc123"},
			[]string{"-az", "-e", sshE, "--exclude=.[gG][iI][tT]", "--exclude=.[fF][oO][rR][tT][rR][aA][bB][bB][iI][tT]", "--exclude=.[dD][dD][eE][vV]", "--exclude=/.[eE][nN][vV]", "--exclude=/.[eE][nN][vV].*", "--exclude=.frbit-*", "--exclude=en-*.sql.gz", "--exclude=ba-*-database*", "--exclude=ba-*-files*", "--safe-links", "--include=[hH][eE][aA][dD]/", "--exclude=[hH][eE][aA][dD]", "--", "en-abc123@ssh.us-e1a.frbit.app:/data/www/", "./"}},
		{[]string{"files", "pull", "web/uploads/", "--environment", "en-abc123", "--delete", "--confirm", "en-abc123"},
			[]string{"-az", "-e", sshE, "--exclude=.[gG][iI][tT]", "--exclude=.[fF][oO][rR][tT][rR][aA][bB][bB][iI][tT]", "--exclude=.[dD][dD][eE][vV]", "--exclude=.frbit-*", "--exclude=en-*.sql.gz", "--exclude=ba-*-database*", "--exclude=ba-*-files*", "--safe-links", "--include=[hH][eE][aA][dD]/", "--exclude=[hH][eE][aA][dD]", "--delete", "--", "en-abc123@ssh.us-e1a.frbit.app:/data/www/web/uploads", "./web/"}},
		{[]string{"files", "pull", "./storage", "--environment", "en-abc123", "--dry-run"},
			[]string{"-az", "-e", sshE, "--exclude=.[gG][iI][tT]", "--exclude=.[fF][oO][rR][tT][rR][aA][bB][bB][iI][tT]", "--exclude=.[dD][dD][eE][vV]", "--exclude=.frbit-*", "--exclude=en-*.sql.gz", "--exclude=ba-*-database*", "--exclude=ba-*-files*", "--safe-links", "--include=[hH][eE][aA][dD]/", "--exclude=[hH][eE][aA][dD]", "--dry-run", "-v", "--", "en-abc123@ssh.us-e1a.frbit.app:/data/www/storage", "./"}},
	}
	for _, c := range cases {
		fake := &fakeRunner{}
		if _, stderr, err := execute(t, dir, invocation{runner: fake, args: c.args}); err != nil {
			t.Fatalf("%v: %v\n%s", c.args, err, stderr)
		}
		if len(fake.syncs) != 1 || !slices.Equal(withoutToolArgs(fake.syncs[0]), c.want) {
			t.Fatalf("%v: ran %q", c.args, fake.syncs)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "web")); err != nil {
		t.Fatalf("local parent not created: %v", err)
	}
}

func TestFilesRsyncArgs(t *testing.T) {
	got := withoutToolArgs(rsyncArgs(true, "ssh -T", options{dryRun: true, delete: true, excludes: []string{"node_modules", "/vendor/"}}, ".", true, "a", "b"))
	want := []string{"-az", "-e", "ssh -T", "--progress", "--exclude=.[gG][iI][tT]", "--exclude=.[fF][oO][rR][tT][rR][aA][bB][bB][iI][tT]", "--exclude=.[dD][dD][eE][vV]", "--exclude=/.[eE][nN][vV]", "--exclude=/.[eE][nN][vV].*", "--exclude=.frbit-*", "--exclude=en-*.sql.gz", "--exclude=ba-*-database*", "--exclude=ba-*-files*", "--exclude=node_modules", "--exclude=/vendor/", "--dry-run", "-v", "--delete", "--", "a", "b"}
	if !slices.Equal(got, want) {
		t.Fatalf("rsyncArgs = %q", got)
	}
}

func TestFilesRejectsParentPath(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"..": ".. is not allowed", "../x": ".. is not allowed", "a/../../b": ".. is not allowed", "a/..": ".. is not allowed", `a\..\b`: "backslash",
		"/etc": "not a relative path", "~": "not a relative path", "~/x": "not a relative path",
		"a;id": "characters other than", "$(id)": "characters other than", "a b": "characters other than",
		`.\./x`: "backslash", `web\uploads`: "backslash",
		".git/hooks": ": inside .git", "./.git": ": inside .git", ".fortrabbit": ": inside .fortrabbit", ".fortrabbit/environments.yml": ": inside .fortrabbit", ".ddev": ": inside .ddev", ".ddev/.downloads/db.sql.gz": ": inside .ddev", ".DDEV": ": inside .ddev", ".Git/hooks": ": inside .git",
		"web/.git": ": inside .git", "web/.git/hooks": ": inside .git", "a/.DDEV/x": ": inside .ddev", "sites/.fortrabbit": ": inside .fortrabbit",
		".env": ": matches /.env,", "./.env": ": matches /.env,", ".env.production": ": matches /.env.*", ".ENV": ": matches /.env,", ".Env.local": ": matches /.env.*", "web/en-abc123.sql.gz": ": matches en-*.sql.gz", "ba-abc123-files.zip": ": matches ba-*-files*", "storage/.frbit-tmp": ": matches .frbit-*",
	}
	for path, want := range cases {
		for _, command := range []string{"pull", "push"} {
			fake := &fakeRunner{}
			requests := []string{}
			args := []string{"files", command, path, "--environment", "en-abc123"}
			if command == "push" {
				args = append(args, "--confirm", "en-abc123")
			}
			_, _, err := execute(t, dir, invocation{runner: fake, requests: &requests, args: args})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("%s %q: %v; want %q", command, path, err, want)
			}
			if len(fake.syncs) != 0 || len(requests) != 0 {
				t.Fatalf("%s %q: syncs %q, requests %q", command, path, fake.syncs, requests)
			}
		}
	}
	for path, want := range map[string]string{"": ".", ".": ".", "./": ".", "a/b/": "a/b", "a//b": "a/b", "a/./b": "a/b", "web/..x": "web/..x", "config/.env": "config/.env", "web/.env.local": "web/.env.local"} {
		got, err := cleanPath(path)
		if err != nil || got != want {
			t.Fatalf("cleanPath(%q) = %q, %v; want %q", path, got, err, want)
		}
	}
}

func TestFilesPushWithoutTTYRequiresConfirm(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"files", "push", "--environment", "en-abc123"},
		{"files", "push", "--environment", "en-abc123", "--confirm", "en-zzz999"},
	} {
		fake := &fakeRunner{}
		requests := []string{}
		_, _, err := execute(t, dir, invocation{runner: fake, requests: &requests, args: args})
		if err == nil || !strings.Contains(err.Error(), "--confirm") {
			t.Fatalf("%v: %v", args, err)
		}
		if len(fake.syncs) != 0 || len(requests) != 0 {
			t.Fatalf("%v: syncs %q, requests %q", args, fake.syncs, requests)
		}
	}

	fake := &fakeRunner{}
	if _, _, err := execute(t, dir, invocation{runner: fake, args: []string{"files", "push", "--environment", "en-abc123", "--confirm", "en-abc123", "--delete"}}); err != nil {
		t.Fatal(err)
	}
	want := []string{"-az", "-e", sshE, "--exclude=.[gG][iI][tT]", "--exclude=.[fF][oO][rR][tT][rR][aA][bB][bB][iI][tT]", "--exclude=.[dD][dD][eE][vV]", "--exclude=/.[eE][nN][vV]", "--exclude=/.[eE][nN][vV].*", "--exclude=.frbit-*", "--exclude=en-*.sql.gz", "--exclude=ba-*-database*", "--exclude=ba-*-files*", "--delete", "--", "./", "en-abc123@ssh.us-e1a.frbit.app:/data/www/"}
	if len(fake.syncs) != 1 || !slices.Equal(withoutToolArgs(fake.syncs[0]), want) {
		t.Fatalf("ran %q", fake.syncs)
	}

	// A dry run changes nothing, so it needs no confirmation.
	fake = &fakeRunner{}
	if _, _, err := execute(t, dir, invocation{runner: fake, args: []string{"files", "push", "--environment", "en-abc123", "--dry-run"}}); err != nil || len(fake.syncs) != 1 {
		t.Fatalf("dry run: %v, %q", err, fake.syncs)
	}

	// A local path that does not exist fails before any request.
	requests := []string{}
	fake = &fakeRunner{}
	if _, _, err := execute(t, dir, invocation{runner: fake, requests: &requests, args: []string{"files", "push", "missing", "--environment", "en-abc123", "--confirm", "en-abc123"}}); err == nil || len(requests) != 0 || len(fake.syncs) != 0 {
		t.Fatalf("missing: %v, %q", err, requests)
	}
}

func TestFilesPushPromptsOnTTY(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "web", "uploads"), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRunner{}
	_, stderr, err := execute(t, dir, invocation{runner: fake, tty: true, stdin: strings.NewReader("nope\n"), args: []string{"files", "push", "web/uploads", "--environment", "en-abc123", "--delete"}})
	if !errors.Is(err, cmdutil.ErrAborted) || len(fake.syncs) != 0 || !strings.Contains(stderr, "Aborted.") {
		t.Fatalf("declined: %v, %q, %q", err, fake.syncs, stderr)
	}
	for _, want := range []string{"/data/www/web/uploads", "en-abc123", "overwritten", "deleted", "Type en-abc123 to confirm:"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr lacks %q: %q", want, stderr)
		}
	}
	if strings.Contains(stderr, "deployment") {
		t.Fatalf("repo warning without a repo: %q", stderr)
	}

	fake = &fakeRunner{}
	_, _, err = execute(t, dir, invocation{runner: fake, tty: true, stdin: strings.NewReader("en-abc123\n"), args: []string{"files", "push", "web/uploads", "--environment", "en-abc123"}})
	want := []string{"-az", "-e", sshTTY, "--progress", "--exclude=.[gG][iI][tT]", "--exclude=.[fF][oO][rR][tT][rR][aA][bB][bB][iI][tT]", "--exclude=.[dD][dD][eE][vV]", "--exclude=.frbit-*", "--exclude=en-*.sql.gz", "--exclude=ba-*-database*", "--exclude=ba-*-files*", "--", "./web/uploads", "en-abc123@ssh.us-e1a.frbit.app:/data/www/web/"}
	if err != nil || len(fake.syncs) != 1 || !slices.Equal(withoutToolArgs(fake.syncs[0]), want) {
		t.Fatalf("confirmed: %v, %q", err, fake.syncs)
	}
}

func TestFilesPushWarnsOnConnectedRepo(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeRunner{}
	env := `{"publicId":"en-abc123","sshHost":"en-abc123@ssh.us-e1a.frbit.app","git":{"branch":"main","directory":null}}`
	_, stderr, err := execute(t, dir, invocation{runner: fake, env: env, tty: true, stdin: strings.NewReader("no\n"), args: []string{"files", "push", "--environment", "en-abc123"}})
	if !errors.Is(err, cmdutil.ErrAborted) || len(fake.syncs) != 0 {
		t.Fatalf("%v, %q", err, fake.syncs)
	}
	if !strings.Contains(stderr, "next deployment") || !strings.Contains(stderr, "main") {
		t.Fatalf("stderr %q", stderr)
	}

	if err := os.MkdirAll(filepath.Join(dir, "content"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, stderr, err = execute(t, dir, invocation{runner: fake, env: env, tty: true, stdin: strings.NewReader("no\n"), args: []string{"files", "push", "content", "--environment", "en-abc123"}})
	if !errors.Is(err, cmdutil.ErrAborted) || !strings.Contains(stderr, "overwritten") || strings.Contains(stderr, "deployment") {
		t.Fatalf("with a path: %v, %q", err, stderr)
	}
}

func TestFilesMissingRsync(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	fake := &fakeRunner{}
	requests := []string{}
	_, _, err := execute(t, dir, invocation{runner: fake, check: sshexec.Check, requests: &requests, args: []string{"files", "pull", "--environment", "en-abc123"}})
	if err == nil || !strings.Contains(err.Error(), "rsync") || len(requests) != 0 || len(fake.syncs) != 0 {
		t.Fatalf("%v, %q", err, requests)
	}
}

func TestFilesRsyncFailures(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeRunner{err: exitError(255)}
	_, _, err := execute(t, dir, invocation{runner: fake, args: []string{"files", "pull", "--environment", "en-abc123", "--confirm", "en-abc123"}})
	if err == nil || !strings.Contains(err.Error(), sshexec.KeyURL) {
		t.Fatalf("255: %v", err)
	}
	fake = &fakeRunner{err: exitError(255), stderr: "Host key verification failed.\r\nrsync: connection unexpectedly closed\n"}
	_, _, err = execute(t, dir, invocation{runner: fake, args: []string{"files", "pull", "--environment", "en-abc123", "--confirm", "en-abc123"}})
	if err == nil || !strings.Contains(err.Error(), "does not match the fortrabbit host key") || strings.Contains(err.Error(), "keyscan") {
		t.Fatalf("host key: %v", err)
	}
	fake = &fakeRunner{err: exitError(23)}
	_, _, err = execute(t, dir, invocation{runner: fake, args: []string{"files", "pull", "--environment", "en-abc123", "--confirm", "en-abc123"}})
	if err == nil || !strings.Contains(err.Error(), "rsync") || !strings.Contains(err.Error(), "23") {
		t.Fatalf("23: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	fake = &fakeRunner{err: exitError(20), onSync: cancel}
	_, stderr, err := execute(t, dir, invocation{runner: fake, ctx: ctx, args: []string{"files", "pull", "--environment", "en-abc123", "--confirm", "en-abc123"}})
	if !errors.Is(err, context.Canceled) || !strings.Contains(stderr, "partway") {
		t.Fatalf("cancel: %v, %q", err, stderr)
	}
}

func TestFilesPullDeleteRequiresConfirm(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"files", "pull", "--environment", "en-abc123", "--delete"},
		{"files", "pull", "--environment", "en-abc123", "--delete", "--confirm", "en-zzz999"},
	} {
		fake := &fakeRunner{}
		requests := []string{}
		_, _, err := execute(t, dir, invocation{runner: fake, requests: &requests, args: args})
		if err == nil || !strings.Contains(err.Error(), "--confirm") {
			t.Fatalf("%v: %v", args, err)
		}
		if len(fake.syncs) != 0 || len(requests) != 0 {
			t.Fatalf("%v: syncs %q, requests %q", args, fake.syncs, requests)
		}
	}

	fake := &fakeRunner{}
	_, stderr, err := execute(t, dir, invocation{runner: fake, tty: true, stdin: strings.NewReader("no\n"), args: []string{"files", "pull", "storage", "--environment", "en-abc123", "--delete"}})
	if !errors.Is(err, cmdutil.ErrAborted) || len(fake.syncs) != 0 || !strings.Contains(stderr, "Local files under "+filepath.Join(dir, "storage")+" that are not on en-abc123 are deleted") {
		t.Fatalf("declined: %v, %q, %q", err, fake.syncs, stderr)
	}

	fake = &fakeRunner{}
	if _, _, err := execute(t, dir, invocation{runner: fake, args: []string{"files", "pull", "--environment", "en-abc123", "--delete", "--confirm", "en-abc123"}}); err != nil {
		t.Fatal(err)
	}
	want := []string{"-az", "-e", sshE, "--exclude=.[gG][iI][tT]", "--exclude=.[fF][oO][rR][tT][rR][aA][bB][bB][iI][tT]", "--exclude=.[dD][dD][eE][vV]", "--exclude=/.[eE][nN][vV]", "--exclude=/.[eE][nN][vV].*", "--exclude=.frbit-*", "--exclude=en-*.sql.gz", "--exclude=ba-*-database*", "--exclude=ba-*-files*", "--safe-links", "--include=[hH][eE][aA][dD]/", "--exclude=[hH][eE][aA][dD]", "--delete", "--", "en-abc123@ssh.us-e1a.frbit.app:/data/www/", "./"}
	if len(fake.syncs) != 1 || !slices.Equal(withoutToolArgs(fake.syncs[0]), want) {
		t.Fatalf("ran %q", fake.syncs)
	}

	// A dry run deletes nothing, so it needs no confirmation.
	fake = &fakeRunner{}
	if _, _, err := execute(t, dir, invocation{runner: fake, args: []string{"files", "pull", "--environment", "en-abc123", "--delete", "--dry-run"}}); err != nil || len(fake.syncs) != 1 {
		t.Fatalf("dry run: %v, %q", err, fake.syncs)
	}
}

func TestFilesPullWithoutPathRequiresConfirm(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"files", "pull", "--environment", "en-abc123"},
		{"files", "pull", ".", "--environment", "en-abc123", "--confirm", "en-zzz999"},
	} {
		fake := &fakeRunner{}
		requests := []string{}
		_, _, err := execute(t, dir, invocation{runner: fake, requests: &requests, args: args})
		if err == nil || !strings.Contains(err.Error(), "--confirm") {
			t.Fatalf("%v: %v", args, err)
		}
		if len(fake.syncs) != 0 || len(requests) != 0 {
			t.Fatalf("%v: syncs %q, requests %q", args, fake.syncs, requests)
		}
	}

	fake := &fakeRunner{}
	_, stderr, err := execute(t, dir, invocation{runner: fake, tty: true, stdin: strings.NewReader("no\n"), args: []string{"files", "pull", "--environment", "en-abc123"}})
	if !errors.Is(err, cmdutil.ErrAborted) || len(fake.syncs) != 0 || !strings.Contains(stderr, "Aborted.") {
		t.Fatalf("declined: %v, %q, %q", err, fake.syncs, stderr)
	}
	for _, want := range []string{"Local files under " + dir + " are overwritten by the copies on en-abc123.", "Type en-abc123 to confirm:"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr lacks %q: %q", want, stderr)
		}
	}

	fake = &fakeRunner{}
	if _, _, err := execute(t, dir, invocation{runner: fake, tty: true, stdin: strings.NewReader("en-abc123\n"), args: []string{"files", "pull", "--environment", "en-abc123"}}); err != nil || len(fake.syncs) != 1 {
		t.Fatalf("confirmed: %v, %q", err, fake.syncs)
	}

	// A dry run and a folder path need no confirmation.
	for _, args := range [][]string{
		{"files", "pull", "--environment", "en-abc123", "--dry-run"},
		{"files", "pull", "web", "--environment", "en-abc123"},
	} {
		fake = &fakeRunner{}
		if _, _, err := execute(t, dir, invocation{runner: fake, args: args}); err != nil || len(fake.syncs) != 1 {
			t.Fatalf("%v: %v, %q", args, err, fake.syncs)
		}
	}
}

func TestExcludesKeepDumpsAndTempFilesOutOfAPush(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not installed")
	}
	src, dst := t.TempDir(), t.TempDir()
	kept := []string{"index.php", "web/notes.sql.gz", "notes.sql.gz", "web/.env", "web/gitignore", ".gitignore", ".github/x"}
	skipped := []string{"web/en-abc123.sql.gz", "web/uploads/ba-abc123-files.zip", "web/uploads/.frbit-download-1", "en-abc123.sql.gz", "ba-abc123-database.sql.gz", "ba-abc123-files.zip", "ba-abc123-files.tar.gz", "ba-abc123-database", "ba-abc123-files", ".frbit-db-pull-123", ".frbit-download-456", ".env", ".git/config", "web/.git/config", "web/.ddev/x", "web/.fortrabbit/x", ".ddev/config.yaml", ".ddev/.downloads/db.sql.gz"}
	for _, name := range append(append([]string{}, kept...), skipped...) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(src, name)), 0o755)
		if err := os.WriteFile(filepath.Join(src, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	args := append([]string{"-r"}, excludes...)
	if output, err := exec.Command("rsync", append(args, src+"/", dst+"/")...).CombinedOutput(); err != nil {
		t.Fatalf("rsync: %v\n%s", err, output)
	}
	for _, name := range kept {
		if _, err := os.Stat(filepath.Join(dst, name)); err != nil {
			t.Errorf("%s not copied", name)
		}
	}
	for _, name := range skipped {
		if _, err := os.Stat(filepath.Join(dst, name)); err == nil {
			t.Errorf("%s copied", name)
		}
	}
}

func TestFilesRefusesWrongLocalRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, args := range [][]string{
		{"files", "push", "--environment", "en-abc123", "--confirm", "en-abc123"},
		{"files", "pull", "--environment", "en-abc123", "--confirm", "en-abc123", "--dry-run"},
		{"files", "pull", "web", "--delete", "--environment", "en-abc123", "--confirm", "en-abc123"},
	} {
		fake := &fakeRunner{}
		requests := []string{}
		_, _, err := execute(t, home, invocation{runner: fake, requests: &requests, args: args})
		if err == nil || !strings.Contains(err.Error(), "home folder") || len(requests) != 0 || len(fake.syncs) != 0 {
			t.Fatalf("%v: %v, %q, %q", args, err, requests, fake.syncs)
		}
	}

	top := t.TempDir()
	sub := filepath.Join(top, "public")
	if err := os.MkdirAll(filepath.Join(sub, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	previous := git
	git = func(_ context.Context, _ string, args ...string) (string, error) {
		if strings.Join(args, " ") == "rev-parse --show-toplevel" {
			return top, nil
		}
		return "", errors.New("git failed")
	}
	t.Cleanup(func() { git = previous })
	for _, args := range [][]string{
		{"files", "push", "--environment", "en-abc123", "--confirm", "en-abc123"},
		{"files", "push", "web", "--delete", "--environment", "en-abc123", "--confirm", "en-abc123"},
	} {
		fake := &fakeRunner{}
		_, _, err := execute(t, sub, invocation{runner: fake, args: args})
		if err == nil || !strings.Contains(err.Error(), "run from the project root "+top) || len(fake.syncs) != 0 {
			t.Fatalf("%v: %v", args, err)
		}
	}
	// A path sync without --delete is relative to the current folder and allowed anywhere.
	fake := &fakeRunner{}
	if _, _, err := execute(t, sub, invocation{runner: fake, args: []string{"files", "push", "web", "--environment", "en-abc123", "--confirm", "en-abc123"}}); err != nil || len(fake.syncs) != 1 {
		t.Fatalf("path push: %v, %q", err, fake.syncs)
	}
	// From the top level the whole-folder sync runs, and the prompt names the local folder.
	fake = &fakeRunner{}
	_, stderr, err := execute(t, top, invocation{runner: fake, tty: true, stdin: strings.NewReader("no\n"), args: []string{"files", "pull", "--environment", "en-abc123"}})
	if !errors.Is(err, cmdutil.ErrAborted) || !strings.Contains(stderr, top) {
		t.Fatalf("top: %v, %q", err, stderr)
	}
}

func TestExcludesApplyInsideASyncedSubfolder(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not installed")
	}
	src, dst := t.TempDir(), t.TempDir()
	for _, name := range []string{"web/uploads/a.jpg", "web/uploads/en-abc123.sql.gz", "web/uploads/.frbit-db-pull-1", "web/uploads/ba-abc123-database.sql.gz"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(src, name)), 0o755)
		if err := os.WriteFile(filepath.Join(src, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Same shape as endpoints for a path push: the folder without a trailing slash into its parent.
	args := append([]string{"-r"}, excludes...)
	if output, err := exec.Command("rsync", append(args, src+"/web/uploads", dst+"/")...).CombinedOutput(); err != nil {
		t.Fatalf("rsync: %v\n%s", err, output)
	}
	entries, _ := os.ReadDir(filepath.Join(dst, "uploads"))
	if len(entries) != 1 || entries[0].Name() != "a.jpg" {
		t.Fatalf("copied %v", entries)
	}
}

func TestFilesEnvironmentFlagTakesLabel(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, ".fortrabbit"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, ".fortrabbit", "environments.yml"), []byte("production: en-abc123\nstaging: en-other1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRunner{}
	stdout, stderr, err := execute(t, dir, invocation{runner: fake, args: []string{"files", "pull", "web", "-e", "production"}})
	if err != nil || len(fake.syncs) != 1 || !strings.Contains(stderr, "→ en-abc123 (production, from .fortrabbit/environments.yml)\n") || strings.Contains(stdout, "→") {
		t.Fatalf("err %v, stderr %q", err, stderr)
	}
	// --confirm compares with the resolved ID, never the label.
	fake = &fakeRunner{}
	if _, _, err := execute(t, dir, invocation{runner: fake, args: []string{"files", "push", "web", "--environment", "production", "--confirm", "production"}}); err == nil || !strings.Contains(err.Error(), "en-abc123") || len(fake.syncs) != 0 {
		t.Fatalf("label confirm: %v", err)
	}
}

func TestFilesExcludeFlag(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeRunner{}
	args := []string{"files", "push", "--environment", "en-abc123", "--confirm", "en-abc123", "--exclude", " node_modules", "--exclude", "/vendor/"}
	if _, stderr, err := execute(t, dir, invocation{runner: fake, args: args}); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if len(fake.syncs) != 1 || !slices.Contains(fake.syncs[0], "--exclude=node_modules") || !slices.Contains(fake.syncs[0], "--exclude=/vendor/") {
		t.Fatalf("ran %q", fake.syncs)
	}

	fake = &fakeRunner{}
	requests := []string{}
	_, _, err := execute(t, dir, invocation{runner: fake, requests: &requests, args: []string{"files", "pull", "web", "--environment", "en-abc123", "--exclude", " "}})
	if err == nil || !strings.Contains(err.Error(), "--exclude needs a pattern") || len(fake.syncs) != 0 || len(requests) != 0 {
		t.Fatalf("empty pattern: %v, %q, %q", err, fake.syncs, requests)
	}
}

func TestUserExcludesWithRsync(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not installed")
	}
	src, dst := t.TempDir(), t.TempDir()
	for _, name := range []string{"index.php", "vendor/a.php", "web/vendor/b.js", "web/node_modules/c.js", "node_modules/d.js", "web/uploads/a.jpg", "web/uploads/cache/x.jpg"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(src, name)), 0o755)
		if err := os.WriteFile(filepath.Join(src, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(extra []string, from, to string) {
		rel := "web/uploads"
		if strings.HasSuffix(from, "/") {
			rel = "."
		}
		args := rsyncArgs(false, "ssh", options{excludes: extra}, rel, true, from, to)[3:]
		if output, err := exec.Command("rsync", append([]string{"-r"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("rsync: %v\n%s", err, output)
		}
	}
	exists := func(name string) bool { _, err := os.Stat(filepath.Join(dst, name)); return err == nil }

	// Whole-folder sync: a leading / anchors at the project folder, other patterns match the end of a path.
	run([]string{"node_modules", "/vendor/", "uploads/cache"}, src+"/", dst+"/")
	for name, want := range map[string]bool{"index.php": true, "web/vendor/b.js": true, "vendor/a.php": false, "node_modules/d.js": false, "web/node_modules/c.js": false, "web/uploads/cache/x.jpg": false, "web/uploads/a.jpg": true} {
		if exists(name) != want {
			t.Errorf("whole folder: %s copied = %v", name, !want)
		}
	}

	// Path sync: / anchors at the parent of the synced folder.
	dst = t.TempDir()
	run([]string{"/uploads/cache/"}, src+"/web/uploads", dst+"/")
	if !exists("uploads/a.jpg") || exists("uploads/cache/x.jpg") {
		t.Errorf("path sync: a.jpg %v, cache %v", exists("uploads/a.jpg"), exists("uploads/cache/x.jpg"))
	}
}

func TestFilesCleanPaths(t *testing.T) {
	cases := map[string]struct{ args, want []string }{
		"none":       {nil, []string{"."}},
		"duplicates": {[]string{"content", "./content/", "users"}, []string{"content", "users"}},
		"inside":     {[]string{"resources/blueprints", "resources", "resources/forms/x"}, []string{"resources"}},
		"prefix":     {[]string{"content", "content2"}, []string{"content", "content2"}},
		"dot":        {[]string{"."}, []string{"."}},
	}
	for name, c := range cases {
		got, err := cleanPaths(c.args, io.Discard)
		if err != nil || !slices.Equal(got, c.want) {
			t.Fatalf("%s: cleanPaths(%q) = %q, %v; want %q", name, c.args, got, err, c.want)
		}
	}
	for want, args := range map[string][]string{"syncs the whole folder": {".", "content"}, "empty path": {"content", ""}, "an empty path": {""}} {
		if _, err := cleanPaths(args, io.Discard); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("cleanPaths(%q) = %v; want %q", args, err, want)
		}
	}
}

func TestFilesPushSeveralPaths(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"content/a.md", "users/u.yaml", "resources/blueprints/b.yaml", "public/assets/i.jpg"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// One confirmation for all paths, and a missing path is skipped with a warning.
	fake := &fakeRunner{}
	_, stderr, err := execute(t, dir, invocation{runner: fake, tty: true, stdin: strings.NewReader("en-abc123\n"), args: []string{"files", "push", "content", "users", "resources/blueprints", "resources/forms", "public/assets", "--environment", "en-abc123"}})
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if strings.Count(stderr, "Type en-abc123 to confirm:") != 1 || !strings.Contains(stderr, "Skipping resources/forms: no such file or directory") || !strings.Contains(stderr, "Syncing resources/blueprints\n") {
		t.Fatalf("stderr %q", stderr)
	}
	if !strings.Contains(stderr, "Files under content, users, resources/blueprints, public/assets in /data/www/ on en-abc123 are overwritten by the local copies from "+dir+".") {
		t.Fatalf("warning lacks the paths: %q", stderr)
	}
	remote := "en-abc123@ssh.us-e1a.frbit.app:/data/www/"
	want := [][]string{
		{"./content", remote},
		{"./users", remote},
		{"./resources/blueprints", remote + "resources/"},
		{"./public/assets", remote + "public/"},
	}
	if len(fake.syncs) != len(want) {
		t.Fatalf("ran %q", fake.syncs)
	}
	for i, sync := range fake.syncs {
		if got := sync[len(sync)-2:]; !slices.Equal(got, want[i]) {
			t.Fatalf("sync %d: %q; want %q", i, got, want[i])
		}
	}

	// Without any existing path there is nothing to push, before any request.
	requests := []string{}
	fake = &fakeRunner{}
	_, _, err = execute(t, dir, invocation{runner: fake, requests: &requests, args: []string{"files", "push", "missing", "gone", "--environment", "en-abc123", "--confirm", "en-abc123"}})
	if err == nil || !strings.Contains(err.Error(), "nothing to push") || len(requests) != 0 || len(fake.syncs) != 0 {
		t.Fatalf("all missing: %v, %q", err, requests)
	}

	// A protected path among good ones is skipped with a warning, so a shell glob over a folder with a dump still works.
	fake = &fakeRunner{}
	_, stderr, err = execute(t, dir, invocation{runner: fake, args: []string{"files", "push", "content", ".env", "en-abc123.sql.gz", "--environment", "en-abc123", "--confirm", "en-abc123"}})
	if err != nil || len(fake.syncs) != 1 || !strings.Contains(stderr, "Skipping .env: matches /.env, which frbit files never syncs\n") || !strings.Contains(stderr, "Skipping en-abc123.sql.gz: matches en-*.sql.gz") {
		t.Fatalf("protected: %v, %q, %q", err, fake.syncs, stderr)
	}

	// Only protected paths leave nothing to sync.
	fake = &fakeRunner{}
	_, _, err = execute(t, dir, invocation{runner: fake, requests: &requests, args: []string{"files", "push", ".env", "web/.git", "--environment", "en-abc123", "--confirm", "en-abc123"}})
	if err == nil || !strings.Contains(err.Error(), "nothing to sync") || len(requests) != 0 || len(fake.syncs) != 0 {
		t.Fatalf("only protected: %v, %q", err, requests)
	}

	// A bad path among good ones fails before any request.
	fake = &fakeRunner{}
	_, _, err = execute(t, dir, invocation{runner: fake, requests: &requests, args: []string{"files", "push", "content", "../x", "--environment", "en-abc123", "--confirm", "en-abc123"}})
	if err == nil || !strings.Contains(err.Error(), ".. is not allowed") || len(requests) != 0 || len(fake.syncs) != 0 {
		t.Fatalf("bad path: %v, %q", err, requests)
	}
}

func TestFilesPullSeveralPaths(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeRunner{}
	_, stderr, err := execute(t, dir, invocation{runner: fake, tty: true, stdin: strings.NewReader("no\n"), args: []string{"files", "pull", "content", "resources/blueprints", "--delete", "--environment", "en-abc123"}})
	if !errors.Is(err, cmdutil.ErrAborted) || len(fake.syncs) != 0 {
		t.Fatalf("declined: %v, %q", err, fake.syncs)
	}
	if want := "Local files under content, resources/blueprints in " + dir + " that are not on en-abc123 are deleted"; !strings.Contains(stderr, want) {
		t.Fatalf("stderr lacks %q: %q", want, stderr)
	}

	// Exit 23 (a path missing on the environment) lets the other paths sync; any other failure stops.
	remote := "en-abc123@ssh.us-e1a.frbit.app:/data/www/"
	fake = &fakeRunner{errs: []error{nil, exitError(23), nil}}
	_, _, err = execute(t, dir, invocation{runner: fake, args: []string{"files", "pull", "content", "nope", "resources/blueprints", "-e", "en-abc123"}})
	if err == nil || !strings.Contains(err.Error(), "exit code 23") || len(fake.syncs) != 3 {
		t.Fatalf("23: %v, %q", err, fake.syncs)
	}
	for i, want := range [][]string{{remote + "content", "./"}, {remote + "nope", "./"}, {remote + "resources/blueprints", "./resources/"}} {
		if got := fake.syncs[i][len(fake.syncs[i])-2:]; !slices.Equal(got, want) {
			t.Fatalf("sync %d: %q; want %q", i, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "resources")); err != nil {
		t.Fatalf("local parent not created: %v", err)
	}
	fake = &fakeRunner{errs: []error{exitError(12), nil}}
	if _, _, err = execute(t, dir, invocation{runner: fake, args: []string{"files", "pull", "content", "resources/blueprints", "-e", "en-abc123"}}); err == nil || len(fake.syncs) != 1 {
		t.Fatalf("12: %v, %q", err, fake.syncs)
	}
}

func TestFilesPushFailsOnUnreadablePath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "content"), 0o755); err != nil {
		t.Fatal(err)
	}
	// file/x is ENOTDIR, not a missing path, so it fails instead of being skipped.
	fake := &fakeRunner{}
	_, _, err := execute(t, dir, invocation{runner: fake, args: []string{"files", "push", "content", "file/x", "-e", "en-abc123", "--confirm", "en-abc123"}})
	if err == nil || !strings.Contains(err.Error(), "not a directory") || len(fake.syncs) != 0 {
		t.Fatalf("%v, %q", err, fake.syncs)
	}
}

func TestFilesPullRemovesEmptyParentOnFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRunner{err: exitError(23)}
	if _, _, err := execute(t, dir, invocation{runner: fake, args: []string{"files", "pull", "public/build/assets", "web/uploads", "-e", "en-abc123"}}); err == nil || len(fake.syncs) != 2 {
		t.Fatalf("%v, %q", err, fake.syncs)
	}
	for name, want := range map[string]bool{"public": true, "public/build": false, "web": false} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s exists = %v", name, err == nil)
		}
	}
	// A parent that rsync filled stays.
	fake = &fakeRunner{err: exitError(23), onSync: func() { _ = os.WriteFile(filepath.Join(dir, "web", "partial"), []byte("x"), 0o600) }}
	_, _, _ = execute(t, dir, invocation{runner: fake, args: []string{"files", "pull", "web/uploads", "-e", "en-abc123"}})
	if _, err := os.Stat(filepath.Join(dir, "web", "partial")); err != nil {
		t.Errorf("filled parent removed: %v", err)
	}
}

func TestNestedEnvFileSyncsWithRsync(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not installed")
	}
	src, dst := t.TempDir(), t.TempDir()
	_ = os.MkdirAll(filepath.Join(src, "config"), 0o755)
	if err := os.WriteFile(filepath.Join(src, "config", ".env"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Same shape as endpoints for a push of config/.env.
	args := rsyncArgs(false, "ssh", options{}, "config/.env", true, src+"/config/.env", dst+"/")[3:]
	if output, err := exec.Command("rsync", append([]string{"-r"}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("rsync: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dst, ".env")); err != nil {
		t.Fatalf("config/.env not copied: %v", err)
	}
}

// withoutToolArgs drops the filters of toolArgs, which have their own tests.
func withoutToolArgs(args []string) []string {
	tools := toolArgs(".", true, nil)
	return slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return slices.Contains(tools, arg) })
}

// localRunner runs the real rsync with the environment's /data/www/ replaced by a local folder.
type localRunner struct{ remote string }

func (r localRunner) Run(ctx context.Context, name string, args []string, _ io.Reader, stdout, stderr io.Writer) error {
	local := make([]string, len(args))
	for i, arg := range args {
		local[i] = strings.Replace(arg, "en-abc123@ssh.us-e1a.frbit.app:/data/www/", r.remote+"/", 1)
	}
	command := exec.CommandContext(ctx, name, local...)
	command.Stdout, command.Stderr = stdout, stderr
	return command.Run()
}

func writeFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func symlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func pull(t *testing.T, remote, dir string, args ...string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not installed")
	}
	stdout, stderr, err := execute(t, dir, invocation{runner: localRunner{remote}, args: append([]string{"files", "pull", "-e", "en-abc123", "--confirm", "en-abc123"}, args...)})
	return stdout + stderr, err
}

func TestFilesPullSkipsProtectedNamesOfAnyType(t *testing.T) {
	for _, name := range []string{".git", ".GIT", ".ddev", ".DDev", ".fortrabbit"} {
		for kind, create := range map[string]func(string){
			"file":    func(p string) { writeFiles(t, filepath.Dir(p), filepath.Base(p)) },
			"folder":  func(p string) { writeFiles(t, p, "config") },
			"symlink": func(p string) { symlink(t, "c", p) },
		} {
			t.Run(name+" "+kind, func(t *testing.T) {
				remote, dir := t.TempDir(), t.TempDir()
				writeFiles(t, remote, "index.php", "c/config", "web/uploads/a.jpg")
				create(filepath.Join(remote, name))
				create(filepath.Join(remote, "web", "uploads", name))
				for _, args := range [][]string{nil, {"web/uploads"}} {
					if output, err := pull(t, remote, dir, args...); err != nil {
						t.Fatalf("%v: %v\n%s", args, err, output)
					}
					for _, parent := range []string{"", "web/uploads"} {
						if _, err := os.Lstat(filepath.Join(dir, parent, name)); err == nil {
							t.Errorf("%v: copied %s", args, filepath.Join(parent, name))
						}
					}
				}
				if _, err := os.Stat(filepath.Join(dir, "web", "uploads", "a.jpg")); err != nil {
					t.Error("a.jpg not copied")
				}
			})
		}
	}
}

func TestFilesPullDeleteKeepsLocalRepository(t *testing.T) {
	remote, dir := t.TempDir(), t.TempDir()
	writeFiles(t, remote, ".git", "index.php")
	writeFiles(t, dir, ".git/HEAD", "old.php")
	if output, err := pull(t, remote, dir, "--delete"); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "HEAD")); err != nil {
		t.Error("local repository replaced")
	}
	if _, err := os.Stat(filepath.Join(dir, "old.php")); err == nil {
		t.Error("old.php not deleted")
	}
}

func TestFilesPullLeavesNoBareRepository(t *testing.T) {
	for _, head := range []string{"HEAD", "head", "web/HEAD", "web/uploads/Head"} {
		remote, dir := t.TempDir(), t.TempDir()
		writeFiles(t, remote, head, "config", "objects/x", "refs/x", "web/uploads/a.jpg", "views/head/index.php")
		symlink(t, "x", filepath.Join(remote, "objects", "HEAD"))
		for _, args := range [][]string{nil, {"web"}, {"web/uploads"}} {
			if output, err := pull(t, remote, dir, args...); err != nil {
				t.Fatalf("%v\n%s", err, output)
			}
		}
		if _, err := os.Lstat(filepath.Join(dir, "objects", "HEAD")); err == nil {
			t.Error("HEAD symlink copied")
		}
		if _, err := os.Lstat(filepath.Join(dir, head)); err == nil {
			t.Errorf("%s copied", head)
		}
		if _, err := os.Stat(filepath.Join(dir, "views", "head", "index.php")); err != nil {
			t.Error("nested head folder not copied")
		}
	}
}

func TestFilesPullSkipsSymlinksOutOfTheTree(t *testing.T) {
	remote, dir := t.TempDir(), t.TempDir()
	writeFiles(t, remote, "storage/a.jpg", "public/index.php")
	symlink(t, "../storage", filepath.Join(remote, "public", "inside"))
	symlink(t, "../../victim", filepath.Join(remote, "public", "outside"))
	symlink(t, "/data/www/storage", filepath.Join(remote, "public", "absolute"))
	output, err := pull(t, remote, dir, "--dry-run")
	if err != nil || !strings.Contains(output, "ignoring unsafe symlink") {
		t.Fatalf("dry run: %v\n%s", err, output)
	}
	if output, err := pull(t, remote, dir); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	if target, err := os.Readlink(filepath.Join(dir, "public", "inside")); err != nil || target != "../storage" {
		t.Errorf("inside: %q, %v", target, err)
	}
	for _, name := range []string{"outside", "absolute"} {
		if _, err := os.Lstat(filepath.Join(dir, "public", name)); err == nil {
			t.Errorf("%s copied", name)
		}
	}

	// With a path, the transfer root is the parent of the synced folder.
	writeFiles(t, remote, "web/uploads/a.jpg")
	symlink(t, "../sibling", filepath.Join(remote, "web", "uploads", "near"))
	symlink(t, "../../storage", filepath.Join(remote, "web", "uploads", "far"))
	if output, err := pull(t, remote, dir, "web/uploads"); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	if _, err := os.Lstat(filepath.Join(dir, "web", "uploads", "near")); err != nil {
		t.Error("near not copied")
	}
	if _, err := os.Lstat(filepath.Join(dir, "web", "uploads", "far")); err == nil {
		t.Error("far copied")
	}
}

func TestFilesPullRefusesUnsafeSymlinkedParent(t *testing.T) {
	outside := t.TempDir()
	for target, want := range map[string]string{
		outside:         "outside the current folder",
		"../missing":    "cannot be resolved",
		".git":          "inside .git",
		"storage/.ddev": "inside .ddev",
		".husky":        "inside .husky",
		"storage":       "",
	} {
		dir := t.TempDir()
		writeFiles(t, dir, ".git/HEAD", "storage/.ddev/x", ".husky/pre-commit")
		symlink(t, target, filepath.Join(dir, "web"))
		for _, name := range []string{"web/uploads", "web/a/b"} {
			fake := &fakeRunner{}
			requests := []string{}
			_, _, err := execute(t, dir, invocation{runner: fake, requests: &requests, args: []string{"files", "pull", name, "-e", "en-abc123"}})
			if want == "" {
				if err != nil || len(fake.syncs) != 1 {
					t.Errorf("%s -> %s: %v", name, target, err)
				}
				continue
			}
			if err == nil || !strings.Contains(err.Error(), want) || len(fake.syncs) != 0 || len(requests) != 0 {
				t.Errorf("%s -> %s: %v, syncs %q; want %q", name, target, err, fake.syncs, want)
			}
		}
	}
}

func push(t *testing.T, remote, dir string, args ...string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not installed")
	}
	stdout, stderr, err := execute(t, dir, invocation{runner: localRunner{remote}, args: append([]string{"files", "push", "-e", "en-abc123", "--confirm", "en-abc123"}, args...)})
	return stdout + stderr, err
}

func present(dir string, names ...string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		_, err := os.Lstat(filepath.Join(dir, name))
		return err != nil
	})
}

func TestFilesLeavesToolFilesOut(t *testing.T) {
	tools := []string{".husky/pre-commit", ".vscode/tasks.json", ".VSCode2", ".idea/a", ".devcontainer/a", ".claude/settings.json", ".cursor/a", ".mcp.json", ".envrc", "mise.toml", ".mise.toml", ".devcontainer.json", "mise.local.toml", ".mise.local.toml", ".mise/config.toml", ".DS_Store", "web/.v\u017fcode/a", "web/.hu\u017f\u212ay/a", "web/mi\u017fe.toml", "web/x/.vscode/a", "web/.DS_Store",
		".opencode/plugins/a.js", "web/x/.OpenCode/plugins/a.js", "web/.opencode/plugins/a.js", "opencode.json", "web/opencode.jsonc", ".agents/skills/a/SKILL.md", ".codex/config.toml", ".gemini/settings.json", ".zed/tasks.json", ".windsurf/a", ".junie/a", ".copilot/a", ".aider.conf.yml", "bunfig.toml"}
	local := []string{"auth.json", ".npmrc", "public/hot", "bootstrap/cache/config.php"}
	kept := []string{"index.php", ".htaccess", "public/.htaccess", "web/.htaccess", ".well-known/security.txt", ".VSCode2", "web/auth.json", "web/public/hot", "public/index.php", "bootstrap/cache/services.php"}
	all := slices.Concat(tools, local, kept)
	for name, c := range map[string]struct {
		sync func(*testing.T, string, string, ...string) (string, error)
		args []string
		want []string
	}{
		"pull":            {pull, nil, slices.Concat(kept, local)},
		"push":            {func(t *testing.T, from, to string, args ...string) (string, error) { return push(t, to, from, args...) }, nil, kept},
		"push include":    {func(t *testing.T, from, to string, args ...string) (string, error) { return push(t, to, from, args...) }, []string{"--include", ".vscode/", "--include", "auth.json"}, slices.Concat(kept, []string{".vscode/tasks.json", "web/x/.vscode/a", "web/.v\u017fcode/a", "auth.json"})},
		"push public":     {func(t *testing.T, from, to string, args ...string) (string, error) { return push(t, to, from, args...) }, []string{"public"}, []string{"public/index.php", "public/.htaccess"}},
		"push public/hot": {func(t *testing.T, from, to string, args ...string) (string, error) { return push(t, to, from, args...) }, []string{"public/hot"}, []string{"public/hot"}},
		"push cache":      {func(t *testing.T, from, to string, args ...string) (string, error) { return push(t, to, from, args...) }, []string{"bootstrap/cache"}, []string{"bootstrap/cache/services.php"}},
		"pull .opencode":  {pull, []string{".opencode"}, []string{".opencode/plugins/a.js"}},
		"pull .vscode":    {pull, []string{".vscode"}, []string{".vscode/tasks.json"}},
	} {
		t.Run(name, func(t *testing.T) {
			from, to := t.TempDir(), t.TempDir()
			writeFiles(t, from, all...)
			for _, parent := range []string{"public", "bootstrap"} {
				if err := os.MkdirAll(filepath.Join(to, parent), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if output, err := c.sync(t, from, to, c.args...); err != nil {
				t.Fatalf("%v\n%s", err, output)
			}
			got, want := present(to, all...), slices.Clone(c.want)
			slices.Sort(got)
			slices.Sort(want)
			if got, want = slices.Compact(got), slices.Compact(want); !slices.Equal(got, want) {
				t.Errorf("copied %q\nwant   %q", got, want)
			}
		})
	}
}

func TestFilesPullDeleteKeepsToolFiles(t *testing.T) {
	remote, dir := t.TempDir(), t.TempDir()
	writeFiles(t, remote, "index.php")
	writeFiles(t, dir, ".vscode/tasks.json", "gone/.DS_Store", "gone/a.php")
	if output, err := pull(t, remote, dir, "--delete"); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	// A .DS_Store is not copied, but does not keep its folder from being deleted.
	if got := present(dir, ".vscode/tasks.json", "gone"); !slices.Equal(got, []string{".vscode/tasks.json"}) {
		t.Errorf("left %q", got)
	}
}

func TestFilesIncludeTakesOnlyDefaults(t *testing.T) {
	for _, name := range []string{".git", ".ddev", ".env", "vendor", ""} {
		fake := &fakeRunner{}
		requests := []string{}
		_, _, err := execute(t, t.TempDir(), invocation{runner: fake, requests: &requests, args: []string{"files", "pull", "web", "-e", "en-abc123", "--include", name}})
		if err == nil || !strings.Contains(err.Error(), ".vscode") || len(fake.syncs) != 0 || len(requests) != 0 {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestFilesPushWarnsAboutDumpsAndKeys(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, "dump.sql", "web/a.PEM", "certs/b.key", "vendor/ca/cacert.pem", "web/node_modules/x/test.key", ".vscode/c.pem", ".git/d.key", "tmp/e.sql", "index.php")
	run := func(args ...string) string {
		t.Helper()
		_, stderr, err := execute(t, dir, invocation{runner: &fakeRunner{}, args: append([]string{"files"}, args...)})
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(stderr) {
			if strings.HasPrefix(line, "Warning: the push includes") {
				return line
			}
		}
		return ""
	}
	base := []string{"-e", "en-abc123", "--confirm", "en-abc123"}
	if got := run(append([]string{"push", "--exclude", "/tmp/"}, base...)...); !strings.Contains(got, ": certs/b.key, dump.sql, web/a.PEM. ") {
		t.Errorf("whole: %q", got)
	}
	if got := run(append([]string{"push", "web", "--exclude", "/web/*.PEM"}, base...)...); got != "" {
		t.Errorf("excluded: %q", got)
	}
	if got := run(append([]string{"pull"}, base...)...); got != "" {
		t.Errorf("pull: %q", got)
	}
}

func TestFilesPullKeepsLocalEnvInAnyCase(t *testing.T) {
	remote, dir := t.TempDir(), t.TempDir()
	writeFiles(t, remote, ".ENV", ".Env.local", "config/.env")
	if output, err := pull(t, remote, dir); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	if got := present(dir, ".ENV", ".Env.local", "config/.env"); !slices.Equal(got, []string{"config/.env"}) {
		t.Errorf("copied %q", got)
	}
}

func TestFilesPushWarnsFromASymlinkedFolder(t *testing.T) {
	dir, link := t.TempDir(), filepath.Join(t.TempDir(), "project")
	writeFiles(t, dir, "dump.sql")
	symlink(t, dir, link)
	_, stderr, err := execute(t, link, invocation{runner: &fakeRunner{}, args: []string{"files", "push", "-e", "en-abc123", "--confirm", "en-abc123"}})
	if err != nil || !strings.Contains(stderr, "dump.sql") {
		t.Fatalf("%v, %q", err, stderr)
	}
}
