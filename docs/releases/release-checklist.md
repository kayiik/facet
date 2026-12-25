# Release checklist

1. Check the candidate from `staging` with the matching
   [staging recipe registry](https://raw.githubusercontent.com/kayiik/facet-recipes/staging/index.staging.json).
   Run CI and exercise the installed CLI or MCP for the behavior that changed.
2. Use the **Release** workflow's manual run to verify actual packages. It
   checks manifests, installs and verifies the packages on supported targets,
   and wires, renders and reviews a clip in clean Ubuntu. This run does not
   publish or attest anything.
3. When the candidate is approved for release, make sure the matching recipe
   archives are available where the default registry points. The version tag
   must match `package.json` and point to the candidate on `main`.
4. The tag-triggered workflow repeats package checks and stages attested assets
   on a draft. Inspect that draft before publishing. A published release is
   never replaced by a workflow rerun.
