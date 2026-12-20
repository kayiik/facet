import { test, expect } from "./fixture.mjs";
import { cp, mkdir, readFile, stat, writeFile } from "node:fs/promises";
import { basename, join } from "node:path";
import { fileURLToPath } from "node:url";

// #132: the project page's 3D player review controls drive the same
// scene3d_review executor as CLI and MCP. These browser checks run only when
// FACET_APP_SCENE_PLAYER stages one scene-player pack for the disposable
// profile:
//
//   released scene-player@0.2.0: explicit camera framing is refused by name
//   candidate scene-player@0.3.0 (recipes PR #18): inspect, warm preview,
//   team-colour overlay, clean diff, cancel and resume all work in the window
//
// Set FACET_APP_SCENE_PLAYER to a scene-player@<version> pack directory that
// contains scene-player/recipe.json. The fixture copies it into the isolated
// profile without touching the person's installed recipes.

const ROOT = fileURLToPath(new URL("../..", import.meta.url));
const recipeSource = process.env.FACET_APP_SCENE_PLAYER || "";
const recipePack = recipeSource ? basename(recipeSource) : "";

// The candidate render, clean diff, cancel and resume take longer than the
// short smoke checks, especially in software-rendered CI containers.
test.describe.configure({ timeout: 180_000 });

const scenePath = "fixtures/human-motion/scene3d-review.json";

async function seedSceneFixtures(dir) {
  const dst = join(dir, "fixtures", "human-motion");
  await mkdir(dst, { recursive: true });
  for (const name of [
    "scene3d-review.json",
    "hero.gltf",
    "partner.gltf",
    "ball.gltf",
    "review-tone.wav",
  ]) {
    await cp(join(ROOT, "fixtures", "human-motion", name), join(dst, name));
  }
}

async function createProject(page, name) {
  await page.getByRole("link", { name: "Projects", exact: true }).click();
  await page.getByLabel("Name", { exact: true }).fill(name);
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
  return (await page.locator("#p-path").textContent()).trim();
}

async function openSeededProject(page, app, name) {
  await page.goto(app.url);
  const dir = await createProject(page, name);
  await seedSceneFixtures(dir);
  await page.reload();
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
  await expect(page.locator("#scene3d-review")).toBeVisible();
  await page.locator("#s3d-scene").fill(scenePath);
  await page.locator("#s3d-shot").fill("shot-1");
  await page.locator("#s3d-seed").fill("scene-player-ui");
  await page.locator("#s3d-width").fill("160");
  await page.locator("#s3d-height").fill("90");
  return dir;
}

// waitResult waits for the page's latest envelope to satisfy predicate and
// returns the parsed #s3d-json payload the window displayed.
async function waitResult(page, label, predicate) {
  await expect.poll(async () => {
    const status = (await page.locator("#s3d-status").textContent()) || "";
    if (!status.includes(label + " finished")) return "";
    const raw = (await page.locator("#s3d-json").textContent()) || "";
    try {
      const data = JSON.parse(raw);
      const envelope = data.envelope || {};
      if (!envelope.ok) return envelope.error?.code || "error";
      return predicate(data, envelope.result || {}) ? "ok" : "";
    } catch {
      return "";
    }
  }, { timeout: 120_000 }).toBe("ok");
  return JSON.parse(await page.locator("#s3d-json").textContent());
}

async function waitRefusal(page, label, want) {
  await expect.poll(async () => {
    const status = (await page.locator("#s3d-status").textContent()) || "";
    return status.includes(label + " did not complete") ? "done" : "";
  }, { timeout: 30_000 }).toBe("done");
  const error = await page.locator("#s3d-error").textContent();
  for (const part of want) expect(error).toContain(part);
  return error;
}

async function waitVideo(page, selector, width) {
  await page.waitForFunction(({ selector, width }) => {
    const video = document.querySelector(selector);
    return video && video.readyState >= 1 && video.videoWidth === width;
  }, { selector, width }, { timeout: 60_000 });
}

