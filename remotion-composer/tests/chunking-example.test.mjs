// Renders the bounded choreography example (kayiik/facet#10) at three
// seconds: before the camera move, during the zoomed beat, and on the held
// tail. Distinct, non-blank stills prove the plan is wired to the frame.
//
//   npm run build:test && node --test tests/chunking-example.test.mjs
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import test from "node:test";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const cli = path.join(root, "node_modules", "@remotion", "cli", "remotion-cli.js");
const entry = path.join(root, "src", "examples", "ChunkingExplainer.tsx");

const run = (command, args) => {
  const result = spawnSync(command, args, { cwd: root, encoding: "utf8", maxBuffer: 20 * 1024 * 1024 });
  assert.equal(result.status, 0, `${command} ${args.join(" ")}\n${result.stdout ?? ""}\n${result.stderr ?? ""}`);
  return result.stdout;
};

const pngSize = (bytes) => ({ width: bytes.readUInt32BE(16), height: bytes.readUInt32BE(20) });
const digest = (bytes) => createHash("sha256").update(bytes).digest("hex");

test("chunking example renders distinct stills before, during and after the camera move", async (t) => {
  const directory = await mkdtemp(path.join(os.tmpdir(), "facet-choreography-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const shots = [];
  for (const frame of [100, 240, 420]) {
    const output = path.join(directory, `frame-${frame}.png`);
    run(process.execPath, [cli, "still", entry, "ChunkingExplainer", output, `--frame=${frame}`, "--log=error"]);
    const bytes = await readFile(output);
    assert.deepEqual(pngSize(bytes), { width: 1080, height: 1920 }, `frame ${frame}`);
    assert.ok(bytes.length > 10 * 1024, `frame ${frame} looks blank (${bytes.length} bytes)`);
    shots.push({ frame, hash: digest(bytes) });
  }
  assert.equal(new Set(shots.map((s) => s.hash)).size, shots.length, JSON.stringify(shots));
});
