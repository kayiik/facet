package recipes

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
)

const usage = `usage:
  facet recipes search [--json] [--registry URL] [--contract remotion|hyperframes|canvas-frame] [--tags a,b] [--limit N] [query]
  facet recipes info [--json] [--registry URL] <recipe-or-pack>
  facet recipes preview [--json] [--registry URL] <recipe-or-pack>
  facet recipes install [--registry URL] [--version V] [--force] <pack-or-recipe>
  facet recipes list [--json]
  facet recipes remove <pack>
  facet recipes verify [--json] <pack>`

// CLI runs `facet recipes`. args starts with "recipes".
func CLI(args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	_ = stdin
	if len(args) < 2 {
		fmt.Fprintln(stderr, usage)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	op := args[1]
	rest := args[2:]
	switch op {
	case "search", "info", "preview", "install", "list", "remove", "verify":
	default:
		fmt.Fprintf(stderr, "unknown recipes operation %q\n%s\n", op, usage)
		return 1
	}
	// Flags may come before or after the query/id.
	fs := flag.NewFlagSet("recipes "+op, flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the result as JSON")
	registry := fs.String("registry", "", "registry index.json URL (default: "+EnvRegistryURL+" or the kayiik/facet-recipes index)")
	contract := fs.String("contract", "", "search only: remotion, hyperframes or canvas-frame")
	tags := fs.String("tags", "", "search only: comma-separated tags every match must carry")
	limit := fs.Int("limit", 0, "search only: maximum results (default 10, max 50)")
	packVersion := fs.String("version", "", "install only: the pack version to install")
	force := fs.Bool("force", false, "install only: reinstall a pack that is already installed")
	if err := fs.Parse(flagsFirst(rest, "registry", "contract", "tags", "limit", "version")); err != nil {
		fmt.Fprintln(stderr, usage)
		return 1
	}
	client := &Client{RegistryURL: RegistryURL(*registry), Version: version}
	switch op {
	case "search":
		return searchCLI(ctx, client, fs.Args(), *contract, *tags, *limit, *asJSON, stdout, stderr)
	case "info":
		return infoCLI(ctx, client, fs.Args(), *asJSON, stdout, stderr)
	case "preview":
		return previewCLI(ctx, client, fs.Args(), *asJSON, stdout, stderr)
	case "install":
		return installCLI(ctx, client, fs.Args(), *packVersion, *force, stdout, stderr)
	case "list":
		return listCLI(fs.Args(), *asJSON, stdout, stderr)
	case "remove":
		return removeCLI(fs.Args(), stdout, stderr)
	case "verify":
		return verifyCLI(fs.Args(), *asJSON, stdout, stderr)
	}
	return 1
}

// flagsFirst moves flags ahead of the positional arguments, so that
// `facet recipes search kinetic --limit 5` reads like
// `facet recipes search --limit 5 kinetic`.
func flagsFirst(args []string, valued ...string) []string {
	var flags, rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			rest = append(rest, arg)
			continue
		}
		flags = append(flags, arg)
		name := strings.TrimLeft(arg, "-")
		if !strings.Contains(name, "=") && i+1 < len(args) {
			for _, v := range valued {
				if name == v {
					i++
					flags = append(flags, args[i])
				}
			}
		}
	}
	return append(flags, rest...)
}

func printJSON(stdout io.Writer, operation string, result any) int {
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{"ok": true, "operation": operation, "result": result, "warnings": []string{}}); err != nil {
		return 1
	}
	return 0
}

func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "facet recipes: %v\n", err)
	return 1
}

func searchCLI(ctx context.Context, client *Client, args []string, contract, tags string, limit int, asJSON bool, stdout, stderr io.Writer) int {
	if len(args) > 1 {
		fmt.Fprintln(stderr, "usage: facet recipes search [query]")
		return 1
	}
	var c Contract
	if contract != "" {
		c = Contract(contract)
		if !c.valid() {
			fmt.Fprintf(stderr, "facet recipes: unknown contract %q; want remotion, hyperframes or canvas-frame\n", contract)
			return 1
		}
	}
	var tagList []string
	if tags != "" {
		tagList = strings.Split(tags, ",")
	}
	query := ""
	if len(args) == 1 {
		query = args[0]
	}
	results, err := client.Search(ctx, SearchOptions{Query: query, Contract: c, Tags: tagList, Limit: limit})
	if err != nil {
		return fail(stderr, err)
	}
	if asJSON {
		return printJSON(stdout, "recipes_search", map[string]any{"query": query, "count": len(results), "recipes": results})
	}
	if len(results) == 0 {
		fmt.Fprintln(stdout, "No recipes match.")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "RECIPE\tPACK\tCONTRACT\tTITLE")
	for _, r := range results {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.ID, r.Pack, r.Contract, r.Title)
	}
	tw.Flush()
	return 0
}

