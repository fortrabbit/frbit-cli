// Package catalog exposes the read-only catalog and git lookups of the public API.
package catalog

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/fortrabbit/frbit-cli/internal/app"
	"github.com/fortrabbit/frbit-cli/internal/cmd/gitapp"
	"github.com/fortrabbit/frbit-cli/internal/cmd/resource"
	"github.com/fortrabbit/frbit-cli/internal/cmdutil"
	"github.com/spf13/cobra"
)

// NewCommands returns the catalog groups and the git group.
func NewCommands(factory *app.Factory) []*cobra.Command {
	var commands []*cobra.Command
	for _, spec := range specs() {
		commands = append(commands, resource.NewCmdGroup(factory, spec))
	}
	return append(commands, newCmdGit(factory))
}

func specs() []resource.Spec {
	list := []resource.Spec{
		{
			Use: "regions", Singular: "region", Path: "/catalog/regions", Short: "List the regions an app can be created in", NoGet: true,
			Fields: []resource.Field{{Header: "IDENTIFIER", Key: "identifier"}, {Header: "NAME", Key: "name"}, {Header: "LOCATION", Key: "location"}, {Header: "RECOMMENDED", Key: "recommended"}},
		},
		{
			Use: "plans", Singular: "plan", Path: "/catalog/component-plans", Short: "List component plans, sizes and prices", NoGet: true,
			QueryFilters:  []resource.QueryFilter{{Name: "region", Usage: "Region identifier, e.g. eu-w1a"}, {Name: "currency", Usage: "Price currency: EUR or USD"}},
			ClientFilters: []resource.ClientFilter{{Name: "component", Usage: "Only the component with this slug, e.g. php", Key: "slug"}},
			Fields:        []resource.Field{{Header: "COMPONENT", Key: "slug"}, {Header: "OPTIONAL", Key: "optional"}, {Header: "AUTOSCALES", Key: "autoscales"}, {Header: "SIZES", Key: "sizes", Format: formatSizes}},
		},
		{
			Use: "templates", Aliases: []string{"presets"}, Singular: "template", Path: "/catalog/software-templates", Short: "List software templates and their versions", NoGet: true,
			Fields: []resource.Field{{Header: "SLUG", Key: "slug"}, {Header: "NAME", Key: "name"}, {Header: "VERSIONS", Key: "versions"}, {Header: "DEFAULT", Key: "defaultVersion"}, {Header: "PRESET GROUP", Key: "presetGroup"}},
		},
		{
			Use: "component-presets", Singular: "component preset group", Path: "/catalog/component-presets", Short: "List component presets per preset group, with their sizes and prices", NoGet: true,
			QueryFilters:  []resource.QueryFilter{{Name: "region", Usage: "Region identifier, e.g. eu-w1a"}, {Name: "currency", Usage: "Price currency: EUR or USD"}},
			ClientFilters: []resource.ClientFilter{{Name: "group", Usage: "Only the preset group with this slug, e.g. web-app", Key: "slug"}},
			Fields:        []resource.Field{{Header: "GROUP", Key: "slug"}, {Header: "TEMPLATES", Key: "softwareTemplates"}, {Header: "PRESETS", Key: "presets", Format: formatPresets}},
		},
		{
			Use: "software", Singular: "software", Path: "/catalog/software", Short: "List software with its versions", NoGet: true,
			Fields: []resource.Field{{Header: "SLUG", Key: "slug"}, {Header: "NAME", Key: "name"}, {Header: "TYPE", Key: "type"}, {Header: "VERSIONS", Key: "versions"}, {Header: "DEFAULT", Key: "defaultVersion"}},
		},
		{
			Use: "php-versions", Singular: "PHP version", Path: "/catalog/php-versions", Short: "List the available PHP versions", NoGet: true,
			Fields: []resource.Field{{Header: "VERSION", Key: "version"}, {Header: "DEFAULT", Key: "default"}, {Header: "EOL", Key: "eol"}, {Header: "SURCHARGE", Key: "surcharge", Format: formatSurcharge}},
		},
		{
			Use: "php-extensions", Singular: "PHP extension", Path: "/catalog/php-extensions", Short: "List the available PHP extensions", NoGet: true,
			Fields: []resource.Field{{Header: "NAME", Key: "name"}, {Header: "DEFAULT ENABLED", Key: "defaultEnabled"}},
		},
		{
			Use: "php-settings", Singular: "PHP setting", Path: "/catalog/php-settings", Short: "List the php.ini directives and their accepted values", NoGet: true,
			Fields: []resource.Field{{Header: "NAME", Key: "name"}, {Header: "DEFAULT", Key: "default"}, {Header: "VALUES", Key: "values"}},
		},
		{
			Use: "node-versions", Singular: "Node.js version", Path: "/catalog/node-versions", Short: "List the available Node.js versions", NoGet: true,
			Fields: []resource.Field{{Header: "VERSION", Key: "version"}, {Header: "DEFAULT", Key: "default"}, {Header: "EOL", Key: "eol"}},
		},
	}
	return list
}

