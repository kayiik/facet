// The Facet App's window. It renders what the agent engine reports and sends
// what the person does; the App behind it holds every decision. Besides the
// conversation it has the screens that need no model: projects and their
// media, technical review and the person's decision, and readiness.
"use strict";

const SESSION = "main";
let session = SESSION; // the conversation sending goes to; a new conversation takes a new id

// The App opens /#t=<token>. A screen's address is #/<screen>, and an
// address may carry both (#/projects?t=<token>). The token is kept for the
// tab and taken out of the address bar.
let token = (() => {
  const hash = location.hash.slice(1);
  const [route, query] = hash.startsWith("/") ? [hash.split("?")[0], hash.split("?")[1] || ""] : ["", hash];
  const fromHash = new URLSearchParams(query).get("t");
  if (fromHash) {
    sessionStorage.setItem("facet-token", fromHash);
    history.replaceState(null, "", location.pathname + (route ? "#" + route : ""));
    return fromHash;
  }
  return sessionStorage.getItem("facet-token") || "";
})();

const $ = (id) => document.getElementById(id);
const conversation = $("conversation");
const messages = new Map(); // message_id -> element
const chips = new Map(); // tool name -> element of the latest call
const approvals = []; // pending approval requests, oldest first
let busy = false;
let model = "";
let agentStatus = "";

// tokenRecovery is what a page without the run's token tells the person:
// the address the App printed is the only way back in.
const tokenRecovery = "Session token missing — reopen the address printed by `facet-app`";

