package apps

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/fortrabbit/frbit-cli/internal/api"
	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/cmd/resource"
	"github.com/fortrabbit/frbit-cli/internal/cmdutil"
	"github.com/spf13/cobra"
)

func NewCmdApps(factory *app.Factory) *cobra.Command {
	command := resource.NewCmdGroup(factory, resource.Spec{
		Use:      "apps",
		Singular: "app",
		Path:     "/apps",
		Short:    "List and inspect apps",
		Delete: &resource.DeleteSpec{
			Warning: "Deleting this app permanently removes all of its environments and their infrastructure. All files and database contents will be erased.",
		},
		SupportsPage:   true,
		SupportsFilter: true,
		Fields: []resource.Field{
			{Header: "ID", Key: "publicId"},
			{Header: "NAME", Key: "name"},
			{Header: "DESCRIPTION", Key: "description"},
			{Header: "TEAMS", Key: "teams"},
			{Header: "TRIAL", Key: "trial"},
			{Header: "UPDATED", Key: "updatedAt"},
		},
	})
	command.AddCommand(newCmdCreate(factory), newCmdUpdate(factory))
	for _, sub := range command.Commands() {
		if sub.Name() == "list" {
			run := sub.RunE
			sub.RunE = func(cmd *cobra.Command, args []string) error {
				if err := run(cmd, args); err != nil {
					return err
				}
				cmdutil.SuggestClaudePlugin(cmd.ErrOrStderr())
				return nil
			}
		}
	}
	return command
}

