package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/kayiik/facet/internal/bundle"
	"github.com/kayiik/facet/internal/components"
	"github.com/kayiik/facet/internal/doctor"
	"github.com/kayiik/facet/internal/hook"
	"github.com/kayiik/facet/internal/mcpserver"
	"github.com/kayiik/facet/internal/planning"
	"github.com/kayiik/facet/internal/recipes"
	"github.com/kayiik/facet/internal/toolbox"
	"github.com/kayiik/facet/internal/wire"
)

// Version is the Facet release version. Release builds set it with
// -ldflags "-X main.Version=<version>"; it is the only version source.
var Version = "0.1.0-dev"

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `Facet - a video production studio for agentic CLIs

Usage:
  facet <command> [arguments]

Commands:
  tools <op> ...     Run tool operations (list, describe, estimate, run)
  capabilities       Show what can be made now: each capability's tools, free first, and what is configured
  pipelines <op>     List the production pipelines, or describe one (and one stage)
  guidance [path]    Read Facet's bundled guidance, pipelines, styles and record schemas
  doctor             Inspect dependencies, runtimes, and %d tools
  components         Show the components Facet's tools run on, and which are missing
  verify             Check the required components are present; exit 1 when any is missing
  install <name>...  Install components beside facet (pinned, checksum-verified)
  remove <name>...   Remove components facet install installed
  recipes <op> ...   Search, describe and install recipe packs from the marketplace
  setup              Ask which components to install, and install them
  mcp                Serve Facet's tools to an agent over MCP (stdio)
  wire               Wire Facet into an agentic CLI at user or project scope
  bundle             Build harness-native bundle layouts for packaging
  hook claude        Answer Claude Code's tool hook: ask before tools that may charge
  version            Print the Facet version
  help               Show this help

Use "facet <command> --help" for command-specific help.
`, len(toolbox.Names()))
}

// commandHelp is the usage every command answers --help (and
// `facet help <command>`) with, on stdout with a zero exit. It used to
// vary by command: recipes called --help an unknown operation, pipelines
// answered a JSON error, verify and version refused it. `facet tools
// --help` keeps its JSON envelope, the contract agents parse.
var commandHelp = map[string]string{
	"capabilities": "usage: facet capabilities\n\nShow what can be made now: each capability's tools, free first, and what is configured. Prints one JSON envelope.\n",
	"pipelines":    "usage:\n  facet pipelines list\n  facet pipelines describe <name> [--stage <stage>]\n\nList the production pipelines, or describe one (and one stage). Prints one JSON envelope.\n",
	"guidance":     "usage: facet guidance [<path>]\n\nRead Facet's bundled guidance, pipelines, styles and record schemas; a folder path lists its files. Prints one JSON envelope.\n",
	"doctor":       "usage: facet doctor [--check-edge-tts]\n\nInspect dependencies, runtimes, and tools. --check-edge-tts also verifies the Edge TTS service WebSocket handshake.\n",
	"components":   "usage: facet components [--json]\n\nShow the components Facet's tools run on, and which are missing.\n",
	"verify":       "usage: facet verify\n\nCheck the required components are present; exit 1 when any is missing.\n",
	"install":      "usage: facet install [--from DIR] [--offline] [--force] <component>...\n\nInstall components beside facet (pinned, checksum-verified): ffmpeg, node, browser, remotion, hyperframes, piper, or defaults, or all.\n",
	"remove":       "usage: facet remove <component>...\n\nRemove components facet install installed: ffmpeg, node, browser, remotion, hyperframes, piper, or defaults, or all.\n",
	"setup":        "usage: facet setup [--yes [--all]] [--from DIR] [--offline]\n\nAsk which components to install, and install them.\n",
	"recipes": "usage:\n" +
		"  facet recipes search [--json] [--registry URL] [--contract remotion|hyperframes|canvas-frame] [--tags a,b] [--limit N] [query]\n" +
		"  facet recipes info [--json] [--registry URL] <recipe-or-pack>\n" +
		"  facet recipes preview [--json] [--registry URL] <recipe-or-pack>\n" +
		"  facet recipes install [--registry URL] [--version V] [--force] <pack-or-recipe>\n" +
		"  facet recipes list [--json]\n" +
		"  facet recipes remove <pack>\n" +
		"  facet recipes verify [--json] <pack>\n\nSearch, describe and install recipe packs from the marketplace.\n",
	"mcp":     "usage: facet mcp [--root DIR]\n\nServe Facet's tools to an agent over MCP (stdio). --root sets the directory tool paths must stay inside (default: client roots, else the working directory).\n",
	"wire":    "usage:\n  facet wire <cli>[,<cli>...]|all [--scope user|project] [--project DIR] [--exe PATH] [--dry-run]\n  facet wire --remove <cli>[,<cli>...]|all [--scope user|project] [--project DIR] [--dry-run]\n  facet wire --refresh [--dry-run]\n  facet wire --status\n\nWire Facet into an agentic CLI at user or project scope.\n",
	"bundle":  "usage: facet bundle --target <claude|codex|copilot|opencode|compa|all> [--scope user|project|plugin] --out DIR\n\nBuild harness-native bundle layouts for packaging.\n",
	"hook":    "usage: facet hook claude\n\nAnswer Claude Code's tool hook: ask before tools that may charge.\n",
	"version": "usage: facet version\n\nPrint the Facet version.\n",
	"help":    "usage: facet help [<command>]\n\nShow help for Facet, or for one command.\n",
}