async function api(path, body) {
  const response = await fetch(path, {
    method: body === undefined ? "GET" : "POST",
    headers: { "X-Facet-Token": token, "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await response.json().catch(() => ({}));
  if (!response.ok) {
    // A 401 is always the token: say how to recover, whatever the screen.
    const err = new Error(response.status === 401 ? tokenRecovery : (data.error || response.statusText));
    err.status = response.status;
    throw err;
  }
  return data;
}

// el builds an element. Text is always set as text, never parsed as HTML.
function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(attrs)) {
    if (value === undefined || value === null || value === false) continue;
    if (key === "class") node.className = value;
    else if (key === "text") node.textContent = value;
    else if (key.startsWith("on")) node.addEventListener(key.slice(2), value);
    else node.setAttribute(key, value === true ? "" : value);
  }
  node.append(...children.filter((child) => child !== null && child !== undefined && child !== false));
  return node;
}

// fill replaces node's children, skipping absent ones as el does:
// replaceChildren itself would show a null as the text "null".
function fill(node, ...children) {
  node.replaceChildren(...children.filter((child) => child !== null && child !== undefined && child !== false));
}

// mediaSrc is the address the browser loads a project file from. Video,
// audio and image elements cannot send the token as a header, so it goes in
// the address.
function mediaSrc(url) {
  return url + (url.includes("?") ? "&" : "?") + "t=" + encodeURIComponent(token);
}

function sizeText(bytes) {
  if (!(bytes >= 0)) return "";
  const units = ["bytes", "KB", "MB", "GB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return (unit === 0 ? value : value.toFixed(value < 10 ? 1 : 0)) + " " + units[unit];
}

function when(iso) {
  const date = new Date(iso);
  return isNaN(date) || date.getFullYear() < 2000 ? "" : date.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}

function kindOf(name) {
  const ext = name.toLowerCase().split(".").pop();
  if (["mp4", "webm", "mov"].includes(ext)) return "video";
  if (["mp3", "wav", "aac", "m4a", "ogg"].includes(ext)) return "audio";
  if (["png", "jpg", "jpeg", "webp"].includes(ext)) return "image";
  return "text";
}

// --- Conversation -----------------------------------------------------------

function add(className, text) {
  const node = document.createElement("div");
  node.className = className;
  node.textContent = text;
  conversation.append(node);
  if (!conversation.closest(".view").hidden) node.scrollIntoView({ block: "end" });
  return node;
}

function setBusy(value) {
  busy = value;
  $("stop").disabled = !value;
}

function setStatus(status, detail) {
  agentStatus = status === "ready" ? "ready" : detail || status;
  const pill = $("status");
  pill.textContent = agentStatus;
  pill.className = "pill " + status;
}

function setModel(name) {
  model = name || "";
  $("model").textContent = model ? "Model: " + model.replace(/^app\//, "") : "";
  $("change-model").hidden = !model;
  $("setup").hidden = !!model;
}

function toolLabel(tool) {
  return tool.facet ? tool.facet.replaceAll("_", " ") : tool.name;
}

function showApproval() {
  const dialog = $("approval");
  const next = approvals[0];
  if (!next) {
    if (dialog.open) dialog.close();
    return;
  }
  $("approval-title").textContent = next.tool.paid ? "Approve a paid tool?" : "Approve this tool?";
  $("approval-paid").hidden = !next.tool.paid;
  $("approval-tool").textContent = toolLabel(next.tool);
  $("approval-args").textContent = JSON.stringify(next.args || {}, null, 2);
  dialog.dataset.id = next.id;
  if (!dialog.open) dialog.showModal();
}

setInterval(() => {
  const next = approvals[0];
  if (!next || !$("approval").open) return;
  const seconds = Math.max(0, Math.round((new Date(next.deadline) - Date.now()) / 1000));
  $("approval-countdown").textContent = `(denied automatically in ${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")})`;
}, 1000);

function render(ev) {
  // Only this conversation's events are shown: after a new conversation,
  // a replayed or late event from the old one must not reappear in it.
  if (ev.session && ev.session !== session) return;
  switch (ev.kind) {
    case "status":
      setStatus(ev.status, ev.detail);
      if (ev.status === "failed") add("notice", "The agent stopped: " + (ev.detail || "see its log"));
      break;
    case "user_message":
      add("msg user", ev.text);
      break;
    case "turn_start":
      setBusy(true);
      break;
    case "turn_end":
      setBusy(false);
      if (ev.status === "aborted") add("notice", "Stopped.");
      if (ev.status === "error") add("notice", "The turn ended with an error.");
      break;
    case "message": {
      let node = messages.get(ev.message_id);
      if (!node) {
        node = add("msg" + (ev.thought ? " thought" : ""), "");
        if (ev.message_id) messages.set(ev.message_id, node);
      }
      node.textContent = ev.text;
      if (!conversation.closest(".view").hidden) node.scrollIntoView({ block: "end" });
      break;
    }
    case "message_deleted":
      messages.get(ev.message_id)?.remove();
      messages.delete(ev.message_id);
      break;
    case "tool_call": {
      const chip = add("chip", "Using " + toolLabel(ev.tool));
      if (ev.tool.paid) {
        const badge = document.createElement("span");
        badge.className = "badge";
        badge.textContent = "may charge";
        chip.append(badge);
      }
      chips.set(ev.tool.facet || ev.tool.name, chip);
      break;
    }
    case "progress": {
      const chip = chips.get(ev.tool?.facet || ev.tool?.name);
      if (chip) chip.firstChild.textContent = (ev.text || "Working") + " ";
      break;
    }
    case "approval_request":
      approvals.push(ev.approval);
      showApproval();
      break;
    case "approval_resolved": {
      const i = approvals.findIndex((a) => a.id === ev.approval.id);
      if (i >= 0) approvals.splice(i, 1);
      add("notice", (ev.approval.approved ? "Approved " : "Not approved: ") + toolLabel(ev.approval.tool) +
        (ev.approval.approved ? "" : ev.approval.reason ? " (" + ev.approval.reason + ")" : ""));
      showApproval();
      break;
    }
    case "notice":
      add("notice", ev.text || ev.detail || "");
      break;
  }
}

let tokenMissing = false;

// showTokenMissing tells the person the page lost its token, once, and
// stops the reconnect loop: without the token every reconnect is refused,
// so hanging on "reconnecting" is a dead end, not a wait.
function showTokenMissing() {
  if (tokenMissing) return;
  tokenMissing = true;
  setStatus("failed", "Session token missing");
  add("notice", tokenRecovery);
}

function connect() {
  const source = new EventSource("/api/events?t=" + encodeURIComponent(token));
  source.onmessage = (e) => render(JSON.parse(e.data));
  source.onerror = async () => {
    source.close();
    if (tokenMissing) return;
    // A refused stream is usually the token: say so instead of retrying
    // a connection that can never succeed.
    try {
      const probe = await fetch("/api/state", { headers: { "X-Facet-Token": token } });
      if (probe.status === 401) {
        showTokenMissing();
        return;
      }
    } catch {}
    setStatus("connecting", "reconnecting");
    setTimeout(() => {
      conversation.replaceChildren();
      messages.clear();
      chips.clear();
      approvals.length = 0;
      connect();
    }, 2000);
  };
}

$("composer").addEventListener("submit", async (e) => {
  e.preventDefault();
  const text = $("input").value.trim();
  if (!text) return;
  $("input").value = "";
  try {
    await api("/api/send", { session, text });
  } catch (err) {
    add("notice", "Not sent: " + err.message);
    $("input").value = text;
  }
});
$("input").addEventListener("keydown", (e) => {
  if (e.key === "Enter" && !e.shiftKey) {
    e.preventDefault();
    $("composer").requestSubmit();
  }
});
$("stop").addEventListener("click", () => api("/api/stop", { session }).catch((err) => add("notice", err.message)));

// A new conversation abandons the old session's history — the engine keeps
// history by session id, so a fresh id is what makes the next send start
// clean — and clears this view. Long conversations warn at 40 tool calls;
// this is the way out before a send fails.
$("new-conversation").addEventListener("click", async () => {
  try {
    const data = await api("/api/conversations/new", { session });
    session = data.session;
  } catch {
    // The old conversation is still abandoned: a fresh id keeps the next
    // send on a history the engine has not grown long.
    session = SESSION + "-" + Date.now().toString(36);
  }
  conversation.replaceChildren();
  messages.clear();
  chips.clear();
  approvals.length = 0;
  showApproval();
  add("notice", "Started a new conversation.");
  $("input").focus();
});

$("approval-form").addEventListener("submit", (e) => {
  const id = $("approval").dataset.id;
  const approve = e.submitter?.value === "approve";
  api("/api/answer", { id, approve }).catch((err) => add("notice", err.message));
});
$("approval").addEventListener("cancel", (e) => e.preventDefault()); // Escape does not answer

$("setup-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const form = new FormData(e.target);
  $("setup-error").textContent = "";
  e.submitter.disabled = true;
  try {
    const data = await api("/api/model", Object.fromEntries(form));
    setModel(data.model);
    e.target.reset();
  } catch (err) {
    $("setup-error").textContent = err.message;
  } finally {
    e.submitter.disabled = false;
  }
});
$("free-detect").addEventListener("click", async () => {
  const endpoint = $("free-endpoint").value.trim();
  $("free-error").textContent = "";
  $("free-result").textContent = "";
  $("free-list").replaceChildren();
  try {
    const data = await api("/api/free-models", { endpoint });
    const cat = data.catalog;
    $("free-result").textContent =
      cat.free_count + " free of " + cat.models.length + " models at " + cat.endpoint +
      " (" + cat.kind + "). A listed free model can still be rate-limited; test before relying on it.";
    for (const m of cat.models) {
      const li = document.createElement("li");
      li.textContent = m.id + (m.free ? " — free" : " — not free");
      if (m.free) {
        const test = document.createElement("button");
        test.type = "button";
        test.textContent = "Test";
        test.addEventListener("click", async () => {
          $("free-result").textContent = "Testing " + m.id + "…";
          try {
            const r = (await api("/api/free-models/test", { endpoint, model: m.id })).test;
            $("free-result").textContent = r.ok
              ? m.id + " answered: " + (r.reply || "ok")
              : m.id + ": " + r.kind.replaceAll("_", " ") + " — " + r.detail;
          } catch (err) { $("free-result").textContent = err.message; }
        });
        li.append(" ", test);
        if (cat.kind === "openai-compatible") {
          const use = document.createElement("button");
          use.type = "button";
          use.textContent = "Use";
          use.addEventListener("click", () => {
            const form = $("setup-form");
            form.elements.endpoint.value = cat.endpoint;
            form.elements.model.value = m.id;
          });
          li.append(" ", use);
        }
      }
      $("free-list").append(li);
    }
    if (cat.kind === "llmgw-extension") {
      $("free-result").textContent +=
        " The extension catalog is detection/test only; to run the agent on a free model, point the endpoint above at your gateway's OpenAI-compatible address.";
    }
  } catch (err) {
    $("free-error").textContent = err.message;
  }
});

$("change-model").addEventListener("click", () => {
  location.hash = "#/";
  $("setup").hidden = false;
});

// --- Screens ----------------------------------------------------------------

const screens = ["conversation", "projects", "project", "readiness"];

// route shows the screen the address names. An address may also carry the
// run's token (#/projects?t=<token>); as at load, it is kept for the tab and
// taken out of the address bar.
function route() {
  const [hash, query = ""] = location.hash.replace(/^#/, "").split("?");
  const fresh = new URLSearchParams(query).get("t");
  if (fresh) {
    token = fresh;
    sessionStorage.setItem("facet-token", fresh);
    history.replaceState(null, "", location.pathname + (hash ? "#" + hash : ""));
  }
  let screen = "conversation";
  let slug = "";
  if (hash === "/projects") screen = "projects";
  else if (hash.startsWith("/projects/")) {
    screen = "project";
    try {
      slug = decodeURIComponent(hash.slice("/projects/".length));
    } catch {
      slug = "";
    }
  } else if (hash === "/readiness") screen = "readiness";
  for (const name of screens) $("view-" + name).hidden = name !== screen;
  $("footer").hidden = screen !== "conversation";
  const tab = screen === "project" ? "projects" : screen;
  document.querySelectorAll("nav a").forEach((a) => {
    if (a.dataset.view === tab) a.setAttribute("aria-current", "page");
    else a.removeAttribute("aria-current");
  });
  if (screen === "projects") loadProjects();
  if (screen === "project") loadProject(slug);
  if (screen === "readiness") loadReadiness();
}
window.addEventListener("hashchange", route);

// sheet shows a result in the shared dialog.
function sheet(title, ...body) {
  $("sheet-title").textContent = title;
  $("sheet-body").replaceChildren(...body);
  if (!$("sheet").open) $("sheet").showModal();
}

// --- Projects ---------------------------------------------------------------

const STAGES = [["brief", "Brief"], ["script", "Script"], ["voiceover", "Voice"], ["composition", "Edit"], ["review", "Review"], ["master", "Final"]];

function stageChips(stages) {
  return STAGES.map(([key, label]) => el("span", { class: "stage" + (stages?.[key] ? " done" : ""), text: label, title: stages?.[key] ? label + ": on disk" : label + ": nothing yet" }));
}

function projectHref(slug) {
  return "#/projects/" + encodeURIComponent(slug);
}

async function loadProjects() {
  $("projects-error").textContent = "";
  try {
    const data = await api("/api/projects");
    $("productions-root").textContent = data.productions_root || "the App's productions folder";
    const list = $("project-list");
    list.replaceChildren(...data.projects.map((p) => {
      const thumb = p.thumbnail_url
        ? el("img", { class: "thumb", src: mediaSrc(p.thumbnail_url), alt: "", loading: "lazy" })
        : el("div", { class: "thumb blank", text: p.name.slice(0, 1).toUpperCase() });
      return el("a", { class: "card", href: projectHref(p.slug) },
        thumb,
        el("strong", { text: p.name }),
        el("div", { class: "stages" }, ...stageChips(p.stages)),
        el("span", { class: "muted small", text: (p.in_workspace ? "" : "Opened folder · ") + "Changed " + when(p.last_modified) }));
    }));
    $("projects-empty").hidden = data.projects.length > 0;
  } catch (err) {
    $("projects-error").textContent = err.message;
  }
}

async function submitForm(form, action) {
  const error = form.querySelector(".error");
  const button = form.querySelector("button[type=submit]");
  error.textContent = "";
  button.disabled = true;
  try {
    await action(new FormData(form));
  } catch (err) {
    error.textContent = err.message;
  } finally {
    button.disabled = false;
  }
}

$("create-form").addEventListener("submit", (e) => {
  e.preventDefault();
  submitForm(e.target, async (form) => {
    const data = await api("/api/projects", { name: form.get("name") });
    e.target.reset();
    location.hash = projectHref(data.project.id);
  });
});

$("open-form").addEventListener("submit", (e) => {
  e.preventDefault();
  submitForm(e.target, async (form) => {
    const data = await api("/api/projects/open", { path: form.get("path") });
    e.target.reset();
    location.hash = projectHref(data.project.id);
  });
});
$("open-form").elements.path.placeholder = /Windows/.test(navigator.userAgent) ? "C:\\Users\\user\\Videos\\My film" : "/Users/you/Videos/My film";

// --- One project ------------------------------------------------------------

let shown = null; // the project on screen: { slug, data }

async function loadProject(slug, keepScroll) {
  const scroll = window.scrollY;
  if (!shown || shown.slug !== slug) {
    shown = { slug };
    $("p-body").hidden = true;
    // A new project starts the room fresh: no armed pin, no pending note.
    setArmed(false);
    room.pending = null;
    $("pin-form").hidden = true;
    resetScene3DReview();
  }
  $("p-crumb").textContent = slug;
  $("p-error").textContent = "";
  try {
    const data = await api("/api/projects/" + encodeURIComponent(slug));
    if (shown.slug !== slug) return; // the person moved on
    shown.data = data;
    renderProject(data);
    $("p-body").hidden = false;
    if (keepScroll) window.scrollTo(0, scroll);
  } catch (err) {
    $("p-error").textContent = err.message;
  }
}

function renderProject(data) {
  const p = data.project;
  $("p-crumb").textContent = p.name;
  $("p-name").textContent = p.name;
  $("p-path").textContent = p.path;
  $("p-stages").replaceChildren(...stageChips(p.stages));
  $("p-outside").hidden = data.in_workspace;

  const video = p.video_url || p.preview_video_url;
  $("p-player").hidden = !video;
  if (video) {
    const src = mediaSrc(video);
    if ($("p-video").getAttribute("src") !== src) $("p-video").setAttribute("src", src);
    if (p.thumbnail_url) $("p-video").setAttribute("poster", mediaSrc(p.thumbnail_url));
    else $("p-video").removeAttribute("poster");
    $("p-video-caption").textContent = (p.video_url ? "Final render: " : "Latest preview: ") + (p.video_path || p.preview_video_path).split("/").pop();
  } else {
    $("p-video").removeAttribute("src");
  }

  $("p-brief-block").hidden = !p.brief;
  $("p-brief").textContent = p.brief || "";
  renderScript(p);
  renderRenders(data);
  renderMedia(data);
  renderReview(data);
  renderReviewRoom(data);
  renderFiles(data);
}

function renderScript(p) {
  const beats = p.beats || [];
  $("p-script-block").hidden = !p.script && beats.length === 0;
  $("p-beats").hidden = beats.length === 0;
  $("p-beats").tBodies[0].replaceChildren(...beats.map((b) => el("tr", {},
    el("td", { text: b.index || "" }),
    el("td", { text: b.time_range || "" }),
    el("td", { text: b.title || "" }),
    el("td", { text: b.narration || b.visual || "" }))));
  $("p-script-details").hidden = !p.script;
  $("p-script-details").open = beats.length === 0;
  $("p-script").textContent = p.script || "";
}

function play(file) {
  $("p-player").hidden = false;
  $("p-video").setAttribute("src", mediaSrc(file.url));
  $("p-video").removeAttribute("poster");
  $("p-video-caption").textContent = "Playing: " + file.name;
  $("p-player").scrollIntoView({ block: "center" });
  $("p-video").play().catch(() => {});
}

function renderRenders(data) {
  $("p-renders").replaceChildren(...data.renders.map((file) => el("li", { class: "row" },
    el("span", { class: "grow" }, el("strong", { text: file.name }), " ", el("span", { class: "muted small", text: sizeText(file.size) + " · " + when(file.last_modified) })),
    el("button", { type: "button", class: "small secondary", text: "Play", onclick: () => play(file) }),
    el("button", { type: "button", class: "small secondary", text: "Inspect", onclick: () => inspect(file) }),
    el("button", { type: "button", class: "small", text: "Review", onclick: () => {
      $("review-render").value = file.relative_path;
      $("review-render").dispatchEvent(new Event("change"));
      $("review-block").scrollIntoView({ block: "start" });
    } }))));
  $("p-renders-empty").hidden = data.renders.length > 0;
}

function preview(file) {
  const src = mediaSrc(file.url);
  switch (kindOf(file.name)) {
    case "image":
      return el("img", { src, alt: file.name, loading: "lazy" });
    case "video":
      return el("video", { src, controls: true, preload: "metadata" });
    case "audio":
      return el("audio", { src, controls: true, preload: "none" });
  }
  return null;
}

function renderMedia(data) {
  const p = data.project;
  const files = [...(p.assets || []), ...(p.narration || [])];
  $("p-media").replaceChildren(...files.map((file) => el("div", { class: "tile" },
    preview(file),
    el("span", { class: "name", text: file.name, title: file.relative_path }),
    el("span", { class: "row-end" },
      el("span", { class: "muted small", text: sizeText(file.size) }),
      el("button", { type: "button", class: "small secondary", text: "Inspect", onclick: () => inspect(file) })))));
  $("p-media-empty").hidden = files.length > 0;
  $("import-hint").textContent = "Imported files go in the project's assets folder, under a safe name. Video, audio and images up to " + sizeText(data.max_upload) + " each.";
}

function renderFiles(data) {
  const files = data.files;
  $("p-files-block").hidden = files.length === 0;
  $("p-files").replaceChildren(...files.map((file) => {
    const kind = kindOf(file.name);
    return el("li", { class: "row" },
      kind === "image" ? el("img", { class: "mini", src: mediaSrc(file.url), alt: "", loading: "lazy" }) : null,
      el("span", { class: "grow" }, el("strong", { text: file.name }), " ", el("span", { class: "muted small", text: file.relative_path.split("/").slice(2).join("/") + " · " + sizeText(file.size) })),
      kind === "text" ? el("button", { type: "button", class: "small secondary", text: "View", onclick: () => viewText(file) }) : null,
      kind === "video" || kind === "audio" || kind === "image" ? el("button", { type: "button", class: "small secondary", text: "Inspect", onclick: () => inspect(file) }) : null);
  }));
}

// viewText shows a document from the project; fetched with the token as a
// header, so its address never needs it.
async function viewText(file) {
  sheet(file.name, el("p", { class: "muted", text: "Loading…" }));
  try {
    const response = await fetch(file.url, { headers: { "X-Facet-Token": token } });
    if (!response.ok) throw new Error((await response.json().catch(() => ({}))).error || response.statusText);
    sheet(file.name, el("pre", { class: "doc tall", text: await response.text() }));
  } catch (err) {
    sheet(file.name, el("p", { class: "error", text: err.message }));
  }
}

// --- Media import -----------------------------------------------------------

function upload(slug, file, ifExists, onProgress) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    const query = new URLSearchParams({ name: file.name });
    if (ifExists) query.set("if_exists", ifExists);
    xhr.open("POST", "/api/projects/" + encodeURIComponent(slug) + "/media?" + query);
    xhr.setRequestHeader("X-Facet-Token", token);
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.upload.onprogress = (e) => e.lengthComputable && onProgress(e.loaded / e.total);
    xhr.onload = () => {
      let data = {};
      try {
        data = JSON.parse(xhr.responseText);
      } catch {}
      if (xhr.status >= 200 && xhr.status < 300) return resolve(data);
      const err = new Error(data.error || xhr.statusText || "the import failed");
      err.status = xhr.status;
      reject(err);
    };
    xhr.onerror = () => reject(new Error("the file did not reach the App"));
    xhr.send(file);
  });
}