func newCmdCreate(factory *app.Factory) *cobra.Command {
	var file string
	var name string
	var region string
	var teamID string
	var softwareTemplate string
	var softwareVersion string
	var noCloudDomain bool
	var components []string
	var autoscaling bool
	var repository string
	var branch string
	var directory string
	var rootPath string
	var buildCommands []string
	var postDeployCommands []string
	var deploy bool
	var paymentMethodID string
	var printJSON bool
	var yes bool
	var dryRun bool

	command := &cobra.Command{
		Use:   "create",
		Short: "Create an app and its initial environment",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			payload, err := appCreatePayload(cmd, factory, file, name, region, teamID, softwareTemplate, softwareVersion, noCloudDomain, components, autoscaling, repository, branch, directory, rootPath, buildCommands, postDeployCommands, deploy, paymentMethodID)
			if err != nil {
				return err
			}
			client, err := cmdutil.APIClient(cmd, factory)
			if err != nil {
				return err
			}
			gitRepository := payloadRepository(payload)
			// The dry run already resolves the repository, so every request may refuse it.
			withHint := func(err error) error {
				if gitRepository == "" || !repositoryRefused(err) {
					return err
				}
				return hintedRefusal(err, gitAppHint(cmd, client, gitRepository, dashboardOf(cmd, factory)))
			}
			if dryRun {
				return withHint(cmdutil.DryRunBilled(cmd, client, "/v1/apps", payload, "app", printJSON))
			}
			confirmed, err := cmdutil.ConfirmBilled(cmd, factory, client, "/v1/apps", payload, yes)
			if err != nil {
				return withHint(err)
			}
			if !confirmed {
				return cmdutil.Aborted(cmd.ErrOrStderr())
			}
			response, err := client.CreateResource(cmd.Context(), "/v1/apps", payload)
			if err != nil {
				return withHint(err)
			}
			if err := resource.Write(cmd, response, printJSON); err != nil || printJSON {
				return err
			}
			environmentID := cmdutil.FirstEnvironment(response.Resource)
			if err := cmdutil.WriteCloudDomain(cmd.Context(), client, cmd.OutOrStdout(), response.Resource, environmentID, environmentID); err != nil {
				return err
			}
			if cmdutil.StartsDeployment(payload) {
				if err := cmdutil.WriteFirstDeployment(cmd.Context(), client, cmd.OutOrStdout(), environmentID); err != nil {
					return err
				}
			}
			if gitRepository != "" {
				return nil
			}
			hint := gitAppHint(cmd, client, "", dashboardOf(cmd, factory))
			if hint == "" {
				return nil
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "\n%s\n", hint)
			return err
		},
	}
	command.Flags().StringVarP(&file, "file", "f", "", "Read the complete request body from a JSON file ('-' for stdin)")
	command.Flags().StringVar(&name, "name", "", "App name")
	command.Flags().StringVar(&region, "region", "", "Region identifier")
	command.Flags().StringVar(&teamID, "team", "", "Owning team public ID")
	command.Flags().StringVar(&softwareTemplate, "software", "", "Software template slug, from frbit templates list")
	command.Flags().StringVar(&softwareVersion, "software-version", "", "Major software version")
	command.Flags().BoolVar(&noCloudDomain, "no-cloud-domain", false, "Create the initial environment without a cloud domain")
	command.Flags().String("preset", "", "Component preset slug from frbit component-presets list, e.g. web-app-2; defaults to the first preset of the software template")
	command.Flags().StringArrayVar(&components, "component", nil, "Component plan as SLUG=SIZE (repeatable); with --preset it changes single components, without it the named components are the whole plan")
	command.Flags().BoolVar(&autoscaling, "autoscaling", true, "Enable autoscaling for the initial environment")
	command.Flags().StringVar(&repository, "repository", "", "Connected Git repository in OWNER/REPOSITORY form")
	command.Flags().StringVar(&branch, "branch", "", "Git branch for the initial environment")
	command.Flags().StringVar(&directory, "directory", "", "Git source directory")
	command.Flags().StringVar(&rootPath, "root-path", "", "Folder of the repository the web server serves, e.g. public")
	command.Flags().StringArrayVar(&buildCommands, "build-command", nil, "Build command (repeatable)")
	command.Flags().StringArrayVar(&postDeployCommands, "post-deploy-command", nil, "Post-deploy command (repeatable)")
	command.Flags().BoolVar(&deploy, "deploy", false, "Start the first deployment after creation")
	command.Flags().StringVar(&paymentMethodID, "payment-method", "", "Payment method public ID")
	command.Flags().BoolVar(&printJSON, "json", false, "Print the API response as JSON")
	command.Flags().BoolVar(&yes, "yes", false, "Confirm billing without asking")
	command.Flags().BoolVar(&dryRun, "dry-run", false, "Show the monthly price and create nothing (with --json, the API response)")
	return command
}

