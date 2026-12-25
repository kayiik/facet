# Facet

Facet is an audiovisual toolbox for the AI agent you already use: Claude Code,
Codex, GitHub Copilot CLI, OpenCode or Compa. It supplies production guidance,
installable recipes and tools for narration, media inspection, editing,
composition, captions, mixing and review. It uses existing engines such as
Remotion, HyperFrames and FFmpeg.

Your agent decides what to make and how to make it. It can use a single tool
for a targeted edit or combine tools and recipes for a larger production.

| Part | What it is |
|---|---|
| **The `facet` command** | Media tools that probe, edit, narrate, compose, caption, generate and review video; 12 production pipelines with their stage guides; and an MCP server, `facet mcp`. |
| **The bundle** | What `facet wire` puts in your agent's CLI: the `facet` skill (the guide) and the MCP server, everywhere; the role agents (researcher, critic, reference analyst) in Claude Code, Copilot CLI and OpenCode, with the `facet` producer agent you can select in Copilot CLI and OpenCode; and a request for approval before any tool that may charge. |
| **The App** | Facet in its own window, a page in your browser, for people who don't work in a terminal agent. It runs a private [Compa](https://github.com/kayiik/compa) kernel with Facet wired in, and tools that may charge always ask in the window first. |

[Make a two-second clip with sound](docs/quickstart.md) using only local tools.

## Install

Windows, in PowerShell:

```powershell
irm https://kayiik.github.io/facet/install.ps1 | iex
```

macOS and Linux:

```sh
curl -fsSL https://kayiik.github.io/facet/install.sh | sh
```

This installs the App and the `facet` command for your user account only, with
no administrator rights, asks which components to install, and starts the
App. On Windows they go to `%LOCALAPPDATA%\Programs\Facet`, whose `bin` folder
is added to your PATH, with Facet in the Start menu. On macOS and Linux they go
to `~/.local/lib/facet`, with `facet` and `facet-app` linked into
`~/.local/bin` (which must be on your PATH) and Facet in your Applications
folder or application menu.

To use Facet from your agent, install the `facet` command and wire it into
your CLIs (`claude`, `codex`, `copilot`, `opencode` or `compa`):

```powershell
& ([scriptblock]::Create((irm https://kayiik.github.io/facet/install.ps1))) -Mode bundle -Harness claude,opencode
```

```sh
curl -fsSL https://kayiik.github.io/facet/install.sh | sh -s -- --mode bundle --harness claude,opencode
```

Use `-Mode core` (`--mode core`) for the `facet` command alone. Run the
installer again with `-Upgrade` (`--upgrade`) to move to a newer release,
`-Verify` to check every installed file, or `-Uninstall` to remove Facet with
its wirings and components; your projects, Facet's records in `~/.facet` and
the App's data are kept. `-DryRun` prints the plan and changes nothing.

Every file is checked against the release's SHA-256 checksums. The programs
are not code-signed, so Windows may warn that the publisher is unknown.

### Components

Facet's tools run on programs that `facet` installs beside itself, pinned and
checked against their SHA-256: FFmpeg, Node.js, a browser (the Chrome headless
shell), Remotion and HyperFrames by default, and Piper with an English voice
when you ask for it (it needs Python 3.9 or newer). The optional 3D authoring
tools BoneDry, Sculta (Linux only; its executable is `forma`) and Hullyeah
install the same way, each on its own; a base install works with all three
absent, and nothing downloads them except `facet install <tool>`. A supported copy already on
your computer is used instead. The installer ends with `facet setup`, which
asks; later:

```sh
facet components          # what is installed, on this computer, or missing
facet install hyperframes # or ffmpeg, node, browser, remotion, piper, bonedry, sculta, hullyeah, defaults, all
facet remove piper
```

## Use

```sh
facet wire claude    # or codex, copilot, opencode, compa, a comma-separated list, or all
facet doctor
```

Start a new session in your CLI from a project folder (in Copilot CLI and
OpenCode, choose the `facet` agent) and ask:

> Make a 45-second animated explainer about why the sky is blue.

The agent can go straight to a specific edit, make a first draft, or work
through a staged production with you. Pipelines provide craft guidance.
Ask for the checkpoints you want. Facet asks before each paid tool call.
Your harness controls its own model and billing.

### Try a local recipe

With Node.js, Chrome headless shell and FFmpeg available, save this as
`walk.json` in a new folder. The pack downloads once.

```json
{"operation":"render","recipe":"ink-walker-scene","width":1280,"height":720,"duration":6,"props":{"palette":"night"},"output_path":"walk.mp4"}
```

```sh
facet recipes install art-motion
facet tools run canvas_compose --input walk.json
```

Change `night` to `day` and the filename to `day.mp4`. Render again offline.
`facet capabilities` lists installed recipe IDs. Use `facet recipes list --json`
for pack paths and `facet recipes remove art-motion` to remove this pack.
A project recipe folder still works through `recipe_dir`. For canvas-frame
renders, per-frame hashes are now opt-in with `"determinism_check": true`.

### Agent integration