// askConflict asks what to do with a file whose name the project has:
// "replace", "keep" or "skip".
function askConflict(name) {
  return new Promise((resolve) => {
    const dialog = $("conflict");
    $("conflict-name").textContent = name;
    dialog.returnValue = "skip";
    dialog.addEventListener("close", () => resolve(dialog.returnValue || "skip"), { once: true });
    dialog.showModal();
  });
}

$("import-files").addEventListener("change", async (e) => {
  const files = [...e.target.files];
  e.target.value = "";
  if (!shown?.data || files.length === 0) return;
  const slug = shown.slug;
  const limit = shown.data.max_upload;
  const progress = $("import-progress");
  for (const file of files) {
    const status = el("span", { class: "muted small", text: "waiting" });
    const row = el("li", { class: "row" }, el("span", { class: "grow", text: file.name }), status);
    progress.append(row);
    if (file.size > limit) {
      status.textContent = "larger than the " + sizeText(limit) + " limit; not imported";
      status.className = "error small";
      continue;
    }
    let choice = "";
    for (;;) {
      try {
        const data = await upload(slug, file, choice, (share) => (status.textContent = Math.round(share * 100) + "%"));
        status.textContent = (data.imported.replaced ? "replaced " : "imported as ") + data.imported.name;
        break;
      } catch (err) {
        if (err.status === 409 && !choice) {
          choice = await askConflict(file.name);
          if (choice !== "skip") continue;
          status.textContent = "skipped";
        } else {
          status.textContent = err.message;
          status.className = "error small";
        }
        break;
      }
    }
  }
  // A long import may end after the person has opened another project;
  // only the project it was for is reloaded.
  if (shown?.slug === slug) await loadProject(slug, true);
  setTimeout(() => progress.replaceChildren(), 8000);
});

// --- Inspection -------------------------------------------------------------