// formatSizes renders plan sizes as "s 5.00 EUR, m 10.00 EUR"; a size without a price shows its name only.
func formatSizes(value any) string {
	sizes, _ := value.([]any)
	parts := make([]string, 0, len(sizes))
	for _, item := range sizes {
		size, _ := item.(map[string]any)
		name, _ := size["size"].(string)
		cents, ok := size["priceInCents"].(float64)
		if !ok {
			parts = append(parts, name)
			continue
		}
		currency, _ := size["currency"].(string)
		parts = append(parts, strings.TrimSpace(fmt.Sprintf("%s %s %s", name, money(cents), currency)))
	}
	return strings.Join(parts, ", ")
}

// formatPresets renders presets as "web-app-1 XS 24.00 EUR (php sm, database sm, …)"; a preset without a price shows no price.
func formatPresets(value any) string {
	presets, _ := value.([]any)
	parts := make([]string, 0, len(presets))
	for _, item := range presets {
		preset, _ := item.(map[string]any)
		slug, _ := preset["slug"].(string)
		name, _ := preset["name"].(string)
		label := strings.TrimSpace(slug + " " + name)
		if cents, ok := preset["priceInCents"].(float64); ok {
			currency, _ := preset["currency"].(string)
			label = strings.TrimSpace(fmt.Sprintf("%s %s %s", label, money(cents), currency))
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", label, formatPresetComponents(preset["components"])))
	}
	return strings.Join(parts, "; ")
}

func formatPresetComponents(value any) string {
	components, _ := value.(map[string]any)
	slugs := make([]string, 0, len(components))
	for slug := range components {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	parts := make([]string, 0, len(slugs))
	for _, slug := range slugs {
		size, _ := components[slug].(string)
		parts = append(parts, slug+" "+size)
	}
	return strings.Join(parts, ", ")
}

// formatSurcharge renders the monthly PHP version surcharge given in cents per currency.
func formatSurcharge(value any) string {
	surcharge, _ := value.(map[string]any)
	var parts []string
	for _, currency := range []string{"eur", "usd"} {
		if cents, ok := surcharge[currency].(float64); ok {
			parts = append(parts, money(cents)+" "+strings.ToUpper(currency))
		}
	}
	return strings.Join(parts, ", ")
}

func money(cents float64) string {
	return fmt.Sprintf("%.2f", cents/100)
}

func newCmdGit(factory *app.Factory) *cobra.Command {
	group := &cobra.Command{Use: "git", Short: "Install the fortrabbit GitHub App and list its installations, repositories and branches", Args: cobra.NoArgs}

	repositories := resource.NewCmdList(factory, resource.Spec{
		Use: "repositories", Singular: "repository", Path: "/git-repositories",
		Fields: []resource.Field{{Header: "REPOSITORY", Key: "fullName"}, {Header: "DEFAULT BRANCH", Key: "defaultBranch"}, {Header: "PRIVATE", Key: "private"}, {Header: "APP", Key: "connectedAppPublicId"}},
	})
	repositories.Use = "repositories"
	repositories.Short = "List repositories the fortrabbit GitHub App can access"

	group.AddCommand(gitapp.NewCmdInstall(factory), gitapp.NewCmdInstallations(factory), repositories, newCmdBranches(factory))
	return group
}

func newCmdBranches(factory *app.Factory) *cobra.Command {
	spec := resource.Spec{
		Use: "branches", Singular: "branch",
		Fields: []resource.Field{{Header: "BRANCH", Key: "name"}, {Header: "PROTECTED", Key: "protected"}},
	}
	var printJSON bool
	command := &cobra.Command{
		Use:   "branches <owner/repo>",
		Short: "List the branches of a repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			owner, repo, ok := strings.Cut(args[0], "/")
			if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") || owner == "." || owner == ".." || repo == "." || repo == ".." {
				return fmt.Errorf("repository must be owner/repo, got %q", args[0])
			}
			client, err := cmdutil.APIClient(cmd, factory)
			if err != nil {
				return err
			}
			response, err := client.ListResources(cmd.Context(), "/v1/git-repositories/"+url.PathEscape(owner)+"/"+url.PathEscape(repo)+"/branches", 0, nil, nil)
			if err != nil {
				return err
			}
			if printJSON {
				return resource.WriteRaw(cmd, response.Raw)
			}
			return resource.WriteResources(cmd.OutOrStdout(), response.Resources, response.TotalItems, spec)
		},
	}
	command.Flags().BoolVar(&printJSON, "json", false, "Print the API response as JSON")
	return command
}