func appCreatePayload(command *cobra.Command, factory *app.Factory, file string, name string, region string, teamID string, softwareTemplate string, softwareVersion string, noCloudDomain bool, componentValues []string, autoscaling bool, repository string, branch string, directory string, rootPath string, buildCommands []string, postDeployCommands []string, deploy bool, paymentMethodID string) (any, error) {
	inputFlags := []string{"name", "region", "team", "software", "software-version", "no-cloud-domain", "preset", "component", "autoscaling", "repository", "branch", "directory", "root-path", "build-command", "post-deploy-command", "deploy", "payment-method"}
	if file != "" {
		if cmdutil.AnyFlagChanged(command, inputFlags...) {
			return nil, fmt.Errorf("--file cannot be combined with request field flags")
		}
		return cmdutil.ReadJSONObject(file, factory.IOStreams.In)
	}
	if name == "" || region == "" {
		return nil, fmt.Errorf("--name and --region are required unless --file is used")
	}

	components, err := cmdutil.ParseAssignments(componentValues)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"teamId":               nil,
		"name":                 name,
		"region":               region,
		"softwareTemplateName": nil,
		"initialEnvironment":   nil,
		"paymentMethodId":      nil,
	}
	if teamID != "" {
		payload["teamId"] = teamID
	}
	if softwareTemplate != "" {
		payload["softwareTemplateName"] = softwareTemplate
	}
	if paymentMethodID != "" {
		payload["paymentMethodId"] = paymentMethodID
	}

	deploymentChanged := cmdutil.AnyFlagChanged(command, "repository", "branch", "directory", "build-command", "post-deploy-command", "deploy")
	if deploymentChanged && (repository == "" || branch == "") {
		return nil, fmt.Errorf("--repository and --branch are required when configuring deployment")
	}
	preset, _ := command.Flags().GetString("preset")
	initialChanged := softwareVersion != "" || noCloudDomain || preset != "" || len(components) > 0 || command.Flags().Changed("autoscaling") || command.Flags().Changed("root-path") || deploymentChanged
	if initialChanged {
		initial := map[string]any{}
		if softwareVersion != "" {
			initial["softwareVersion"] = softwareVersion
		}
		if noCloudDomain {
			initial["cloudDomain"] = nil
		}
		if preset != "" {
			initial["componentPreset"] = preset
		}
		if len(components) > 0 {
			initial["components"] = components
		}
		if command.Flags().Changed("autoscaling") {
			initial["autoscaling"] = autoscaling
		}
		if command.Flags().Changed("root-path") {
			initial["rootPath"] = rootPath
		}
		if deploymentChanged {
			git := map[string]any{"repository": repository, "branch": branch}
			if directory != "" {
				git["directory"] = directory
			}
			deployment := map[string]any{"git": git}
			if command.Flags().Changed("build-command") {
				deployment["buildCommands"] = buildCommands
			}
			if command.Flags().Changed("post-deploy-command") {
				deployment["postDeployCommands"] = postDeployCommands
			}
			if deploy {
				deployment["startFirstDeployment"] = true
			}
			initial["deployment"] = deployment
		}
		payload["initialEnvironment"] = initial
	}
	return payload, nil
}

// Warnings for app updates that change every environment; they follow what the API does on these changes.
const (
	connectRepositoryWarning    = "Connecting a repository clears the deploy branch and the deploy file settings of every environment of this app. No environment deploys until a branch is set again."
	softwareTemplateWarning     = "Changing the software template sets the software version of every environment of this app to the template default and clears pinned versions. The next deployment uses that version."
	disconnectRepositoryWarning = "Disconnecting the repository resets the branches of all environments and stops deployments until a repository is connected again."
)