function factsTable(rows) {
  return el("table", { class: "facts" }, el("tbody", {}, ...rows.filter(([, value]) => value).map(([label, value]) => el("tr", {}, el("th", { text: label }), el("td", { text: value })))));
}

function probeFacts(result, warnings) {
  const format = result.format || {};
  const video = result.video;
  const audio = (result.audio_streams || [])[0];
  const fps = video?.fps ? Math.round(video.fps * 100) / 100 + " fps" : "";
  return [
    factsTable([
      ["Length", format.duration > 0 ? format.duration.toFixed(2) + " s" : ""],
      ["Size", sizeText(format.size)],
      ["Container", format.format_long_name || format.format_name],
      ["Video", video ? [video.codec, video.width && video.width + " × " + video.height, fps, video.pixel_format].filter(Boolean).join(", ") : "none"],
      ["Audio", audio ? [audio.codec, audio.sample_rate && audio.sample_rate + " Hz", audio.channel_layout || (audio.channels && audio.channels + " channels")].filter(Boolean).join(", ") : "none"],
      ["SHA-256", result.sha256],
    ]),
    (warnings || []).length ? el("p", { class: "muted small", text: "Notes: " + warnings.join("; ") }) : null,
    el("details", {}, el("summary", { text: "Everything media_probe reported" }), el("pre", { class: "doc tall", text: JSON.stringify(result, null, 2) })),
  ].filter(Boolean);
}

async function inspect(file) {
  const title = "Inspect " + file.name;
  sheet(title, el("p", { class: "muted", text: "Inspecting with media_probe…" }));
  try {
    const envelope = await api("/api/probe", { ref: file.relative_path });
    if (!envelope.ok) sheet(title, el("p", { class: "error", text: envelope.error?.message || "media_probe could not inspect the file" }));
    else sheet(title, ...probeFacts(envelope.result, envelope.warnings));
  } catch (err) {
    sheet(title, el("p", { class: "error", text: err.message }));
  }
}

// --- Review and decision ----------------------------------------------------

const GATES = { profile: "Size and frame rate", duration: "Length", video_codec: "Video codec", pixel_format: "Pixel format", audio: "Sound", content: "Picture content" };

function verdict(status) {
  const words = { pass: "Passed", warn: "Passed with notes", fail: "Failed", assumed: "Not checked", unknown: "Unknown" };
  return el("span", { class: "verdict " + (status || "unknown"), text: words[status] || status || "Unknown" });
}

function frameStrip(frames, caption) {
  return el("div", { class: "frames" }, ...frames.map((frame) => el("figure", {},
    el("img", { src: mediaSrc(frame.url), alt: caption(frame), loading: "lazy" }),
    el("figcaption", { text: caption(frame) }))));
}

function renderReport(data) {
  const report = data.project.review_report;
  const kept = [...(data.project.review_frames || []), ...(data.project.qa_frames || [])];
  const keptFrames = kept.length
    ? el("details", {}, el("summary", { text: "Frames kept for review (" + kept.length + ")" }), frameStrip(kept, (frame) => frame.name))
    : null;
  const box = $("p-report");
  if (!report) {
    fill(box, el("p", { class: "muted small", text: "No technical review yet." }), keptFrames);
    return;
  }
  const gates = Array.isArray(report.gates) ? report.gates.filter((gate) => gate && typeof gate === "object") : [];
  const samples = data.review?.samples || [];
  fill(box,
    el("p", {}, el("strong", { text: "Latest technical review " }), verdict(report.status),
      data.review?.file ? el("span", { class: "muted small", text: " of " + data.review.file }) : null),
    gates.length ? el("table", { class: "gates" },
      el("thead", {}, el("tr", {}, el("th", { text: "Check" }), el("th", { text: "Result" }), el("th", { text: "Detail" }))),
      el("tbody", {}, ...gates.map((gate) => el("tr", {},
        el("td", { text: GATES[gate.name] || gate.name }),
        el("td", {}, verdict(gate.status)),
        el("td", { class: "muted small", text: gate.message || "" }))))) : null,
    samples.length ? frameStrip(samples, (sample) => sample.timestamp.toFixed(1) + " s") : null,
    keptFrames);
}

function renderDecision(data) {
  const decision = data.project.decision;
  const box = $("p-decision");
  if (!decision) {
    box.replaceChildren(el("p", { class: "muted small", text: "No decision recorded yet." }));
    return;
  }
  // Only a record this App sealed is the person's decision: the agent can
  // write files in a project, including a decision record.
  if (!decision.sealed) {
    box.replaceChildren(el("p", { class: "error small", text: "This project has a decision file (" + decision.decision + ", " +
      decision.artifact + ") that this App did not record: another program, or the agent, wrote it. It is not your decision; record your own below." }));
    return;
  }
  box.replaceChildren(el("div", { class: "decision " + decision.decision },
    el("p", {}, el("strong", { text: decision.decision === "accepted" ? "Accepted" : "Rejected" }),
      el("span", { class: "muted small", text: " · " + decision.artifact + " · " + when(decision.decided_at) })),
    decision.note ? el("p", { text: "“" + decision.note + "”" }) : null,
    el("p", { class: "muted small", text: "SHA-256 " + decision.sha256.slice(0, 16) + "… · " + sizeText(decision.size) + " · " +
      (decision.current ? "the file is unchanged since." : "the file has changed since, or is gone: this decision is about other bytes.") })));
}

function renderReview(data) {
  const select = $("review-render");
  const previous = select.value;
  select.replaceChildren(...data.renders.map((file) => el("option", { value: file.relative_path, text: file.name })));
  const preferred = [previous, data.review?.file && data.ref + "/" + data.review.file, data.project.video_path].find((ref) => ref && data.renders.some((file) => file.relative_path === ref));
  if (preferred) select.value = preferred;
  $("review-none").hidden = data.renders.length > 0;
  $("review-tools").hidden = data.renders.length === 0;
  renderReport(data);
  renderDecision(data);
}

function applyPreset(form) {
  const [width, height, fps] = (form.elements.preset.value || "").split("x");
  if (!width) return;
  form.elements.width.value = width;
  form.elements.height.value = height;
  form.elements.fps.value = fps;
}
applyPreset($("review-form"));
$("review-form").elements.preset.addEventListener("change", () => applyPreset($("review-form")));
for (const name of ["width", "height", "fps"]) {
  $("review-form").elements[name].addEventListener("input", () => ($("review-form").elements.preset.value = ""));
}

$("review-form").addEventListener("submit", (e) => {
  e.preventDefault();
  const button = e.submitter;
  submitForm(e.target, async (form) => {
    const body = { ref: $("review-render").value, audio: form.get("audio") === "on" };
    for (const key of ["width", "height", "audio_sample_rate", "audio_channels"]) if (form.get(key)) body[key] = parseInt(form.get(key), 10);
    for (const key of ["fps", "duration", "duration_tolerance"]) if (form.get(key)) body[key] = parseFloat(form.get(key));
    for (const key of ["video_codec", "pixel_format", "audio_codec"]) if (form.get(key).trim()) body[key] = form.get(key).trim();
    button.textContent = "Reviewing…";
    try {
      const result = await api("/api/review", body);
      await loadProject(shown.slug, true);
      if (!result.envelope.ok) throw new Error("The review could not finish: " + (result.envelope.error?.message || "output_review failed"));
    } finally {
      button.textContent = "Run technical review";
    }
  });
});

$("decision-form").addEventListener("submit", (e) => {
  e.preventDefault();
  submitForm(e.target, async (form) => {
    const decision = form.get("decision");
    const note = (form.get("note") || "").trim();
    if (decision === "reject" && !note) throw new Error("Say what must change before you reject the render.");
    await api("/api/decision", { ref: $("review-render").value, decision, note });
    e.target.reset();
    await loadProject(shown.slug, true);
  });
});

// --- Review Room -----------------------------------------------------------
// Frame-pinned point-to-edit pins, A/B take comparison, and the live recipe
// knob drawer. The room works on the render the review form has selected;
// pins go to the agent through the window's own API, and a slice preview
// runs video_trimmer directly, without spending an LLM turn.

const room = {
  armed: false,
  drag: null,
  pending: null, // { x, y, w, h, timestamp_sec, frame, aspect }
  takes: [],
  winner: null,
  compareMode: "side",
  knobPane: null,
  knobParams: null,
  knobTimer: null,
};

function roomRef() {
  return $("review-render").value;
}

function roomFps() {
  const fps = parseFloat($("room-fps").value);
  return fps > 0 && isFinite(fps) ? fps : 30;
}

