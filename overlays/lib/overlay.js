// Shared overlay runtime. An overlay page includes this file and calls
//   overlay(state => { ...update the DOM... })
// The callback receives the engine state (see internal/engine/engine.go, State)
// whenever it changes. The page reloads itself when any overlay file changes.
function overlay(render) {
  const connect = () => {
    const es = new EventSource("/events");
    es.addEventListener("state", (e) => {
      const s = JSON.parse(e.data);
      document.body.classList.toggle("offline", !s.connected);
      try { render(s); } catch (err) { console.error(err); }
    });
    es.addEventListener("reload", () => location.reload());
    es.onerror = () => {
      document.body.classList.add("offline");
      es.close();
      setTimeout(connect, 1000);
    };
  };
  connect();
}

// Formatting helpers.
const fmt = {
  n: (v, d = 1) => (v == null || !isFinite(v) ? "–" : v.toFixed(d)),
  pct: (v, d = 0) => (v == null || !isFinite(v) ? "–" : (v * 100).toFixed(d) + "%"),
  time: (sec) => {
    if (sec == null || !isFinite(sec) || sec < 0) return "–";
    const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = Math.floor(sec % 60);
    return (h ? h + ":" + String(m).padStart(2, "0") : m) + ":" + String(s).padStart(2, "0");
  },
};

const $ = (sel) => document.querySelector(sel);
