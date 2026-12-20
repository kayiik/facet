# Facet working scope

**Current focus** — Simplify the existing CLI and MCP bundle so an agent can
discover a capability, use it and revise just the part the user asks to change.
Work in [#179](https://github.com/kayiik/facet/pull/179). The older
[delivery index](https://github.com/kayiik/facet/issues/114) is paused.
Its examples, counts and worker assignments are historical.

**Next** — Try a fresh wired CLI session with an ordinary brief and a follow-up
edit. Look for anything that makes the agent read Facet source, rebuild a tool
or ask for an irrelevant decision. Fix the smallest reusable cause. Stop when
the workflow is usable. Aesthetic refinements belong in the project or recipe.

## What stays where

| Decision | Scope |
| --- | --- |
| Keep | Go CLI and MCP, the [shared skill](../skills/facet/SKILL.md), [pipelines](../pipelines), [optional tools](../internal/components) and existing renderers. The host chooses the approach and its model. |
| Simplify | Use stage guides as craft advice. Honor requested checkpoints. Let a direct edit go straight to the relevant tool. |
| Relocate | Keep reusable looks, animation styles and player presets in [recipe packs](https://github.com/kayiik/facet-recipes). Keep the script, cast, assets, shot choices and output in the project. General [scene operations](../internal/scene3d) stay in Facet. |
| Remove | Repeated audio decoding and unused copies of canvas logic. Keep invalid input checks and tests at the code that does the work. |
| Recover selectively | Reuse the existing [player](https://github.com/kayiik/facet-recipes/pull/18) and [portable replay](https://github.com/kayiik/facet/pull/177). If component removal fails on layered filesystems, isolate the relevant fix in [#178](https://github.com/kayiik/facet/pull/178). |

Reviewed from Facet `8fb58c9` and recipes `dda9cd1`. Leave the event compiler
[#175](https://github.com/kayiik/facet/pull/175) and dedicated review workflow
[#176](https://github.com/kayiik/facet/pull/176) parked. The [ink contrast fix](https://github.com/kayiik/facet-recipes/pull/20)
belongs to its pack. Compa and the Web UI can expose this same bundle later.

Use the diff, existing tests and actual tool calls as evidence. Check an
agent's work against the request. Reserve exact comparisons for explicit
technical contracts. When focus changes, replace the two paragraphs above.
