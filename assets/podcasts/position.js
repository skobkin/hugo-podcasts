// Where the recording of an episode page starts: at the time of a link such as
// #t=1240.5, or else where the listener stopped. It works through the public
// methods of the player, or on the audio element alone if there is no player, and
// it keeps no state of the playback. If this script is missing or fails,
// listening goes on without it.
(function () {
  "use strict";
  const page = document.querySelector("[data-podcast-episode-page]");
  const audio = page && page.querySelector("section[data-podcast-audio] audio");
  if (!audio || audio.hasAttribute("data-podcast-position")) { // the script ran before
    return;
  }
  audio.setAttribute("data-podcast-position", "");
  const player = audio.closest("podcast-player");

  // Milliseconds: between two saves, and for a reload to go on by itself.
  const SAVE_EVERY = 5000;
  const FRESH = 30000;

  // The seconds of a fragment, or null if it is anything but one plain number.
  function parse(hash) {
    const match = /^#t=(\d+(?:\.\d+)?)$/.exec(hash);
    const seconds = match ? Number(match[1]) : NaN;
    return seconds <= Number.MAX_SAFE_INTEGER ? seconds : null;
  }

  // Its script can be missing.
  function enhanced() {
    return !!player && typeof player.seek === "function";
  }

  function seek(seconds) {
    if (enhanced()) {
      return player.seek(seconds);
    }
    audio.currentTime = seconds;
    return true;
  }

  function reachable(seconds) {
    const { seekable } = audio;
    return Array.from(seekable, (_, i) => i).some((i) => seconds >= seekable.start(i) && seconds <= seekable.end(i));
  }

  // Whether the position of the element is where the listener is.
  function settled() {
    return !audio.error && !audio.seeking && audio.readyState > 0 && !(player && player.settled === false);
  }

  // Whether something has chosen a position or played before this script ran. A
  // mere request to play has not: it may as well start at the right place.
  function begun() {
    return audio.played.length > 0 || audio.currentTime > 0 || audio.seeking || !!player && player.settled === false;
  }

  function finished() {
    return audio.ended || (audio.duration > 0 && audio.currentTime >= audio.duration);
  }

  // --- Storage --------------------------------------------------------------

  // Storage can be denied, full or missing, and can hold anything.
  function attempt(action) {
    try {
      return action();
    } catch (error) {
      return null;
    }
  }

  // The same for every address and language of an episode, and different for two
  // sites on one host. Without one of the parts nothing is saved.
  const site = document.currentScript && document.currentScript.getAttribute("data-podcast-site");
  const names = [site, page.getAttribute("data-podcast-episode-show"), page.getAttribute("data-podcast-episode-page")];
  const key = names.every(Boolean) ? attempt(() => "hugo-podcasts/progress/1/" + names.map(encodeURIComponent).join("/")) : null;
  const CONTINUE = "hugo-podcasts/continue/1"; // for this tab only

  function savedPosition() {
    const record = key && attempt(() => JSON.parse(localStorage.getItem(key)));
    const position = record && record.position;
    // The first second is not worth a mention.
    return Number.isFinite(position) && position >= 1 && position <= Number.MAX_SAFE_INTEGER ? position : null;
  }

  // --- Progress -------------------------------------------------------------

  let listened = false; // something was heard since the page was opened
  let target = null; // a position that this script chose and nobody has heard yet
  let choosing = false; // it is doing so now
  let landed = null; // where the element went for it
  let guard = null; // what is saved, if playback had to start somewhere else
  let confirmed = null; // where the listener was last
  let written = null; // what this page has saved
  let writtenAt = 0;
  let active = false; // there may be something to save; not in an idle tab
  let completed = false; // the end is dealt with
  let mark = null; // the time at the last "timeupdate" of an uninterrupted playback

  function go(seconds) {
    target = seconds;
    mark = landed = null; // the guard stays until this is heard
    choosing = true;
    seek(seconds);
    choosing = false;
  }

  function forget() {
    confirmed = written = guard = null;
    if (key) {
      attempt(() => localStorage.removeItem(key));
    }
  }

  function confirm() {
    if (!listened || target !== null || !settled()) {
      return;
    }
    if (!finished()) {
      confirmed = audio.currentTime;
      completed = false;
    } else if (!completed) { // once, because another tab may have started again
      completed = true;
      forget();
    }
  }

  // Whether a position is another one than that of the listener.
  function elsewhere(position) {
    return Math.abs(position - (confirmed === null ? 0 : confirmed)) > 1;
  }

  function save() {
    if (!key || confirmed === null || confirmed === written || (guard !== null && confirmed < guard)) {
      return;
    }
    guard = null; // passed
    writtenAt = performance.now();
    const record = JSON.stringify({ position: Math.round(confirmed * 1000) / 1000 });
    attempt(() => {
      localStorage.setItem(key, record);
      written = confirmed;
    });
  }

  // Saves what has changed since the last time.
  function keep() {
    if (active) {
      confirm();
      save();
      active = !audio.paused;
    }
  }

  // Only time that passes while it plays is listening.
  function hear() {
    const before = mark;
    mark = !audio.paused && settled() ? audio.currentTime : null;
    if (before === null || mark === null || mark <= before) {
      return;
    }
    // A target beyond the end plays only the last moment, which nobody asked for.
    // Some browsers estimate the length and go on for a while.
    if (target !== null && target - 1 > mark && target >= audio.duration && mark > audio.duration - 120) {
      return;
    }
    if (target !== null) { // now the choice counts
      guard = null;
    }
    // Without the player nobody reports that the browser could not go there, or
    // to the end for a target beyond it.
    if (!enhanced() && target !== null && target - 1 > mark && (target >= audio.duration || !reachable(target))) {
      guard = savedPosition();
    }
    const first = !listened || target !== null;
    listened = active = true;
    target = null;
    hideNote();
    confirm();
    if (first || performance.now() - writtenAt >= SAVE_EVERY) {
      save();
    }
  }

  function listenToPlayback() {
    const on = (types, handler) => types.split(" ").forEach((type) => audio.addEventListener(type, handler));
    on("timeupdate", hear);
    on("seeking emptied", () => {
      mark = null;
      if (restored !== null && audio.readyState > 0 && Math.abs(audio.currentTime - restored) > 1) {
        hideNote();
      }
    });
    on("seeked", () => {
      // The browser's control and other scripts move the element without a word.
      if (settled()) {
        if (target === null) {
          // A browser that cannot seek lands at the start.
          if (audio.currentTime > 1 && elsewhere(audio.currentTime)) {
            guard = null;
          }
        } else if (landed === null) {
          landed = audio.currentTime;
        } else if (!finished() && Math.abs(audio.currentTime - landed) > 0.1) {
          // A browser itself goes only to the end, when it corrects the length.
          target = guard = null;
        }
      }
      active = true;
      keep();
    });
    on("pause", keep);
    on("ended", () => {
      if (target !== null && target < audio.currentTime) { // the rest was too short to notice
        listened = true;
        target = null;
        hideNote();
      }
      active = true;
      keep();
    });
    // The file may have been replaced by a shorter one.
    on("loadedmetadata durationchange", () => {
      if (restored !== null && target === restored && audio.duration <= restored) {
        hideNote();
        go(0);
      }
    });
    if (player) {
      player.addEventListener("podcast-seek", ({ detail }) => {
        if (detail.refused) {
          // Playback stays or starts at the beginning, which nobody chose.
          target = null;
          if (confirmed === null || Math.abs(audio.currentTime - confirmed) > 1) {
            guard = savedPosition();
          }
          hideNote();
        } else if (!choosing && detail.position !== target) { // and no second try
          target = null;
          if (elsewhere(detail.position)) { // "Try again" stays where it was
            guard = null;
          }
          hideNote();
        }
      });
    }
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "hidden") {
        keep();
      }
    });
    window.addEventListener("pagehide", () => {
      keep();
      // Evidence for a reload that it interrupts a playback at the saved position.
      if (key && !audio.paused && !audio.ended && settled() && confirmed !== null && confirmed === written) {
        attempt(() => sessionStorage.setItem(CONTINUE, JSON.stringify({ key, at: Date.now() })));
      }
    });
    window.addEventListener("pageshow", (event) => {
      if (event.persisted) { // the page was not reloaded after all
        interrupted();
      }
    });
  }

  // Whether this is a reload of a page that was playing. True only once.
  function interrupted() {
    const record = attempt(() => JSON.parse(sessionStorage.getItem(CONTINUE)));
    attempt(() => sessionStorage.removeItem(CONTINUE));
    const [navigation] = performance.getEntriesByType("navigation");
    const age = record ? Date.now() - record.at : NaN;
    return !!key && !!navigation && navigation.type === "reload" && !document.wasDiscarded &&
      age >= 0 && age < FRESH && record.key === key;
  }

  // --- The saved position ---------------------------------------------------

  let restored = null; // the saved position while it is only an offer
  let note = null; // the text about it

  function play() {
    return Promise.resolve(attempt(() => audio.play()));
  }

  function part(name) {
    return player && player.querySelector(`[data-podcast-player="${name}"]`);
  }

  function showNote() {
    const template = player && player.querySelector("template[data-podcast-strings]");
    const source = template && template.content.querySelector("[data-podcast-saved]");
    const words = source && source.querySelector("p") && typeof player.words === "function" && player.words(restored);
    if (!words || note) {
      return;
    }
    note = source.cloneNode(true);
    const text = note.querySelector("p");
    text.textContent = text.textContent.replace("{position}", () => words);
    const restart = note.querySelector("button");
    if (restart) {
      restart.addEventListener("click", () => {
        forget();
        go(0);
        play().catch(() => {}); // the player says what is wrong
        hideNote();
      });
    }
    player.before(note);
    if (part("play")) {
      part("play").setAttribute("aria-describedby", text.id);
    }
  }

  function hideNote() {
    restored = null;
    if (!note) {
      return;
    }
    const focused = note.contains(document.activeElement);
    note.remove();
    note = null;
    const button = part("play");
    if (button) {
      button.removeAttribute("aria-describedby");
    }
    if (focused) {
      (button || audio).focus({ preventScroll: true });
    }
  }

  function restore(position, goOn) {
    restored = position;
    go(position);
    if (!goOn || !audio.paused || document.visibilityState !== "visible") {
      showNote();
      return;
    }
    play().catch(() => {
      if (restored !== null && !audio.error) {
        showNote();
      }
    });
  }

  // --- Links to a time ------------------------------------------------------

  let recent = null; // the fragment followed last
  let recentAt = 0;

  // One step of the history can be reported by two events.
  function follow(hash) {
    const seconds = parse(hash);
    if (seconds === null || (hash === recent && performance.now() - recentAt < 100)) {
      return;
    }
    recent = hash;
    recentAt = performance.now();
    hideNote();
    go(seconds);
  }

  function listenToLinks() {
    window.addEventListener("hashchange", (event) => {
      // Of several quick changes only the last one counts.
      if (event.newURL === location.href) {
        follow(location.hash);
      }
    });
    // The browser reports no change for a link to the present fragment.
    document.addEventListener("click", (event) => {
      const link = event.target instanceof Element && event.target.closest("a[href]");
      if (!link || event.defaultPrevented || event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey ||
          link.href !== location.href || link.hasAttribute("download") || !/^(_self)?$/i.test(link.target)) {
        return;
      }
      follow(location.hash);
    });
    // A page that comes back as it was left keeps its position, unless it comes
    // back at another entry of the history.
    let left = null;
    window.addEventListener("pagehide", () => {
      left = location.hash;
    });
    window.addEventListener("pageshow", (event) => {
      if (event.persisted && location.hash !== left) {
        follow(location.hash);
      }
    });
  }

  // --- Start ----------------------------------------------------------------

  function start() {
    const goOn = interrupted();
    const position = savedPosition();
    if (begun()) {
      // Playback from the start, before this script could offer the position. It
      // may have failed since.
      const { played, currentTime } = audio;
      if ((audio.error || settled()) && !audio.seeking && played.length === 1 && played.start(0) < 1 && currentTime < played.end(0) + 1) {
        guard = position;
        confirmed = currentTime; // "Try again" stays there
      }
      return;
    }
    const linked = parse(location.hash);
    if (linked !== null) {
      go(linked);
    } else if (position !== null) {
      restore(position, goOn);
    }
  }

  listenToPlayback();
  listenToLinks();
  if (document.prerendering) { // what is saved can change until the page is shown
    document.addEventListener("prerenderingchange", start, { once: true });
  } else {
    start();
  }
})();
