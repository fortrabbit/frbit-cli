package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
const sharedHelp = `.git, .fortrabbit and .ddev (in any letter case), files named like the default outputs of db pull and backups download (en-*.sql.gz, ba-*-database*, ba-*-files*) and .frbit-* temp files are never copied or deleted, at any depth. Without a path, .env and .env.* in the current folder and in /data/www/ are never copied or deleted either. A path into .git, .fortrabbit or .ddev at any depth, a .env or .env.* in the project folder itself, and a path named like the files above are skipped with a warning among several paths and fail alone; a .env in a subfolder, such as config/.env, syncs like any file.

Editor, agent and tool settings (.husky, .vscode, .idea, .devcontainer, .devcontainer.json, .claude, .cursor, .opencode, opencode.json, opencode.jsonc, .agents, .codex, .gemini, .zed, .windsurf, .junie, .copilot, .aider.conf.yml, bunfig.toml, .mcp.json, .envrc, mise.toml, .mise and their local variants) and .DS_Store are left out at any depth. A push also leaves out auth.json, .npmrc, public/hot and bootstrap/cache/config.php of the project folder. --include <name> syncs one of them and can be repeated; a path that names one, such as .vscode, syncs it too.

--exclude <pattern> leaves more files out, and can be repeated. It takes an rsync pattern: node_modules or uploads/cache match at the end of a path at any depth, and a leading / anchors a pattern at the top of the transfer, which is the project folder without a path and the parent of the synced folder with one (/vendor/ without a path, /uploads/cache/ for web/uploads). Excluded files are neither copied nor deleted.

A sync without a path, and any --delete, refuses to run from /, your home folder, or a subfolder of a git checkout: run it from the top of the project.

The environment is an ID or a label from .fortrabbit/environments.yml passed with --environment (-e); without one, the environment of the checkout is used (see frbit link).`

type options struct {
	env, confirmation string
	dryRun, delete    bool
	excludes          []string
	includes          []string
}

