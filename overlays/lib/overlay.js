// Shared overlay runtime. An overlay page includes this file and calls
//   overlay(state => html`<div class="panel">...</div>`)
// The callback returns the whole overlay as an html`` template on every
// update; it is drawn into <div id="root"> (created if missing). Values in
// ${...} are escaped; nested html`` templates, arrays of them, and
// false/null/undefined (draws nothing) are allowed, so conditions read as
// ${ok && html`...`} and lists as ${items.map(i => html`...`)}.
// A callback that returns nothing may update the DOM itself instead.
// The callback receives the engine state (see internal/engine/engine.go, State)
// whenever it changes. The page reloads itself when any overlay file changes.
//
// Layout edit mode (tray menu > Edit layout): the window becomes draggable,
// with a handle in the bottom-right corner to change its width. The window name comes from
// the ?win= query parameter the app adds to each overlay window's URL.
//
// Each app window keeps the width you give it, and its height follows the
// content (fitWindow), so overlays fit at any resolution and display scaling.
//
// In the app's windows (with ?win=) the content hides unless you are on track
// (driving or watching cars) with the game in front, like TinyPedal. Menus,
// garage, setup and other apps hide it; edit mode always shows it.
function overlay(render) {
  const inWindow = new URLSearchParams(location.search).has("win");
  const connect = () => {
    const es = new EventSource("/events");
    es.addEventListener("state", (e) => {
      const s = JSON.parse(e.data);
      document.body.classList.toggle("offline", !s.connected);
      if (inWindow) document.body.classList.toggle("offtrack", !s.show);
      try { mount(render(s)); } catch (err) { console.error(err); }
      if (inWindow) fitWindow();
    });
    es.addEventListener("reload", () => location.reload());
    es.addEventListener("edit", (e) => {
      document.body.classList.toggle("editing", JSON.parse(e.data).on);
    });
    es.onerror = () => {
      document.body.classList.add("offline");
      if (inWindow) document.body.classList.add("offtrack");
      es.close();
      setTimeout(connect, 1000);
    };
  };
  connect();
  setupLayoutEditing();
  if (inWindow) {
    addEventListener("resize", fitWindow);
    document.fonts.ready.then(fitWindow);
  }
}

// fitWindow sets the window's height to the content's, in CSS pixels; the
// app converts them for the display's scaling. Room is left for the panel's
// shadow. One request at a time, only when the height is off, and not twice
// for the same height unless the window was resized since.
let fitBusy = false, fitAsked = 0;
addEventListener("resize", () => { fitAsked = 0; });
async function fitWindow() {
  const win = new URLSearchParams(location.search).get("win");
  const root = document.getElementById("root");
  if (!win || !root || fitBusy) return;
  const h = Math.ceil(root.getBoundingClientRect().height) + 10;
  if (h < 20 || Math.abs(h - innerHeight) < 2 || h === fitAsked) return; // 1 px: scaling rounding
  fitBusy = true;
  fitAsked = h;
  try {
    await fetch(`/api/window/fit?name=${encodeURIComponent(win)}&h=${h}`, { method: "POST" });
  } catch {}
  fitBusy = false;
}

function setupLayoutEditing() {
  const win = new URLSearchParams(location.search).get("win");
  if (!win) return; // opened in a normal browser

  const handle = document.createElement("div");
  handle.className = "resize-handle";
  const label = document.createElement("div");
  label.className = "edit-label";
  label.textContent = win + " · drag to move";
  document.addEventListener("DOMContentLoaded", () => document.body.append(label, handle));
  if (document.body) document.body.append(label, handle);

  // Pending deltas are sent at most once per animation frame; one request in flight at a time.
  let pending = { dx: 0, dy: 0 }, mode = null, busy = false, lastX = 0, lastY = 0;
  const flush = async () => {
    if (busy || !mode) return;
    const dx = Math.trunc(pending.dx), dy = Math.trunc(pending.dy);
    if (!dx && !dy) return;
    pending.dx -= dx; pending.dy -= dy;
    busy = true;
    const [a, b] = mode === "move" ? ["dx", "dy"] : ["dw", "dh"];
    try {
      await fetch(`/api/window/${mode}?name=${encodeURIComponent(win)}&${a}=${dx}&${b}=${dy}`, { method: "POST" });
    } catch {}
    busy = false;
    requestAnimationFrame(flush);
  };

  document.addEventListener("pointerdown", (e) => {
    if (!document.body.classList.contains("editing") || e.button !== 0) return;
    mode = e.target === handle ? "resize" : "move";
    lastX = e.screenX; lastY = e.screenY;
    document.documentElement.setPointerCapture(e.pointerId);
    e.preventDefault();
  });
  document.addEventListener("pointermove", (e) => {
    if (!mode) return;
    // screenX/Y stay correct while the window moves underneath the pointer.
    pending.dx += e.screenX - lastX;
    // The height follows the content, so the handle only changes the width.
    if (mode === "move") pending.dy += e.screenY - lastY;
    lastX = e.screenX; lastY = e.screenY;
    requestAnimationFrame(flush);
  });
  const end = () => { flush(); mode = null; };
  document.addEventListener("pointerup", end);
  document.addEventListener("pointercancel", end);
}

// Formatting helpers.
const fmt = {
  n: (v, d = 1) => (v == null || !isFinite(v) ? "–" : v.toFixed(d)),
  pct: (v, d = 0) => (v == null || !isFinite(v) ? "–" : (v * 100).toFixed(d) + "%"),
  // Short durations: "46 s", or "1:05" from a minute on.
  secs: (sec) => {
    if (sec == null || !isFinite(sec) || sec < 0) return "–";
    const r = Math.round(sec);
    return r < 60 ? r + " s" : Math.floor(r / 60) + ":" + String(r % 60).padStart(2, "0");
  },
  time: (sec) => {
    if (sec == null || !isFinite(sec) || sec < 0) return "–";
    const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = Math.floor(sec % 60);
    return (h ? h + ":" + String(m).padStart(2, "0") : m) + ":" + String(s).padStart(2, "0");
  },
};

const $ = (sel) => document.querySelector(sel);

// html`` templates: see the top of this file.
class Html {
  constructor(text) { this.text = text; }
}

function html(strings, ...values) {
  let out = strings[0];
  values.forEach((v, i) => { out += htmlValue(v) + strings[i + 1]; });
  return new Html(out);
}

function htmlValue(v) {
  if (v == null || v === false) return "";
  if (v instanceof Html) return v.text;
  if (Array.isArray(v)) return v.map(htmlValue).join("");
  return String(v).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
}

// Draw a template into #root, only when it changed.
let lastHTML = null;
function mount(out) {
  if (!(out instanceof Html) || out.text === lastHTML) return;
  let root = document.getElementById("root");
  if (!root) {
    root = document.createElement("div");
    root.id = "root";
    document.body.prepend(root);
  }
  root.innerHTML = lastHTML = out.text;
}
