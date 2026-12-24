import { test, expect } from "./fixture.mjs";
import { execFileSync } from "node:child_process";
import { mkdir, readdir, readFile, writeFile } from "node:fs/promises";
import { join } from "node:path";

const modelKey = "facet-smoke-model-key";

// makeVideo renders a short real video with ffmpeg: test pattern picture and
// a tone, frequent keyframes so a trimmed slice starts cleanly.
function makeVideo(path, seconds = 6) {
  execFileSync("ffmpeg", ["-hide_banner", "-loglevel", "error", "-y",
    "-f", "lavfi", "-i", `testsrc2=size=320x240:rate=30:duration=${seconds}`,
    "-f", "lavfi", "-i", `sine=frequency=440:sample_rate=48000:duration=${seconds}`,
    "-c:v", "libx264", "-pix_fmt", "yuv420p", "-g", "15",
    "-c:a", "aac", "-ac", "2", "-shortest", path], { stdio: "pipe" });
}

async function chooseModel(page, app) {
  await page.goto(app.url);
  await expect(page.locator("#status")).toHaveText("ready", { timeout: 90_000 });
  await page.getByLabel("Endpoint", { exact: true }).fill(app.endpoint);
  await page.getByLabel("Model", { exact: true }).fill("scripted");
  await page.getByLabel("API key", { exact: true }).fill(modelKey);
  await page.getByRole("button", { name: "Save and start" }).click();
  await expect(page.locator("#model")).toHaveText("Model: scripted", { timeout: 90_000 });
  await expect(page.locator("#status")).toHaveText("ready");
}

async function createProject(page, name) {
  await page.getByRole("link", { name: "Projects", exact: true }).click();
  await page.getByLabel("Name", { exact: true }).fill(name);
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
  return (await page.locator("#p-path").textContent()).trim();
}

async function seedReviewRoom(dir) {
  await mkdir(join(dir, "renders"), { recursive: true });
  await mkdir(join(dir, "takes"), { recursive: true });
  await mkdir(join(dir, "recipe"), { recursive: true });
  makeVideo(join(dir, "renders", "final.mp4"));
  makeVideo(join(dir, "takes", "take-001.mp4"));
  makeVideo(join(dir, "takes", "take-002.mp4"));
  await writeFile(
    join(dir, "takes", "take-002.json"),
    JSON.stringify({ recipe: "animated-explainer", props: { pace: 1.2 }, qa: { review_status: "pass" } }),
  );
  await writeFile(
    join(dir, "recipe", "props.schema.json"),
    JSON.stringify({ type: "object", properties: {
      pace: { type: "number", title: "Pace", minimum: 0.5, maximum: 2, default: 1 },
      palette: { type: "string", title: "Palette", enum: ["warm", "cool"], default: "warm" },
    } }),
  );
}

async function waitForVideo(page) {
  await page.waitForFunction(() => {
    const video = document.querySelector("#p-video");
    return video && video.readyState >= 1 && video.videoWidth > 0;
  }, { timeout: 30_000 });
}

async function readPins(dir) {
  const names = await readdir(join(dir, "review", "pins")).catch(() => []);
  const pins = [];
  for (const name of names.filter((n) => n.endsWith(".json"))) {
    pins.push(JSON.parse(await readFile(join(dir, "review", "pins", name), "utf8")));
  }
  return pins;
}

test("frame-stepping, pinning a point, and the pin reaches the loopback model", async ({ page, app }) => {
  await chooseModel(page, app);
  const dir = await createProject(page, "Review Room Film");
  await seedReviewRoom(dir);
  await page.reload();
  await expect(page.getByRole("heading", { name: "Review Room Film", exact: true })).toBeVisible();
  await waitForVideo(page);

  await page.getByRole("button", { name: "Step forward one frame", exact: true }).click();
  await page.getByRole("button", { name: "Step forward one frame", exact: true }).click();
  await expect(page.locator("#frame-time")).toHaveText("0.07 s · frame 2");

  await page.getByRole("button", { name: "Pin a frame", exact: true }).click();
  await expect(page.locator("#pin-layer")).toHaveClass(/armed/);
  // Click the middle of the layer: the video picture is letterboxed inside
  // its element, so a corner click could land outside the picture.
  const layer = await page.locator("#pin-layer").boundingBox();
  await page.locator("#pin-layer").click({ position: { x: layer.width / 2, y: layer.height / 2 } });
  await expect(page.locator("#pin-where")).toContainText("0.07 s (frame 2, 4:3) — point");
  await page.locator("#pin-note").fill("Fix the typo on the lower third.");
  await page.getByRole("button", { name: "Save pin and send to the agent", exact: true }).click();
  await expect(page.locator("#pin-status")).toContainText("Pin saved and sent to the agent.");

  // The exact pin payload — coordinates, frame, crop — is on disk, and the
  // same message reached the loopback model as a user message.
  const pins = await readPins(dir);
  expect(pins).toHaveLength(1);
  const pin = pins[0];
  expect(pin.artifact).toBe("renders/final.mp4");
  expect(pin.timestamp_sec).toBeCloseTo(2 / 30, 5);
  expect(pin.frame).toBe(2);
  expect(pin.aspect).toBe("4:3");
  expect(pin.note).toBe("Fix the typo on the lower third.");
  expect(pin.w).toBe(0);
  expect(pin.h).toBe(0);
  expect(pin.x).toBeGreaterThan(0);
  expect(pin.x).toBeLessThan(1);
  expect(pin.y).toBeGreaterThan(0);
  expect(pin.y).toBeLessThan(1);
  const crop = await readFile(join(dir, pin.crop));
  expect(crop.subarray(0, 8)).toEqual(Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]));
  await expect(page.locator("#conversation")).toContainText(`[review pin ${pin.id}]`);
  await expect(page.locator("#conversation")).toContainText("Fix the typo on the lower third.");
  await expect(page.locator("#room-pins")).toContainText("Fix the typo on the lower third.");
});