function aspectOf(video) {
  const gcd = (a, b) => (b ? gcd(b, a % b) : a);
  const w = video.videoWidth || 16;
  const h = video.videoHeight || 9;
  const d = gcd(w, h) || 1;
  return (w / d) + ":" + (h / d);
}

function updateFrameTime() {
  const video = $("p-video");
  if (!video.duration) {
    $("frame-time").textContent = "";
    return;
  }
  const t = video.currentTime;
  $("frame-time").textContent = t.toFixed(2) + " s · frame " + Math.round(t * roomFps());
}

function stepFrame(dir) {
  const video = $("p-video");
  if (!video.duration) return;
  video.pause();
  const fps = roomFps();
  video.currentTime = Math.min(Math.max(video.currentTime + dir / fps, 0), video.duration);
}

$("frame-prev").addEventListener("click", () => stepFrame(-1));
$("frame-next").addEventListener("click", () => stepFrame(1));
$("p-video").addEventListener("timeupdate", updateFrameTime);
$("p-video").addEventListener("seeked", updateFrameTime);
$("p-video").addEventListener("loadedmetadata", updateFrameTime);

// contentRect is the video picture inside its element: the element may
// letterbox, so a click's position is measured against the picture, not the
// element.
function contentRect(video) {
  const rect = video.getBoundingClientRect();
  const vw = video.videoWidth;
  const vh = video.videoHeight;
  if (!vw || !vh) return rect;
  const scale = Math.min(rect.width / vw, rect.height / vh);
  const width = vw * scale;
  const height = vh * scale;
  return {
    left: rect.left + (rect.width - width) / 2,
    top: rect.top + (rect.height - height) / 2,
    width,
    height,
  };
}

function toNormalized(event) {
  const rect = contentRect($("p-video"));
  return {
    x: Math.min(Math.max((event.clientX - rect.left) / rect.width, 0), 1),
    y: Math.min(Math.max((event.clientY - rect.top) / rect.height, 0), 1),
  };
}

function setPinBox(region) {
  const wrap = $("video-wrap").getBoundingClientRect();
  const content = contentRect($("p-video"));
  const box = $("pin-box");
  box.hidden = false;
  box.style.left = (content.left - wrap.left + region.x * content.width) + "px";
  box.style.top = (content.top - wrap.top + region.y * content.height) + "px";
  box.style.width = Math.max(region.w * content.width, 2) + "px";
  box.style.height = Math.max(region.h * content.height, 2) + "px";
}

function setArmed(armed) {
  room.armed = armed;
  $("pin-layer").classList.toggle("armed", armed);
  $("pin-hint").hidden = !armed;
  $("pin-arm").textContent = armed ? "Cancel pinning" : "Pin a frame";
  if (armed) {
    $("p-video").pause();
    $("pin-form").hidden = true;
    $("pin-status").textContent = "";
  } else {
    $("pin-box").hidden = true;
    room.drag = null;
  }
}

$("pin-arm").addEventListener("click", () => setArmed(!room.armed));

$("pin-layer").addEventListener("pointerdown", (e) => {
  if (!room.armed) return;
  e.preventDefault();
  $("p-video").pause();
  const at = toNormalized(e);
  room.drag = { x0: at.x, y0: at.y, x1: at.x, y1: at.y };
  $("pin-layer").setPointerCapture(e.pointerId);
  setPinBox({ x: at.x, y: at.y, w: 0, h: 0 });
});

$("pin-layer").addEventListener("pointermove", (e) => {
  if (!room.drag) return;
  const at = toNormalized(e);
  room.drag.x1 = at.x;
  room.drag.y1 = at.y;
  setPinBox({
    x: Math.min(room.drag.x0, room.drag.x1),
    y: Math.min(room.drag.y0, room.drag.y1),
    w: Math.abs(room.drag.x1 - room.drag.x0),
    h: Math.abs(room.drag.y1 - room.drag.y0),
  });
});

$("pin-layer").addEventListener("pointerup", (e) => {
  if (!room.drag) return;
  const at = toNormalized(e);
  const x = Math.min(room.drag.x0, at.x);
  const y = Math.min(room.drag.y0, at.y);
  const w = Math.abs(at.x - room.drag.x0);
  const h = Math.abs(at.y - room.drag.y0);
  room.drag = null;
  const video = $("p-video");
  // A click is a point pin; a drag is a box pin.
  const region = w < 0.005 && h < 0.005
    ? { x: at.x, y: at.y, w: 0, h: 0 }
    : { x, y, w, h };
  room.pending = {
    ...region,
    timestamp_sec: video.currentTime,
    frame: Math.round(video.currentTime * roomFps()),
    aspect: aspectOf(video),
  };
  setPinBox(region);
  $("pin-where").textContent = region.w === 0
    ? "At " + room.pending.timestamp_sec.toFixed(2) + " s (frame " + room.pending.frame + ", " + room.pending.aspect +
      ") — point x=" + region.x.toFixed(2) + ", y=" + region.y.toFixed(2) + "."
    : "At " + room.pending.timestamp_sec.toFixed(2) + " s (frame " + room.pending.frame + ", " + room.pending.aspect +
      ") — region x=" + region.x.toFixed(2) + ", y=" + region.y.toFixed(2) + ", w=" + region.w.toFixed(2) + ", h=" + region.h.toFixed(2) + ".";
  $("pin-form").hidden = false;
  $("pin-error").textContent = "";
  $("pin-note").value = "";
  $("pin-note").focus();
  setArmed(false);
  setPinBox(region);
});

$("pin-cancel").addEventListener("click", () => {
  room.pending = null;
  $("pin-form").hidden = true;
  $("pin-box").hidden = true;
});

// captureCrop draws the current frame into a canvas, crops the pin's
// region (a window around a point pin), and annotates it: a red box around
// the region and a crosshair on the point, so the crop shows exactly what
// the person meant.
function captureCrop(region) {
  const video = $("p-video");
  const vw = video.videoWidth;
  const vh = video.videoHeight;
  let sx;
  let sy;
  let sw;
  let sh;
  if (region.w === 0) {
    sw = Math.max(Math.round(vw * 0.25), 8);
    sh = Math.max(Math.round(vh * 0.25), 8);
    sx = Math.min(Math.max(Math.round(region.x * vw - sw / 2), 0), vw - sw);
    sy = Math.min(Math.max(Math.round(region.y * vh - sh / 2), 0), vh - sh);
  } else {
    sx = Math.round(region.x * vw);
    sy = Math.round(region.y * vh);
    sw = Math.max(Math.round(region.w * vw), 8);
    sh = Math.max(Math.round(region.h * vh), 8);
    sw = Math.min(sw, vw - sx);
    sh = Math.min(sh, vh - sy);
  }
  const canvas = document.createElement("canvas");
  canvas.width = Math.min(sw, 640);
  canvas.height = Math.min(sh, 640);
  const ctx = canvas.getContext("2d");
  ctx.drawImage(video, sx, sy, sw, sh, 0, 0, canvas.width, canvas.height);
  const scaleX = canvas.width / sw;
  const scaleY = canvas.height / sh;
  ctx.strokeStyle = "#dc2626";
  ctx.lineWidth = 3;
  if (region.w === 0) {
    const px = (region.x * vw - sx) * scaleX;
    const py = (region.y * vh - sy) * scaleY;
    ctx.beginPath();
    ctx.moveTo(px - 14, py);
    ctx.lineTo(px + 14, py);
    ctx.moveTo(px, py - 14);
    ctx.lineTo(px, py + 14);
    ctx.stroke();
    ctx.strokeRect(px - 10, py - 10, 20, 20);
  } else {
    ctx.strokeRect(
      (region.x * vw - sx) * scaleX,
      (region.y * vh - sy) * scaleY,
      region.w * vw * scaleX,
      region.h * vh * scaleY);
  }
  return canvas.toDataURL("image/png");
}

$("pin-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  if (!room.pending) return;
  const note = $("pin-note").value.trim();
  if (!note) {
    $("pin-error").textContent = "Say what should change before saving the pin.";
    return;
  }
  $("pin-error").textContent = "";
  $("pin-status").textContent = "Saving…";
  $("pin-save").disabled = true;
  try {
    const body = { ...room.pending, ref: roomRef(), note, crop: captureCrop(room.pending), session };
    const data = await api("/api/projects/" + encodeURIComponent(shown.slug) + "/pins", body);
    $("pin-status").textContent = data.sent_to_kernel
      ? "Pin saved and sent to the agent."
      : "Pin saved. No model is running, so the agent has not heard it yet — it is kept in review/pins/.";
    room.pending = null;
    $("pin-form").hidden = true;
    $("pin-box").hidden = true;
    const pins = await api("/api/projects/" + encodeURIComponent(shown.slug) + "/pins");
    renderPins(pins.pins || []);
  } catch (err) {
    $("pin-error").textContent = err.message;
  } finally {
    $("pin-save").disabled = false;
  }
});