`facet wire` installs the skill and agents, registers the `facet` MCP server,
and adds a rule to ask before each tool that may charge (Claude Code, Codex,
OpenCode and Compa; Copilot CLI already asks before every tool that is not
read-only). Facet declares each tool's effects; your CLI enforces consent.

Claude Code, Codex and Copilot CLI can instead add Facet as a plugin from this
repository's marketplace, once the `facet` command is installed:

```sh
claude plugin marketplace add kayiik/facet && claude plugin install facet@facet
codex plugin marketplace add kayiik/facet && codex plugin add facet@facet
copilot plugin marketplace add kayiik/facet && copilot plugin install facet@facet
```

Use the plugin or `facet wire` for a CLI, not both.

Free models behind a local llm-gateway extension or gateway can be
detected without spending anything, in the App's model setup screen or:

```sh
facet-app models --endpoint http://127.0.0.1:18888            # list, free first
facet-app models --endpoint http://127.0.0.1:18888 --test mimo-v2.6-flash-free
```

Only models the catalog marks free can be test-called; a rate limit comes
back as `rate_limited` with the upstream detail (a listed free model can
still be limit-blocked). Direct extension callers: the catalog is
`GET /extension/v1/opencode_zen_anonymous/models` and inference is
`POST /extension/v1/opencode_zen_anonymous/invoke` with `X-Model` and
`X-Surface: chat_completions` headers and an OpenAI chat body. To run the
App's agent on a free model, point its endpoint at your gateway's
OpenAI-compatible address; the extension surface is detection/test only.

People and scripts can run the same tools directly:

```sh
facet capabilities
facet tools describe video_compose
facet tools run video_compose --input request.json
```

## Development

See [Contributing](CONTRIBUTING.md), the [code of conduct](CODE_OF_CONDUCT.md) and [private reporting guidance](SECURITY.md).

Go 1.26, Node.js and Python 3.12. FFmpeg for the tool tests.

```sh
go build ./...
go test -short ./...
node --test "bin/*.test.js" "scripts/*.test.mjs"
python -m unittest discover -s scripts -p "test_*.py"
```

`scripts/dev.ps1` (Windows) and `scripts/dev.sh` build `facet` and
`facet-app` into `build/dev`, laid out like an installed runtime
(`bin/facet`, `bin/facet-app`, `kernel/compa-kernel`): the composer is
linked to this checkout and HyperFrames is installed with `facet install`.
This repo does not build Compa, so the dev scripts fetch the pinned
`compa-kernel` the release ships (SHA-256 verified, see
`scripts/fetch-compa-kernel.py`; run it alone with
`python3 scripts/fetch-compa-kernel.py --out build/dev`, or set
`FACET_APP_KERNEL` to your own). Then `build/dev/bin/facet-app --no-browser`
starts the App. They wire the build into Claude Code and OpenCode unless
you pass `-NoWire` (`NO_WIRE=1`).

The App is `cmd/facet-app`, with its packages in `internal/app`: `kernel`
(the agent engine, implemented with Compa's web channel and a stdio hook),
`toolkit` (runs `facet` for the App's own screens, only tools that cannot
charge and are read-only or local), `journeys` (projects, technical review
and review decisions) and `window` (the page and its API, on `127.0.0.1`
with a per-run token). It reaches Facet only through the `facet` command.
Its integration tests need a `compa-kernel` and a `facet`; without them they
are skipped:

```sh
FACET_APP_KERNEL=/path/to/compa-kernel FACET_APP_FACET=/path/to/facet go test ./internal/app/...
```

The small [App browser smoke suite](tests/app/README.md) also needs the
built `facet-app`. It uses the real products with a local scripted model
and provider, never a real API key. Run it with `npm run test:app`; manual
CI runs include it on Linux/Chromium. Normal PR/push runs are unchanged.

A release is both products for Windows, macOS and Linux on amd64 and arm64.
Build and check one from a clean checkout, into an empty folder outside it,
and install from it (here for Linux on amd64; `--targets` takes any of the
six):

```sh
python scripts/build-release.py --out "$HOME/facet-release" --targets linux/amd64
python scripts/verify-release.py --directory "$HOME/facet-release" --smoke
sh install.sh --mode core --distribution-dir "$HOME/facet-release"
```

The end-to-end test installs such a release with its own `install.sh` into a
clean Ubuntu container, wired into OpenCode with the default components, and
then, with no network, has OpenCode load the wiring and `facet` render and
review a video. It needs Docker and a linux build for Docker's architecture:

```sh
python scripts/uat.py --release "$HOME/facet-release"
```

The Release workflow builds every target from a `vX.Y.Z` tag on `main`,
installs the result on each platform, runs the end-to-end test, attests its
build provenance and drafts the GitHub release.

## License

Facet is licensed under
[AGPL-3.0-or-later](https://github.com/kayiik/facet/blob/main/LICENSE). See
[THIRD_PARTY_NOTICES.md](https://github.com/kayiik/facet/blob/main/THIRD_PARTY_NOTICES.md)
for third-party notices.