func newCmdUpdate(factory *app.Factory) *cobra.Command {
	var file string
	var name string
	var paymentMethodID string
	var softwareTemplate string
	var gitDeployComments bool
	var technicalContacts []string
	var clearTechnicalContacts bool
	var repository string
	var disconnectRepository bool
	var confirmation string
	var printJSON bool
	command := &cobra.Command{
		Use:   "update <public-id>",
		Short: "Update an app",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			publicID := args[0]
			fieldFlags := []string{"name", "payment-method", "software", "git-deploy-comments", "technical-contact", "clear-technical-contacts"}
			var payload any
			if file != "" {
				if cmdutil.AnyFlagChanged(cmd, append(fieldFlags, "repository", "disconnect-repository")...) {
					return fmt.Errorf("--file cannot be combined with request field flags")
				}
				input, err := cmdutil.ReadJSONObject(file, factory.IOStreams.In)
				if err != nil {
					return err
				}
				payload = input
			} else {
				if repository != "" && disconnectRepository {
					return fmt.Errorf("--repository cannot be combined with --disconnect-repository")
				}
				if clearTechnicalContacts && len(technicalContacts) > 0 {
					return fmt.Errorf("--clear-technical-contacts cannot be combined with --technical-contact")
				}
				fields := map[string]any{}
				if cmd.Flags().Changed("name") {
					fields["name"] = name
				}
				if cmd.Flags().Changed("payment-method") {
					fields["paymentMethodId"] = paymentMethodID
				}
				if cmd.Flags().Changed("software") {
					fields["softwareTemplateName"] = softwareTemplate
				}
				if cmd.Flags().Changed("git-deploy-comments") {
					fields["gitDeployComments"] = gitDeployComments
				}
				if clearTechnicalContacts {
					fields["technicalContacts"] = []string{}
				} else if len(technicalContacts) > 0 {
					fields["technicalContacts"] = technicalContacts
				}
				if len(fields) == 0 && repository == "" && !disconnectRepository {
					return fmt.Errorf("provide an update flag such as --name, --repository or --software, or --file")
				}
				if len(fields) > 0 {
					payload = fields
				}
			}
			var warnings []string
			if repository != "" {
				warnings = append(warnings, connectRepositoryWarning)
			}
			// Decided on the body, so --file needs the same confirmation as --software.
			var body struct {
				SoftwareTemplateName json.RawMessage `json:"softwareTemplateName"`
				SoftwarePresetName   json.RawMessage `json:"softwarePresetName"`
			}
			if raw, err := json.Marshal(payload); err == nil && json.Unmarshal(raw, &body) == nil && (body.SoftwareTemplateName != nil || body.SoftwarePresetName != nil) {
				warnings = append(warnings, softwareTemplateWarning)
			}
			if disconnectRepository {
				warnings = append(warnings, disconnectRepositoryWarning)
			}
			if cmd.Flags().Changed("confirm") && len(warnings) == 0 {
				return fmt.Errorf("--confirm is only used with --repository, --software or --disconnect-repository")
			}
			const action = "this app update"
			if len(warnings) > 0 {
				if err := cmdutil.CheckDestructive(factory, action, publicID, confirmation); err != nil {
					return err
				}
			}
			client, err := cmdutil.APIClient(cmd, factory)
			if err != nil {
				return err
			}
			if len(warnings) > 0 {
				confirmed, err := cmdutil.ConfirmDestructiveContext(cmd.Context(), factory, cmd.ErrOrStderr(), action, publicID, confirmation, strings.Join(warnings, "\n"))
				if err != nil {
					return err
				}
				if !confirmed {
					return cmdutil.Aborted(cmd.ErrOrStderr())
				}
			}
			var response api.ResourceResponse
			if payload != nil {
				if response, err = client.UpdateResource(cmd.Context(), "/v1/apps/"+url.PathEscape(publicID), payload); err != nil {
					return err
				}
			}
			if repository != "" {
				if response, err = client.PutResource(cmd.Context(), "/v1/apps/"+url.PathEscape(publicID)+"/git-repository", map[string]any{"repository": repository}); err != nil {
					return partialFailure(payload != nil, "connecting", err)
				}
			}
			if disconnectRepository {
				if response, err = client.DeleteForResource(cmd.Context(), "/v1/apps/"+url.PathEscape(publicID)+"/git-repository"); err != nil {
					return partialFailure(payload != nil, "disconnecting", err)
				}
			}
			return resource.Write(cmd, response, printJSON)
		},
	}
	command.Flags().StringVarP(&file, "file", "f", "", "Read the complete request body from a JSON file ('-' for stdin)")
	command.Flags().StringVar(&name, "name", "", "New app name")
	command.Flags().StringVar(&paymentMethodID, "payment-method", "", "New payment method public ID")
	command.Flags().StringVar(&softwareTemplate, "software", "", "Software template slug, from frbit templates list; resets the software version of every environment to the template default (asks first)")
	command.Flags().BoolVar(&gitDeployComments, "git-deploy-comments", false, "Comment on GitHub pull requests with the deployment (true or false)")
	command.Flags().StringArrayVar(&technicalContacts, "technical-contact", nil, "Technical contact person public ID, replaces the list (repeatable)")
	command.Flags().BoolVar(&clearTechnicalContacts, "clear-technical-contacts", false, "Remove all technical contacts")
	command.Flags().StringVar(&repository, "repository", "", "Connect a GitHub repository in OWNER/REPOSITORY form; clears every environment's deploy branch (asks first)")
	command.Flags().BoolVar(&disconnectRepository, "disconnect-repository", false, "Disconnect the GitHub repository; stops deployments until one is connected again (asks first)")
	command.Flags().StringVar(&confirmation, "confirm", "", "Confirm --repository, --software or --disconnect-repository by repeating the app ID")
	command.Flags().BoolVar(&printJSON, "json", false, "Print the API response as JSON")
	return command
}

