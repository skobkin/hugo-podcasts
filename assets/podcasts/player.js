// The player of an episode page: controls for the audio element that the page
// already has. The element is never moved or replaced, and it is the only state:
// what the controls show is read from it, whoever changed it. If this script or
// the player's style is missing or fails, the browser's own controls stay.
(function () {
  "use strict";
  if (!window.customElements || customElements.get("podcast-player")) {
    return;
  }

  // Milliseconds. A short wait is not worth a message.
  const LOADING_AFTER = 1000;
  const SLOW_AFTER = 15000;
  // How long the message about a copied link stays.
  const COPIED_FOR = 10000;
  // Seconds per key press on the position, whatever the length of the recording.
  const KEYS = { ArrowLeft: -5, ArrowDown: -5, ArrowRight: 5, ArrowUp: 5, PageDown: -60, PageUp: 60 };

  function clock(seconds, hours) {
    const s = Math.floor(seconds);
    const two = (n) => String(n).padStart(2, "0");
    const minutes = Math.floor(s / 60) % 60;
    return hours ? Math.floor(s / 3600) + ":" + two(minutes) + ":" + two(s % 60) : minutes + ":" + two(s % 60);
  }

  function fill(text, values) {
    return String(text || "").replace(/\{(\w+)\}/g, (whole, name) => (name in values ? values[name] : whole));
  }

  // A number of seconds, also from text. Number() makes 0 of null and "", such as
  // a parameter that is missing.
  function toSeconds(value) {
    return typeof value === "string" && value.trim() !== "" ? Number(value) : value;
  }

  // Writes only changes, so that nothing is announced or laid out again.
  function setText(element, text) {
    if (element && element.textContent !== text) {
      element.textContent = text;
    }
  }

  function setAttribute(element, name, value) {
    if (element && element.getAttribute(name) !== value) {
      element.setAttribute(name, value);
    }
  }

  // Some systems leave the volume to the hardware and ignore this. Asked of an
  // element that plays nothing, so that the recording reports no change.
  function volumeIsFixed() {
    const probe = document.createElement("video");
    probe.volume = 0.5;
    return probe.volume !== 0.5;
  }

  function list(ranges) {
    return Array.from({ length: ranges.length }, (_, i) => [ranges.start(i), ranges.end(i)]);
  }

  // Chromium says so of a stream without a length, and then waits for data that
  // may never come.
  function endless(audio) {
    return list(audio.seekable).some(([, end]) => end === Infinity);
  }

  // What can be reached.
  function ranges(audio) {
    return list(endless(audio) ? audio.buffered : audio.seekable);
  }

  // Whether that is not known yet.
  function undecided(audio) {
    return !!audio.error || audio.readyState === 0 || (audio.readyState < 3 && ranges(audio).length === 0);
  }

  // The point of some ranges that is nearest to a position.
  function closest(spans, wanted) {
    const points = spans.map(([start, end]) => Math.min(Math.max(wanted, start), end));
    return points.sort((a, b) => Math.abs(a - wanted) - Math.abs(b - wanted))[0];
  }

  // The position to write for a wanted one, or null if it cannot be reached.
  function reach(audio, wanted) {
    const { duration } = audio;
    const known = Number.isFinite(duration);
    const position = known ? Math.min(wanted, duration) : wanted;
    const spans = ranges(audio).filter(([start, end]) => end > start);
    // A position inside a range counts before one that is only close to another.
    if (spans.some(([start, end]) => position >= start && position <= end)) {
      return position;
    }
    const close = spans.filter(([start, end], i) => {
      // A range may start a little after 0 (MP3), and the last one may end a
      // little before the length.
      const last = i === spans.length - 1 && known && duration - end <= 1 ? duration : end + 0.1;
      return position >= start - 0.1 && position <= last;
    });
    return close.length ? closest(close, position) : null;
  }

  // Where a browser moves by itself if it cannot go to the wanted position.
  function nearest(audio, wanted) {
    return closest(ranges(audio), wanted);
  }

  class PodcastPlayer extends HTMLElement {
    #audio = null;
    #texts = null;
    #plurals = null;
    #panel = null;
    #parts = {};
    #listeners = null; // an AbortController while connected
    #observer = null; // of the place of the full player
    #resizing = null; // an observer of the compact view
    #loadingTimer = 0;
    #slowTimer = 0;

    #waiting = false; // playback is requested, but there is no data
    #notice = ""; // about waiting: "", "loading" or "slow"
    #blocked = false; // the browser refused to start
    #refused = false; // the last position could not be reached
    #request = null; // the last promise of play()
    #started = false; // the compact view is of use only after the first start
    #away = false; // the place of the full player is out of view
    #preview = null; // a position that is being chosen
    #pointer = null; // the pointer that is choosing it
    #cancelled = null; // a pointer whose remaining gesture has no effect
    // A requested position that is neither applied nor rejected: { audio,
    // position, seen, given, own, at }. "seen" is the currentTime as last looked
    // at, "given" what the element got to start from, or null. "own" counts the
    // "seeking" events of seeks older than the request that may still come, and
    // "at" is where such a seek was seen going, or null.
    #pending = null;
    #heard = null; // where the last "seeking" went, until that seek is over
    #settling = false; // the listeners for it are attached
    #reloading = false; // the player itself has called load()
    #retrying = false; // it is asking for the same position again after that
    #audible = null; // the volume before the listener moved it to 0
    #copies = 0; // counts the attempts to copy a link; only the last one reports
    #copiedTimer = 0;

    connectedCallback() {
      this.#listeners = new AbortController();
      this.#keepPending();
      if (document.readyState === "loading") {
        this.#on(document, "DOMContentLoaded", () => this.#enhance());
      } else {
        this.#enhance();
      }
    }

    disconnectedCallback() {
      this.#restore();
    }

    // Moves the recording to a position in seconds, also before anything is
    // loaded. It neither starts nor pauses. Returns whether that was possible,
    // or, while that is not known yet, whether the position was accepted.
    seek(seconds) {
      const audio = this.querySelector("audio");
      const wanted = toSeconds(seconds);
      if (!audio || !Number.isFinite(wanted)) {
        return false;
      }
      const position = Math.max(wanted, 0);
      this.#preview = null;
      this.#refused = false;
      // Also without a panel, a pending position has to be settled.
      if (this.isConnected) {
        this.#listenToSettle(audio);
      }
      // A newer position may have to wait for the same ranges as an older one.
      if (undecided(audio) || (this.#pending && audio.readyState < 3 && reach(audio, position) === null)) {
        const older = this.#pending;
        let given = older ? older.given : null;
        // A seek under way whose event has not been handled may have any number of
        // them queued, all with its position.
        let own = audio.seeking && this.#heard !== audio.currentTime ? Infinity : older ? older.own : 0;
        let at = audio.seeking ? audio.currentTime : null;
        // By the standard an element without data keeps the position for the start.
        if (audio.readyState === 0) {
          audio.currentTime = given = position;
          // The browser goes there by itself once it has metadata, but not to 0.
          own = position > 0 ? 1 : 0;
          at = null;
        }
        this.#pending = { audio, position, seen: audio.currentTime, given, own, at };
        this.#show();
        this.#tell(position, false);
        return true;
      }
      const possible = reach(audio, position);
      this.#pending = null;
      // Without byte ranges only what is loaded can be reached. To stay is
      // better than to land somewhere else.
      this.#refused = possible === null;
      if (possible !== null) {
        audio.currentTime = possible;
      }
      this.#show();
      this.#tell(possible ?? position, possible === null);
      return possible !== null;
    }

    // The position in seconds: the accepted one, also before anything is loaded,
    // or that of the playback. One that is only being dragged to does not count.
    get position() {
      const audio = this.querySelector("audio");
      return audio ? this.#position(audio) : 0;
    }

    // Whether the recording is at that position, as far as can be told. It is not
    // while an accepted one waits for data.
    get settled() {
      const audio = this.querySelector("audio");
      if (audio) {
        this.#dropStale(audio);
      }
      return !this.#pending;
    }

    // The address of this page that opens at a position, by default the present
    // one, or null. Nothing of a query or of credentials gets into it.
    link(seconds = this.position) {
      const wanted = toSeconds(seconds);
      if (!Number.isFinite(wanted) || wanted > Number.MAX_SAFE_INTEGER) {
        return null;
      }
      const url = new URL(location.href);
      url.username = url.password = url.search = "";
      url.hash = "t=" + Math.round(Math.max(wanted, 0) * 1000) / 1000;
      return url.href;
    }

    // A time in words, in the language of the page, or "" if it has none.
    words(seconds) {
      const wanted = toSeconds(seconds);
      try {
        this.#texts ||= this.#strings();
        return Number.isFinite(wanted) ? this.#spoken(Math.max(wanted, 0)) : "";
      } catch (error) { // a site's own template may lack the texts
        return "";
      }
    }

    // No media event reports a position that waits for data. "retry" tells a new
    // start at the same position from a choice of the listener.
    #tell(position, refused) {
      this.dispatchEvent(new CustomEvent("podcast-seek", { detail: { position, refused, retry: this.#retrying } }));
    }

    #strings() {
      const template = this.querySelector("template[data-podcast-strings]");
      return template && JSON.parse(template.getAttribute("data-podcast-strings"));
    }

    #listenToSettle(audio) {
      if (this.#settling) {
        return;
      }
      this.#settling = true;
      this.#on(audio, "seeked emptied", () => {
        this.#heard = null;
        if (this.#pending && !audio.seeking && audio.readyState > 0) { // no older event is left
          this.#pending.own = 0;
          this.#pending.at = null;
        }
      });
      this.#on(audio, "emptied", () => {
        // Another script starts over. The position stays only if the element
        // holds it for the new start: load() and then seek().
        const pending = this.#pending;
        if (!this.#reloading && pending && !(audio.readyState === 0 && audio.currentTime === pending.position)) {
          this.#pending = null;
        }
        this.#reloading = false;
      });
      this.#on(audio, "loadstart play loadedmetadata loadeddata durationchange progress canplay playing seeking timeupdate",
        (event) => {
          if (event.type === "seeking") {
            this.#heard = audio.currentTime;
          }
          this.#settle(audio, event.type);
        });
    }

    // The element of the player can be removed and added again.
    #keepPending() {
      const audio = this.querySelector("audio");
      if (this.#pending && this.#pending.audio !== audio) {
        this.#pending = null;
      }
      if (this.#pending) {
        this.#listenToSettle(audio);
        this.#settle(audio, "added"); // a seek may have happened meanwhile
      }
    }

    // Without data, only a script can have moved away from what was seen.
    #dropStale(audio) {
      if (this.#pending && !audio.error && audio.readyState === 0 && audio.currentTime !== this.#pending.seen) {
        this.#pending = null;
      }
    }

    // Applies or rejects the pending position, as soon as that can be told.
    #settle(audio, type) {
      this.#dropStale(audio);
      const pending = this.#pending;
      if (!pending || audio.error || audio.readyState === 0) {
        return;
      }
      const { position, seen, given, own, at } = pending;
      const now = audio.currentTime;
      const near = (points, slack) => points.some((p) => p !== null && Math.abs(now - p) <= slack);
      // Where the browser goes by itself with what it got to start from.
      const started = given === null ? [] : [given, nearest(audio, given)];
      // Another script has chosen since; its choice wins.
      if (type === "added") {
        // The events were missed, and it may have played since.
        if (!near([at, seen, ...started], audio.seeking ? 0.01 : 1)) {
          this.#pending = null;
          return;
        }
      } else if (audio.seeking || type === "seeking") {
        // Once the older events have come, a further one is a newer write, also to
        // the same position. Browsers may merge events, but they add none.
        if (!near([at, ...(own > 0 ? started : [])], 0.01) || (type === "seeking" && own === 0)) {
          this.#pending = null;
          return;
        }
        pending.at = now;
        pending.own = type === "seeking" ? own - 1 : own;
      }
      const possible = reach(audio, position);
      if (possible !== null) {
        this.#pending = null;
        // The browser may have started there, and have played a little since. A
        // little before an exact position is not there.
        const early = possible === position ? 0.01 : 0.1;
        if (given !== position || now < possible - early || now > possible + 1) {
          audio.currentTime = possible;
        }
      } else if (audio.readyState >= 3 || endless(audio)) {
        this.#pending = null;
        this.#refused = true;
        // Firefox starts at the end of what it has loaded, and Chromium waits at
        // the position in a stream without a length. Nobody wanted that.
        if (given !== null && now > 1) {
          audio.currentTime = reach(audio, 0) || 0;
        }
        this.#tell(position, true);
      } else {
        pending.seen = now;
      }
    }

    #show() {
      if (this.#panel) {
        this.#update();
        this.#describe();
      }
    }

    #enhance() {
      const audio = this.querySelector("audio");
      const template = this.querySelector("template[data-podcast-strings]");
      if (this.#panel || !audio || !template) {
        return;
      }
      const setting = this.#setting();
      if (setting !== "full" && setting !== "compact") {
        if (document.readyState !== "complete") { // a late style sheet
          this.#on(window, "load", () => this.#enhance());
        }
        return;
      }
      // A page restored from a copy of its markup may have an old panel.
      this.querySelectorAll(".podcast-player").forEach((old) => old.remove());
      try {
        this.#audio = audio;
        this.#texts = this.#strings();
        this.#panel = template.content.firstElementChild.cloneNode(true);
        this.#panel.querySelectorAll("[data-podcast-player]").forEach((part) => {
          this.#parts[part.getAttribute("data-podcast-player")] = part;
        });
        this.#started = !audio.paused || audio.played.length > 0;
        this.#listen();
        if (audio.error) { // see the listener for it
          audio.pause();
        }
        this.#update();
        this.#describe();
        audio.before(this.#panel);
      } catch (error) {
        this.#restore();
        this.#keepPending();
        throw error;
      }
      const focused = document.activeElement === audio;
      audio.controls = false;
      if (focused) {
        this.#parts.play.focus({ preventScroll: true });
      }
      if (window.IntersectionObserver) {
        this.#observer = new IntersectionObserver((entries) => {
          this.#away = !entries[entries.length - 1].isIntersecting;
          this.#place();
        });
        this.#observer.observe(this);
      }
    }

    // What the style sheet or the theme wants, see player.css.
    #setting() {
      return getComputedStyle(this).getPropertyValue("--podcast-player").trim();
    }

    // Leaves the markup as the server sent it.
    #restore() {
      this.#listeners.abort();
      this.#listeners = new AbortController(); // for seek() on a connected element
      this.#stopWatch();
      clearTimeout(this.#copiedTimer);
      this.#copies++;
      if (this.#observer) {
        this.#observer.disconnect();
      }
      this.#observer = null;
      this.#waiting = this.#blocked = this.#refused = this.#away = this.#settling = this.#reloading = false;
      this.#notice = "";
      this.#heard = null;
      this.#request = this.#preview = this.#pointer = this.#cancelled = null;
      if (this.#panel) {
        this.#setCompact(false);
        this.#panel.remove();
        this.#audio.controls = true;
      }
      this.#panel = this.#audio = null;
      this.#parts = {};
    }

    #on(target, types, handler) {
      types.split(" ").forEach((type) => target.addEventListener(type, handler, { signal: this.#listeners.signal }));
    }

    #listen() {
      const audio = this.#audio;
      const { play, rate, mute, volume, seek, full } = this.#parts;
      const update = () => this.#update();
      this.#listenToSettle(audio); // first, so that each update shows its result
      this.#on(audio, "loadedmetadata loadeddata play playing pause waiting canplay seeking seeked timeupdate durationchange ratechange volumechange ended emptied", update);
      this.#on(audio, "progress", () => {
        if (this.#waiting && this.#notice !== "slow") {
          this.#watchForData();
        }
        update();
      });
      this.#on(audio, "error", () => {
        // The element still counts as playing after a failure, and some browsers
        // then move it to the end.
        this.#pending = { audio, position: this.#position(), seen: audio.currentTime, given: null, own: 0, at: null };
        audio.pause();
        update();
      });

      this.#on(play, "click", () => this.#toggle());
      this.#panel.querySelectorAll("[data-podcast-skip]").forEach((button) => {
        this.#on(button, "click", () => {
          if (!this.#seekable(audio)) {
            return;
          }
          this.seek(this.#moved(Number(button.getAttribute("data-podcast-skip"))));
        });
      });
      if (rate) {
        this.#on(rate, "change", () => {
          audio.playbackRate = Number(rate.value);
        });
      }
      if (mute) {
        this.#on(mute, "click", () => {
          const silent = audio.muted || audio.volume === 0;
          audio.muted = !silent;
          if (silent && audio.volume === 0) {
            audio.volume = this.#audible || 1;
          }
        });
      }
      if (volume) {
        volume.hidden = volumeIsFixed();
        this.#on(volume, "input", () => {
          if (this.#audible === null) { // a drag to 0 passes low values
            this.#audible = audio.volume;
          }
          audio.volume = Number(volume.value) / 100;
          audio.muted = false;
        });
        this.#on(volume, "change", () => {
          if (audio.volume > 0) {
            this.#audible = null;
          }
        });
      }
      if (full) {
        this.#on(full, "click", () => {
          this.#setCompact(false);
          this.scrollIntoView({ block: "center" });
        });
      }
      this.#listenToSeek(seek);
      this.#listenToCopy();
    }

    // The button copies a link to the position of the moment when it is pressed.
    // Where the browser does not copy, a field shows the link.
    #listenToCopy() {
      const { copy, copied, link, close } = this.#parts;
      if (!copy || !copied || !link) {
        return;
      }
      const field = link.closest(".podcast-player-link") || link; // a site's own markup may lack the box
      const say = (text, brief) => {
        clearTimeout(this.#copiedTimer);
        setText(copied, ""); // so that the same message is announced again
        this.#copiedTimer = setTimeout(() => {
          setText(copied, text);
          if (brief) {
            this.#copiedTimer = setTimeout(() => setText(copied, ""), COPIED_FOR);
          }
        }, 100);
      };
      this.#on(copy, "click", () => {
        const position = this.#position();
        const address = this.link(position);
        if (address === null) { // nobody can mean a position that far away
          return;
        }
        const attempt = ++this.#copies;
        const done = (success) => {
          if (attempt !== this.#copies) {
            return;
          }
          link.value = address;
          field.hidden = success;
          say(success ? fill(this.#texts.copied, { position: this.#spoken(position) }) : this.#texts.uncopied || "", success);
        };
        try {
          navigator.clipboard.writeText(address).then(() => done(true), () => done(false));
        } catch (error) { // no clipboard, such as without HTTPS
          done(false);
        }
      });
      const hide = () => {
        field.hidden = true;
        say("");
        copy.focus({ preventScroll: true });
        if (document.activeElement !== copy) { // a small compact view hides it
          this.#parts.play.focus({ preventScroll: true });
        }
      };
      this.#on(link, "focus", () => link.select());
      this.#on(field, "keydown", (event) => {
        if (event.key === "Escape") {
          hide();
        }
      });
      if (close) {
        this.#on(close, "click", hide);
      }
      copy.hidden = false;
    }

    // A gesture only previews the position; its end takes it. So updates of the
    // playback do not move the handle meanwhile, and a cancelled gesture leaves
    // the playback alone.
    #listenToSeek(seek) {
      const finish = (event) => {
        if (event.pointerId !== this.#pointer && event.pointerId !== this.#cancelled) {
          return;
        }
        this.#pointer = null;
        // The browser reports the final value only after this event, or not at
        // all if the handle is back where it was.
        setTimeout(() => {
          this.#commit();
          this.#cancelled = null;
        });
      };
      let touch = false;
      this.#on(seek, "pointerdown", (event) => {
        touch = event.pointerType === "touch";
        // The end of another button's press may go to a context menu.
        if (this.#pointer === null && event.button === 0) {
          const disabled = this.#disabled();
          this.#pointer = disabled ? null : event.pointerId;
          this.#cancelled = disabled ? event.pointerId : null;
        }
      });
      this.#on(window, "pointerup", finish);
      this.#on(window, "pointercancel", (event) => {
        if (event.pointerId === this.#pointer) {
          this.#cancel();
        }
        finish(event);
      });
      this.#on(seek, "input", () => {
        // Without a preview the update puts the handle back.
        this.#preview = this.#cancelled !== null || this.#disabled() ? null : Number(seek.value);
        this.#show();
      });
      this.#on(seek, "change", () => {
        this.#commit();
        this.#cancelled = null;
      });
      // The end of a gesture may never arrive.
      this.#on(window, "blur", () => this.#cancel());
      this.#on(seek, "blur", () => this.#cancel());
      this.#on(seek, "contextmenu", () => {
        if (!touch) { // a finger that rests on the handle may go on
          this.#cancel();
        }
      });
      this.#on(seek, "lostpointercapture", (event) => {
        if (event.pointerId === this.#pointer) { // a release has cleared it before
          this.#cancel();
        }
      });
      this.#on(document, "visibilitychange", () => {
        if (document.visibilityState === "hidden") {
          this.#cancel();
        }
      });
      this.#on(seek, "keydown", (event) => {
        if (event.altKey || event.ctrlKey || event.metaKey) {
          return;
        }
        if (event.key === "Escape" && (this.#preview !== null || this.#pointer !== null)) {
          event.preventDefault();
          this.#cancel();
          return;
        }
        let position;
        if (event.key === "Home") {
          position = 0;
        } else if (event.key === "End") {
          position = this.#total();
        } else if (event.key in KEYS) {
          let step = KEYS[event.key];
          if (event.shiftKey) {
            step = Math.sign(step);
          }
          if (/^Arrow(Left|Right)$/.test(event.key) && getComputedStyle(seek).direction === "rtl") {
            step = -step;
          }
          position = this.#moved(step);
        } else {
          return;
        }
        event.preventDefault();
        if (this.#pointer === null && position !== null && !this.#disabled()) {
          this.seek(position);
        }
      });
    }

    #commit() {
      const position = this.#preview;
      if (position === null) {
        return;
      }
      this.#preview = null;
      if (this.#disabled() || !this.seek(position)) { // it may have become impossible meanwhile
        this.#show();
      }
    }

    #cancel() {
      if (this.#pointer === null && this.#preview === null) {
        return;
      }
      this.#preview = null;
      if (this.#pointer !== null) {
        this.#cancelled = this.#pointer;
        this.#pointer = null;
      }
      this.#show();
    }

    #toggle() {
      const audio = this.#audio;
      if (!audio.paused && !audio.error) {
        audio.pause();
        return;
      }
      if (!audio.error && !audio.ended && this.#atEnd()) {
        this.seek(0);
      }
      if (audio.error || this.#notice === "slow") {
        // Loading again forgets the position and the speed.
        const position = this.#position();
        const { playbackRate } = audio;
        this.#reloading = true;
        audio.load();
        audio.playbackRate = playbackRate;
        this.#retrying = true;
        this.seek(position);
        this.#retrying = false;
      }
      this.#blocked = this.#refused = false;
      this.#notice = "";
      const request = audio.play();
      this.#request = request;
      if (request) {
        request.catch((error) => {
          // An AbortError is a pause or a reload, and a failure of the file has
          // its own event.
          if (request === this.#request && this.#audio && error.name !== "AbortError" && !audio.error) {
            this.#blocked = true;
            this.#update();
          }
        });
      }
      this.#update();
    }

    // The message about waiting comes late, and it changes if nothing arrives.
    #watch() {
      this.#loadingTimer = setTimeout(() => this.#notify("loading"), LOADING_AFTER);
      this.#watchForData();
    }

    #watchForData() {
      clearTimeout(this.#slowTimer);
      this.#slowTimer = setTimeout(() => this.#notify("slow"), SLOW_AFTER);
    }

    #stopWatch() {
      clearTimeout(this.#loadingTimer);
      clearTimeout(this.#slowTimer);
    }

    #notify(notice) {
      this.#notice = notice;
      this.#update();
    }

    // Not every browser says "ended" after a paused element was moved to its end.
    // Anything before the end is a position to go on from.
    #atEnd() {
      const { ended, paused, duration, currentTime } = this.#audio;
      return !this.#pending && (ended || (paused && duration > 0 && currentTime >= duration));
    }

    #seekable(audio) {
      return undecided(audio) || ranges(audio).some(([start, end]) => end > start);
    }

    // Whether the timeline takes no input from the listener.
    #disabled() {
      return !this.#seekable(this.#audio) || this.#total() === null;
    }

    #position(audio = this.#audio) {
      this.#dropStale(audio);
      const position = this.#pending ? this.#pending.position : audio.currentTime;
      return Number.isFinite(position) ? Math.max(position, 0) : 0;
    }

    // The position some seconds away, at most the end. A script may have chosen
    // one beyond the stated length; forward must not lead back from there.
    #moved(seconds) {
      const position = this.#position();
      const total = this.#total();
      return total === null ? position + seconds : Math.min(position + seconds, Math.max(total, position));
    }

    // The length in seconds or null. Until the browser knows it, the stated one
    // of the page is used, unless the playback has shown that it is too short.
    #total() {
      const known = this.#audio.duration;
      if (Number.isFinite(known) && known > 0) {
        return known;
      }
      const page = this.closest("[data-podcast-episode-page]");
      const time = page && page.querySelector("[data-podcast-duration]");
      const match = time && /^PT(\d+(?:\.\d+)?)S$/.exec(time.getAttribute("datetime"));
      const stated = match ? Number(match[1]) : 0;
      const position = this.#position();
      return stated > 0 && (this.#pending || stated >= position) ? stated : null;
    }

    #update() {
      const audio = this.#audio;
      const texts = this.#texts;
      const { play, rate, mute, volume, seek, elapsed, total, status } = this.#parts;
      const active = !audio.paused && !audio.ended && !audio.error;
      const waiting = active && audio.readyState < 3;
      const state = audio.error ? "error" : waiting ? "loading" : active ? "playing" : this.#atEnd() ? "ended" : "paused";

      if (waiting !== this.#waiting) {
        this.#waiting = waiting;
        this.#stopWatch();
        if (waiting) {
          this.#watch();
        }
      }
      // Only "slow" outlasts a pause, for the next start.
      if (!waiting && (this.#notice === "loading" || audio.readyState >= 3 || audio.error)) {
        this.#notice = "";
      }
      if (active) {
        this.#blocked = false;
        if (!this.#started) {
          this.#started = true;
          this.#place();
        }
      }

      setAttribute(this.#panel, "data-podcast-state", state);
      setText(play.querySelector("span"), { error: texts.retry, ended: texts.replay, paused: texts.play }[state] || texts.pause);

      const length = this.#total();
      const position = this.#preview === null ? this.#position() : this.#preview;
      const hours = Math.max(length || 0, position) >= 3600;
      const seekable = this.#seekable(audio);
      setText(elapsed, clock(position, hours));
      setText(total, length === null ? "–:––" : clock(length, hours));
      seek.step = length !== null && length < 120 ? "0.1" : "1";
      seek.max = String(length === null ? 0 : length);
      if (this.#preview === null) {
        seek.value = String(position);
      }
      // Not "disabled", which would drop the keyboard focus.
      setAttribute(seek, "aria-disabled", String(this.#disabled()));
      this.#panel.querySelectorAll("[data-podcast-skip]").forEach((button) => {
        setAttribute(button, "aria-disabled", String(!seekable));
      });
      // A screen reader would read every change of a focused control aloud.
      if (document.activeElement !== seek || state !== "playing") {
        this.#describe();
      }

      if (rate) {
        this.#showRate(rate, audio.playbackRate);
      }
      const silent = audio.muted || audio.volume === 0;
      if (mute) {
        setAttribute(mute, "aria-label", silent ? texts.unmute : texts.mute);
        setAttribute(mute, "data-podcast-muted", String(silent));
      }
      if (volume) {
        const percent = silent ? 0 : Math.round(audio.volume * 100);
        volume.value = String(percent);
        setAttribute(volume, "aria-valuetext", percent + "%");
      }

      let message = "";
      if (audio.error) {
        message = audio.error.code === 2 ? texts.network : texts.failed;
      } else if (this.#blocked) {
        message = texts.blocked;
      } else if (this.#notice) {
        message = texts[this.#notice];
      } else if (!seekable || this.#refused) {
        message = texts.unseekable;
      }
      setText(status, message);
    }

    #showRate(select, rate) {
      if (Number(select.value) === rate) {
        return;
      }
      let option = [...select.options].find((o) => Number(o.value) === rate);
      if (!option) { // chosen by something else
        option = select.querySelector("[data-podcast-other]") || select.appendChild(document.createElement("option"));
        option.setAttribute("data-podcast-other", "");
        option.value = String(rate);
        option.textContent = fill(this.#texts.rate, { n: rate.toLocaleString(this.#locale()) });
      }
      option.selected = true;
    }

    #describe() {
      const length = this.#total();
      const position = this.#spoken(this.#preview === null ? this.#position() : this.#preview);
      setAttribute(this.#parts.seek, "aria-valuetext", length === null ? position :
        fill(this.#texts.position, { position: position, duration: this.#spoken(length) }));
    }

    #locale() {
      try {
        return Intl.getCanonicalLocales(this.#texts.locale)[0];
      } catch (error) {
        return undefined;
      }
    }

    // A time in words. The page has the text for some counts; the one of the same
    // plural form fits.
    #spoken(seconds) {
      const s = Math.floor(seconds);
      if (!this.#plurals) {
        this.#plurals = new Intl.PluralRules(this.#locale());
      }
      const words = (n, samples) => {
        const counts = Object.keys(samples);
        const form = this.#plurals.select(n);
        const count = counts.find((c) => this.#plurals.select(Number(c)) === form);
        return fill(samples[count || counts[counts.length - 1]], { n: n });
      };
      const parts = [];
      [[Math.floor(s / 3600), "hours"], [Math.floor(s / 60) % 60, "minutes"], [s % 60, "seconds"]].forEach(([n, unit]) => {
        if (n > 0 || (unit === "seconds" && parts.length === 0)) {
          parts.push(words(n, this.#texts[unit]));
        }
      });
      return parts.join(" ");
    }

    #place() {
      this.#setCompact(this.#away && this.#started && this.#setting() === "compact");
    }

    // The same controls move to the edge of the window, so the focus and every
    // choice stay. The full player keeps its space on the page.
    #setCompact(compact) {
      if (compact === this.hasAttribute("data-podcast-compact")) {
        return;
      }
      const root = document.documentElement;
      if (!compact) {
        const focused = document.activeElement;
        this.removeAttribute("data-podcast-compact");
        this.style.removeProperty("--podcast-player-height");
        root.style.removeProperty("--podcast-player-space");
        if (this.#resizing) {
          this.#resizing.disconnect();
        }
        this.#resizing = null;
        // Its button is only in the compact view.
        if (focused && focused === this.#parts.full) {
          this.#parts.play.focus({ preventScroll: true });
        }
        return;
      }
      this.style.setProperty("--podcast-player-height", this.offsetHeight + "px");
      this.setAttribute("data-podcast-compact", "");
      const box = this.#panel.getBoundingClientRect();
      // A theme can switch the view off with another position. Inside a
      // transformed or contained element the panel cannot leave its place: its
      // "top" is then not the distance from the window.
      const style = getComputedStyle(this.#panel);
      const top = parseFloat(style.top) + (parseFloat(style.marginTop) || 0);
      if (style.position !== "fixed" || box.top < 0 || box.top >= window.innerHeight || Math.abs(box.top - top) > 1) {
        this.#setCompact(false);
        return;
      }
      const space = () => {
        const offset = parseFloat(getComputedStyle(this.#panel).bottom) || 0;
        root.style.setProperty("--podcast-player-space", this.#panel.offsetHeight + offset + "px");
      };
      space();
      // The browser made something visible before it knew about this view.
      const focused = document.activeElement;
      if (focused && !this.contains(focused)) {
        const { top, bottom, height } = focused.getBoundingClientRect();
        if (top > 0 && top < window.innerHeight && bottom > box.top && height < box.top) {
          window.scrollBy(0, bottom - box.top + 8);
        }
      }
      if (window.ResizeObserver) {
        this.#resizing = new ResizeObserver(space);
        this.#resizing.observe(this.#panel);
      }
    }
  }

  customElements.define("podcast-player", PodcastPlayer);
})();