function renderPins(pins) {
  $("room-pins").replaceChildren(...pins.map((pin) => el("li", { class: "row" },
    pin.url ? el("img", { class: "pin-crop", src: mediaSrc(pin.url), alt: "Crop of the pinned frame", loading: "lazy" }) : null,
    el("span", { class: "grow" },
      el("strong", { text: pin.timestamp_sec.toFixed(2) + " s · frame " + pin.frame + " · " + pin.aspect }),
      el("span", { class: "muted small", text: " — “" + pin.note + "”" })),
    el("button", { type: "button", class: "small secondary", text: "Go to frame", onclick: () => {
      const video = $("p-video");
      video.currentTime = pin.timestamp_sec;
      $("p-player").scrollIntoView({ block: "center" });
      video.pause();
    } }))));
  $("room-pins-empty").hidden = pins.length > 0;
}

// --- A/B takes ---------------------------------------------------------------

function takeVideos() {
  return [$("take-a-video"), $("take-b-video"), $("wipe-a-video"), $("wipe-b-video")];
}

function setTakeVideos() {
  const a = room.takes.find((t) => t.id === $("take-a").value);
  const b = room.takes.find((t) => t.id === $("take-b").value);
  const time = $("take-a-video").currentTime || 0;
  for (const [video, take, caption] of [[$("take-a-video"), a, "take-a-caption"], [$("wipe-a-video"), a, null], [$("take-b-video"), b, "take-b-caption"], [$("wipe-b-video"), b, null]]) {
    if (!take) continue;
    const src = mediaSrc(take.url);
    if (video.getAttribute("src") !== src) video.setAttribute("src", src);
    video.currentTime = time;
    if (caption) $(caption).textContent = take.id + (take.recipe ? " · " + take.recipe : "");
  }
}

function renderTakes(data) {
  room.takes = data.takes || [];
  room.winner = data.winner || null;
  $("room-takes-empty").hidden = room.takes.length > 0;
  $("room-takes").hidden = room.takes.length === 0;
  if (room.takes.length === 0) return;
  const previousA = $("take-a").value;
  const previousB = $("take-b").value;
  for (const select of [$("take-a"), $("take-b")]) {
    select.replaceChildren(...room.takes.map((take) => el("option", { value: take.id, text: take.id })));
  }
  $("take-a").value = room.takes.some((t) => t.id === previousA) ? previousA : room.takes[0].id;
  $("take-b").value = room.takes.some((t) => t.id === previousB) ? previousB : (room.takes[1] || room.takes[0]).id;
  setTakeVideos();
  renderWinner();
  $("room-takes-list").replaceChildren(...room.takes.map((take) => el("li", { class: "row" },
    el("span", { class: "grow" },
      el("strong", { text: take.id }),
      el("span", { class: "muted small", text: (take.recipe ? " · " + take.recipe : "") + (take.qa?.review_status ? " · QA " + take.qa.review_status : "") + " · " + sizeText(take.size) }),
      room.winner?.take === take.id ? el("span", { class: "verdict pass", text: "Winner" }) : null),
    el("button", { type: "button", class: "small", text: room.winner?.take === take.id ? "Winner" : "Choose winner", disabled: room.winner?.take === take.id, onclick: () => chooseWinner(take.id) }))));
}

function renderWinner() {
  $("room-winner").textContent = room.winner
    ? "Winner: " + room.winner.take + (room.winner.decided_at ? " · chosen " + when(room.winner.decided_at) : "") + "."
    : "No winner chosen yet.";
}

async function chooseWinner(id) {
  try {
    const data = await api("/api/projects/" + encodeURIComponent(shown.slug) + "/takes/winner", { take: id });
    room.winner = data.winner;
    renderWinner();
    renderTakes({ takes: room.takes, winner: room.winner });
  } catch (err) {
    $("room-winner").textContent = err.message;
  }
}

$("take-a").addEventListener("change", setTakeVideos);
$("take-b").addEventListener("change", setTakeVideos);

function setCompareMode(mode) {
  room.compareMode = mode;
  $("compare-mode-side").setAttribute("aria-pressed", String(mode === "side"));
  $("compare-mode-wipe").setAttribute("aria-pressed", String(mode === "wipe"));
  $("compare-side").hidden = mode !== "side";
  $("compare-wipe").hidden = mode !== "wipe";
  // Carry the playhead across modes.
  const oldA = mode === "side" ? $("wipe-a-video") : $("take-a-video");
  const oldB = mode === "side" ? $("wipe-b-video") : $("take-b-video");
  const newA = mode === "side" ? $("take-a-video") : $("wipe-a-video");
  const newB = mode === "side" ? $("take-b-video") : $("wipe-b-video");
  if (isFinite(oldA.currentTime)) newA.currentTime = oldA.currentTime;
  if (isFinite(oldB.currentTime)) newB.currentTime = oldB.currentTime;
  // Only the visible pair ever plays: pause the pair the switch just hid,
  // so its audio does not double the visible pair's.
  const hiddenA = mode === "side" ? $("wipe-a-video") : $("take-a-video");
  const hiddenB = mode === "side" ? $("wipe-b-video") : $("take-b-video");
  hiddenA.pause();
  hiddenB.pause();
}
$("compare-mode-side").addEventListener("click", () => setCompareMode("side"));
$("compare-mode-wipe").addEventListener("click", () => setCompareMode("wipe"));
$("wipe-slider").addEventListener("input", (e) => {
  $("wipe-b-video").style.clipPath = "inset(0 0 0 " + e.target.value + "%)";
});

$("compare-play").addEventListener("click", () => {
  // Play only the visible pair: the hidden pair's audio would double it.
  const active = room.compareMode === "wipe"
    ? [$("wipe-a-video"), $("wipe-b-video")]
    : [$("take-a-video"), $("take-b-video")];
  for (const video of active) video.play().catch(() => {});
});
$("compare-pause").addEventListener("click", () => {
  for (const video of takeVideos()) video.pause();
});

// Keep a take pair in step: when A drifts from B, B jumps to A.
function syncPair(a, b) {
  a.addEventListener("timeupdate", () => {
    if (!a.paused && Math.abs(a.currentTime - b.currentTime) > 0.25) b.currentTime = a.currentTime;
  });
}
syncPair($("take-a-video"), $("take-b-video"));
syncPair($("wipe-a-video"), $("wipe-b-video"));

// --- Recipe knobs ------------------------------------------------------------

function buildKnobs(data) {
  if (room.knobPane) {
    room.knobPane.dispose();
    room.knobPane = null;
  }
  room.knobParams = null;
  const schema = data.props_schema || {};
  const properties = schema.properties || {};
  const values = data.knob_values || {};
  $("knobs-note").textContent = data.props_custom
    ? "Knobs from this project's recipe (props.schema.json)."
    : "This project has no recipe schema, so the standard knobs are shown.";
  if (!window.Tweakpane) {
    $("knobs-note").textContent += " The knob drawer did not load.";
    return;
  }
  const params = { ...values };
  room.knobParams = params;
  const pane = new window.Tweakpane.Pane({ container: $("knobs-pane"), title: "Recipe knobs" });
  room.knobPane = pane;
  for (const [key, spec] of Object.entries(properties)) {
    if (!spec || typeof spec !== "object") continue;
    if (!(key in params) && spec.default !== undefined) params[key] = spec.default;
    let binding = null;
    if (spec.type === "number" || spec.type === "integer") {
      binding = pane.addBinding(params, key, {
        label: spec.title || key,
        min: spec.minimum,
        max: spec.maximum,
        step: spec.type === "integer" ? 1 : 0.01,
      });
    } else if (spec.type === "string" && Array.isArray(spec.enum)) {
      const options = {};
      for (const option of spec.enum) options[option] = option;
      binding = pane.addBinding(params, key, { label: spec.title || key, options });
    } else if (spec.type === "boolean") {
      binding = pane.addBinding(params, key, { label: spec.title || key });
    }
    if (!binding) continue;
    binding.element?.setAttribute("data-knob", key);
    binding.on("change", scheduleKnobSave);
  }
  pane.addButton({ title: "Preview 3s slice" }).on("click", previewSlice);
}

function scheduleKnobSave() {
  $("knobs-status").textContent = "";
  clearTimeout(room.knobTimer);
  room.knobTimer = setTimeout(async () => {
    try {
      const data = await api("/api/projects/" + encodeURIComponent(shown.slug) + "/knobs", { values: room.knobParams });
      room.knobParams = { ...data.values };
      $("knobs-status").textContent = "Saved.";
    } catch (err) {
      $("knobs-status").textContent = err.message;
    }
  }, 500);
}