func infoCLI(ctx context.Context, client *Client, args []string, asJSON bool, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: facet recipes info <recipe-or-pack>")
		return 1
	}
	d, err := client.Describe(ctx, args[0])
	if err != nil {
		return fail(stderr, err)
	}
	if asJSON {
		return printJSON(stdout, "recipes_info", d)
	}
	if d.Kind == "pack" {
		fmt.Fprintf(stdout, "%s %s\n%s\nlicense: %s\narchive: %s\nsha256: %s\n", d.Pack.ID, d.Pack.Version, d.Pack.Summary, d.Pack.License, d.Pack.ArchiveURL, d.Pack.SHA256)
		fmt.Fprintf(stdout, "recipes: %d\n", len(d.Recipes))
		for _, r := range d.Recipes {
			fmt.Fprintf(stdout, "  %s (%s) — %s\n", r.ID, r.Contract, r.Title)
		}
	} else {
		r := d.Recipe
		fmt.Fprintf(stdout, "%s %s\n%s\npack: %s %s\ncontract: %s\nentry: %s\nlicense: %s\n", r.ID, r.Version, r.Title, r.Pack, r.Version, r.Contract, r.Entry, r.License)
		if r.Summary != "" {
			fmt.Fprintf(stdout, "%s\n", r.Summary)
		}
		if len(r.Tags) > 0 {
			fmt.Fprintf(stdout, "tags: %s\n", strings.Join(r.Tags, ", "))
		}
		if r.DefaultFPS > 0 {
			fmt.Fprintf(stdout, "default fps: %d\n", r.DefaultFPS)
		}
		if r.Attribution != "" {
			fmt.Fprintf(stdout, "attribution: %s\n", r.Attribution)
		}
		if r.Preview.URL != "" {
			fmt.Fprintf(stdout, "preview: %s (%s)\n", r.Preview.URL, r.Preview.Kind)
		}
	}
	if d.Installed {
		fmt.Fprintf(stdout, "installed at %s\n", d.InstallDir)
	}
	return 0
}

func previewCLI(ctx context.Context, client *Client, args []string, asJSON bool, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: facet recipes preview <recipe-or-pack>")
		return 1
	}
	d, err := client.Describe(ctx, args[0])
	if err != nil {
		return fail(stderr, err)
	}
	if d.Kind == "pack" {
		return fail(stderr, fmt.Errorf("preview needs a recipe, not a pack; %s has %d recipes", d.Pack.ID, len(d.Recipes)))
	}
	if d.Recipe.Preview.URL == "" {
		return fail(stderr, fmt.Errorf("recipe %s has no preview", d.Recipe.ID))
	}
	if asJSON {
		return printJSON(stdout, "recipes_preview", d.Recipe.Preview)
	}
	fmt.Fprintf(stdout, "%s\nkind: %s\n", d.Recipe.Preview.URL, d.Recipe.Preview.Kind)
	if d.Recipe.Preview.Width > 0 {
		fmt.Fprintf(stdout, "size: %dx%d\n", d.Recipe.Preview.Width, d.Recipe.Preview.Height)
	}
	return 0
}

func installCLI(ctx context.Context, client *Client, args []string, version string, force bool, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: facet recipes install <pack-or-recipe>")
		return 1
	}
	res, err := client.Install(ctx, args[0], InstallOptions{Version: version, Force: force, Log: stdout})
	if err != nil {
		return fail(stderr, err)
	}
	if res.AlreadyInstalled {
		fmt.Fprintf(stdout, "%s %s is already installed at %s\n", res.Pack, res.Version, res.Dir)
		return 0
	}
	fmt.Fprintf(stdout, "Installed %s %s (%d recipes) at %s\n", res.Pack, res.Version, len(res.Recipes), res.Dir)
	return 0
}

func listCLI(args []string, asJSON bool, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: facet recipes list")
		return 1
	}
	installed, err := ListInstalled()
	if err != nil {
		return fail(stderr, err)
	}
	if asJSON {
		return printJSON(stdout, "recipes_list", map[string]any{"packs": installed})
	}
	if len(installed) == 0 {
		fmt.Fprintln(stdout, "No recipe packs installed.")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PACK\tVERSION\tRECIPES\tINSTALLED")
	for _, p := range installed {
		when := p.InstalledAt
		if t, err := time.Parse(time.RFC3339, when); err == nil {
			when = t.Format("2006-01-02")
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", p.Pack, p.Version, len(p.Recipes), when)
	}
	tw.Flush()
	return 0
}

func removeCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: facet recipes remove <pack>")
		return 1
	}
	dir, err := Remove(args[0], "")
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "Removed %s.\n", dir)
	return 0
}

func verifyCLI(args []string, asJSON bool, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: facet recipes verify <pack>")
		return 1
	}
	res, err := Verify(args[0], "")
	if err != nil {
		return fail(stderr, err)
	}
	if asJSON {
		return printJSON(stdout, "recipes_verify", res)
	}
	if res.OK {
		fmt.Fprintf(stdout, "%s %s verifies: %s\n", res.Pack, res.Version, strings.Join(res.Checks, "; "))
		return 0
	}
	fmt.Fprintf(stdout, "%s %s does NOT verify:\n", res.Pack, res.Version)
	for _, p := range res.Problems {
		fmt.Fprintf(stdout, "  - %s\n", p)
	}
	return 1
}