func partialFailure(settingsApplied bool, verb string, err error) error {
	if !settingsApplied {
		return err
	}
	return fmt.Errorf("app settings updated, but %s the repository failed: %w", verb, err)
}

// payloadRepository is the repository of the create request, from the flags or --file.
func payloadRepository(payload any) string {
	var body struct {
		InitialEnvironment struct {
			Deployment struct {
				Git struct {
					Repository string `json:"repository"`
				} `json:"git"`
			} `json:"deployment"`
		} `json:"initialEnvironment"`
	}
	if raw, err := json.Marshal(payload); err == nil {
		_ = json.Unmarshal(raw, &body)
	}
	return body.InitialEnvironment.Deployment.Git.Repository
}

// repositoryRefused matches FRAPI's refusals of the repository: the git field (422) or no GitHub user at all (409).
func repositoryRefused(err error) bool {
	httpErr, ok := errors.AsType[*api.HTTPError](err)
	if !ok {
		return false
	}
	switch httpErr.Status {
	case http.StatusUnprocessableEntity:
		if httpErr.Problem != nil {
			return slices.ContainsFunc(httpErr.Problem.Violations, func(violation api.Violation) bool { return violation.PropertyPath == "git" })
		}
		return strings.HasPrefix(httpErr.Message, "git: ")
	case http.StatusConflict:
		return strings.Contains(httpErr.Message, "GitHub is not connected") || strings.Contains(httpErr.Message, "The fortrabbit GitHub App is not installed")
	}
	return false
}

// hintError shows only the hint and still unwraps to the API error, so --json prints its problem document.
type hintError struct {
	hint string
	err  error
}

func (e *hintError) Error() string { return e.hint }

func (e *hintError) Unwrap() error { return e.err }

// hintedRefusal adds the hint to a refused repository; it replaces the 409, which only repeats that the GitHub App is missing.
func hintedRefusal(err error, hint string) error {
	if hint == "" {
		return err
	}
	if httpErr, ok := errors.AsType[*api.HTTPError](err); ok && httpErr.Status == http.StatusConflict {
		return &hintError{hint: hint, err: err}
	}
	return fmt.Errorf("%w\n%s", err, hint)
}

func dashboardOf(cmd *cobra.Command, factory *app.Factory) func() (string, error) {
	return func() (string, error) { return cmdutil.DashboardURL(cmd, factory) }
}

// gitAppHint says what deploying from GitHub still needs, for repository or, without one, for any repository; empty when nothing.
func gitAppHint(cmd *cobra.Command, client *api.Client, repository string, dashboard func() (string, error)) string {
	response, err := client.You(cmd.Context())
	if err != nil {
		return ""
	}
	you := response.You
	if repository == "" {
		if you.GitAppInstalled {
			return ""
		}
		return "Deploy on every git push to GitHub: install the fortrabbit GitHub App, then connect a repository.\n  " + cmdutil.GitInstallCommand
	}
	owner, _, _ := strings.Cut(repository, "/")
	if slices.ContainsFunc(you.GitInstallationAccounts, func(account string) bool { return strings.EqualFold(account, owner) }) {
		dashboardURL, err := dashboard()
		if err != nil {
			return ""
		}
		return fmt.Sprintf("The fortrabbit GitHub App is installed on %s but can't access %s. Grant it access to the repository on GitHub: \"Manage on GitHub\" in\n  %s/you/git-apps", owner, repository, dashboardURL)
	}
	command := cmdutil.GitInstallCommand
	if you.GitAppInstalled {
		command += " --add"
	}
	return fmt.Sprintf("Deploying from %s needs the fortrabbit GitHub App on %s. Install it:\n  %s", repository, owner, command)
}