// previewSlice cuts three seconds around the current frame with
// video_trimmer, directly through the window's API — no agent turn.
async function previewSlice() {
  const video = $("p-video");
  if (!video.duration) {
    $("slice-status").textContent = "Play a render first, then preview a slice of it.";
    return;
  }
  const to = Math.min(video.duration, video.currentTime + 1.5);
  const from = Math.max(0, to - 3);
  if (to - from < 0.5) {
    $("slice-status").textContent = "Too close to the end for a 3-second slice.";
    return;
  }
  $("slice-status").textContent = "Cutting a slice…";
  try {
    const data = await api("/api/projects/" + encodeURIComponent(shown.slug) + "/preview-slice", { ref: roomRef(), from, to });
    if (!data.envelope?.ok) {
      throw new Error("The slice could not be cut: " + (data.envelope?.error?.message || "video_trimmer failed"));
    }
    const slice = data.slice;
    $("slice-video").setAttribute("src", mediaSrc(slice.url));
    $("slice-video").hidden = false;
    $("slice-status").textContent = "Slice " + from.toFixed(2) + "–" + to.toFixed(2) + " s — cut with video_trimmer, no agent turn used.";
    $("slice-video").play().catch(() => {});
  } catch (err) {
    $("slice-status").textContent = err.message;
  }
}

function renderReviewRoom(data) {
  renderPins(data.pins || []);
  renderTakes(data);
  buildKnobs(data);
}

// --- 3D player review --------------------------------------------------------

const scene3d = { jobs: new Map(), busy: false };
const s3dActionButtons = ["s3d-inspect", "s3d-preview", "s3d-diff", "s3d-range", "s3d-resume"];

function resetScene3DReview() {
  scene3d.jobs.clear();
  scene3d.busy = false;
  for (const id of s3dActionButtons) $(id).disabled = false;
  $("s3d-status").textContent = "";
  $("s3d-error").textContent = "";
  $("s3d-result").replaceChildren();
  $("s3d-components-wrap").hidden = true;
  $("s3d-components").tBodies[0].replaceChildren();
  $("s3d-jobs-wrap").hidden = true;
  $("s3d-jobs").replaceChildren();
  $("s3d-json-details").hidden = true;
  $("s3d-json").textContent = "";
  $("s3d-output-wrap").hidden = true;
  $("s3d-caption").textContent = "";
  $("s3d-video").removeAttribute("src");
}

function setScene3DBusy(busy) {
  scene3d.busy = busy;
  for (const id of s3dActionButtons) $(id).disabled = busy;
}

function s3dInteger(id, label, min) {
  const raw = $(id).value.trim();
  if (raw === "") return undefined;
  if (!/^-?\d+$/.test(raw)) throw new Error(label + " must be a whole number.");
  const value = Number(raw);
  if (value < min) throw new Error(label + " must be at least " + min + ".");
  return value;
}

