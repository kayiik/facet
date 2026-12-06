// Chunking explainer driven by the choreography plan (kayiik/facet#10).
//
// The page is a plain HyperFrames composition: one root div, a paused GSAP
// timeline registered on window.__timelines, and no work in timers. Each
// seek asks the shared runtime what is on screen at that second, then writes
// the camera transform, the anchored marks and the caption; the DOM is a pure
// function of time, so a render and a scrub agree.
import { seekState } from "../assets/vendor/choreography.mjs";
import { CUES, PLAN, WORDS } from "../plan.mjs";

export const DURATION = 18;

export function sceneState(t, pace = 1) {
  return seekState(PLAN, CUES, t, { pace });
}

const SVG_NS = "http://www.w3.org/2000/svg";

function svgNode(name, attrs = {}) {
  const node = document.createElementNS(SVG_NS, name);
  for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, String(value));
  return node;
}

function setAttrs(node, attrs) {
  for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, String(value));
}

export function prepareMarks(root) {
  const svg = root.querySelector("#marks");
  const marks = new Map();
  for (const annotation of PLAN.annotations) {
    const group = svgNode("g", { "data-annotation": annotation.id });
    let shape;
    let head = null;
    switch (annotation.kind) {
      case "highlight":
        shape = svgNode("rect", { rx: 8, "fill-opacity": 0.14, "stroke-width": 2.5 });
        break;
      case "underline":
        shape = svgNode("line", { "stroke-width": 6, "stroke-linecap": "round" });
        break;
      case "bracket":
        shape = svgNode("polyline", { fill: "none", "stroke-width": 4, "stroke-linejoin": "round" });
        break;
      case "arrow":
      default:
        shape = svgNode("line", { "stroke-width": 4, "stroke-linecap": "round" });
        head = svgNode("polygon");
        break;
    }
    group.appendChild(shape);
    if (head) group.appendChild(head);
    const label = svgNode("text", {
      "font-family": "Inter, system-ui, sans-serif",
      "font-weight": 700,
      "font-size": 22,
    });
    group.appendChild(label);
    group.style.display = "none";
    svg.appendChild(group);
    marks.set(annotation.id, { annotation, group, shape, head, label });
  }
  return marks;
}

function arrowHead(points) {
  const from = points[0];
  const tip = points[points.length - 1];
  const dx = tip.x - from.x;
  const dy = tip.y - from.y;
  const len = Math.hypot(dx, dy) || 1;
  const ux = dx / len;
  const uy = dy / len;
  const base = { x: tip.x - ux * 16, y: tip.y - uy * 16 };
  return [
    `${tip.x},${tip.y}`,
    `${base.x - uy * 8},${base.y + ux * 8}`,
    `${base.x + uy * 8},${base.y - ux * 8}`,
  ].join(" ");
}

function paintMarks(marks, state) {
  const active = new Map(state.annotations.map((annotation) => [annotation.id, annotation]));
  for (const [id, mark] of marks) {
    const annotation = active.get(id);
    if (!annotation) {
      mark.group.style.display = "none";
      continue;
    }
    mark.group.style.display = "";
    const { shape, head, label } = mark;
    shape.setAttribute("stroke", annotation.color);
    if (mark.annotation.kind === "highlight") {
      shape.setAttribute("fill", annotation.color);
      setAttrs(shape, {
        x: annotation.bbox.x,
        y: annotation.bbox.y,
        width: annotation.bbox.width,
        height: annotation.bbox.height,
      });
    } else if (mark.annotation.kind === "underline") {
      setAttrs(shape, {
        x1: annotation.points[0].x,
        y1: annotation.points[0].y,
        x2: annotation.points[1].x,
        y2: annotation.points[1].y,
      });
    } else if (mark.annotation.kind === "bracket") {
      shape.setAttribute("points", annotation.points.map((p) => `${p.x},${p.y}`).join(" "));
    } else {
      const from = annotation.points[0];
      const tip = annotation.points[annotation.points.length - 1];
      setAttrs(shape, { x1: from.x, y1: from.y, x2: tip.x, y2: tip.y });
      if (head) {
        head.setAttribute("fill", annotation.color);
        head.setAttribute("points", arrowHead(annotation.points));
      }
    }
    label.setAttribute("fill", annotation.color);
    setAttrs(label, { x: annotation.labelAt.x, y: annotation.labelAt.y });
    label.textContent = annotation.label || "";
  }
}

function activePage(words, t) {
  const ms = t * 1000;
  const current = words.find((word) => ms >= word.startMs && ms < word.endMs);
  if (current) return { line: current.line, active: current };
  const next = words.find((word) => ms < word.startMs);
  if (next) return { line: next.line, active: null };
  const last = words[words.length - 1];
  return { line: last ? last.line : 0, active: null };
}

export function paintScene(scene, state, t) {
  const { root, marks } = scene;
  const camera = root.querySelector("#camera");
  camera.style.transform = `translate(${state.camera.x}px, ${state.camera.y}px) scale(${state.camera.scale})`;
  paintMarks(marks, state);

  const pace = scene.pace;
  const page = activePage(scene.words, t / pace);
  const lineWords = scene.words.filter((word) => word.line === page.line);
  const activeWord = page.active;
  const caption = root.querySelector("#caption");
  if (activeWord) {
    if (caption.dataset.line !== String(page.line)) {
      caption.dataset.line = String(page.line);
      caption.replaceChildren();
      for (const word of lineWords) {
        const span = document.createElement("span");
        span.textContent = word.word;
        span.dataset.start = String(word.startMs);
        caption.appendChild(span);
      }
    }
    for (const span of caption.querySelectorAll("span")) {
      span.classList.toggle("on", Number(span.dataset.start) === activeWord.startMs);
    }
  }
}

export function install(root = document.getElementById("root"), gsapApi = globalThis.gsap) {
  if (!gsapApi) throw new Error("gsap is required; load ./assets/vendor/gsap.min.js first");
  const pace = Number(root.dataset.facetPace || 1);
  const scene = {
    root,
    pace,
    words: WORDS,
    marks: prepareMarks(root),
  };

  const probe = { time: 0 };
  let timeline;
  timeline = gsapApi.timeline({
    paused: true,
    onUpdate: () => paintScene(scene, sceneState(timeline.time(), pace), timeline.time()),
  });
  timeline.to(probe, { time: DURATION, duration: DURATION, ease: "none" }, 0);

  paintScene(scene, sceneState(0, pace), 0);
  return timeline;
}


