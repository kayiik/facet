# Get started with Facet in OpenCode v2

## 1. Install and connect

If you already use [OpenCode v2](https://opencode.ai/), open a project and ask:

> Install Facet from https://github.com/kayiik/facet and connect it to OpenCode
> so I can use it in any project. Keep approvals for paid tools and check that
> Facet is connected before you finish.

If Facet is already installed, just ask to connect it. The connection is ready
when `/mcps` in OpenCode lists **facet — Connected** and OpenCode can use
Facet's `recipe_search`, `recipe_install` and `canvas_compose` tools.

## 2. Make a first video

Open a session in the folder where you want the video and ask:

> Use Facet to make an eight-second silent video of a paper village popping
> open. Find an existing papercraft recipe and save the MP4 in this project.

The agent can install any needed recipe pack from the registry. Open a fresh
session in a different folder and give it a new brief. User-level setup and
installed packs carry across projects; the conversations and output files
belong to their own projects.

[Try more recipes](https://kayiik.github.io/facet/recipes.html) ·
[Copyable prompts for each recipe](https://github.com/kayiik/facet-recipes/blob/main/docs/recipe-examples.md)

## Terminal setup

Install the CLI for your account from the official site:

**Windows (PowerShell)**

```powershell
& ([scriptblock]::Create((irm https://kayiik.github.io/facet/install.ps1))) -Mode core -Components none
```

**macOS and Linux**

```sh
curl -fsSL https://kayiik.github.io/facet/install.sh | sh -s -- --mode core --components none
```

Open a new terminal to pick up PATH changes and run `facet --version`. On
macOS and Linux, make sure `~/.local/bin` is on PATH. The installer verifies
checksums; the Windows executable is not code-signed.

Run `facet wire opencode --scope user` to install the Facet skill and agents
and set up MCP. Builds with v2 wiring write the server and paid-tool rules
directly. **If `facet --version` prints `v0.1.0`,** follow the extra step below.

<details>
<summary>Connect the published v0.1.0 CLI to OpenCode v2</summary>

The v0.1.0 wiring command installs the skill and agents but writes the older
MCP and permission keys. Ask OpenCode to register the installed executable
using its [native v2 MCP command](https://opencode.ai/docs/mcp-servers):

```sh
opencode mcp add facet --global -- <absolute-path-to-facet> mcp
```

Use the path from `(Get-Command facet).Source` in PowerShell or
`command -v facet` on macOS and Linux, quoted if needed.
In the same user configuration, add a v2 permission rule for each tool
marked `may_charge` in `facet tools list`. For example:

```json
{"action": "facet_sora_video", "resource": "*", "effect": "ask"}
```

Add those objects to the `permissions` array while keeping existing rules
and blocks. The server belongs under `mcp.servers.facet`.

</details>

In a fresh OpenCode session, check `/mcps` or run `opencode mcp list` in a
terminal. Try asking OpenCode to search Facet's recipes for “papercraft”.

## Local rendering

`facet components` shows what is available. For the first paper-world
recipe, `facet install ffmpeg node browser` installs the missing components.
If desktop Chrome fails to capture, `facet install --force browser` installs
Facet's managed headless browser. Other recipes can require Remotion or
HyperFrames; OpenCode can inspect the recipe and install the runtime it needs.

[Installer flags and components](installation.md) · [Local CLI walkthrough](quickstart.md)
