# Installation reference

The installers run for your user account and verify the release checksums.
The Windows executables are not code-signed. For a worked example, see the
[OpenCode v2 quickstart](opencode.md).

## Install the CLI

**Windows (PowerShell)**

```powershell
& ([scriptblock]::Create((irm https://kayiik.github.io/facet/install.ps1))) -Mode core -Components none
```

**macOS and Linux**

```sh
curl -fsSL https://kayiik.github.io/facet/install.sh | sh -s -- --mode core --components none
```

Open a new terminal and run `facet --version`. On macOS and Linux, make sure
`~/.local/bin` is on PATH. Add render components and agent setup as needed.

## Installation modes

| Mode | Installs |
| --- | --- |
| `core` | The `facet` CLI. |
| `bundle` | The CLI and its wiring for the agents you select. |
| `app` (default) | The CLI and the Facet App, which starts after installation. |

Use `-Mode` with the [PowerShell installer](https://kayiik.github.io/facet/install.ps1)
or `--mode` with the [shell installer](https://kayiik.github.io/facet/install.sh).
In bundle mode `-Harness` (`--harness`) accepts `claude`, `codex`, `copilot`,
`opencode`, `compa` or a comma-separated list. See the [OpenCode release
note](opencode.md#terminal-setup) before wiring the published v0.1.0 to v2.

On Windows the CLI is installed in `%LOCALAPPDATA%\Programs\Facet\bin`. On
macOS and Linux it is linked into `~/.local/bin`, which must be on PATH.
For other installer options, use `-Upgrade`, `-Verify`, `-Uninstall` or
`-DryRun` (`--upgrade`, `--verify`, `--uninstall`, `--dry-run`).
Uninstalling keeps projects, Facet records and App data.

## Components

Run `facet components` to see which runtimes are available. Install only what
your workflow needs:

| Components | Use |
| --- | --- |
| `ffmpeg`, `node`, `browser` | Media operations and local Canvas recipes. The managed browser is Chrome headless shell. |
| `remotion`, `hyperframes` | Recipe and custom-scene rendering in those engines. |
| `piper` | Offline narration with an English voice. Requires Python 3.9 or newer. |
| `bonedry`, `sculta`, `hullyeah` | Optional 3D authoring; Sculta is Linux-only. See `facet install --help` for availability in your build. |

`facet install defaults` gets FFmpeg, Node.js, the browser, Remotion and
HyperFrames. `facet install piper` adds narration later; `facet remove piper`
removes it. Supported programs already installed can be used. Managed
downloads are pinned and verified.

## Built-in agent setup

Run `facet wire <cli>` after a core install. Built-in targets are `claude`
(Claude Code), `codex`, `copilot` (GitHub Copilot CLI), `opencode` and `compa`.
The OpenCode adapter targets v2. Claude Code, Codex and Copilot CLI can also
install the plugin once the Facet CLI is installed:

```sh
claude plugin marketplace add kayiik/facet && claude plugin install facet@facet
codex plugin marketplace add kayiik/facet && codex plugin add facet@facet
copilot plugin marketplace add kayiik/facet && copilot plugin install facet@facet
```

Use one installation method per agent. `facet doctor` reports available
components and `facet wire --status` checks recorded wiring.

## Use another agent CLI

An agent with shell access can run `facet` directly. For native tool access,
register `facet mcp` as a local stdio server using your agent's MCP settings.
If the agent can import skills, export the nearest supported layout and point
it to the `facet` skill. For example:

```sh
facet bundle --target claude --scope project --out facet-bundle
```

That writes the skill to `facet-bundle/claude/.claude/skills/facet/`. For the
Copilot CLI layout, use `--target copilot`; the skill is under
`facet-bundle/copilot/.github/skills/facet/`. Your agent can adapt these files
to its own conventions. Set the host's approval rules for tools marked
`may_charge` in `facet tools list`, then ask it to find a recipe with Facet.

## App model setup

The App can detect free models behind a local llm-gateway:

```sh
facet-app models --endpoint http://127.0.0.1:18888
facet-app models --endpoint http://127.0.0.1:18888 --test mimo-v2.6-flash-free
```

Only models the catalog marks free can be test-called. A rate limit returns
`rate_limited` even for a listed model. The extension endpoints are
`GET /extension/v1/opencode_zen_anonymous/models` and
`POST /extension/v1/opencode_zen_anonymous/invoke` with `X-Model`,
`X-Surface: chat_completions` and an OpenAI chat body. To run the App's agent,
point it at the gateway's OpenAI-compatible address; the extension endpoints
are for detection and testing.
