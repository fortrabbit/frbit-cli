package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/cmdutil"
	"github.com/fortrabbit/frbit-cli/internal/link"
	"github.com/fortrabbit/frbit-cli/internal/sshexec"
	"github.com/spf13/cobra"
)

const remoteRoot = "/data/www/"

// runner, checkTool and git are replaced in tests.
var (
	runner    sshexec.Runner = sshexec.System{}
	checkTool                = sshexec.Check
	git       link.GitRunner = link.SystemGit
)

// segment allows only characters no remote shell interprets, since older rsync passes the remote path through it unquoted.
var segment = regexp.MustCompile(`^[A-Za-z0-9._@+-]+$`)

func NewCmdFiles(factory *app.Factory) *cobra.Command {
	command := &cobra.Command{Use: "files", Short: "Sync files between an environment and the current folder", Args: cobra.NoArgs}
	command.AddCommand(newCmdSync(factory, false), newCmdSync(factory, true))
	return command
}

// sharedHelp ends the long help of pull and push.
const sharedHelp = `Files named like the default outputs of db pull and backups download (en-*.sql.gz, ba-*-database*, ba-*-files*) and .frbit-* temp files are never copied or deleted, at any depth. Without a path, .git/, .fortrabbit/, .ddev/, .env and .env.* in the current folder and in /data/www/ are never copied or deleted either; these are anchored at the top of the transfer, so they do not apply inside a synced subfolder.

--exclude <pattern> leaves more files out, and can be repeated. It takes an rsync pattern: node_modules or uploads/cache match at the end of a path at any depth, and a leading / anchors a pattern at the top of the transfer, which is the project folder without a path and the parent of the synced folder with one (/vendor/ without a path, /uploads/cache/ for web/uploads). Excluded files are neither copied nor deleted.

A sync without a path, and any --delete, refuses to run from /, your home folder, or a subfolder of a git checkout: run it from the top of the project.

The environment is an ID or a label from .fortrabbit/environments.yml passed with --environment (-e); without one, the environment of the checkout is used (see frbit link).`

type options struct {
	env, confirmation string
	dryRun, delete    bool
	excludes          []string
}

func newCmdSync(factory *app.Factory, push bool) *cobra.Command {
	var opts options
	command := &cobra.Command{
		Use:   "pull [path...]",
		Short: "Copy files from an environment to the current folder",
		Long: `Copy files from /data/www/ on an environment to the current folder with rsync over SSH, using your own SSH key.

A path is relative to /data/www/ and to the current folder; without one, all of /data/www/ is synced into the current folder. A folder path syncs that folder onto the same-named local folder, so web/uploads syncs /data/www/web/uploads into ./web/uploads. Several paths sync in one run, with one rsync call per parent folder; a path that does not exist on the environment fails after the others are copied. Absolute paths, .., a path into .git, .fortrabbit or .ddev, and characters outside letters, digits and . _ - + @ / are refused.

Files that changed are overwritten locally. --delete also removes local files that do not exist on the environment. Without a path, and with --delete, it asks you to type the environment ID on a terminal; without one, pass --confirm <environment>. --dry-run lists what would change and needs no confirmation.

` + sharedHelp,
		Example: `  frbit files pull web/uploads
  frbit files pull web/uploads -e en-a1b2c3
  frbit files pull content users resources/blueprints public/assets
  frbit files pull storage --dry-run --delete`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return run(cmd, factory, push, args, opts)
		},
	}
	if push {
		command.Use = "push [path...]"
		command.Short = "Copy files from the current folder to an environment"
		command.Long = `Copy files from the current folder to /data/www/ on an environment with rsync over SSH, using your own SSH key.

A path is relative to the current folder and to /data/www/; without one, the whole current folder is synced onto /data/www/. A folder path syncs that folder onto the same-named remote folder, whose parent must exist on the environment. Several paths sync in one run with one confirmation, with one rsync call per parent folder; a path that does not exist locally is skipped with a warning, so one command fits every site of a CMS. Absolute paths, .., a path into .git, .fortrabbit or .ddev, and characters outside letters, digits and . _ - + @ / are refused.

Files that changed are overwritten on the environment. --delete also removes files on the environment that do not exist locally; --dry-run lists what would change. When the environment deploys from a Git repository, the next deployment overwrites code you push this way.

It asks you to type the environment ID on a terminal; without one, pass --confirm <environment>. A dry run needs no confirmation.

` + sharedHelp
		command.Example = `  frbit files push web/uploads -e en-a1b2c3
  frbit files push web/uploads --dry-run
  frbit files push content users resources/blueprints public/assets
  frbit files push web/uploads -e en-a1b2c3 --confirm en-a1b2c3`
	}
	command.Flags().StringVar(&opts.confirmation, "confirm", "", "Confirm by repeating the environment ID")
	command.Flags().StringVarP(&opts.env, "environment", "e", "", "Environment ID, label or app/environment (default: the environment of the checkout)")
	command.Flags().BoolVar(&opts.dryRun, "dry-run", false, "List what would change without copying")
	command.Flags().BoolVar(&opts.delete, "delete", false, "Remove files on the receiving side that the sending side does not have")
	command.Flags().StringArrayVar(&opts.excludes, "exclude", nil, "Leave files matching this rsync pattern out, can be repeated (e.g. node_modules, /vendor/)")
	return command
}