func isHelpArg(arg string) bool {
	return arg == "--help" || arg == "-h" || arg == "-help" || arg == "help"
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	toolbox.SetProductVersion(Version)
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}
	// Uniform help: `facet <command> --help` and `facet help <command>`
	// answer usage on stdout and succeed, for every command. Tools keeps
	// its JSON help envelope below.
	if len(args) >= 2 && args[0] != "tools" && isHelpArg(args[1]) {
		if text, ok := commandHelp[args[0]]; ok {
			fmt.Fprint(stdout, text)
			return 0
		}
	}
	switch args[0] {
	case "help", "-h", "--help":
		if len(args) == 2 {
			if text, ok := commandHelp[args[1]]; ok {
				fmt.Fprint(stdout, text)
				return 0
			}
			if args[1] == "tools" {
				result, ok := toolbox.CLI([]string{"tools", "--help"})
				return encode(stdout, stderr, result, ok, true)
			}
			fmt.Fprintf(stderr, "Unknown command %q. Run 'facet help' for usage.\n", args[1])
			return 1
		}
		printUsage(stdout)
		return 0

	case "version", "-v", "--version":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "Version error: unexpected arguments")
			return 1
		}
		fmt.Fprintf(stdout, "facet v%s\n", Version)
		return 0

	case "tools":
		// Milestones such as a submitted provider job go to stderr as they
		// happen: a run cut off before its envelope still told its job id.
		result, ok := toolbox.CLIWithProgress(args, func(p toolbox.Progress) {
			fmt.Fprintln(stderr, "facet: "+p.Message)
		})
		return encode(stdout, stderr, result, ok, true)

	case "capabilities", "pipelines", "guidance":
		result, ok := planning.CLI(args)
		return encode(stdout, stderr, result, ok, true)

	case "doctor":
		fs := flag.NewFlagSet("doctor", flag.ExitOnError)
		fs.SetOutput(stderr)
		checkEdgeTTS := fs.Bool("check-edge-tts", false, "verify the Edge TTS service WebSocket handshake")
		_ = fs.Parse(args[1:])
		if fs.NArg() != 0 {
			fmt.Fprintln(stderr, "Doctor error: unexpected arguments")
			return 1
		}
		if _, err := doctor.RunWithEdgeTTSProbe(stdout, *checkEdgeTTS); err != nil {
			fmt.Fprintf(stderr, "Doctor error: %v\n", err)
			return 1
		}
		return 0

	case "components", "install", "remove", "setup":
		return components.CLI(args, os.Stdin, stdout, stderr, Version)

	case "verify":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "Verify error: unexpected arguments")
			return 1
		}
		return components.Verify(stdout)

	case "recipes":
		return recipes.CLI(args, os.Stdin, stdout, stderr, Version)

	case "mcp":
		fs := flag.NewFlagSet("mcp", flag.ExitOnError)
		fs.SetOutput(stderr)
		root := fs.String("root", "", "Directory that tool paths must stay inside (default: client roots, else the working directory)")
		_ = fs.Parse(args[1:])
		if fs.NArg() != 0 {
			fmt.Fprintln(stderr, "MCP error: unexpected arguments")
			return 1
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := mcpserver.Run(ctx, mcpserver.Options{Root: *root, Version: Version, In: os.Stdin, Out: os.Stdout}); err != nil {
			fmt.Fprintf(stderr, "MCP error: %v\n", err)
			return 1
		}
		return 0

	case "wire":
		return wire.CLI(args[1:], stdout, stderr, Version)

	case "bundle":
		return bundle.CLI(args[1:], stdout, stderr, Version)

	case "hook":
		return hook.CLI(args[1:], os.Stdin, stdout, stderr)

	default:
		fmt.Fprintf(stderr, "Unknown command %q. Run 'facet help' for usage.\n", args[0])
		return 1
	}
}

func encode(stdout, stderr io.Writer, value any, ok, indent bool) int {
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	if indent {
		encoder.SetIndent("", "  ")
	}
	if err := encoder.Encode(value); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if !ok {
		return 1
	}
	return 0
}
