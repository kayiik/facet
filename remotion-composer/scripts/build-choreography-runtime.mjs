// Build the runtime-neutral choreography module.
//
// `src/lib/choreography.ts` is the single source of truth: the Remotion
// example imports it typed, and this script transpiles it to one plain ESM
// file with no imports, no clock and no randomness. That file is what the
// canvas-frame and HyperFrames examples run in the browser, and what
// facet-recipes packs vendor when they adopt the plan. A SHA-256 pin records
// the bytes every copy must match.
//
//   node scripts/build-choreography-runtime.mjs --write   # regenerate
//   node scripts/build-choreography-runtime.mjs --check   # verify (default)
//
// Every copy is committed; `--check` is the sync test that fails when the
// source changed without the artifact and its copies being regenerated.
import { createHash } from "node:crypto";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import ts from "typescript";

const composerRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const repoRoot = path.resolve(composerRoot, "..");
const sourcePath = path.join(composerRoot, "src", "lib", "choreography.ts");
const artifactPath = path.join(composerRoot, "runtime", "choreography.mjs");
const pinPath = path.join(composerRoot, "runtime", "choreography.sha256");

// Browser-served examples must be self-contained: a recipe directory is the
// canvas runner's document root, so it cannot import a module outside it.
// Each entry here is vendored byte-for-byte from the artifact.
const copies = [
  path.join(repoRoot, "examples", "canvas-chunking", "lib", "choreography.mjs"),
  path.join(repoRoot, "examples", "hyperframes-chunking", "assets", "vendor", "choreography.mjs"),
];

export const runtimePaths = { artifactPath, pinPath, copies };

const BANNER = `// Generated from remotion-composer/src/lib/choreography.ts by
// remotion-composer/scripts/build-choreography-runtime.mjs. Do not edit.
// Runtime-neutral: no imports, no clock, no randomness.

`;

export function buildRuntime() {
  const source = readFileSync(sourcePath, "utf8");
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: {
      target: ts.ScriptTarget.ES2020,
      module: ts.ModuleKind.ESNext,
      removeComments: false,
      newLine: ts.NewLineKind.LineFeed,
    },
    fileName: sourcePath,
  });
  const code = outputText.replace(/\n?\/\/# sourceMappingURL=.*\s*$/u, "\n").trimEnd();
  const artifact = BANNER + code + "\n";

  const forbidden = [
    [/^\s*import\s/mu, "an import"],
    [/\brequire\s*\(/u, "require()"],
    [/\bMath\.random\s*\(/u, "Math.random()"],
    [/\bDate\.now\s*\(/u, "Date.now()"],
    [/\bfetch\s*\(/u, "fetch()"],
  ];
  for (const [pattern, name] of forbidden) {
    if (pattern.test(artifact)) throw new Error(`generated runtime contains ${name}`);
  }
  return { artifact, sha256: createHash("sha256").update(artifact).digest("hex") };
}

function check(write) {
  const { artifact, sha256 } = buildRuntime();
  const targets = [
    { path: artifactPath, content: artifact, label: "artifact" },
    { path: pinPath, content: `${sha256}\n`, label: "pin" },
    ...copies.map((copy) => ({ path: copy, content: artifact, label: "copy" })),
  ];

  if (write) {
    for (const target of targets) {
      mkdirSync(path.dirname(target.path), { recursive: true });
      writeFileSync(target.path, target.content);
      console.log(`wrote ${path.relative(repoRoot, target.path)}`);
    }
    return 0;
  }

  let failed = false;
  for (const target of targets) {
    let current = "";
    try {
      current = readFileSync(target.path, "utf8");
    } catch {
      current = "";
    }
    if (current !== target.content) {
      failed = true;
      console.error(`${target.label} out of date: ${path.relative(repoRoot, target.path)} (run npm run build:runtime)`);
    }
  }
  if (!failed) {
    console.log(`choreography runtime ${sha256} matches its pin and ${copies.length} example copies`);
  }
  return failed ? 1 : 0;
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isMain) {
  const known = new Set(["--write", "--check"]);
  const unknown = process.argv.slice(2).filter((arg) => !known.has(arg));
  if (unknown.length > 0) {
    console.error(`unknown argument: ${unknown[0]}`);
    process.exit(2);
  }
  process.exit(check(process.argv.includes("--write")));
}