// cleanPath returns path relative to /data/www/ and the current folder, "." for all of it.
func cleanPath(raw string) (string, error) {
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "~") || (len(raw) > 1 && raw[1] == ':') {
		return "", fmt.Errorf("%s is not a relative path; give a path relative to %s and the current folder", raw, remoteRoot)
	}
	// A remote shell may read a backslash as an escape, which would let .\. become .. after the checks.
	if strings.Contains(raw, `\`) {
		return "", fmt.Errorf("%s contains a backslash; separate folders with /", raw)
	}
	for _, part := range strings.Split(raw, "/") {
		if part == "" {
			continue
		}
		if part == ".." {
			return "", fmt.Errorf("%s leaves %s; .. is not allowed", raw, remoteRoot)
		}
		if !segment.MatchString(part) {
			return "", fmt.Errorf("%s contains characters other than letters, digits and . _ - + @ /", raw)
		}
	}
	clean := path.Clean("./" + raw)
	// The repository, the link folder and the local DDEV config are never a sync target: files from an environment are untrusted, hooks would run locally, and .ddev holds local dumps.
	first, _, _ := strings.Cut(clean, "/")
	// Compared case-insensitively, since .DDEV is the same folder on a case-insensitive file system.
	for _, kept := range []string{".git", ".fortrabbit", ".ddev"} {
		if strings.EqualFold(first, kept) {
			return "", fmt.Errorf("%s is inside %s; frbit files does not sync it", raw, kept)
		}
	}
	return clean, nil
}

// cleanPaths cleans every argument and drops duplicates and paths inside another one; no argument is ".", which cannot be combined.
func cleanPaths(args []string) ([]string, error) {
	if len(args) == 0 {
		args = []string{""}
	}
	rels := make([]string, 0, len(args))
	for _, raw := range args {
		rel, err := cleanPath(raw)
		if err != nil {
			return nil, err
		}
		// An empty variable among several paths must not widen the sync to the whole folder.
		if rel == "." && len(args) > 1 {
			return nil, fmt.Errorf("%q syncs the whole folder; give it alone, without other paths", raw)
		}
		rels = append(rels, rel)
	}
	kept := make([]string, 0, len(rels))
	for _, rel := range rels {
		covered := slices.ContainsFunc(rels, func(other string) bool {
			return other != rel && strings.HasPrefix(rel, other+"/")
		})
		if !covered && !slices.Contains(kept, rel) {
			kept = append(kept, rel)
		}
	}
	return kept, nil
}

// group is the paths of one rsync call: they share a parent folder, so they share a destination.
type group struct {
	parent string
	rels   []string
}

// groupByParent keeps the order of the first path of each parent.
func groupByParent(rels []string) []group {
	var groups []group
	for _, rel := range rels {
		parent := path.Dir(rel)
		i := slices.IndexFunc(groups, func(g group) bool { return g.parent == parent })
		if i < 0 {
			groups = append(groups, group{parent: parent})
			i = len(groups) - 1
		}
		groups[i].rels = append(groups[i].rels, rel)
	}
	return groups
}

// excludes keep the repository, its link file, the local DDEV config and local secrets (top level only) and dumps, backups and temp files (any depth) out of a sync and a --delete.
var excludes = []string{"--exclude=/.git/", "--exclude=/.fortrabbit/", "--exclude=/.ddev/", "--exclude=/.env", "--exclude=/.env.*", "--exclude=.frbit-*", "--exclude=en-*.sql.gz", "--exclude=ba-*-database*", "--exclude=ba-*-files*"}

// rsyncArgs builds the rsync arguments, with --progress on a terminal; "--" ends the options before the paths.
func rsyncArgs(interactive bool, rsh string, dryRun, del bool, extra []string, srcs []string, dst string) []string {
	args := []string{"-az", "-e", rsh}
	if interactive {
		args = append(args, "--progress")
	}
	args = append(args, excludes...)
	for _, pattern := range extra {
		args = append(args, "--exclude="+pattern)
	}
	if dryRun {
		args = append(args, "--dry-run", "-v")
	}
	if del {
		args = append(args, "--delete")
	}
	args = append(args, "--")
	args = append(args, srcs...)
	return append(args, dst)
}

// endpoints returns each path of g without a trailing slash and their shared parent; not rsync -R, since macOS openrsync then deletes in implied parent folders and replaces a symlinked parent.
func endpoints(target string, g group, push bool) (srcs []string, dst string) {
	remote, local := target+":"+remoteRoot, "./"
	if g.rels[0] == "." {
		if push {
			return []string{local}, remote
		}
		return []string{remote}, local
	}
	remoteParent, localParent := remote, local
	if g.parent != "." {
		remoteParent += g.parent + "/"
		localParent += g.parent + "/"
	}
	for _, rel := range g.rels {
		if push {
			srcs = append(srcs, local+rel)
		} else {
			srcs = append(srcs, remote+rel)
		}
	}
	if push {
		return srcs, remoteParent
	}
	return srcs, localParent
}

func run(cmd *cobra.Command, factory *app.Factory, push bool, args []string, opts options) error {
	ctx := cmd.Context()
	stderr := cmd.ErrOrStderr()
	rels, err := cleanPaths(args)
	if err != nil {
		return err
	}
	for i, pattern := range opts.excludes {
		opts.excludes[i] = strings.TrimSpace(pattern)
		if opts.excludes[i] == "" {
			return fmt.Errorf("--exclude needs a pattern")
		}
	}
	if push {
		if rels, err = existing(rels, stderr); err != nil {
			return err
		}
	}
	whole := rels[0] == "."
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if whole || opts.delete {
		if err := checkRoot(ctx, dir); err != nil {
			return err
		}
	}
	for _, tool := range []string{"rsync", "ssh"} {
		if err := checkTool(tool); err != nil {
			return err
		}
	}
	client, err := cmdutil.APIClient(cmd, factory)
	if err != nil {
		return err
	}
	resolveTarget := link.NewTarget(cmd, dir)
	resolveTarget.NoSave = push || opts.delete || whole
	id, err := resolveTarget.Resolve(ctx, client, opts.env)
	if err != nil {
		return err
	}
	destructive := !opts.dryRun && (push || opts.delete || whole)
	action := "files pull"
	if opts.delete {
		action += " --delete"
	}
	if push {
		action = "files push"
	}
	if destructive {
		if err := cmdutil.CheckDestructive(factory, action, id, opts.confirmation); err != nil {
			return err
		}
	}
	env, err := link.Environment(ctx, client, id)
	if err != nil {
		return err
	}
	target, err := sshexec.Target(env, cmdutil.IsDefaultHost(client.Host()))
	if err != nil {
		return err
	}
	if destructive {
		local, remote := listPaths(dir, rels)
		warning := fmt.Sprintf("Local files under %s that are not on %s are deleted.", local, id)
		if whole {
			warning = fmt.Sprintf("Local files under %s are overwritten by the copies on %s.", local, id)
			if opts.delete {
				warning += fmt.Sprintf(" Local files there that are not on %s are deleted.", id)
			}
		}
		if push {
			from := local
			if len(rels) > 1 {
				from = dir
			}
			warning = fmt.Sprintf("Files under %s on %s are overwritten by the local copies from %s.", remote, id, from)
			if opts.delete {
				warning += " Files there that do not exist locally are deleted."
			}
			if branch := gitBranch(env); branch != "" {
				warning += fmt.Sprintf(" %s deploys from the Git branch %s: the next deployment overwrites code changes made this way.", id, branch)
			}
		}
		if opts.delete && len(opts.excludes) > 0 {
			warning += " Files matching --exclude are kept."
		}
		confirmed, err := cmdutil.ConfirmDestructiveContext(ctx, factory, stderr, action, id, opts.confirmation, warning)
		if err != nil {
			return err
		}
		if !confirmed {
			return cmdutil.Aborted(stderr)
		}
	}

	interactive := factory.IOStreams.IsTTY
	var stdin io.Reader
	if interactive {
		stdin = factory.IOStreams.In
	}
	rsh, err := sshexec.RshCommand(target, interactive)
	if err != nil {
		return err
	}
	// A path missing on the sending side ends rsync with 23, after the rest of its call; the other calls still run.
	var partial error
	groups := groupByParent(rels)
	for _, g := range groups {
		// rsync names files relative to the parent folder, so with several calls this tells them apart.
		if len(groups) > 1 {
			_, _ = fmt.Fprintf(stderr, "Syncing %s\n", strings.Join(g.rels, ", "))
		}
		if !push && !opts.dryRun && g.parent != "." {
			if err := os.MkdirAll(g.parent, 0o755); err != nil {
				return err
			}
		}
		srcs, dst := endpoints(target, g, push)
		tail := sshexec.NewTail(stderr)
		err := runner.Run(ctx, "rsync", rsyncArgs(interactive, rsh, opts.dryRun, opts.delete, opts.excludes, srcs, dst), stdin, cmd.OutOrStdout(), tail)
		if err != nil && ctx.Err() != nil {
			_, remote := listPaths(dir, g.rels)
			_, _ = fmt.Fprintf(stderr, "Cancelled: the sync of %s stopped partway; some files may be copied and others not.\n", remote)
			return ctx.Err()
		}
		if mapped := sshexec.MapOutput(target, err, tail.String()); mapped != err {
			return sshexec.Explain(ctx, mapped, client)
		}
		if code := sshexec.ExitCode(err); err != nil && code > 0 {
			failed := fmt.Errorf("rsync failed with exit code %d; see the message above", code)
			if code != 23 {
				return failed
			}
			partial = failed
		} else if err != nil {
			return fmt.Errorf("rsync: %w", err)
		}
	}
	return partial
}

// existing drops the paths to push that do not exist locally, with a warning, and fails when none is left.
func existing(rels []string, stderr io.Writer) ([]string, error) {
	kept := make([]string, 0, len(rels))
	var missing error
	for _, rel := range rels {
		if _, err := os.Lstat(rel); err != nil {
			missing = err
			if len(rels) > 1 {
				_, _ = fmt.Fprintf(stderr, "Skipping %s: %v\n", rel, errors.Unwrap(err))
			}
			continue
		}
		kept = append(kept, rel)
	}
	if len(kept) == 0 {
		return nil, fmt.Errorf("nothing to push: %w", missing)
	}
	return kept, nil
}

// listPaths returns the local and the remote path of one rel, or the rels listed once with the folder they are in.
func listPaths(dir string, rels []string) (local, remote string) {
	if len(rels) > 1 {
		names := strings.Join(rels, ", ")
		return names + " in " + dir, names + " in " + remoteRoot
	}
	remote = remoteRoot
	if rels[0] != "." {
		remote += rels[0]
	}
	return filepath.Join(dir, rels[0]), remote
}

// gitBranch returns the branch the environment deploys from, "" when no repository is connected.
func gitBranch(env map[string]any) string {
	git, _ := env["git"].(map[string]any)
	branch, _ := git["branch"].(string)
	return branch
}

// checkRoot refuses a whole-folder sync or a --delete from a folder that cannot be the project: / , the home folder, or a subfolder of a git checkout.
func checkRoot(ctx context.Context, dir string) error {
	real := resolved(dir)
	if real == filepath.Dir(real) {
		return fmt.Errorf("refusing to sync the root folder %s; run frbit files from the project folder", dir)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && real == resolved(home) {
		return fmt.Errorf("refusing to sync your home folder %s; run frbit files from the project folder", dir)
	}
	if top, ok := (link.Resolver{Git: git}).TopLevel(ctx, dir); ok && resolved(top) != real {
		return fmt.Errorf("%s is a subfolder of the git checkout; run from the project root %s", dir, top)
	}
	return nil
}

// resolved returns path with symlinks resolved, or the cleaned path when that fails.
func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}
