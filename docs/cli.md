# frbit CLI

`frbit` is the command-line interface for the [fortrabbit public API](https://api.fortrabbit.com/v1/docs). Use it to create, configure, and inspect apps and related resources from a terminal, script, or agent.

This page is the complete reference for the commands currently available in `frbit`.

## Install

Use the install script, Homebrew, npm, or a GitHub release archive. The
[installation guide](https://docs.fortrabbit.com/platform/automation/cli/install) covers
every supported method and platform.

Confirm the installation:

```sh
frbit version
```

Check the whole setup: the version against the latest release, the sign-in, the
local tools (`ssh`, `rsync`, `git`), the linked environment and an SSH connection
to it, and the coding agents. Most problems come with their fix. The command exits
1 when a check fails; `--json` prints the checks for agents.

```sh
frbit doctor
frbit doctor --json
```

For every command and option available in your installed version, run:

```sh
frbit --help
frbit apps list --help
```

## Shell completion

Homebrew installs completion automatically. For other installation methods, run
the command for your shell once:

```sh
frbit completion install bash
frbit completion install fish
frbit completion install powershell
frbit completion install zsh
```

The bash and fish installers save to their auto-discovery directories. The
PowerShell installer adds the completion to its profile, and the zsh installer
saves it in `~/.zfunc/_frbit` and adds that directory to zsh's completion path.

Tab also completes environments, for every command that takes one and for `-e`/`--environment`: the labels from `.fortrabbit/environments.yml`, then `app/environment` names with the ID as the description. After `en-` it completes IDs. The list comes from the API and is cached for a minute. Without a sign-in, or when the API does not answer, Tab offers no names and prints no error.

Bash completion needs a fresh install after updating from frbit 1.18 or earlier, `frbit completion install bash`, to show the descriptions. zsh, fish and PowerShell pick up the change on their own.

## Authenticate

Sign in through the browser:

```sh
frbit auth login
```

The command prints the sign-in URL and a code first, opens the URL in your default browser, and waits up to 15 minutes. Type the code on the consent page: it shows that the sign-in in the browser belongs to this terminal. Without an account, the same page signs you up. It stores the credential in your operating system's credential store and saves the API host for subsequent commands. It then prints the next setup step and the optional ones: `frbit git install` while the fortrabbit GitHub App is not installed, and the step to add an SSH key while your account has none. The credential refreshes itself before it expires and is only sent to the API host it signed in to; for another host, run `frbit --host <origin> auth login`.

| Option | Effect |
|--|--|
| `--no-browser` | Print the URL without opening a browser |
| `--json` | Print `{"url": …, "confirmation_code": …, "status": "waiting"}` at once, then `{"status": "signed_in", "next": …}` |
| `--name "<name>"` | Suggest a name for a new account, 1 to 100 characters |

If the person denies the consent request, the browser tab shows "Not connected. Your agent knows; you can close this tab." and the command fails. With `--json` the last line is `{"status": "error", "code": "access_denied", "error": …}`. The consent request is used up, so ask the person before running `frbit auth login` again. Other stable codes: `timeout` and `frbit_token_set`.

Coding agents run `frbit auth login --json` in the background, show the URL to the person, and continue with `next`.

Sign up with GitHub in one go:

```sh
frbit auth signup github
```

The browser opens GitHub's "Authorize fortrabbit" screen right away. GitHub returns to the dashboard, which creates the account, or signs in an account that already logs in with that GitHub user. The rest works like `frbit auth login`, with the same options except `--token-stdin`: after the consent page, the browser shows that the CLI is logged in. Signing up with GitHub does not install the fortrabbit GitHub App; run `frbit git install` for that. Without a provider, `frbit auth signup` is the same as `frbit auth login`.

Verify the active credential at any time. It shows the profile, host, credential kind, expiry, and the next setup step. With `--json` it prints one line with `"status": "signed_in"` and the same fields, `{"status": "signed_out"}` (exit 0) without a credential, or `{"status": "error", "error": …}` (exit 1):

```sh
frbit auth status
```

Remove the stored credential when you no longer need it on this machine. A browser sign-in is revoked on the server first, so it leaves the Connections list in the dashboard. When the server cannot be reached, the credential is still removed here and the sign-in stays under Connections until you disconnect it there. A stored API token is only removed locally; revoke it under API tokens. While `FRBIT_TOKEN` is set, `logout` and `auth status` warn on stderr that the token is used instead of a stored sign-in (`auth status --json` adds a `warning` field):

```sh
frbit auth logout
```

### Non-interactive authentication

Use `FRBIT_TOKEN` in CI, scripts, containers, and agents. It is used only for the current process and takes precedence over a token stored in the system credential store.

```sh
FRBIT_TOKEN=frbit-at-… frbit apps list
```

Without a browser, store a personal API token from standard input instead of signing in. `frbit auth login` without `--token-stdin` refuses to start while `FRBIT_TOKEN` is set. Avoid placing tokens directly in shell history or command-line arguments.

```sh
printf '%s' "$FRBIT_TOKEN" | frbit auth login --token-stdin
```

## Uninstall

`frbit uninstall` removes everything fortrabbit put on the machine for coding agents: the MCP server and the skill in Claude Code and Codex, the Claude Code plugin, the sign-in of the selected profile, the config and cache folders, and the binary. It lists everything and asks once; `--yes` skips the question. A Homebrew or npm install is removed with `brew uninstall frbit` or `npm uninstall --global @fortrabbit/cli`. On Windows, delete the binary yourself afterwards: a running executable cannot delete itself. Repeat `frbit auth logout --profile <name>` for other profiles before.

By hand, with the counterpart of the install method:

```sh
rm "$(command -v frbit)"                # install script or release archive
brew uninstall frbit                    # Homebrew
npm uninstall --global @fortrabbit/cli  # npm
```

`brew untap fortrabbit/tap` is only needed when no other formula from the fortrabbit tap remains. Generic binary installers remove their own copies, for example `eget --remove` or `mise uninstall`.

Two files can stay behind. `frbit/config.json` below the user config directory holds the saved API host, and `frbit/update-check.json` below the user cache directory holds the last update check. On macOS those are `~/Library/Application Support` and `~/Library/Caches`, on Linux `~/.config` and `~/.cache`, on Windows `%AppData%` and `%LocalAppData%`. Tokens are not stored in either: they sit in the operating system credential store under the service name `frbit-cli`.

## Apps

### List and inspect apps

List the apps available to the authenticated person:

```sh
frbit apps list
```

The default output is a readable table with each app's public ID, name, description, trial status, and last update time.

#### Pagination

Request a specific page of results. Pages start at `1`.

```sh
frbit apps list --page 2
```

`--limit N` returns at most N apps and fetches further pages until it has them. `--all` returns every page. Both work on every `list` command except `environments firewall-rules list` and `git branches`. `--all` cannot be combined with `--page` or `--limit`.

```sh
frbit apps list --limit 50
frbit apps list --all --json
```

With `--limit` or `--all`, `--json` prints one JSON array of the returned resources instead of the API response of a single page.

#### Filter by public ID

Use `--id` once or repeatedly to return a known set of apps:

```sh
frbit apps list --id ap-a1b2c3 --id ap-d4e5f6
```

#### Get one app

```sh
frbit apps get ap-a1b2c3
```

#### JSON output

Pass `--json` to print the API response unchanged. This is intended for scripts and tools such as `jq`.

```sh
frbit apps list --json
frbit apps list --json | jq '(."hydra:member" // .member // .)[] | .name'
```

`--json` is available on resource reads and on commands that return a created or updated resource. It prints the API response unchanged.

When the API rejects a request made with `--json`, the CLI prints the API's problem document (`title`, `detail`, `violations`) to standard output and exits non-zero. Without `--json` the error goes to standard error, one line per rejected field.

A command can be released before its API endpoint. Until the endpoint is there, the command fails with `this command is not available on api.fortrabbit.com (yet)`; with `--json` the problem document has the `type` `endpoint-not-available`, so it differs from a resource that was not found.

Deprecation notices from the API (`Warning`, `Deprecation` and `Sunset` headers) are printed to standard error as `warning: ...` lines, so they never mix with `--json` output: `Warning` as sent, `Deprecation` as `this API route is deprecated; update frbit`, `Sunset` as `this API route stops working on <date>`.

When the API answers 429 and asks to wait a minute or less, the CLI prints `rate limited by the API; retrying in …` to stderr and repeats the request once. That covers reads and creates; creates send an `Idempotency-Key` header and repeat with the same key. Updates and deletes are not repeated, and a create is never repeated after a 5xx error, because the resource may already exist: check with a list command before running it again.

API responses can contain account data, personal information, payment metadata,
environment-variable values, and application log output. Treat terminal captures and CI logs as sensitive,
especially when using `--json` or `deployments logs`.

### Create an app

Create an app with its default environment. Without `--preset` and `--component`, the environment gets the first, smallest component preset of the software template's preset group. Without `--software`, the template is `general-php`.

```sh
frbit apps create \
  --name acme-shop \
  --region eu-w1a \
  --software laravel \
  --software-version 11
```

Pick a larger preset with `--preset`, and change single components on top of it with `--component SLUG=SIZE`. `frbit component-presets list` shows the presets with their sizes and prices:

```sh
frbit apps create \
  --name acme-shop \
  --region eu-w1a \
  --software laravel \
  --preset web-app-2 \
  --component php=lg
```

With `--component` but no `--preset`, only the named components are booked: name every required one (`php`, `storage`, `traffic`, `backups`); optional ones you leave out are off.

Configure Git and start the first deployment as part of the same workflow:

```sh
frbit apps create \
  --name acme-shop \
  --region eu-w1a \
  --software laravel \
  --repository acme/shop \
  --branch main \
  --build-command 'composer install --no-dev' \
  --post-deploy-command 'php artisan migrate --force' \
  --deploy
```

Use `--team` or `--payment-method` to select an accessible team or payment method. For the complete nested API payload, pass a JSON object with `--file`, or use `--file -` to read it from standard input.

The API gives the initial environment a cloud domain with a label derived from the app name, and creates none when that label is invalid, reserved or taken. Pass `--no-cloud-domain` to create the app without one, or set `initialEnvironment.cloudDomain` with `--file` to choose the label.

Pass `--root-path public` to set the folder of the repository the web server serves; it defaults to the root path of the software template.

Pass `--deploy` to start the initial deployment as part of creation. It requires Git configuration: `apps create` needs both `--repository` and `--branch`. Without `--deploy`, creating an app does not start a deployment. The output ends with the deployment ID, its status and the `frbit deployments logs` command, or says that no deployment started; `--json` prints the API response alone.

An app created without a repository while the fortrabbit GitHub App is not installed ends with the hint to run `frbit git install`. When the repository, from `--repository` or the `--file` body, is one the fortrabbit GitHub App can't access, the error says what is missing: `frbit git install` without an installation, `frbit git install --add` when the app is not installed on the repository's owner, or, when it is, granting the app access to the repository on GitHub with "Manage on GitHub" on the GitHub App tab of the dashboard (`/you/git-apps`).

### Billed creates

`apps create` and `environments create` first run the same request as a dry run, print the monthly price and the payment method, and ask `Create and start billing? [y/N]`. The price and the question go to stderr. Trial apps without a payment method cost nothing and are created without a question. Without a terminal the command fails with `billed change needs --yes`; pass `--yes` only after the person has seen the price. The dry run applies to `--file` bodies too and sends no idempotency key.

`--dry-run` stops after that dry run: it prints the price to stdout, asks nothing, creates nothing and exits 0. It works with field flags and `--file`; with `--json` it prints the API response instead. Use it to show the price before asking the person, also on a trial account, where the real create asks nothing.

```text
$ frbit apps create --name shop --region eu-w1a --dry-run
Monthly price: 24.00 EUR
Payment method: default payment method
Dry run: nothing was created.

$ frbit apps create --name shop --region eu-w1a --dry-run   # trial account
The app would be created as a trial at no cost until 2026-11-14T10:30:00+00:00; after the trial: 24.00 EUR/month.
Dry run: nothing was created.
```

### Update an app

```sh
frbit apps update ap-a1b2c3 --name renamed-shop
frbit apps update ap-a1b2c3 --payment-method pm-a1b2c3
frbit apps update ap-a1b2c3 --git-deploy-comments=false
frbit apps update ap-a1b2c3 --software laravel --confirm ap-a1b2c3
frbit apps update ap-a1b2c3 --technical-contact pn-a1b2c3 --technical-contact pn-d4e5f6
frbit apps update ap-a1b2c3 --clear-technical-contacts
frbit apps update ap-a1b2c3 --repository acme/shop --confirm ap-a1b2c3
frbit apps update ap-a1b2c3 --disconnect-repository --confirm ap-a1b2c3
```

- `--software` sets the software version of every environment to the template default and clears pinned versions; the next deployment uses that version.
- `--technical-contact` (repeatable) replaces the list with the given person public IDs; `--clear-technical-contacts` empties it.
- `--git-deploy-comments=true|false` toggles deployment comments on GitHub pull requests.
- `--repository OWNER/REPOSITORY` connects a GitHub repository (`PUT /v1/apps/{id}/git-repository`) and clears the deploy branch and deploy file settings of every environment; no environment deploys until you set a branch again with `environments update`. Combined with other flags, the app is updated first, then the repository connected.
- `--disconnect-repository` removes the connection and stops deployments until a repository is connected again.
- `--repository`, `--software` (or `softwareTemplateName`, or its deprecated alias `softwarePresetName`, in a `--file` body) and `--disconnect-repository` print what they change and ask you to type the app ID, once for all of them; without a terminal pass `--confirm <app-id>`. The check runs before any request. `--confirm` with none of these flags is an error.

## Environments

List environments, optionally select a page or specific public IDs, or retrieve one environment. The table shows the app of each environment; `--json` prints the API response, which has no app field:

```sh
frbit environments list
frbit environments list --page 2 --id en-a1b2c3
frbit environments get en-a1b2c3
```

Create an environment with the default preset of the app's software template, with a named preset, or clone the plans from an existing environment. `--preset` beats `--source-environment`, and `--component` changes single components of the preset. `--component` without `--preset` replaces the preset and the clone: name every required component then.

```sh
frbit environments create \
  --app ap-a1b2c3 \
  --name staging

frbit environments create \
  --app ap-a1b2c3 \
  --name production \
  --preset web-app-3

frbit environments create \
  --app ap-a1b2c3 \
  --name preview \
  --source-environment en-a1b2c3
```

Git settings, build commands, environment variables, and the first deployment can be orchestrated during creation:

```sh
frbit environments create \
  --app ap-a1b2c3 \
  --name staging \
  --source-environment en-a1b2c3 \
  --branch main \
  --env APP_ENV=staging \
  --deploy
```

Pass `--root-path public` to set the folder of the repository the web server serves.

Pass `--deploy` to start the initial deployment as part of creation. It requires `--branch` so the environment has a Git source. Without `--deploy`, creating an environment does not start a deployment. The output names the deployment as for `apps create`.

The API gives the environment a cloud domain with a label derived from the app's cloud-domain label, or the app name when the app has none, plus the environment name, for example `acme-shop-staging`. It creates none when that label is invalid, reserved or taken. Pass `--no-cloud-domain` to create the environment without one, or set `cloudDomain` with `--file` to choose the label.

Update the environment name or replace its deployment configuration:

```sh
frbit environments update en-a1b2c3 --name staging
frbit environments update en-a1b2c3 --branch develop --directory web
frbit environments update en-a1b2c3 --clear-build-commands
frbit environments update en-a1b2c3 --root-path public    # empty value resets it
```

Change the deployment settings. Each flag sends only its own key; repeatable list flags replace the whole list and a `--clear-<list>` flag empties it:

```sh
frbit environments update en-a1b2c3 --strategy merge --replace-pattern /vendor
frbit environments update en-a1b2c3 --exclude-pattern /storage --cached-directory vendor
frbit environments update en-a1b2c3 --clear-exclude-patterns
frbit environments update en-a1b2c3 --trigger manual --permission connectedDevelopers
frbit environments update en-a1b2c3 --node-version 24 --deploy-hook
frbit environments update en-a1b2c3 --software-version 11 --php-version 8.4   # --php-version stops automatic PHP updates
```

| Flag | Values |
| --- | --- |
| `--strategy` | `merge` or `replace` |
| `--exclude-pattern`, `--clear-exclude-patterns` | Path patterns left out of deployments |
| `--replace-pattern`, `--clear-replace-patterns` | Path patterns replaced on deployment, only with strategy `merge` |
| `--cached-directory`, `--clear-cached-directories` | Directories cached between deployments |
| `--trigger` | `push`, `manual` or `hook` |
| `--permission` | `connectedDevelopers` or `repositoryAccess` |
| `--node-version` | A version from `frbit node-versions list`; stops following newer Node.js versions |
| `--deploy-hook[=false]` | Turn the deploy hook on or off; the hook URL is in the dashboard |

The strategy, the pattern lists and the cached directories are refused while a deploy file in the repository manages them. `trigger`, `permission`, `nodeVersion` and `deployHook` are always editable. `environments get` lists the settings as `deployment.<field>` rows next to `rootPath`.

Read or merge environment variables. `--set` and `--delete` are repeatable:

```sh
frbit environments variables get en-a1b2c3             # values are masked
frbit environments variables get en-a1b2c3 --reveal    # show values explicitly
frbit environments variables update en-a1b2c3 \
  --set APP_ENV=production \
  --delete OLD_FLAG
```

Values supplied directly on the command line can be retained in shell history. For sensitive values, pass the API request object using `--file` or `--file -` and standard input.

Restart an environment or trigger a deployment from its configured Git source:

```sh
frbit environments restart en-a1b2c3
frbit environments deploy en-a1b2c3
frbit environments deploy en-a1b2c3 --follow   # print the log until the deployment ends
```

`deploy --follow` prints the deployment ID to stderr and the log to stdout, like [`deployments logs --follow`](#deployments). It exits 0 when the deployment `succeeded`, 1 when it is `failed`, `canceled` or `unknown`, and 130 on Ctrl-C; the deployment itself keeps running. It also exits 1 when the API refuses a request or its status cannot be read for 5 minutes; the error then says that the deployment may still be running. With `--json` it prints one log entry per line.

The `apps create`, `apps update`, `environments create`, `environments update`, and `environments variables update` commands accept `--file`. Request field flags and `--file` cannot be combined.

### PHP settings, access and components

```sh
frbit php-settings list                  # valid directives and values
frbit php-extensions list
frbit environments php-settings get en-a1b2c3
frbit environments php-settings update en-a1b2c3 --set max_execution_time=120 --set upload_max_filesize=256M --extension apcu=on

frbit environments basic-auth get en-a1b2c3
printf '%s\n' "$PASSWORD" | frbit environments basic-auth update en-a1b2c3 --enabled --username preview --password-stdin

frbit environments firewall-rules list en-a1b2c3
frbit environments firewall-rules create en-a1b2c3 --description "Metrics exporter" --port 8080-8090
frbit environments firewall-rules delete fr-a1b2c3 --confirm fr-a1b2c3

frbit environments components get en-a1b2c3
frbit environments components update en-a1b2c3 --component php=md --dry-run
frbit environments components update en-a1b2c3 --component php=md --component database=off --yes
```

- Directives and extensions you do not name stay unchanged. Numeric `--set` values are sent as numbers.
- The basic auth password is read as one line from stdin and is never a flag or part of any output. Pipe it in; a password typed on a terminal is echoed. Omit `--password-stdin` to keep the current password.
- `--port N` opens one port, `--port N-M` a range of at most 1000 ports, within 1-65535.
- `firewall-rules delete` needs the exact rule ID: typed on a terminal, or `--confirm <id>` without one.
- `components update` sends the change as a dry run first: the API checks it like the real change (an unknown size or a refused change is an error before anything changes) and returns the monthly price after the change and the payment method, printed to stderr. A billed change asks `Change and bill the new price? [y/N]`, also for a downsize; a trial app or a free environment does not ask. Without a terminal it fails with `billed change needs --yes`. `--dry-run` prints the price and changes nothing (with `--json`, the API response). The change is applied asynchronously (202).

### Metrics

```sh
frbit environments metrics en-a1b2c3
frbit environments metrics --metric php-requests   # the environment of the checkout
frbit environments metrics en-a1b2c3 --metric php-requests --range 7d
frbit environments metrics en-a1b2c3 --metric web-storage --range 30d --step hour
```

Without `--metric`, `metrics` prints one row per booked component (storage, database, traffic) with current usage, limit and percentage, the last 24 hours (requests, 500/503/504 responses, response times, PHP memory, out-of-memory kills) and the available metric slugs. With `--metric <slug>` it prints the history: totals and one point per step. `--range 1h|24h|7d|30d` (default `24h`) sets `from` and `to` (ISO 8601, UTC) counted back from now; `--step hour|day` defaults to `hour` for 1h and 24h and `day` for 7d and 30d (the API allows hourly steps up to 83 days). `--json` prints the raw API body.

### Logs

```sh
frbit environments logs                       # the environment of the checkout
frbit environments logs production            # a label from .fortrabbit/environments.yml
frbit environments logs en-a1b2c3 --source access --status 5xx --since 1h
frbit environments logs --follow              # keep printing new entries until Ctrl-C
```

Prints the newest `--limit` entries (default 100, max 1000) of one `--source` (`php` default, `apache`, `access`, `jobs`), oldest first, paging back through the `Link` header. `--since` takes a duration (`15m`, `24h`, `7d`) or an ISO 8601 time with a time zone. `--status` (`500`, `5xx`, `500,503`) and `--method` filter the access log only. Control characters other than tabs are stripped. `--json` prints the raw API body when one page satisfies the request, the merged array (newest first) when several pages were needed. `--follow` keeps polling for new entries until Ctrl-C; with `--json` it prints one entry per line.

## Deployments

Inspect deployments and retrieve the log entries for one deployment. The list shows the newest 30 first; `--environment` narrows it to one environment:

```sh
frbit deployments list
frbit deployments list --environment en-a1b2c3 --page 2
frbit deployments list -e production
frbit deployments get dp-a1b2c3
frbit deployments logs dp-a1b2c3
frbit deployments logs dp-a1b2c3 --follow
```

`logs --follow` polls every 2 seconds, prints each line once and stops when the deployment is `succeeded`, `failed`, `canceled` or `unknown` and its logs are complete (`ready: true`). It exits 0 for each of these states. `--follow` retries after 429, 5xx and network errors, gives up after 5 minutes without a status, and waits at most two and a half minutes for the log once the deployment ended, because the API can hold back a long log for two minutes. The API returns at most 5,000 lines. It prints `waiting for logs…` to stderr once while none have arrived. Without `--follow`, logs that are still being collected say so.

## Domains

```sh
frbit domains list
frbit domains list --page 2 --id do-a1b2c3
frbit domains get do-a1b2c3
frbit domains create en-a1b2c3 www.example.com --main
frbit domains create production acme-shop --cloud
frbit domains dns do-a1b2c3 --refresh
```

`domains create <environment> <name>` adds a domain you own (`name` is a hostname) and prints the DNS record to set at your DNS provider, the record found in DNS now, and the verification state. A bare apex such as `example.com` also creates `www.example.com`. `--main` makes it the environment's main domain.

With `--cloud`, `name` is a label such as `acme-shop`, not a full hostname; the API appends the cloud domain root. Cloud domains need no DNS record. An environment can have one cloud domain.

`domains dns <id>` shows the expected and actual record. `--refresh` makes the API check DNS again first. Cloud and default frbit.app domains have no DNS record and answer 404. Domains are not billed. `--json` prints the raw API body (for `create`, the created domain only).

## Jobs

```sh
frbit jobs list
frbit jobs list en-a1b2c3
frbit jobs get jo-a1b2c3
frbit jobs create en-a1b2c3 --name queue --type worker --command "php artisan queue:work"
frbit jobs create en-a1b2c3 --name nightly --type cron --command "php artisan schedule:run" --interval day --max-runtime 3600
frbit jobs create en-a1b2c3 --name sync --type cron --command "php sync.php" --interval custom --expression "0 */2 * * *" --max-runtime 300
frbit jobs update jo-a1b2c3 --inactive
frbit jobs delete jo-a1b2c3 --confirm jo-a1b2c3
```

`jobs list [environment]` prints the jobs and a footer `Jobs: <count> of <limit>` from the `X-Jobs-Count` and `X-Jobs-Limit` headers of the first page (text output only; `--json` prints the jobs array); `--limit` and `--all` follow further pages. The limit is 0 when no jobs plan is booked (create then answers 403). A worker runs all the time (a Laravel or Craft queue worker); a cron job runs on a schedule.

`create` needs `--name`, `--command` (must start with `php ` or `bash `) and `--type worker|cron`. A cron job also needs `--interval minute|hour|day|custom` and `--max-runtime 300|1800|3600|10800|21600`; `--interval custom` needs `--expression`. The CLI sends the flags as typed; the API checks the values and names each rejected field. Optional: `--inactive`, `--exit-timeout 1|5|10|30`, `--exit-signal TERM|INT`.

`update <job>` takes the same flags plus `--active`, and sends only the flags you pass. `delete <job>` stops and removes the job; it needs the job ID typed on a terminal or `--confirm <id>` without one. `--json` prints the raw API body.

## MySQL

```sh
frbit mysql get en-a1b2c3
frbit mysql rotate-password en-a1b2c3 --confirm en-a1b2c3
```

`mysql get [environment]` prints host, port, user and database; it never prints a password (`--json` prints the raw API body). `rotate-password` starts a password rotation; the app breaks until it reads the new password (redeploy or restart). It needs the environment ID typed on a terminal or `--confirm <id>` without one. The new password is never printed: the app reads it from its environment variables.

## Database pull

```sh
frbit db pull
frbit db pull en-a1b2c3 --output ./dumps/
```

`db pull [environment]` dumps the database of an environment to a local gzipped file and never touches a local database: import the file yourself, or let ddev do it. Without an argument it uses the environment of the checkout (see [Link a local project](#link-a-local-project)). An environment without a database fails before any SSH call, with the command to book one; `db push` does the same after its `--confirm` check.

It runs the local `ssh` with your own SSH key; `mysqldump --single-transaction --set-gtid-purged=OFF --no-tablespaces` runs on the environment, so no database credentials reach your machine. Without a terminal, ssh runs with `BatchMode=yes` and fails instead of asking for a password.

The default output is `<environment>.sql.gz` in the current folder; `--output` is a file or a folder. The file has mode 0600 and appears only once the dump is complete. An existing file is not overwritten unless you pass `--force`. `--output -` is refused: `db pull` writes a file.

A failed SSH connection is explained as under [SSH](#ssh). A missing `ssh` client fails before any request.

The host key of fortrabbit's production SSH endpoints (`ssh.<region>.frbit.app`) ships with frbit: `ssh-ed25519`, fingerprint `SHA256:UB3p/YgtQSuK3WESB/0ra5dTDWkggrCOz0WkWe4Tvvg`. frbit writes it to `known_hosts` in its config folder (mode 0600, rewritten when it differs) and checks these hosts against that file alone, with `StrictHostKeyChecking=yes`. The first connection from an agent or CI needs no prompt and no entry in `~/.ssh/known_hosts`. Entries for these hosts in your own `known_hosts` files are not used, because ssh accepts a key found in any listed file. If the server shows another key, the command stops: do not accept the key by hand; update frbit, and contact fortrabbit support if it persists.

With the default API host, an SSH host outside `ssh.*.frbit.app` is refused. Other hosts (with another `--host`) keep your ssh setup. When their host key is not in your `known_hosts` yet (`Host key verification failed`, common on the first connection without a terminal), the error says to run `ssh <target> exit` once in a terminal. This applies to `db push` and `files` too.

## Database push

```sh
frbit db push dump.sql.gz en-a1b2c3
frbit db push dump.sql --confirm en-a1b2c3
```

`db push <file> [environment]` replaces the database of an environment with a local dump: every table in the dump is dropped and recreated; tables that exist only on the environment stay. The file is plain SQL (gzipped while uploading) or gzipped SQL. An empty file or a `.gz` file that is not gzip data fails before any request. Without an environment it uses the environment of the checkout (see [Link a local project](#link-a-local-project)).

It needs the environment ID typed on a terminal, or `--confirm <id>` without one. The check runs before any SSH call; with a label or the environment of the checkout, the environment may already have been read from the API to resolve it.

Each step is its own SSH call with your own SSH key:

1. Backup: `mysqldump` of the current database to `/data/home/frbit-backup-<UTC time>.sql.gz` on the environment, written as `.part` and renamed when complete. When it fails or is cancelled, the partial file is removed and the database is not touched. When the connection drops, `frbit-backup-<UTC time>.sql.gz.part` may stay in `/data/home/`; it never carries the backup name.
2. Upload to `/data/home/frbit-import.sql.gz`.
3. `gzip -t` of the upload. A damaged upload imports nothing.
4. Import: `gunzip -c | mysql "$FORTRABBIT_DB_NAME"`.
5. Removal of the upload.

A failure or Ctrl-C after the backup says whether the database changed and prints the backup path and the command to restore it, `ssh <target> 'set -o pipefail; gunzip -c /data/home/frbit-backup-<UTC time>.sql.gz | mysql "$FORTRABBIT_DB_NAME"'`. Ctrl-C during the import leaves the database partly imported. The backup stays on the environment; remove it once you no longer need it. A failed SSH connection is explained as under [SSH](#ssh).

## SSH

```sh
frbit ssh                                     # a shell on the environment of the checkout
frbit ssh en-a1b2c3
frbit ssh -- php artisan migrate --force      # one command; frbit exits with its exit code
frbit ssh -- 'cd web && php craft up'         # one argument is a command line for the remote shell
frbit ssh --print                             # print the ssh command instead of running it
```

Several arguments after `--` are quoted one by one, so a space or `;` inside one stays part of it; a single argument goes to the remote shell as it is, as with plain `ssh`. A remote exit code, 255 included, becomes frbit's exit code.

The connection uses your own SSH key and the same settings as `db` and `files`: no agent or X11 forwarding and the pinned host key of fortrabbit's SSH endpoints. With a terminal, ssh gets one too; without one, as in scripts, it runs in batch mode and never prompts.

When ssh itself fails (exit 255), frbit reads its message and names the missing step:

| ssh says | frbit says |
|--|--|
| `Permission denied (publickey)` | Whether your account has no SSH key, ssh has none to offer here, or the key here is not on your account or needs `ssh-add` for its passphrase. Without a key here: create one with `ssh-keygen -t ed25519`. Then add it with `frbit ssh-keys add` (see [SSH keys](#ssh-keys)) or at <https://dash.fortrabbit.com/new/ssh-key>. |
| `Too many authentication failures` | ssh offered too many keys: set `IdentitiesOnly yes` and the `IdentityFile` for the host in `~/.ssh/config`. |
| `Could not resolve hostname`, `Connection refused`, a timeout | The connection failed: check the network, a firewall or VPN, and <https://status.fortrabbit.com>. |
| `Host key verification failed` | The host key is unknown, changed, or not fortrabbit's. |
| anything else | All of the above as possible causes. |

frbit learns whether your account has a key from the "Add an SSH key" setup step, and whether this machine has one from `ssh -G` and the SSH agent.

## SSH keys

```sh
frbit ssh-keys list
frbit ssh-keys get sk-a1b2c3
frbit ssh-keys add                            # ~/.ssh/id_ed25519.pub, then ~/.ssh/id_rsa.pub
frbit ssh-keys add ~/.ssh/work.pub
frbit ssh-keys delete sk-a1b2c3 --confirm sk-a1b2c3
```

These are the personal SSH keys of your account. A personal key gives SSH and SFTP access to every environment you can access, for `ssh`, `db` and `files`. Deploy keys of an environment are managed in the dashboard.

`add [file]` sends the public key line of the file; without a file it takes `~/.ssh/id_ed25519.pub`, then `~/.ssh/id_rsa.pub`. fortrabbit accepts ed25519 and rsa keys. A private key file is refused and never sent. A key that is already on your account counts as done. An account holds up to 25 personal SSH keys. Only a browser sign-in (`frbit auth login`) that is not limited to apps can add keys; a personal API token gets 403. fortrabbit emails you about every new key.

`delete <id>` removes the key from every environment; it needs the key ID typed on a terminal or `--confirm <id>` without one, and a browser sign-in with `Allow deletes` that is not limited to apps; a personal API token gets 403.

## Files

```sh
frbit files pull web/uploads -e en-a1b2c3 --dry-run
frbit files pull storage -e production --delete --confirm en-a1b2c3
frbit files push web/uploads --environment en-a1b2c3 --confirm en-a1b2c3
frbit files push content users resources/blueprints public/assets -e production
```

`files pull [path...]` copies files from `/data/www/` on an environment into the current folder; `files push [path...]` copies them the other way. Both run the local `rsync` over `ssh` with your own SSH key; the API token only resolves the environment and its SSH host. The environment comes from `--environment`/`-e` (ID, label or `app/environment`) or from the checkout (see [Link a local project](#link-a-local-project)).

A path is relative to `/data/www/` and to the current folder; without one, all of `/data/www/` syncs with the current folder. A folder path syncs onto the same-named folder on the other side: `web/uploads` syncs `/data/www/web/uploads` with `./web/uploads`, not into `./web/uploads/uploads`. A file path syncs that file. Absolute paths, `..`, `~` and characters other than letters, digits and `. _ - + @ /` are refused before any request. A path frbit never syncs is skipped with a warning: one into `.git`, `.fortrabbit` or `.ddev` at any depth (in any letter case), a `.env` or `.env.*` in the project folder itself, or one named like the dumps, backups and temp files below. When no path is left, the command fails. A `.env` in a subfolder, such as `config/.env`, syncs like any other file. On push, the parent folder of the path must exist on the environment.

Several paths sync in one run with one confirmation. Duplicates and paths inside another given path are dropped; an empty path, or `.` among several, is refused, so an unset shell variable cannot widen the sync to the whole folder. frbit runs one rsync call per path and prints `Syncing <path>` before each call when there is more than one; each call opens its own SSH connection. It does not use `rsync -R`, because the macOS rsync then deletes files next to a synced folder with `--delete` and replaces a symlinked parent folder with a real one. On push, a path that does not exist locally is skipped with a warning, so one command fits every site of a CMS; when none exists, nothing is pushed. A path that does not exist on the sending side ends its call with rsync exit code 23; the other paths still sync, and the command then fails naming exit code 23. Any other failure stops at once.

Changed files are overwritten on the receiving side. `--delete` also removes files there that the sending side does not have. `--dry-run` lists what would change and copies nothing.

No sync copies or deletes these, as a file, folder or symlink:

- `.git`, `.fortrabbit` and `.ddev`, at any depth and in any letter case: the repository, the deploy file, the link file and the local DDEV config with its database dumps.
- `.frbit-*`, `en-*.sql.gz`, `ba-*-database*` and `ba-*-files*`, at any depth: the dumps and backups that `frbit db pull` and `frbit backups download` save under their default names, and their temp files.
- `.env` and `.env.*` in the project folder, in any letter case, on a sync without a path. With a path, the path itself is checked when it is read.
- A file or symlink named `HEAD`, at any depth and in any letter case, on a pull: Git takes a folder with `HEAD`, `objects` and `refs` for a repository. Folders named `head` sync.

These are left out too, and are neither copied nor deleted, until `--include <name>` or the path itself names them:

- At any depth and in any letter case, because they belong to one machine or run commands when a tool opens the project: `.husky`, `.vscode`, `.idea`, `.devcontainer`, `.devcontainer.json`, `.claude`, `.cursor`, `.opencode`, `opencode.json`, `opencode.jsonc`, `.agents`, `.codex`, `.gemini`, `.zed`, `.windsurf`, `.junie`, `.copilot`, `.aider.conf.yml`, `bunfig.toml`, `.mcp.json`, `.envrc`, `mise.toml`, `mise.local.toml`, `.mise.toml`, `.mise.local.toml`, `.mise` and `.DS_Store`. Unlike the others, a `.DS_Store` on the receiving side is removed by `--delete`.
- In the project folder, on a push only: `auth.json` and `.npmrc`, which can hold registry tokens, `public/hot`, which points a site to the local Vite server, and `bootstrap/cache/config.php`, the cached local Laravel config.

`--include` can be repeated and takes only these names: `frbit files push --include auth.json`. `frbit files pull .vscode` works without it.

A push warns on stderr about `*.sql`, `*.pem` and `*.key` files it includes, outside `vendor` and `node_modules`, and goes on.

A pull runs rsync with `--safe-links`: symlinks that stay inside the transfer root are copied, those that point outside of it and all absolute ones are not. `--dry-run` lists them as `ignoring unsafe symlink`. The transfer root is the project folder without a path and the parent of the synced folder with one: `files pull public` copies `public/storage -> ../storage/app/public`, `files pull web/uploads` leaves out `web/uploads/shared -> ../../shared`. A pull refuses a path whose local parent folder is a symlink out of the current folder, or into `.git`, `.fortrabbit` or `.ddev`. A push copies symlinks as they are.

`--exclude <pattern>` adds an rsync exclude pattern and can be repeated: `node_modules` or `uploads/cache` match the end of a path at any depth; a leading `/` anchors a pattern at the transfer root, which is the project folder without a path and the parent of the synced folder with one: `/vendor/` for a whole-folder sync, `/uploads/cache/` for `web/uploads`. Excluded files are neither copied nor deleted, also with `--delete`. Patterns are trimmed; a blank one is refused.

A sync without a path, and any sync with `--delete`, refuses to run from `/`, your home folder, or a subfolder of a git checkout; the error names the project root to run it from. The confirmation names the absolute local folder.

`files push`, `files pull` without a path, and `files pull --delete` need the environment ID typed on a terminal, or `--confirm <id>` without one; a dry run needs neither. The check runs before rsync starts; with a label or the environment of the checkout, the environment may already have been read from the API to resolve it. When the environment deploys from Git, use `files push` for the folders in its exclude patterns, such as uploads and CMS content; code goes through Git. A push without a path includes the code, so its warning says that the next deployment overwrites code changes.

On a terminal rsync shows per-file progress (`--progress`). Missing `rsync` or `ssh` fails with how to install it. A failed SSH connection is explained as under [SSH](#ssh); any other rsync failure names rsync's exit code. Ctrl-C stops rsync and says the sync stopped partway.

## People

```sh
frbit people list
frbit people list --id pn-a1b2c3
frbit people get pn-a1b2c3
```

## Teams

```sh
frbit teams list
frbit teams get tm-a1b2c3
```

## Payment methods

```sh
frbit payment-methods list
frbit payment-methods get pm-a1b2c3
```

## Catalog

Look up the values `apps create` needs instead of guessing them. These lists are not paginated; `--limit` and `--all` are accepted for consistency. `frbit presets list` still works as an alias of `frbit templates list`.

```sh
frbit regions list
frbit plans list --component php --region eu-w1a --currency EUR
frbit component-presets list --group web-app --region eu-w1a
frbit templates list
frbit software list
frbit php-versions list
frbit php-extensions list
frbit node-versions list
```

`plans list` accepts `--region` and `--currency` (`EUR` or `USD`) and filters client-side with `--component <slug>`. `component-presets list` accepts the same `--region` and `--currency` and filters with `--group <slug>`; `templates list` shows the preset group of each template. All catalog lists accept `--json`.

## GitHub App and repositories

```sh
frbit git install
frbit git installations
frbit git repositories
frbit git branches acme/site
```

`git install` opens the dashboard install page, which lets GitHub authorize repository access first when needed and then opens GitHub's install screen. It waits up to 15 minutes for the installation, then prints the GitHub user and the accounts and orgs the fortrabbit GitHub App is installed on. With the app installed, it prints them and opens nothing. `--add` installs the app on another GitHub account or org and waits for that installation. `--no-browser` prints the URL only. The provider argument is optional: `github` is the only one.

`git installations` lists the GitHub accounts and orgs the fortrabbit GitHub App is installed on, with the GitHub user that has repository access. Suspended installations are left out. `--json` prints them as a list, empty without an installation.

## Backups

```sh
frbit backups list
frbit backups list en-a1b2c3 --trigger manual
frbit backups create en-a1b2c3
frbit backups get ba-a1b2c3
frbit backups restore ba-a1b2c3 --confirm en-a1b2c3
frbit backups download ba-a1b2c3 --type database --output ./backups/
```

`list` shows the backups of every environment with the backups component, newest first, with their app and environment, 30 to a page; dates are days. Without an environment it lists all of them, in a linked checkout too, like `deployments list`. Name an environment to see only its backups, and narrow further with `--app <app-id>` and `--trigger manual|scheduled`. `list` and `get` take `--json`; `list` also takes `--limit` and `--all` to follow further pages.

`create` requests a manual backup; it appears in `list` once completed.

`restore` overwrites the live database and files of the environment with the backup and cannot be undone. It reads the backup first and shows its environment (name and ID) and creation date; a backup without an environment fails there. It asks you to type the environment ID, or takes `--confirm <environment-id>` without a terminal; a missing or wrong value (also the backup ID) fails before the restore request and names the environment ID to use. `--json` prints the API response of the restore request.

`download` asks the API for a signed link (`--type files|database`, default `files`) and streams it to disk without sending the API token to the storage host. When the API is reached over https, the link and every redirect must be https too: an http link fails with `the backup link is not https; refusing to download`, a redirect to http with `the download redirected to plain http; refusing`, and neither error prints the signed link. Against a plain http API (local development, `--host http://localhost:8085`) http links are allowed. Downloads follow at most 10 redirects. `--output` is a file, a folder, or `-` for stdout; the default is `<backup>-<type>` plus the extension from the storage response, in the current folder. The data goes to a temporary file in the target folder that is renamed on success and removed on failure. The file is written with mode 0600 because a backup holds database dumps. An existing target file is not overwritten unless you pass `--force`. `--output -` may leave partial output on stdout when the transfer fails. The link expires; run the command again for a fresh one.

## Events

```sh
frbit events list
frbit events list --environment shop/production --limit 50
frbit events list --app ap-a1b2c3 -q "PHP version"
frbit events list --app ap-a1b2c3 --show all
frbit events list --before ev-a1b2c3d4e5
frbit events show ev-a1b2c3d4e5
```

`list` shows what changed on your apps, environments, teams and payment methods, and what you changed, newest first: when, who, via which channel (`dashboard`, `api`, `cli`, `mcp` or `git`; `system`, `autoscaling` or `backfill` for the platform; `ehoro` for fortrabbit staff), the app of an event on an environment, domain or SSH key, and what changed. The channel comes with the AI agent (`cli with codex`) or the connected app (`mcp (Zed)`); `show` also names the API token. The platform is listed as fortrabbit. An event caused by another one, such as the apps deleted with their payment method, is listed under its cause, marked `(+N caused)`; `--cause <event-id>` lists the events it caused. Narrow it with `--app <app-id>`, `--environment` (an ID, a label or `app/environment`), `--team <team-id>` and `-q`, which searches names, issuers and what changed. `--show all` adds every event of the apps you pay for or reach through a team; the default is `--show yours`, also with `--app`. It prints the newest 20 events, or `--limit N`, and then the command for the older ones, with `--before` set to the last event listed; `--all` reads every page. `--json` prints the listed events as one JSON array.

`show` (or `get`) prints one event with its old and new values, its issuer, channel, credential and agent, and `url`, its page in the dashboard. `--json` prints the API response.

After a change, `frbit events list --environment <environment>` shows what it did. The dashboard link of an event is the one to hand to a person.

## Choosing the environment

Every command that works on one environment takes it the same way: an ID (`en-a1b2c3`), a label from `.fortrabbit/environments.yml` (see [Link a local project](#link-a-local-project)), or the app and environment names as `app/environment`, for example `shop/production`.

- Order: an ID first, then a label, then a name. A label may contain `/`, so when `shop/production` is both, the label wins.
- The name splits on the last `/`, because environment names cannot contain one. An app with a single environment also resolves by the app name alone.
- App names match exactly first, then ignoring case. A name that matches no environment, or more than one, for example two apps named `Shop`, fails and lists the candidates.
- Names can change: scripts and agents should pass IDs. An app name with spaces needs quotes: `"Acme Shop/main"`.

- Commands that only read (`environments get`, `logs`, `metrics`, `variables get`, the settings `get`/`list` subcommands, `jobs list`, `mysql get`, `db pull`) may omit it. They then use the environment of the checkout, in this order: `FORTRABBIT_ENVIRONMENT`, the file entry for the current branch, the environment deploying the current branch of the connected repository, the only entry in the file. When none applies, a terminal shows the environments of the account as `app/environment` to pick from, by number, name or ID, and offers to save the choice in `.fortrabbit/environments.yml` as `frbit link` does. Without a terminal they fail with `no environment for this checkout; pass the environment ID or run frbit link <env-id>`, followed by up to 20 environments and their IDs.
- Commands that change something (`environments update`, `restart`, `deploy`, `variables update`, the settings `update`/`create` subcommands, `components update`, `jobs create`, `backups create`, `mysql rotate-password`, `domains create`) need it named. Without one, or with an empty one, they fail with `name the environment: frbit <command> <env-id|label>`.
- `deployments list -e` takes an ID, a label or a name; without `-e` it lists every deployment and never reads the checkout.
- `backups list` takes its environment the same way as an argument; without one it lists every backup and never reads the checkout.
- `db push` and `files pull|push` keep using the checkout, and pick on a terminal like the read commands, guarded by the `--confirm <en-id>` check. `files` takes the environment with `--environment`/`-e`, because its argument is the path. `db push`, `files push`, `files pull --delete` and a whole-folder `files pull` skip the offer to save, as they may still stop at the confirmation.
- `--confirm` and the typed confirmation always compare with the resolved `en-` ID, never the label.

When the environment comes from a label or the checkout, one line on stderr says which; `--json` output on stdout stays clean:

```text
→ en-a1b2c3 (production, from .fortrabbit/environments.yml)
→ en-a1b2c3 (from FORTRABBIT_ENVIRONMENT)
→ en-a1b2c3 (from the repository acme/site, branch main)
→ en-a1b2c3 (shop/production)
```

## Link a local project

```sh
frbit link
frbit link --json
frbit link --print-id
frbit link en-a1b2c3
frbit link en-d4e5f6 --label staging
frbit link shop/production
```

Commands find the environment of the current checkout as described in [Choosing the environment](#choosing-the-environment).

The server lookup matches the GitHub `origin` remote to the repository connected to an app, and the current branch to the environment that deploys it. On such a connected repository `frbit link` confirms the match and writes nothing.

Bare `frbit link` runs the same steps, except the argument, and prints the environment and the step that found it. `--json` prints it as one JSON object:

```json
{"environment":"en-a1b2c3","source":"repository","repository":"acme/site","branch":"main","app":"ap-a1b2c3","name":"production","sshHost":"en-a1b2c3@ssh.eu-w1a.frbit.app","region":"eu-w1a"}
```

`source` is `env` (`FORTRABBIT_ENVIRONMENT`), `file` (with `label`) or `repository` (with `repository`, `branch` and `app`). `name`, `sshHost` and `region` come from the API. Without an environment, `--json` fails.

`--print-id` prints only the environment ID and a newline, for scripts such as `--confirm "$(frbit link --print-id)"`. Without an environment it fails and prints nothing to stdout, also on a terminal. It does not combine with an environment, `--label` or `--json`.

`.fortrabbit/environments.yml` lives at the top of the git checkout, so every command finds it from any subfolder; outside git it is read from and written to the current folder.

Without a connection, `frbit link <environment>` writes `.fortrabbit/environments.yml`, a flat map of label to environment ID. The label defaults to the current branch; `--label` sets another one. Bare `frbit link` with nothing to show picks as described in [Choosing the environment](#choosing-the-environment) and writes the pick without asking, outside git under the environment name. Other entries stay; commit the file. `.fortrabbit/deploy.yml` is never touched.

```yaml
main: en-a1b2c3
staging: en-d4e5f6
```

An ID outside your account fails, for example in a fork of a template. When it comes from an entry in `.fortrabbit/environments.yml`, every command (`link`, `link --json`, `db`, `files`) names the entry and the fix: relink with `frbit link <env-id> --label <label>`, or edit the file. An ID passed directly points to `frbit environments list`. A `.fortrabbit` file (with `app-env-id=`, written by an older fortrabbit skill) blocks the folder: every command that reads the checkout fails with `.fortrabbit is a link file from an older fortrabbit skill; delete it and run frbit link <env-id>`.

## Deleting resources

Apps, environments, domains, jobs, SSH keys, teams, and payment methods can be deleted. The CLI retrieves the resource first, displays the consequences, and requires the exact public ID before sending the irreversible request:

```sh
frbit apps delete ap-a1b2c3
frbit environments delete en-a1b2c3
frbit domains delete do-a1b2c3
frbit jobs delete jo-a1b2c3
frbit ssh-keys delete sk-a1b2c3
frbit teams delete tm-a1b2c3
frbit payment-methods delete pm-a1b2c3
```

For intentional non-interactive use, repeat the public ID with `--confirm`. A missing or mismatched value prevents the deletion:

```sh
frbit apps delete ap-a1b2c3 --confirm ap-a1b2c3
```

Deleting an app or environment permanently erases its files and database contents. Deleting a payment method or team can also delete connected apps and environments. Deleting an SSH key removes it from every environment you can access.

### Exit codes for confirmations

Every confirmation works the same way, for deletes, billed creates and changes, `apps update`, `db push`, `files`, `mysql rotate-password`, `backups restore`, and the agent removals (`uninstall`, `setup agent --remove`, `mcp remove`, `skills remove`):

| Outcome | Output | Exit code |
|---|---|---|
| Confirmed, or the matching `--confirm`/`--yes` | the command's result | 0 |
| Declined: `n`, an empty answer, or a wrong ID typed | `Aborted.` on stderr, no error line | 1 |
| No terminal and no `--confirm`/`--yes` | `error: …` naming the flag to pass | 1 |
| Ctrl-C at the prompt | `interrupted` | 130 |

A script can therefore test the exit code: `frbit backups restore ba-… && ./notify.sh` runs the second command only after a restore was started.

## Agent setup

Set up the complete fortrabbit agent integration with one command:

```sh
frbit setup agent
```

The command detects Claude Code and Codex, registers the remote fortrabbit MCP
server with each detected agent, and installs the latest fortrabbit skills. It
uses each agent's native CLI to update only the MCP entry named `fortrabbit` and
prints every skills and MCP configuration path it touched. Re-running the
command is safe: current MCP entries are left unchanged and the skills are
refreshed from their independently versioned release.

The install script runs the same step right after installing when given
`--setup-agent`, or `--agent <name>` for one agent:

```sh
curl -fsSL https://github.com/fortrabbit/frbit-cli/releases/latest/download/install.sh | sh -s -- --setup-agent
```

Select one or more agents explicitly to bypass detection:

```sh
frbit setup agent --agent codex
frbit setup agent --agent claude-code --agent codex
```

The setup summary reports whether a public API credential is configured for the
selected `frbit` profile. That credential is separate from the MCP server's
OAuth authorization. Codex authorization can be started with
`codex mcp login fortrabbit`; in Claude Code, use `/mcp`.

`setup agent` is user-wide and supports Claude Code and Codex. To install only
the skills, including project-scoped skills or GitHub Copilot skills, use the
`frbit skills` commands below.

When Claude Code has the fortrabbit plugin enabled, `setup agent` and
`mcp install` skip Claude Code: the plugin brings its own skill and MCP server.

Undo the setup with `--remove`. It lists the MCP entries, skills and the CLI
sign-in it will remove and asks before it does; `--yes` skips the question. The
binary and the plugin stay; `frbit uninstall` removes them as well:

```sh
frbit setup agent --remove
frbit setup agent --remove --agent codex --yes
```

Run by a coding agent, frbit adds the agent's name to the `User-Agent` of its API and sign-in requests, for example `frbit/1.16.0 agent/claude-code`, so the account's events can tell agent actions from a person's. It comes from `AI_AGENT` or the agent's own environment variable (`CLAUDECODE`, `CODEX_SANDBOX`, `CODEX_CI`, `CODEX_THREAD_ID`, `CURSOR_AGENT`, `OPENCODE`, `GEMINI_CLI`); nothing is added at a plain terminal.

## MCP server

Manage the MCP registration independently when you do not want to change the
skills:

```sh
frbit mcp install
frbit mcp list
frbit mcp remove
```

All three commands accept repeatable `--agent claude-code|codex`. Without that
option, the CLI detects installed agents. `install` creates the named entry or
updates a stale fortrabbit URL while leaving all other MCP servers alone.
`remove` lists the affected agent configuration files and asks for confirmation;
pass `--yes` only for intentional unattended removal.

The remote endpoint is `https://mcp.fortrabbit.com/mcp`. Claude Code stores its
user-scoped entry in `~/.claude.json`; Codex stores it in
`~/.codex/config.toml`.

## Agent skills

Install the latest release of the
[fortrabbit agent skills](https://github.com/fortrabbit/agent-skills):

```sh
frbit skills install
```

A user-wide install detects existing Claude Code (`~/.claude`) and Codex
(`~/.codex`) configuration directories. Codex skills are written to its
user-skill location at `~/.agents/skills`. Select an agent explicitly to bypass
detection. Repeat `--agent` to install for more than one agent. GitHub Copilot
is never detected: select it with `--agent copilot` to write its user skills to
`~/.copilot/skills`.

```sh
frbit skills install --agent claude-code
frbit skills install --agent claude-code --agent codex
frbit skills install --agent copilot
```

Install into the current project with `--project`. With no explicit agent, a
project install writes the skills for Claude Code (`.claude/skills`), Codex
(`.agents/skills`) and GitHub Copilot (`.github/skills`).

Install and update remove fortrabbit skills that the release no longer ships,
and the `.github/instructions/fortrabbit.instructions.md` file written by
earlier releases for Copilot.

```sh
frbit skills install --project
frbit skills install --project --agent copilot
```

Installed skills retain their version independently of the `frbit` CLI. List
the CLI version together with installed skill versions and exact target paths,
update the skills, or remove them:

```sh
frbit skills list
frbit skills update
frbit skills remove
```

Pass `--project` or `--agent` to those commands to select the same scope and
targets used during installation. `remove` prints every path and asks for
confirmation. Use `--yes` only when an unattended removal is intentional.

## Profiles

Profiles let you keep separate stored credentials for different accounts or environments. The default profile is named `default`.

Pass `--profile` before the command group to select a profile:

```sh
frbit --profile work auth login
frbit --profile work apps list
frbit --profile work auth logout
```

`FRBIT_TOKEN` overrides the stored token for every profile. This makes it suitable for automation, where a token is normally supplied by the job's secret store instead of being saved on disk.

## Changes for scripts

Behaviour that changed since v1.14.0 and can break a script:

| Before (v1.14.0) | Now |
|---|---|
| `apps create` and `environments create` created at once, also without a terminal | A billed create without a terminal fails with `billed change needs --yes`; each create first sends a dry-run request for the price |
| A declined confirmation exited 0 | It prints `Aborted.` and exits 1 |
| The delete warning went to stdout | It goes to stderr |
| An API error with `--json` printed to stderr only | The problem document (`title`, `detail`, `violations`) also goes to stdout; `auth status` and `auth login` keep their own one-line JSON |
| `Warning`, `Deprecation` and `Sunset` headers were not shown | They print `warning: …` lines on stderr |
| A path argument with `.` or `..` segments was sent as is | The CLI refuses it before any request |
| `environments list` printed `ID NAME SOFTWARE UPDATED` | It prints `ID APP NAME UPDATED`; `--json` is unchanged |
| `backups list` without an environment used the environment of the checkout, and printed `ID STATUS TRIGGER CREATED …` with full times | It lists the backups of every environment, 30 to a page; pass an environment for one. It prints `ID APP ENVIRONMENT TRIGGER CREATED …` with days only; `--json` items gain `app`, `appName` and `environmentName` |
| `files pull` and `files push` copied editor and agent settings such as `.vscode`, `.claude` and `.opencode`, and a push copied `auth.json`, `.npmrc`, `public/hot` and `bootstrap/cache/config.php` | They are left out until `--include <name>` or the path names them |
| `files pull` copied every symlink, and wrote through a symlinked parent folder | It leaves out absolute symlinks and those that lead out of the transfer root, and refuses a path whose local parent leads out of the current folder |
| A command with nothing linked failed with `no environment for this checkout; …` only | Without a terminal, the environments of the account follow on the next lines; on a terminal it asks |
| `auth login --signup` opened the sign-up page | The flag is gone and fails as unknown: the sign-in page also creates accounts |

## Command reference

| Command | Description |
| --- | --- |
| `frbit auth login` | Sign in through the browser. Accepts `--no-browser`, `--json`, `--name`, and `--token-stdin` for a personal API token. |
| `frbit auth signup [provider]` | Sign up through the browser; `github` opens GitHub's authorize screen right away. Accepts `--no-browser`, `--json`, `--name`. |
| `frbit auth status` | Validate the credential selected by `--profile` or `FRBIT_TOKEN` and show its kind, expiry, and the next setup step. Accepts `--json`. |
| `frbit auth logout` | Revoke a browser sign-in and remove the stored credential for the selected profile. |
| `frbit apps list` | List apps. Accepts `--page`, `--limit`, `--all`, repeatable `--id`, and `--json`. |
| `frbit apps get <id>` | Get an app. |
| `frbit apps create` | Create an app and its initial environment. Accepts field flags or `--file`. Shows the monthly price and asks first; `--yes` skips the question. `--dry-run` only prints the price. |
| `frbit apps update <id>` | Update an app: name, payment method, software template, technical contacts, deployment comments, repository connection. Accepts field flags or `--file`. |
| `frbit apps delete <id>` | Permanently delete an app. |
| `frbit environments list` / `get [environment]` | List or get environments. Environment arguments everywhere: see [Choosing the environment](#choosing-the-environment). `list` accepts `--page`, `--limit`, `--all`, and repeatable `--id`. |
| `frbit environments create` | Create and optionally configure/deploy an environment. Accepts field flags or `--file`. Shows the monthly price and asks first; `--yes` skips the question. `--dry-run` only prints the price. |
| `frbit environments update <environment>` | Update an environment and its deployment configuration, `--software-version`, `--php-version`. |
| `frbit environments php-settings get [environment]` / `update <environment>` | Read or change php.ini settings (`--set KEY=VALUE`) and extensions (`--extension NAME=on\|off`). |
| `frbit environments basic-auth get [environment]` / `update <environment>` | Read or change basic auth; the password only via `--password-stdin`. |
| `frbit environments firewall-rules list [environment]` / `create <environment>` / `delete <id>` | Manage opened ports; `create` takes `--description` and `--port N[-M]`, `delete` needs a browser sign-in too, and `--confirm <id>` without a terminal. |
| `frbit environments components get [environment]` / `update <environment>` | Read or change component sizes (`--component SLUG=SIZE`); update shows prices and needs `--yes` without a terminal. |
| `frbit environments delete <id>` | Permanently delete an environment. |
| `frbit environments variables get [environment]` | Get custom and platform-injected environment variables. |
| `frbit environments variables update <environment>` | Set or delete custom environment variables. |
| `frbit environments restart <environment>` | Request an environment restart. `--json` prints `{"environment":…,"restart":"requested"}`. |
| `frbit ssh [environment] [-- command]` | Open a shell on the environment, or run one command and exit with its exit code. `--print` prints the ssh command. |
| `frbit environments deploy <environment>` | Create a deployment from the configured Git source. `--follow` prints its log and exits 1 unless it succeeded. |
| `frbit environments logs [environment]` | Show environment logs: `--source`, `--limit`, `--since`, `--status`, `--method`. |
| `frbit environments metrics [environment]` | Show the usage summary, or the history of one metric with `--metric <slug>`, `--range` and `--step`. Accepts `--json`. |
| `frbit deployments list` / `get <id>` / `logs <id>` | List deployments, get one, or retrieve its logs (`logs --follow` until the deployment ends). `list` accepts `--page`, `--limit`, `--all`, and `--environment`/`-e` (an ID, a label or `app/environment`; default: all deployments). |
| `frbit domains list` / `get <id>` / `delete <id>` / `create <environment> <name>` / `dns <id>` | List, get, delete, create domains, or show their DNS record. `list` accepts `--page`, `--limit`, `--all`, and repeatable `--id`. |
| `frbit jobs list [environment]` / `get <id>` / `create <environment>` / `update <id>` / `delete <id>` | Manage workers and cron jobs; `list` shows the jobs-plan limit, `delete` needs `--confirm <id>` without a terminal. |
| `frbit backups list [environment]` / `get <backup>` / `create <environment>` | List, get, or request backups. Without an environment, `list` shows every environment's backups. `list` accepts `--app`, `--trigger`, `--limit`, `--all`, and `--json`. |
| `frbit backups download <backup>` | Download the files or the database of a backup through a signed link. Accepts `--type files\|database`, `--output` (file, folder, or `-` for stdout), `--force`. |
| `frbit backups restore <backup>` | Restore a backup, overwriting the live data of its environment; needs `--confirm <environment-id>` without a terminal. Accepts `--json`. |
| `frbit events list` / `show <event>` | List events, newest first, or show one with its dashboard link. `list` accepts `--app`, `--environment`, `--team`, `-q`, `--cause`, `--show`, `--before`, `--limit`, `--all`, and `--json`; `show` (alias `get`) accepts `--json`. |
| `frbit mysql get [environment]` / `rotate-password <environment>` | Show host, port, user and database (never the password), or generate a new password; `rotate-password` needs `--confirm <environment>` without a terminal. |
| `frbit db pull [environment]` | Dump the database of an environment to `<environment>.sql.gz` over SSH. Accepts `--output`, `--force`. |
| `frbit db push <file> [environment]` | Replace the database of an environment with a local dump over SSH, after a backup dump on the environment. Accepts `--confirm`. |
| `frbit files pull [path...]` / `push [path...]` | Sync files between `/data/www/` on an environment and the current folder with rsync over SSH. Accept `--environment`/`-e`, `--dry-run`, `--delete`, `--exclude` and `--include` (repeatable), `--confirm` (push, pull without a path, pull with `--delete`). No sync touches `.git`, `.fortrabbit`, `.ddev`, `.frbit-*` or default dump and backup files; a whole-folder sync also leaves `.env` and `.env.*` alone. Editor and agent settings are left out until `--include` names them. |
| `frbit ssh-keys list` / `get <id>` / `add [file]` / `delete <id>` | Manage the personal SSH keys of your account. `list` accepts `--limit`, `--all`, and `--json`. Without a file, `add` takes `~/.ssh/id_ed25519.pub`, then `id_rsa.pub`; it needs a browser sign-in. `delete` needs `--confirm <id>` without a terminal. |
| `frbit people list` / `get <id>` | List or get people. `list` accepts `--limit`, `--all`, and repeatable `--id`. |
| `frbit teams list` / `get <id>` / `delete <id>` | List, get, or delete teams. `list` accepts `--limit` and `--all`. |
| `frbit payment-methods list` / `get <id>` / `delete <id>` | List, get, or delete payment methods. `list` accepts `--limit` and `--all`. |
| `frbit regions list` / `templates list` / `software list` | List regions, software templates, or software with versions. |
| `frbit plans list` | List component plans with sizes and prices. Accepts `--region`, `--currency`, and `--component`. |
| `frbit component-presets list` | List component presets per preset group with sizes and prices. Accepts `--region`, `--currency`, and `--group`. |
| `frbit php-versions list` / `php-extensions list` / `php-settings list` / `node-versions list` | List the available PHP versions, PHP extensions, php.ini directives with accepted values, or Node.js versions. |
| `frbit git install [provider]` | Install the fortrabbit GitHub App in the dashboard and wait for it. Accepts `--add`, `--no-browser`. |
| `frbit git installations` | List the accounts and orgs the fortrabbit GitHub App is installed on. Accepts `--json`. |
| `frbit git repositories` | List repositories the fortrabbit GitHub App can access. |
| `frbit git branches <owner/repo>` | List the branches of a repository. |
| `frbit link [environment]` | Show the environment of the checkout, or link it: confirm the connected repository, or write `.fortrabbit/environments.yml` at the git top level. Accepts `--label`, `--json` (without an environment). |
| `frbit uninstall` | Remove the agent setup, the Claude Code plugin, the sign-in, the config and cache folders and the binary after confirmation. Accepts `--yes`. |
| `frbit setup agent` | Register the remote MCP server and install skills for detected agents. Accepts repeatable `--agent`; `--remove` undoes it and signs out. |
| `frbit mcp install` | Register or update the named fortrabbit MCP entry. Accepts repeatable `--agent`. |
| `frbit mcp list` | List the fortrabbit MCP status, URL, and agent configuration paths. |
| `frbit mcp remove` | List and remove the named fortrabbit MCP entry after confirmation. Accepts `--yes`. |
| `frbit skills install` | Install the latest fortrabbit agent skills. Accepts repeatable `--agent` and `--project`. |
| `frbit skills list` | List installed skills, versions, scopes, and target paths. |
| `frbit skills update` | Update installed skills, or report that the installed version is current. |
| `frbit skills remove` | List and remove installed skills after confirmation. Accepts `--yes`. |
| `frbit version` | Print the CLI version, source commit, and build date. |

Global options:

| Option | Description |
| --- | --- |
| `--profile <name>` | Stored credential profile to use. Defaults to `default`. |

## Environment variables

| Variable | Description |
| --- | --- |
| `FRBIT_TOKEN` | Public API token for the current command. Overrides a stored credential. |
| `FORTRABBIT_ENVIRONMENT` | Environment of the current checkout, after an explicit argument. Set by the platform on every environment. |

## Troubleshooting

If a command reports that no API token is available, set `FRBIT_TOKEN` for that command or run `frbit auth login`.

An expired or revoked sign-in fails with "the sign-in expired or was revoked" and the `frbit auth login` command for the profile and host in use. A refused `FRBIT_TOKEN` names that variable.

If authentication fails, confirm that the token is active and has access to the expected apps, then run `frbit auth status` to test the exact profile and host in use.

`frbit ssh-keys add` fails with 403 when `FRBIT_TOKEN` holds an API token or the sign-in is limited to apps: run `frbit auth login` without an app limit, or add the key in the dashboard. A 422 saying the key is a deploy key of an environment means the key is in use there: use another key, or remove the deploy key in the dashboard first.