test("released scene-player@0.2.0 refuses explicit camera framing in the window", async ({ page, app }) => {
  test.skip(!/^scene-player@0\.2\.0$/.test(recipePack),
    "stage released scene-player@0.2.0 in FACET_APP_SCENE_PLAYER to run this check");
  const dir = await openSeededProject(page, app, "Scene Review Refusal");

  // Inspect does not render, so it still reports the installed 0.2.0 engine
  // identity and its component keys in the window.
  await page.getByRole("button", { name: "Inspect cache", exact: true }).click();
  const inspected = await waitResult(page, "Inspect cache", (data, result) =>
    result.operation === "inspect" && String(result.engine_version || "").startsWith("scene-player@0.2.0+sha256:"));
  expect(inspected.envelope.result.engine_version).toMatch(/^scene-player@0\.2\.0\+sha256:[0-9a-f]{64}$/);
  await expect(page.locator("#s3d-result")).toContainText("scene-player@0.2.0+sha256:");
  await expect(page.locator("#s3d-components-wrap")).toBeVisible();
  expect(await page.locator("#s3d-components tbody tr").count()).toBeGreaterThan(0);

  const refusalParts = ["scene-player@0.2.0", "scene-player@0.3.0", "camera framing", "dependency_missing"];

  await page.locator("#s3d-output").fill("review/scene3d/refused-preview.mp4");
  await page.getByRole("button", { name: "Preview shot", exact: true }).click();
  await waitRefusal(page, "Preview shot", refusalParts);

  await page.getByRole("button", { name: "Diff warm vs clean", exact: true }).click();
  await waitRefusal(page, "Diff warm vs clean", refusalParts);

  await page.locator("#s3d-output").fill("review/scene3d/refused-range.mp4");
  await page.locator("#s3d-job").fill("job-ui-refused");
  await page.locator("#s3d-from").fill("0");
  await page.locator("#s3d-to").fill("2");
  await page.locator("#s3d-chunk").fill("2");
  await page.getByRole("button", { name: "Render frame range", exact: true }).click();
  await waitRefusal(page, "Render frame range", refusalParts);

  await expect(page.locator("#s3d-output-wrap")).toBeHidden();
  for (const rel of ["review/scene3d/refused-preview.mp4", "review/scene3d/refused-range.mp4"]) {
    await expect(stat(join(dir, rel))).rejects.toThrow();
  }
  const refused = JSON.parse(await page.locator("#s3d-json").textContent());
  expect(refused.envelope.ok).toBe(false);
  expect(refused.envelope.error.code).toBe("dependency_missing");
  expect(refused.envelope.error.details.installed_engine).toBe("scene-player@0.2.0");
  expect(refused.envelope.error.details.required_engine).toBe("scene-player@0.3.0");
  expect(refused.output).toBeUndefined();
});