test("dragging a box pins a region with width and height", async ({ page, app }) => {
  await chooseModel(page, app);
  const dir = await createProject(page, "Box Pin Film");
  await seedReviewRoom(dir);
  await page.reload();
  await waitForVideo(page);

  await page.getByRole("button", { name: "Pin a frame", exact: true }).click();
  const box = await page.locator("#pin-layer").boundingBox();
  await page.mouse.move(box.x + box.width * 0.3, box.y + box.height * 0.3);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width * 0.7, box.y + box.height * 0.7, { steps: 5 });
  await page.mouse.up();
  await expect(page.locator("#pin-where")).toContainText("— region");
  await page.locator("#pin-note").fill("Crop this tighter.");
  await page.getByRole("button", { name: "Save pin and send to the agent", exact: true }).click();
  await expect(page.locator("#pin-status")).toContainText("Pin saved and sent to the agent.");

  const pins = await readPins(dir);
  expect(pins).toHaveLength(1);
  expect(pins[0].w).toBeGreaterThan(0.1);
  expect(pins[0].h).toBeGreaterThan(0.1);
  expect(pins[0].note).toBe("Crop this tighter.");
});

test("A/B takes compare across modes and the winner survives a reload", async ({ page, app }) => {
  await page.goto(app.url);
  const dir = await createProject(page, "Takes Film");
  await seedReviewRoom(dir);
  await page.reload();
  await expect(page.getByRole("heading", { name: "Takes Film", exact: true })).toBeVisible();
  await waitForVideo(page);

  await expect(page.locator("#room-takes")).toBeVisible();
  await page.locator("#take-a").selectOption("take-001");
  await page.locator("#take-b").selectOption("take-002");
  await expect(page.locator("#take-a-caption")).toContainText("take-001");
  await expect(page.locator("#take-b-caption")).toContainText("take-002");
  await expect(page.locator("#room-takes-list")).toContainText("animated-explainer");
  await expect(page.locator("#room-takes-list")).toContainText("QA pass");

  await page.getByRole("button", { name: "Split wipe", exact: true }).click();
  await expect(page.locator("#compare-wipe")).toBeVisible();
  await page.locator("#wipe-slider").fill("30");
  expect(await page.evaluate(() => document.querySelector("#wipe-b-video").style.clipPath))
    .toMatch(/^inset\(0(px)? 0(px)? 0(px)? 30%\)$/);

  await page.getByRole("button", { name: "Play both", exact: true }).click();
  // Split wipe is the visible pair, so it plays; the hidden side-by-side
  // pair stays paused, or its audio would double the wipe pair's.
  await page.waitForFunction(() => {
    const a = document.querySelector("#wipe-a-video");
    const b = document.querySelector("#wipe-b-video");
    return a && b && !a.paused && !b.paused;
  }, { timeout: 15_000 });
  expect(await page.evaluate(() => {
    const a = document.querySelector("#take-a-video");
    const b = document.querySelector("#take-b-video");
    return a.paused && b.paused;
  })).toBe(true);
  await page.getByRole("button", { name: "Pause both", exact: true }).click();

  await page.locator("#room-takes-list li", { hasText: "take-002" }).getByRole("button", { name: "Choose winner" }).click();
  await expect(page.locator("#room-winner")).toContainText("Winner: take-002");
  await page.reload();
  await expect(page.getByRole("heading", { name: "Takes Film", exact: true })).toBeVisible();
  await expect(page.locator("#room-winner")).toContainText("Winner: take-002");
  await expect(page.locator("#room-takes-list li", { hasText: "take-002" })).toContainText("Winner");
});

test("tweaking a Tweakpane knob saves it and triggers a 3s slice render", async ({ page, app }) => {
  await chooseModel(page, app);
  const dir = await createProject(page, "Knobs Film");
  await seedReviewRoom(dir);
  await page.reload();
  await expect(page.getByRole("heading", { name: "Knobs Film", exact: true })).toBeVisible();
  await waitForVideo(page);

  await expect(page.locator("#knobs-note")).toContainText("Knobs from this project's recipe");
  const pace = page.locator('[data-knob="pace"] input').first();
  await expect(pace).toBeVisible();
  await pace.fill("1.5");
  await pace.blur();
  await expect(page.locator("#knobs-status")).toContainText("Saved.", { timeout: 15_000 });
  const saved = JSON.parse(await readFile(join(dir, "review", "knobs.json"), "utf8"));
  expect(saved.values.pace).toBe(1.5);

  await page.evaluate(() => {
    const video = document.querySelector("#p-video");
    video.currentTime = 2;
  });
  await expect(page.locator("#frame-time")).toHaveText("2.00 s · frame 60");
  await page.getByRole("button", { name: "Preview 3s slice", exact: true }).click();
  await expect(page.locator("#slice-status")).toContainText("Slice 0.50–3.50 s", { timeout: 60_000 });
  await expect(page.locator("#slice-video")).toBeVisible();
  const slices = await readdir(join(dir, "review", "slices"));
  expect(slices.filter((n) => n.endsWith(".mp4"))).toHaveLength(1);
  const probe = JSON.parse(execFileSync("ffprobe", ["-v", "quiet", "-print_format", "json",
    "-show_format", join(dir, "review", "slices", slices[0])], { encoding: "utf8" }));
  expect(Number(probe.format.duration)).toBeCloseTo(3, 0.5);
});