function scene3dRequest(operation) {
  const body = { operation };
  if (operation !== "cancel" && operation !== "resume") {
    const scene = $("s3d-scene").value.trim();
    if (!scene) throw new Error("Enter the scene path inside this project.");
    body.scene_path = scene;
    const shot = $("s3d-shot").value.trim();
    if (shot) body.shot_id = shot;
    const seed = $("s3d-seed").value.trim();
    if (seed) body.seed = seed;
    const width = s3dInteger("s3d-width", "Width", 2);
    const height = s3dInteger("s3d-height", "Height", 2);
    const settings = {};
    if (width !== undefined) settings.width = width;
    if (height !== undefined) settings.height = height;
    if (Object.keys(settings).length) body.settings = settings;
    const color = $("s3d-team-color").value.trim();
    if (color) {
      if (!/^#[0-9a-fA-F]{6}$/.test(color)) throw new Error("Team colour must be #rrggbb.");
      body.team_colors = { hero: color };
    }
    if (operation === "preview" || operation === "frame_range") {
      const output = $("s3d-output").value.trim();
      if (output) body.output_path = output;
    }
    if (operation === "frame_range") {
      const from = s3dInteger("s3d-from", "From frame", 0);
      const to = s3dInteger("s3d-to", "To frame", 0);
      const chunk = s3dInteger("s3d-chunk", "Chunk size", 1);
      if (from !== undefined) body.from_frame = from;
      if (to !== undefined) body.to_frame = to;
      if (chunk !== undefined) body.chunk_size = chunk;
      if (from !== undefined && to !== undefined && from > to) throw new Error("From frame must not be after To frame.");
    }
  }
  const job = $("s3d-job").value.trim();
  if ((operation === "cancel" || operation === "resume") && !job) {
    throw new Error("Enter the job ID to " + operation + ".");
  }
  if (job) body.job_id = job;
  return body;
}

function s3dFactsTable(rows) {
  const visible = rows.filter(([, value]) => value !== undefined && value !== null && value !== "");
  if (visible.length === 0) return null;
  return el("table", { class: "facts" }, el("tbody", {},
    ...visible.map(([label, value]) => el("tr", {},
      el("th", { text: label }),
      el("td", { text: String(value) })))));
}

function s3dJoinChunks(chunks) {
  if (!Array.isArray(chunks)) return "";
  return chunks.length ? chunks.join(", ") : "none";
}

function renderScene3DJobs() {
  const jobs = [...scene3d.jobs.values()];
  $("s3d-jobs-wrap").hidden = jobs.length === 0;
  $("s3d-jobs").replaceChildren(...jobs.map((job) => {
    const parts = [job.operation || "", job.status || ""];
    if (job.total_frames !== undefined) parts.push(job.total_frames + " frames");
    if (job.chunk_count !== undefined) parts.push(job.chunk_count + " chunks");
    if (job.completed_chunks) parts.push("completed [" + s3dJoinChunks(job.completed_chunks) + "]");
    if (job.output) parts.push(job.output);
    if (job.cancelled) parts.push("cancelled");
    if (job.output_preserved) parts.push("last good output preserved");
    if (job.already_completed) parts.push("already completed");
    return el("li", { class: "row" },
      el("span", { class: "grow" },
        el("strong", { text: job.job_id }),
        el("span", { class: "muted small", text: " — " + parts.filter(Boolean).join(" · ") })),
      el("button", { type: "button", class: "small secondary", text: "Use job ID", onclick: () => {
        $("s3d-job").value = job.job_id;
      } }));
  }));
}

function renderScene3DResponse(data, label) {
  const envelope = data.envelope || {};
  if (!envelope.ok) {
    const error = envelope.error || {};
    const code = error.code ? " (" + error.code + ")" : "";
    $("s3d-error").textContent = (error.message || "scene3d_review failed") + code;
    $("s3d-status").textContent = label + " did not complete.";
    $("s3d-json-details").hidden = false;
    $("s3d-json").textContent = JSON.stringify(data, null, 2);
    return;
  }
  $("s3d-error").textContent = "";
  const result = envelope.result || {};
  const output = data.output || {};
  const operation = output.operation || result.operation || "";
  const status = output.status || result.status || "";

  const rows = [
    ["Operation", operation],
    ["Status", status],
    ["Engine", result.engine_version],
    ["Seed", result.seed],
    ["Scene", result.scene_id],
    ["Shot", result.shot_id],
    ["Job", output.job_id || result.job_id],
    ["Cache", result.cache_hits !== undefined
      ? result.cache_hits + " hits, " + result.cache_misses + " misses"
      : (result.warm_cache_hits !== undefined
        ? "warm " + result.warm_cache_hits + " hits / " + result.warm_cache_misses + " misses · clean " + result.clean_cache_hits + " hits / " + result.clean_cache_misses + " misses"
        : "")],
    ["All hit", result.all_hit === undefined ? "" : result.all_hit ? "yes" : "no"],
    ["Stale components", result.stale_components],
    ["Picture identical", result.identical === undefined ? "" : result.identical ? "yes" : "no"],
    ["Frame hashes match", result.frame_hashes_match === undefined ? "" : result.frame_hashes_match ? "yes" : "no"],
    ["Differing frames", result.differing_frames],
    ["Audio identical", result.audio_identical === undefined ? "" : result.audio_identical ? "yes" : "no"],
    ["Audio MD5", result.audio_md5],
    ["Output", output.file || result.output_path || result.output],
    ["Output SHA-256", output.sha256 || result.output_sha256],
    ["Frames", result.output_frames !== undefined
      ? result.output_frames + (result.width && result.height ? " at " + result.width + "×" + result.height + " @ " + result.fps + " fps" : "")
      : ""],
    ["Total frames", result.total_frames],
    ["Chunk size", result.chunk_size],
    ["Chunk count", result.chunk_count],
    ["Completed chunks", result.completed_chunks ? s3dJoinChunks(result.completed_chunks) : ""],
    ["Cancelled", result.cancelled || output.cancelled ? "yes" : ""],
    ["Last good output preserved", result.output_preserved || output.output_preserved ? "yes" : ""],
    ["Already completed", result.already_completed || output.already_completed ? "yes" : ""],
    ["Target output", result.target_output],
    ["Last good output", result.last_good_output],
  ];
  const table = s3dFactsTable(rows);
  const warnings = Array.isArray(envelope.warnings) && envelope.warnings.length
    ? el("p", { class: "muted small", text: "Warnings: " + envelope.warnings.join("; ") })
    : null;
  fill($("s3d-result"), table, warnings);

  const components = Array.isArray(result.components) ? result.components : [];
  $("s3d-components-wrap").hidden = components.length === 0;
  $("s3d-components").tBodies[0].replaceChildren(...components.map((component) => {
    const key = component.key || "";
    return el("tr", {},
      el("td", {}, el("code", { text: component.component_id || "" })),
      el("td", { text: component.kind || "" }),
      el("td", { text: component.hit ? "hit" : "miss" }),
      el("td", { text: component.stale ? "stale" : "" }),
      el("td", { text: Array.isArray(component.invalidated_by) ? component.invalidated_by.join(", ") : "" }),
      el("td", { class: "path", title: key + (component.pose_hash ? " pose " + component.pose_hash : ""),
        text: (key.length > 16 ? key.slice(0, 16) + "…" : key) + (component.pose_hash ? " · pose " + String(component.pose_hash).slice(0, 12) : "") }));
  }));

  const jobId = output.job_id || result.job_id;
  if (jobId) {
    const previous = scene3d.jobs.get(jobId) || {};
    scene3d.jobs.set(jobId, {
      ...previous,
      job_id: jobId,
      operation: operation || previous.operation,
      status: status || previous.status,
      completed_chunks: Array.isArray(result.completed_chunks) ? result.completed_chunks : previous.completed_chunks,
      total_frames: result.total_frames !== undefined ? result.total_frames : previous.total_frames,
      chunk_count: result.chunk_count !== undefined ? result.chunk_count : previous.chunk_count,
      output: output.file || result.output_path || previous.output,
      cancelled: result.cancelled || output.cancelled || previous.cancelled,
      output_preserved: result.output_preserved || output.output_preserved || previous.output_preserved,
      already_completed: result.already_completed || output.already_completed || previous.already_completed,
    });
    renderScene3DJobs();
  }

  if (output.url) {
    $("s3d-video").setAttribute("src", mediaSrc(output.url));
    $("s3d-output-wrap").hidden = false;
    $("s3d-caption").textContent = (output.operation || "output") + ": " + (output.file || "") +
      (output.sha256 ? " · sha256 " + output.sha256.slice(0, 16) + "…" : "");
  }

  const summary = [operation, status].filter(Boolean).join(": ");
  $("s3d-status").textContent = label + " finished — " + summary + ".";
  $("s3d-json-details").hidden = false;
  $("s3d-json").textContent = JSON.stringify(data, null, 2);
}

async function runScene3DAction(operation, label) {
  if (!shown || !shown.slug) {
    $("s3d-error").textContent = "Open a project first.";
    return;
  }
  $("s3d-error").textContent = "";
  let body;
  try {
    body = scene3dRequest(operation);
  } catch (err) {
    $("s3d-status").textContent = "";
    $("s3d-error").textContent = err.message;
    return;
  }
  $("s3d-status").textContent = "Running " + label + "…";
  if (operation !== "cancel") setScene3DBusy(true);
  try {
    const data = await api("/api/projects/" + encodeURIComponent(shown.slug) + "/scene3d-review", body);
    renderScene3DResponse(data, label);
  } catch (err) {
    $("s3d-status").textContent = label + " did not complete.";
    $("s3d-error").textContent = err.message;
  } finally {
    if (operation !== "cancel") setScene3DBusy(false);
  }
}

$("s3d-form").addEventListener("submit", (e) => e.preventDefault());
for (const [id, operation, label] of [
  ["s3d-inspect", "inspect", "Inspect cache"],
  ["s3d-preview", "preview", "Preview shot"],
  ["s3d-diff", "diff", "Diff warm vs clean"],
  ["s3d-range", "frame_range", "Render frame range"],
  ["s3d-cancel", "cancel", "Cancel job"],
  ["s3d-resume", "resume", "Resume job"],
]) {
  $(id).addEventListener("click", () => runScene3DAction(operation, label));
}

// --- Readiness --------------------------------------------------------------

function need(dep) {
  const names = dep.alternatives?.length ? dep.alternatives.join(" or ") : dep.name;
  switch (dep.type) {
    case "env":
      return "the key " + names;
    case "binary":
      return names + " installed";
    case "runtime":
      return "the " + names + " runtime";
  }
  return names;
}

function toolRow(tool) {
  const status = tool.configured
    ? tool.unverified.length ? "Ready; " + tool.unverified.join(", ") + " is set but not verified until the provider answers" : "Ready"
    : "Needs " + tool.missing.map(need).join(", and ");
  return el("li", { class: "row" },
    el("span", { class: "grow" },
      el("code", { text: tool.name }), " ", el("span", { class: "muted small", text: tool.capability }),
      el("span", { class: "status small" + (tool.configured ? "" : " needs"), text: status })),
    tool.may_charge ? el("span", { class: "tag paid", text: "may charge" }) : null,
    tool.network ? el("span", { class: "tag", text: "online" }) : null,
    tool.direct ? el("span", { class: "tag", text: "runs in this window", title: "Read-only or local, and free: this window may run it itself" }) : null);
}

async function loadReadiness() {
  $("r-error").textContent = "";
  try {
    const data = await api("/api/readiness");
    await stateLoaded;
    const ready = data.tools.filter((t) => t.configured);
    const missing = data.tools.filter((t) => !t.configured);
    fill($("r-summary"),
      el("p", {}, el("strong", { text: "Facet Toolkit " + (data.version || "(version unknown)") }),
        el("span", { class: "muted", text: " · " + ready.length + " of " + data.tools.length + " tools ready on this computer" })),
      el("p", { class: "muted small", text: model
        ? "The agent uses " + model.replace(/^app\//, "") + " (" + agentStatus + ")."
        : "The agent has no model yet: choose one in Conversation. Projects and Readiness work without it." }),
      data.version_error ? el("p", { class: "error small", text: data.version_error }) : null);
    $("r-missing-title").hidden = missing.length === 0;
    $("r-missing").replaceChildren(...missing.map(toolRow));
    $("r-ready").replaceChildren(...ready.map(toolRow));
    // The install hint names every missing component, not just the ones no
    // other component needs: ffmpeg and the browser are required to render
    // even though remotion, HyperFrames and Piper run on them.
    const hint = $("r-install-hint");
    const components = installComponents(missing);
    hint.hidden = components.length === 0;
    if (components.length) {
      hint.textContent = "Install what's missing with: facet install " + components.join(" ") +
        " — or run facet setup, which asks about each, or facet install defaults for every default component.";
    }
  } catch (err) {
    $("r-error").textContent = err.message;
  }
}

// componentOf maps a missing tool dependency onto the component that
// provides it, as `facet components` reports it; a credential has none.
const componentOf = {
  ffmpeg: "ffmpeg",
  ffprobe: "ffmpeg",
  node: "node",
  browser: "browser",
  "remotion-composer": "remotion",
  hyperframes: "hyperframes",
  piper: "piper",
};

// installComponents lists the components the missing tools need, in the
// order they install, each once.
function installComponents(missingTools) {
  const order = ["ffmpeg", "node", "browser", "remotion", "hyperframes", "piper"];
  const ids = new Set();
  for (const tool of missingTools) {
    for (const dep of tool.missing || []) {
      const id = componentOf[dep.name];
      if (id) ids.add(id);
    }
  }
  return [...ids].sort((a, b) => order.indexOf(a) - order.indexOf(b));
}

const stateLoaded = api("/api/state").then((s) => {
  setModel(s.model);
  setStatus(s.status || "starting", s.detail);
}).catch((err) => {
  if (err.status === 401) showTokenMissing();
  else setStatus("failed", err.message);
});
// Without a token the stream is refused at once: say how to recover
// instead of opening it and hanging on "reconnecting".
if (token) connect();
else showTokenMissing();
route();