test("candidate scene-player@0.3.0 drives review, diff, cancel and resume in the window", async ({ page, app }) => {
  test.skip(!/^scene-player@0\.3\.0$/.test(recipePack),
    "stage candidate scene-player@0.3.0 (recipes PR #18) in FACET_APP_SCENE_PLAYER to run this check");
  const dir = await openSeededProject(page, app, "Scene Review Candidate");

  // Inspect before any render: engine identity names 0.3.0 plus its
  // implementation digest, and every component is a cache miss.
  await page.getByRole("button", { name: "Inspect cache", exact: true }).click();
  const inspected = await waitResult(page, "Inspect cache", (data, result) =>
    result.operation === "inspect" && String(result.engine_version || "").startsWith("scene-player@0.3.0+sha256:"));
  expect(inspected.envelope.result.all_hit).toBe(false);
  expect(inspected.envelope.result.components.length).toBe(7);
  await expect(page.locator("#s3d-result")).toContainText("scene-player@0.3.0+sha256:");

  // Cold preview warms every component, publishes the video, and replays it
  // through the window's own media URL with the token query.
  await page.locator("#s3d-output").fill("review/scene3d/ui-preview.mp4");
  await page.getByRole("button", { name: "Preview shot", exact: true }).click();
  const preview = await waitResult(page, "Preview shot", (data, result) =>
    result.operation === "preview" && result.status === "completed" &&
    data.output?.file === "review/scene3d/ui-preview.mp4");
  expect(preview.envelope.result.cache_hits).toBe(0);
  expect(preview.envelope.result.cache_misses).toBe(7);
  expect(preview.envelope.result.output_frames).toBe(69);
  expect(preview.output.url).toMatch(/^\/api\/media\/projects\/[^/]+\/review\/scene3d\/ui-preview\.mp4$/);
  await expect(page.locator("#s3d-result")).toContainText("69 at 160×90 @ 30 fps");
  await expect(page.locator("#s3d-components-wrap")).toBeVisible();
  expect(await page.locator("#s3d-components tbody tr").count()).toBe(7);
  const componentText = await page.locator("#s3d-components").textContent();
  for (const id of ["bake:run-clip", "bake:plant-clip", "bake:kick-clip", "bake:partner-idle", "shot_frames:shot-1", "overlay:shot-1", "sound"]) {
    expect(componentText).toContain(id);
  }
  await expect(page.locator("#s3d-output-wrap")).toBeVisible();
  await expect(page.locator("#s3d-caption")).toContainText("ui-preview.mp4");
  expect(await page.locator("#s3d-video").getAttribute("src")).toContain("t=");
  await waitVideo(page, "#s3d-video", 160);
  expect((await stat(join(dir, "review/scene3d/ui-preview.mp4"))).size).toBeGreaterThan(0);

  // Warm preview reuses every component.
  await page.locator("#s3d-output").fill("review/scene3d/ui-warm.mp4");
  await page.getByRole("button", { name: "Preview shot", exact: true }).click();
  const warm = await waitResult(page, "Preview shot", (data, result) =>
    result.operation === "preview" && data.output?.file === "review/scene3d/ui-warm.mp4");
  expect(warm.envelope.result.cache_hits).toBe(7);
  expect(warm.envelope.result.cache_misses).toBe(0);
  expect(warm.envelope.result.all_hit).toBe(true);
  await expect(page.locator("#s3d-result")).toContainText("7 hits, 0 misses");

  // Team colour changes only the shot overlay; pose hashes stay identical.
  await page.locator("#s3d-output").fill("review/scene3d/ui-team.mp4");
  await page.locator("#s3d-team-color").fill("#ff0000");
  await page.getByRole("button", { name: "Preview shot", exact: true }).click();
  const team = await waitResult(page, "Preview shot", (data, result) =>
    result.operation === "preview" && data.output?.file === "review/scene3d/ui-team.mp4");
  expect(team.envelope.result.cache_hits).toBe(6);
  expect(team.envelope.result.cache_misses).toBe(1);
  expect(team.envelope.result.keys["overlay:shot-1"]).not.toBe(preview.envelope.result.keys["overlay:shot-1"]);
  expect(team.envelope.result.pose_hashes).toEqual(preview.envelope.result.pose_hashes);
  await waitVideo(page, "#s3d-video", 160);

  // Warm-versus-clean diff matches decoded frames and audio.
  await page.locator("#s3d-team-color").fill("");
  await page.getByRole("button", { name: "Diff warm vs clean", exact: true }).click();
  const diff = await waitResult(page, "Diff warm vs clean", (data, result) =>
    result.operation === "diff" && result.status === "completed");
  expect(diff.envelope.result.identical).toBe(true);
  expect(diff.envelope.result.frame_hashes_match).toBe(true);
  expect(diff.envelope.result.audio_identical).toBe(true);
  expect(diff.envelope.result.warm_cache_misses).toBe(0);
  expect(diff.envelope.result.clean_cache_misses).toBe(7);
  await expect(page.locator("#s3d-result")).toContainText("Picture identical");
  await expect(page.locator("#s3d-result")).toContainText("Audio identical");

  // Frame-range cancel preserves a last-good output; resume completes it.
  const target = join(dir, "review/scene3d/ui-range.mp4");
  await mkdir(join(dir, "review/scene3d"), { recursive: true });
  await writeFile(target, "last-good-output");
  await page.locator("#s3d-output").fill("review/scene3d/ui-range.mp4");
  await page.locator("#s3d-job").fill("job-ui-range");
  await page.locator("#s3d-from").fill("0");
  await page.locator("#s3d-to").fill("29");
  await page.locator("#s3d-chunk").fill("2");
  await page.getByRole("button", { name: "Render frame range", exact: true }).click();
  await expect(page.locator("#s3d-status")).toContainText("Running Render frame range");
  await page.getByRole("button", { name: "Cancel job", exact: true }).click();
  const cancelled = await waitResult(page, "Render frame range", (data, result) =>
    result.operation === "frame_range" && result.status === "cancelled");
  expect(cancelled.envelope.result.cancelled).toBe(true);
  expect(cancelled.envelope.result.output_preserved).toBe(true);
  expect(await readFile(target, "utf8")).toBe("last-good-output");
  await expect(page.locator("#s3d-result")).toContainText("Last good output preserved");
  await expect(page.locator("#s3d-jobs")).toContainText("job-ui-range");
  await expect(page.locator("#s3d-jobs")).toContainText("last good output preserved");

  await page.getByRole("button", { name: "Resume job", exact: true }).click();
  const resumed = await waitResult(page, "Resume job", (data, result) =>
    result.operation === "resume" && result.status === "completed" &&
    result.already_completed !== true && data.output?.file === "review/scene3d/ui-range.mp4");
  expect(resumed.envelope.result.resumed).toBe(true);
  expect(resumed.envelope.result.chunk_count).toBe(15);
  expect(resumed.envelope.result.completed_chunks.length).toBe(15);
  expect(resumed.output.url).toContain("review/scene3d/ui-range.mp4");
  await expect(page.locator("#s3d-caption")).toContainText("ui-range.mp4");
  await waitVideo(page, "#s3d-video", 160);
  expect((await stat(target)).size).toBeGreaterThan("last-good-output".length);

  // Resuming a completed job is idempotent and reports it in the window.
  await page.getByRole("button", { name: "Resume job", exact: true }).click();
  const again = await waitResult(page, "Resume job", (data, result) =>
    result.operation === "resume" && result.already_completed === true);
  expect(again.envelope.result.status).toBe("completed");
  await expect(page.locator("#s3d-result")).toContainText("Already completed");
  await expect(page.locator("#s3d-json-details")).toBeVisible();
});
