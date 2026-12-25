// Shareable synthetic control for the M0 regression fixtures (facet#115).
// Beat times and colours mirror fixture.json in this directory; the Go
// test in internal/toolbox renders this through canvas_compose and asserts
// the decoded picture and sound. No private or recorded material.
export const meta = {
  id: "m0-synthetic-control",
  width: 90,
  height: 160,
  fps: 12,
  duration: 4,
  seed: "canvas-fixture",
};

const BEAT_COLORS = ["#10243e", "#14532d", "#713f12", "#e4572e"];

export function renderFrame(ctx, { t, duration, width, height }) {
  const beat = Math.min(BEAT_COLORS.length - 1, Math.max(0, Math.floor(t)));
  ctx.fillStyle = BEAT_COLORS[beat];
  ctx.fillRect(0, 0, width, height);
  // A moving white bar makes frame order visible without dominating the
  // frame's average colour.
  const x = Math.floor((t / duration) * (width - 10));
  ctx.fillStyle = "#ffffff";
  ctx.fillRect(x, height - 12, 10, 6);
  // Beat index blocks, one per elapsed beat.
  ctx.fillStyle = "#ffffff";
  for (let i = 0; i <= beat; i++) {
    ctx.fillRect(6 + i * 14, 6, 10, 10);
  }
}