func newCmdSync(factory *app.Factory, push bool) *cobra.Command {
	var opts options
	command := &cobra.Command{
		Use:   "pull [path...]",
		Short: "Copy files from an environment to the current folder",
		Long: `Copy files from /data/www/ on an environment to the current folder with rsync over SSH, using your own SSH key.

A path is relative to /data/www/ and to the current folder; without one, all of /data/www/ is synced into the current folder. A folder path syncs that folder onto the same-named local folder, so web/uploads syncs /data/www/web/uploads into ./web/uploads. Several paths sync in one run, one rsync call each; a path that does not exist on the environment fails after the others are copied. Absolute paths, .. and characters outside letters, digits and . _ - + @ / are refused.

Symlinks that point outside the project folder, or with a path outside the parent of the synced folder, and all absolute ones are not copied; --dry-run lists them. A path whose local parent folder is a symlink out of the current folder is refused. A file or symlink named HEAD is not copied either, at any depth: Git would take its folder for a repository.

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

A path is relative to the current folder and to /data/www/; without one, the whole current folder is synced onto /data/www/. A folder path syncs that folder onto the same-named remote folder, whose parent must exist on the environment. Several paths sync in one run with one confirmation, one rsync call each; a path that does not exist locally is skipped with a warning, so one command fits every site of a CMS. Absolute paths, .. and characters outside letters, digits and . _ - + @ / are refused.

Files that changed are overwritten on the environment. --delete also removes files on the environment that do not exist locally; --dry-run lists what would change. A push warns about *.sql, *.pem and *.key files outside vendor and node_modules. When the environment deploys from Git, use push for the folders in its exclude patterns, such as uploads and CMS content; code goes through Git.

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
	command.Flags().StringArrayVar(&opts.includes, "include", nil, "Sync a file that is left out by default, can be repeated (e.g. .vscode, auth.json)")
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
	// A repository, the link folder and the DDEV config are never a sync target, at any depth: files from an environment are untrusted, hooks would run locally, and .ddev holds local dumps.
	if name := protectedName(clean); name != "" {
		return "", protectedError{raw, "inside " + name}
	}
	// A path the excludes would skip copies nothing; the anchored ones (the root .env) only guard the top of the project.
	base := path.Base(clean)
	for _, pattern := range []string{".frbit-*", "en-*.sql.gz", "ba-*-database*", "ba-*-files*"} {
		if matched, _ := path.Match(pattern, base); matched {
			return "", protectedError{raw, "matches " + pattern}
		}
	}
	if !strings.Contains(clean, "/") {
		for _, pattern := range []string{".env", ".env.*"} {
			if matched, _ := path.Match(pattern, strings.ToLower(base)); matched {
				return "", protectedError{raw, "matches /" + pattern}
			}
		}
	}
	return clean, nil
}

// protectedName returns the repository, link or DDEV folder that path is or goes through, "" for none.
func protectedName(path string) string {
	for _, part := range strings.Split(path, "/") {
		// Compared case-insensitively, since .DDEV is the same folder on a case-insensitive file system.
		for _, name := range []string{".git", ".fortrabbit", ".ddev"} {
			if strings.EqualFold(part, name) {
				return name
			}
		}
	}
	return ""
}

// checkParent refuses a pull through a local symlink that leads out of dir or into a protected folder: rsync follows it and would write there.
func checkParent(dir, rel string) error {
	root := resolved(dir)
	for parent := path.Dir(rel); parent != "."; parent = path.Dir(parent) {
		local := filepath.Join(root, filepath.FromSlash(parent))
		if _, err := os.Lstat(local); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		real, err := filepath.EvalSymlinks(local)
		if err != nil {
			return fmt.Errorf("the local folder %s cannot be resolved, so %s is not pulled: %w", parent, rel, err)
		}
		inside, err := filepath.Rel(root, real)
		if err != nil || !filepath.IsLocal(inside) {
			return fmt.Errorf("the local folder %s leads to %s, outside the current folder; replace the symlink with a folder to pull %s", parent, real, rel)
		}
		if name := protectedName(filepath.ToSlash(inside)); name != "" {
			return fmt.Errorf("the local folder %s leads to %s, inside %s, which frbit files never syncs", parent, real, name)
		}
		for _, name := range toolFiles {
			if hasPart(filepath.ToSlash(inside), name) && !hasPart(rel, name) {
				return fmt.Errorf("the local folder %s leads to %s, inside %s; replace the symlink with a folder to pull %s", parent, real, name, rel)
			}
		}
		return nil
	}
	return nil
}

// protectedError marks a path that is valid but never synced, so it is skipped rather than failing the run.
type protectedError struct{ path, reason string }

func (e protectedError) Error() string {
	return e.path + ": " + e.reason + ", which frbit files never syncs"
}

// mkdirParent creates the local parent of rel and returns a function that removes the folders it created again while they are empty.
func mkdirParent(rel string) (func(), error) {
	parent := path.Dir(rel)
	first := ""
	for dir := parent; dir != "."; dir = path.Dir(dir) {
		if _, err := os.Lstat(dir); err != nil {
			first = dir
		}
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, err
	}
	return func() {
		if first == "" {
			return
		}
		for dir := parent; ; dir = path.Dir(dir) {
			if os.Remove(dir) != nil || dir == first {
				return
			}
		}
	}, nil
}

// cleanPaths cleans every argument, skips protected paths with a warning and drops duplicates and paths inside another one; no argument is ".", which cannot be combined.
func cleanPaths(args []string, stderr io.Writer) ([]string, error) {
	if len(args) == 0 {
		return []string{"."}, nil
	}
	rels := make([]string, 0, len(args))
	var skipped error
	for _, raw := range args {
		// An unset shell variable must not widen the sync to the whole folder.
		if raw == "" {
			return nil, fmt.Errorf("an empty path is not allowed; leave the path out to sync the whole folder")
		}
		rel, err := cleanPath(raw)
		if _, ok := errors.AsType[protectedError](err); ok {
			skipped = err
			if len(args) > 1 {
				_, _ = fmt.Fprintf(stderr, "Skipping %v\n", err)
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if rel == "." && len(args) > 1 {
			return nil, fmt.Errorf("%q syncs the whole folder; give it alone, without other paths", raw)
		}
		rels = append(rels, rel)
	}
	if len(rels) == 0 {
		return nil, fmt.Errorf("nothing to sync: %w", skipped)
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

// excludes keep local secrets (top level only) and the repository, its link file, the local DDEV config, dumps, backups and temp files (any depth) out of a sync and a --delete. A trailing slash would let a file or symlink of that name through.
var excludes = append(excludeArgs(".git", ".fortrabbit", ".ddev", "/.env", "/.env.*"), "--exclude=.frbit-*", "--exclude=en-*.sql.gz", "--exclude=ba-*-database*", "--exclude=ba-*-files*")

// headArgs keep a pull from creating a bare Git repository, whose config can run commands: Git needs a HEAD file or symlink in it. Folders of that name still sync.
var headArgs = []string{"--include=" + anyCase("HEAD") + "/", "--exclude=" + anyCase("HEAD")}

// toolFiles belong to one machine or run commands when an editor, a shell, an agent or Git opens the project. They are left out at any depth unless --include or the path names them.
var toolFiles = []string{".husky", ".vscode", ".idea", ".devcontainer", ".claude", ".cursor", ".opencode", "opencode.json", "opencode.jsonc", ".agents", ".codex", ".gemini", ".zed", ".windsurf", ".junie", ".copilot", ".aider.conf.yml", "bunfig.toml", ".mcp.json", ".envrc", "mise.toml", ".mise.toml", ".devcontainer.json", "mise.local.toml", ".mise.local.toml", ".mise", ".DS_Store"}

// localFiles are paths from the project folder that hold credentials or the state of a local build. They are left out of a push unless --include or the path names them.
var localFiles = []string{"auth.json", ".npmrc", "public/hot", "bootstrap/cache/config.php"}

// anyCase returns the rsync pattern for name in any letter case, since .VSCODE is the same folder on a case-insensitive file system.
func anyCase(name string) string { return strings.Join(anyCaseParts(name), "") }

func anyCaseParts(name string) []string {
	parts := strings.Split(name, "")
	for i, char := range parts {
		if lower, upper := strings.ToLower(char), strings.ToUpper(char); lower != upper {
			parts[i] = "[" + lower + upper + "]"
		}
	}
	return parts
}

// excludeArgs returns the rsync excludes for names in any spelling that opens the same file on macOS, which also folds \u017f to s and \u212a to k.
func excludeArgs(names ...string) []string {
	var args []string
	for _, name := range names {
		patterns := []string{""}
		for _, char := range anyCaseParts(name) {
			folded := map[string]string{"[sS]": "\u017f", "[kK]": "\u212a"}[char]
			for i, pattern := range patterns {
				patterns[i] = pattern + char
				if folded != "" {
					// Its own pattern: rsync before 3.0 reads a bracket byte by byte.
					patterns = append(patterns, pattern+folded)
				}
			}
		}
		for _, pattern := range patterns {
			args = append(args, "--exclude="+pattern)
		}
	}
	return args
}

// toolArgs returns the rsync filters that leave toolFiles, and on a push localFiles, out of the sync of rel.
func toolArgs(rel string, push bool, includes []string) []string {
	var args []string
	for _, name := range toolFiles {
		if slices.Contains(includes, name) || hasPart(rel, name) {
			continue
		}
		if name == ".DS_Store" {
			// Hidden, not excluded: --delete still removes a folder that holds nothing else.
			args = append(args, "--filter=H "+anyCase(name))
			continue
		}
		args = append(args, excludeArgs(name)...)
	}
	if !push {
		return args
	}
	for _, name := range localFiles {
		if slices.Contains(includes, name) || rel != "." && !strings.HasPrefix(name, rel+"/") {
			continue
		}
		// The transfer root is the project folder, or the parent of the synced folder.
		args = append(args, "--exclude=/"+strings.TrimPrefix(name, path.Dir(rel)+"/"))
	}
	return args
}

// hasPart reports whether path is or goes through name, in any letter case.
func hasPart(path, name string) bool {
	return slices.ContainsFunc(strings.Split(path, "/"), func(part string) bool { return strings.EqualFold(part, name) })
}

// cleanIncludes checks that every --include names a file that is left out by default.
func cleanIncludes(includes []string) error {
	for i, name := range includes {
		name = strings.TrimSuffix(strings.TrimSpace(name), "/")
		if !slices.Contains(toolFiles, name) && !slices.Contains(localFiles, name) {
			return fmt.Errorf("--include %q is not one of the files it can bring back: %s", name, strings.Join(slices.Concat(toolFiles, localFiles), ", "))
		}
		includes[i] = name
	}
	return nil
}

// sensitiveFiles returns the *.sql, *.pem and *.key files a push of rels would copy, without the ones in vendor and node_modules, which ship public certificates.
func sensitiveFiles(dir string, rels []string, opts options) []string {
	var found []string
	for _, rel := range rels {
		_ = filepath.WalkDir(filepath.Join(dir, rel), func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			local, err := filepath.Rel(dir, name)
			if err != nil {
				return nil
			}
			local = filepath.ToSlash(local)
			base := path.Base(local)
			left := protectedName(base) != "" || base == "vendor" || base == "node_modules" || excluded(opts.excludes, strings.TrimPrefix(local, path.Dir(rel)+"/"))
			for _, tool := range toolFiles {
				left = left || strings.EqualFold(base, tool) && !hasPart(rel, tool) && !slices.Contains(opts.includes, tool)
			}
			if entry.IsDir() {
				if left && local != rel {
					return filepath.SkipDir
				}
				return nil
			}
			if !left && slices.Contains([]string{".sql", ".pem", ".key"}, strings.ToLower(path.Ext(base))) {
				found = append(found, local)
			}
			return nil
		})
	}
	return found
}

// excluded reports whether an --exclude pattern matches name, a path from the transfer root. It knows no ** and then lists a file too many.
func excluded(patterns []string, name string) bool {
	for _, pattern := range patterns {
		pattern = strings.TrimSuffix(pattern, "/")
		target := name
		if anchored, ok := strings.CutPrefix(pattern, "/"); ok {
			pattern = anchored
		} else {
			parts := strings.Split(name, "/")
			target = strings.Join(parts[max(0, len(parts)-strings.Count(pattern, "/")-1):], "/")
		}
		if matched, _ := path.Match(pattern, target); matched {
			return true
		}
	}
	return false
}

// warnSensitive names the files of a push that may hold a dump or a key.
func warnSensitive(stderr io.Writer, found []string) {
	if len(found) == 0 {
		return
	}
	names, more := found, ""
	if len(found) > 5 {
		names, more = found[:5], fmt.Sprintf(" and %d more", len(found)-5)
	}
	_, _ = fmt.Fprintf(stderr, "Warning: the push includes files that may hold a database dump or a key: %s%s. Leave them out with --exclude.\n", strings.Join(names, ", "), more)
}

// rsyncArgs builds the rsync arguments, with --progress on a terminal and the anchored excludes only for a whole-folder sync, since with a path they match nothing but the path itself.
func rsyncArgs(interactive bool, rsh string, opts options, rel string, push bool, src, dst string) []string {
	whole := rel == "."
	args := []string{"-az", "-e", rsh}
	if interactive {
		args = append(args, "--progress")
	}
	for _, pattern := range excludes {
		if whole || !strings.HasPrefix(pattern, "--exclude=/") {
			args = append(args, pattern)
		}
	}
	args = append(args, toolArgs(rel, push, opts.includes)...)
	if !push {
		// A copied symlink out of the tree would redirect a later pull to a folder outside the project.
		args = append(args, "--safe-links")
	}
	for _, pattern := range opts.excludes {
		args = append(args, "--exclude="+pattern)
	}
	// After --exclude, since the first matching rule wins and headArgs include folders.
	if !push {
		args = append(args, headArgs...)
	}
	if opts.dryRun {
		args = append(args, "--dry-run", "-v")
	}
	if opts.delete {
		args = append(args, "--delete")
	}
	return append(args, "--", src, dst)
}

// endpoints returns the source and destination: the path without a trailing slash into its parent, so a folder lands on the same-named folder and a file on the same-named file.
func endpoints(target, rel string, push bool) (src, dst string) {
	remote, local := target+":"+remoteRoot, "./"
	if rel == "." {
		if push {
			return local, remote
		}
		return remote, local
	}
	parent := path.Dir(rel)
	remoteParent, localParent := remote, local
	if parent != "." {
		remoteParent += parent + "/"
		localParent += parent + "/"
	}
	if push {
		return local + rel, remoteParent
	}
	return remote + rel, localParent
}

func run(cmd *cobra.Command, factory *app.Factory, push bool, args []string, opts options) error {
	ctx := cmd.Context()
	stderr := cmd.ErrOrStderr()
	rels, err := cleanPaths(args, stderr)
	if err != nil {
		return err
	}
	for i, pattern := range opts.excludes {
		opts.excludes[i] = strings.TrimSpace(pattern)
		if opts.excludes[i] == "" {
			return fmt.Errorf("--exclude needs a pattern")
		}
	}
	if err := cleanIncludes(opts.includes); err != nil {
		return err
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
	if !push {
		for _, rel := range rels {
			if err := checkParent(dir, rel); err != nil {
				return err
			}
		}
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
	if push {
		warnSensitive(stderr, sensitiveFiles(resolved(dir), rels, opts))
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
			if branch := gitBranch(env); whole && branch != "" {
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
	// One call per path, not rsync -R or several sources: macOS openrsync with -R deletes next to the synced folder, and one missing source makes rsync skip --delete for the whole call.
	var partial error
	for _, rel := range rels {
		if len(rels) > 1 {
			_, _ = fmt.Fprintf(stderr, "Syncing %s\n", rel)
		}
		undo := func() {}
		if !push && !opts.dryRun && path.Dir(rel) != "." {
			if undo, err = mkdirParent(rel); err != nil {
				return err
			}
		}
		src, dst := endpoints(target, rel, push)
		tail := sshexec.NewTail(stderr)
		err := runner.Run(ctx, "rsync", rsyncArgs(interactive, rsh, opts, rel, push, src, dst), stdin, cmd.OutOrStdout(), tail)
		if err != nil {
			undo()
		}
		if err != nil && ctx.Err() != nil {
			_, remote := listPaths(dir, []string{rel})
			_, _ = fmt.Fprintf(stderr, "Cancelled: the sync of %s stopped partway; some files may be copied and others not.\n", remote)
			return ctx.Err()
		}
		if mapped := sshexec.MapOutput(target, err, tail.String()); mapped != err {
			return sshexec.Explain(ctx, mapped, client)
		}
		// Exit 23 is a path missing on the sending side; the other paths still sync.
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
			if !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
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
