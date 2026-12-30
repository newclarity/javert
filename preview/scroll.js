// Added by Javert to what its preview server sends, and to nothing else. When
// the same page is loaded again, it goes back to where the reader was.
(function () {
  "use strict";
  var limit = 10000; // how long to wait for the page to become tall enough
  var quiet = 1500; // how long a loaded page must keep its size to be done
  var store, key, saved, watcher, timer, done;
  var restoring = false;

  try {
    store = window.sessionStorage;
    key = "javert-scroll:" + location.pathname + location.search;
    saved = JSON.parse(store.getItem(key));
  } catch (e) {
    if (!store) {
      return; // blocked
    }
  }

  function save() {
    if (restoring) {
      return;
    }
    try {
      store.setItem(key, JSON.stringify([window.scrollX, window.scrollY]));
    } catch (e) {
      // Full, or blocked meanwhile. The page works without it.
    }
  }

  function stop() {
    if (!restoring) {
      return;
    }
    restoring = false;
    clearTimeout(timer);
    clearTimeout(done);
    if (watcher) {
      watcher.disconnect();
    }
    save();
  }

  function restore() {
    if (!restoring) {
      return;
    }
    // Not smoothly, whatever the page's style says.
    window.scrollTo({ left: saved[0], top: saved[1], behavior: "instant" });
    // What loads late, above this place, would move it.
    clearTimeout(done);
    if (document.readyState === "complete" && Math.abs(window.scrollY - saved[1]) < 2) {
      done = setTimeout(stop, quiet);
    }
  }

  window.addEventListener("scroll", save, { passive: true });
  window.addEventListener("pagehide", save);

  // A URL with a # part says itself where to go.
  if (location.hash || !Array.isArray(saved) || !(saved[0] > 0 || saved[1] > 0)) {
    return;
  }
  restoring = true;
  if ("scrollRestoration" in history) {
    history.scrollRestoration = "manual";
  }
  // From the first sign that the reader scrolls, the place is up to them.
  ["wheel", "touchstart", "pointerdown", "mousedown", "keydown", "hashchange"].forEach(function (name) {
    window.addEventListener(name, stop, { passive: true, capture: true });
  });
  document.addEventListener("DOMContentLoaded", function () {
    // The page grows as its images load.
    if (window.ResizeObserver) {
      watcher = new ResizeObserver(restore);
      watcher.observe(document.documentElement);
      watcher.observe(document.body);
    }
    restore();
  });
  window.addEventListener("load", restore);
  timer = setTimeout(stop, limit);
})();
