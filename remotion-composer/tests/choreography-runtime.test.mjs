// The choreography runtime has one source of truth: the typed module in
// src/lib/choreography.ts. This test fails when the committed runtime
// artifact, its SHA-256 pin, or either browser-vendored example copy drifts
// from it, so the canvas-frame and HyperFrames examples always run the same
// code as the Remotion library.
//
//   npm run build:runtime   # regenerate after editing the source
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import { buildRuntime, runtimePaths } from "../scripts/build-choreography-runtime.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

test("the committed runtime artifact matches src/lib/choreography.ts", () => {
  const { artifact } = buildRuntime();
  assert.equal(readFileSync(runtimePaths.artifactPath, "utf8"), artifact);
});

test("the pin is the artifact's SHA-256", () => {
  const { sha256 } = buildRuntime();
  assert.equal(readFileSync(runtimePaths.pinPath, "utf8").trim(), sha256);
});

test("every browser-vendored copy is byte-identical to the artifact", () => {
  const { artifact } = buildRuntime();
  for (const copy of runtimePaths.copies) {
    assert.equal(
      readFileSync(copy, "utf8"),
      artifact,
      `${path.relative(root, copy)} is stale; run npm run build:runtime`,
    );
  }
});

test("the runtime is browser-neutral", () => {
  const { artifact } = buildRuntime();
  assert.doesNotMatch(artifact, /^\s*import\s/mu);
  assert.doesNotMatch(artifact, /\brequire\s*\(/u);
  assert.doesNotMatch(artifact, /\bMath\.random\s*\(/u);
  assert.doesNotMatch(artifact, /\bDate\.now\s*\(/u);
  assert.doesNotMatch(artifact, /\bfetch\s*\(/u);
  // It must still expose the contract the examples call.
  for (const name of ["seekState", "cameraAt", "annotationGeometry", "checkCueBoundaries"]) {
    assert.match(artifact, new RegExp(`export (?:function|const) ${name}\\b`));
  }
});
