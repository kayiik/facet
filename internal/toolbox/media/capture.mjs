import { spawn, execFileSync } from "node:child_process";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { once } from "node:events";
import { setTimeout as delay } from "node:timers/promises";

// Chrome's private debugging pipe uses NUL-delimited JSON. No debugging port or shared profile is needed.
function connect(browser) {
  let id = 0,
    pending = Buffer.alloc(0),
    closed = false;
  const requests = new Map(),
    events = new Map();
  function close() {
    closed = true;
    for (const request of requests.values())
      request.reject(Error("browser closed"));
    for (const event of events.values()) event.reject(Error("browser closed"));
    requests.clear();
    events.clear();
  }
  browser.once("error", close);
  browser.once("exit", close);
  browser.stdio[3].on("error", close);
  browser.stdio[4].on("data", (chunk) => {
    pending = Buffer.concat([pending, chunk]);
    let end;
    while ((end = pending.indexOf(0)) >= 0) {
      const message = JSON.parse(pending.subarray(0, end).toString());
      pending = pending.subarray(end + 1);
      if (message.id) {
        const request = requests.get(message.id);
        requests.delete(message.id);
        if (message.error) request?.reject(Error("Chrome command failed"));
        else request?.resolve(message.result);
      } else {
        const key = message.sessionId + ":" + message.method;
        events.get(key)?.resolve(message.params);
        events.delete(key);
      }
    }
  });
  return {
    send(method, params = {}, sessionId) {
      if (closed) return Promise.reject(Error("browser closed"));
      const seq = ++id;
      return new Promise((resolve, reject) => {
        requests.set(seq, { resolve, reject });
        browser.stdio[3].write(
          JSON.stringify({ id: seq, method, params, sessionId }) + "\0",
        );
      });
    },
    event(method, sessionId) {
      return new Promise((resolve, reject) =>
        events.set(sessionId + ":" + method, { resolve, reject }),
      );
    },
  };
}

export async function applyAction(send, action) {
  const expr =
    action.type === "scroll"
      ? `window.scrollBy(0,${action.y})`
      : `(()=>{const el=document.querySelector(${JSON.stringify(action.selector)});if(!el)throw Error('missing selector');el.click()})()`;
  const result = await send("Runtime.evaluate", { expression: expr });
  if (result.exceptionDetails) throw Error("page action failed");
}

export async function run(r) {
  const dir = r.workspace;
  const browser = spawn(
    r.browser,
    [
      "--headless",
      "--disable-background-networking",
      "--disable-extensions",
      "--no-first-run",
      "--remote-debugging-pipe",
      "--user-data-dir=" + join(dir, "profile"),
      "about:blank",
    ],
    { stdio: ["ignore", "ignore", "ignore", "pipe", "pipe"] },
  );
  const exit = once(browser, "close").catch(() => {});
  try {
    const c = connect(browser);
    const { targetId } = await c.send("Target.createTarget", {
      url: "about:blank",
    });
    const { sessionId } = await c.send("Target.attachToTarget", {
      targetId,
      flatten: true,
    });
    const send = (method, params) => c.send(method, params, sessionId);
    await send("Page.enable");
    await send("Emulation.setDeviceMetricsOverride", {
      width: r.width,
      height: r.height,
      deviceScaleFactor: 1,
      mobile: false,
    });
    const loaded = c.event("Page.loadEventFired", sessionId);
    // Handle rejection even if navigation returns an error before the load.
    loaded.catch(() => {});
    const navigation = await send("Page.navigate", { url: r.url });
    if (navigation.errorText) throw Error("page navigation failed");
    await loaded;
    async function frame(path) {
      const { data } = await send("Page.captureScreenshot", {
        format: "png",
        captureBeyondViewport: false,
      });
      await writeFile(path, Buffer.from(data, "base64"));
    }
    if (r.format === "png") {
      for (const action of r.actions ?? []) {
        await applyAction(send, action);
        await delay(action.wait_ms);
      }
      await frame(r.output);
      return;
    }
    const fps = 10;
    let count = 0;
    async function record(ms) {
      for (let i = 0; i < Math.max(1, Math.ceil((ms * fps) / 1000)); i++) {
        const start = performance.now();
        await frame(join(dir, `frame-${String(++count).padStart(4, "0")}.png`));
        await delay(Math.max(0, 1000 / fps - (performance.now() - start)));
      }
    }
    await record(300);
    for (const action of r.actions ?? []) {
      await applyAction(send, action);
      await record(action.wait_ms);
    }
    await record(300);
    execFileSync(
      r.ffmpeg,
      [
        "-nostdin",
        "-v",
        "error",
        "-framerate",
        String(fps),
        "-i",
        join(dir, "frame-%04d.png"),
        "-c:v",
        "libvpx-vp9",
        "-deadline",
        "realtime",
        "-pix_fmt",
        "yuv420p",
        "-y",
        r.output,
      ],
      { stdio: "pipe" },
    );
  } finally {
    browser.kill();
    await exit;
  }
}
