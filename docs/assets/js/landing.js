// GoTail, the landing page. Everything can be read and used without this file.
"use strict";

const $ = (what, from = document) => from.querySelector(what);
const $$ = (what, from = document) => [...from.querySelectorAll(what)];
const clamp = (v, a = 0, b = 1) => Math.min(Math.max(v, a), b);
const now = () => performance.now();
const root = document.documentElement;
const wide = matchMedia("(min-width: 1000px)");
const drawn = matchMedia("(min-width: 1240px)");      // a room is one window, and everything has its place on the drawing

function make(html) {
  const box = document.createElement("template");
  box.innerHTML = html.trim();
  return box.content.firstElementChild;
}


/* 0  How much moves --------------------------------------------------------

   Who has told the system to show less motion gets small life only: the rabbits breathe and blink, and one scrolls as everywhere. A note on the first
   screen says so, and its button brings back the rest. The browser remembers that. */

const asks = matchMedia("(prefers-reduced-motion: reduce)"), calm = Object.assign(new EventTarget(), { matches: false });
let wanted;
try { wanted = localStorage.motion; } catch {}

function choose() {
  calm.matches = asks.matches && wanted !== "all";
  $("#movements").media = calm.matches ? "not all" : "all";
  calm.dispatchEvent(new Event("change"));
}
asks.addEventListener("change", choose); choose();

if (asks.matches) {
  const button = Object.assign(document.createElement("button"), { type: "button", textContent: calm.matches ? "Let them play" : "Let the rabbits rest" });
  button.addEventListener("click", () => {
    try { if (calm.matches) localStorage.motion = "all"; else delete localStorage.motion; } catch {}
    location.reload();
  });
  if (calm.matches) $("#surface").append(make('<div class="whisper" role="note"><span>Your system asks for less motion, so the rabbits keep still.</span></div>'));
  $(calm.matches ? ".whisper" : ".foot__words").append(button);
}

/* And how fast is this computer? If its pictures come too late, what costs the most is left out: first the wind, the clouds that stay behind and the
   father who falls past us (1), then the glide itself, and a veil falls between two rooms (2). After ten minutes it glides again, if it can. */
const AGAIN = 600_000;
let slow = 0, late = 0, veiled = 0;
let beat = 34;                    // ms from one picture to the next while the page rests, at most that of a browser that saves power
function slower(to) {
  slow = clamp(to, 0, 2);
  root.classList.toggle("is-light", slow > 0);
}
try { veiled = +(sessionStorage.veiled ?? 0); } catch {}
if (Date.now() - veiled < AGAIN) slower(2);

// Forty pictures in a row while the page rests. A screen shows sixty in a second, so there is one every 17 ms. A browser that saves power shows only
// thirty, however fast the computer is: then nothing is gained by leaving something out, and it stays.
function weigh(before = 0) {
  const gaps = [];
  let last = 0;
  requestAnimationFrame(function look(time) {
    if (slow > 1) return;
    if (document.hidden || flight || ground.moves) return void setTimeout(weigh, 1000, before);
    if (last) gaps.push(time - last);
    last = time;
    if (gaps.length < 40) return void requestAnimationFrame(look);
    const each = gaps.sort((a, b) => a - b)[20];
    if (each > 25 && !before) { slower(1); return weigh(each); }
    if (each > before * .8 && each < 37) slower(0);
    beat = clamp(each, 17, 34);
  });
}

// After a glide, with the ms from one picture to the next. Everybody stumbles once.
function weighGlide(each) {
  late = Math.max(0, late + (each > beat + 28 ? 2 : each > beat + 13 ? 1 : -1));
  if (late < 2) return;
  late = 0;
  slower(slow + 1);
  if (slow > 1) veiled = Date.now();
  try { sessionStorage.veiled = veiled; } catch {}
}


/* 1  The scroll ------------------------------------------------------------

   Every room is a stop, and there the page rests. Who pushes the wheel leans on the ground: it gives way a little and
   springs back. After enough of a push it breaks, and the page glides into the next room. ?scroll=free switches that off. */

const DOWN = 240, UP = 120;       // px of wheel travel until the ground breaks; a notch of a mouse wheel is 100, and 80 at 125 % zoom
const GIVE = 12;                  // px it gives way before that
const HOLD = 650;                 // ms it waits for the next push before it springs back
const KEEP = 2500;                // ms it remembers a push after that, less and less
const GLIDE = 820;                // ms from one room to the next
const VEIL = 460;                 // ms from one room to the next where a glide would stutter
const REST = 350;                 // ms after an arrival until a wheel that is still being turned counts again
const PAUSE = 130;                // ms without an event: the next one is a new push
const STRONGER = 2;               // or this many times stronger than the dying one before it

const rooms = $$("[data-room]");
const asked = new URLSearchParams(location.search).get("scroll");
const free = () => asked === "free" || !wide.matches || calm.matches;

let stops = rooms.map(() => [0, 0]);      // for each room the first and the last position in which it rests; two only if it is taller than the window
let place = { room: 0, part: 0 }; // where one is: in which room, and how many of its heights below its stop
let flight = null, soft = null;   // a glide, and where the soft scrolling in a tall room goes
let expected = null;              // where we have scrolled to; if the page is somewhere else, somebody else has scrolled
let running = 0, before = 0;
let behind = null;                // a room that is being prepared (see prepare), not in its place
const veil = make('<div class="veil" aria-hidden="true"></div>');
document.body.append(veil);

function putBack() {
  if (behind) behind.style.translate = behind.style.zIndex = "";
  behind = null;
}

function measure() {
  putBack();
  const end = root.scrollHeight - innerHeight;
  stops = rooms.map((room) => {
    const { top, bottom } = room.getBoundingClientRect(), style = getComputedStyle(room);
    const first = top + scrollY - parseFloat(style.scrollMarginTop), last = bottom + scrollY + parseFloat(style.scrollMarginBottom) - innerHeight;
    return [clamp(first, 0, end), clamp(Math.max(first, last), 0, end)];
  });
}

const restsIn = (y) => stops.findIndex(([first, last]) => y > first - 3 && y < last + 3);
const beyond = (room, way) => rooms[room + way] && Math.abs(stops[room + way][way > 0 ? 0 : 1] - stops[room][way > 0 ? 1 : 0]) > 3;      // the last room and the foot can share a window
const nearest = (y) => stops.reduce((best, [first, last], i) => (Math.abs(clamp(y, first, last) - y) < Math.abs(clamp(y, ...stops[best]) - y) - 1 ? i : best), 0);

function scrollToY(y) {
  scrollTo({ top: y, behavior: "instant" });
  expected = scrollY;
}

function run() {
  if (running) return;
  before = now();
  running = requestAnimationFrame(frame);
}

function frame(time) {
  const dt = clamp(time - before, 0, 40);
  before = time;
  if (expected !== null && Math.abs(scrollY - expected) > 2) halt();
  const busy = [flight && fly(time), soft !== null && roll(dt), ground.moves && ground.frame(time, dt)].some(Boolean);
  if (!busy) expected = null;
  running = busy || (spent && time - push.last < 2 * PAUSE) ? requestAnimationFrame(frame) : 0;      // awake for as long as a used push goes on
}

// Somebody has taken hold of the page in another way: it stays where it is.
function halt() {
  flight = soft = expected = null;
  veil.style.opacity = 0;
  root.classList.remove("is-gliding");
  if (ground.dir) tell("lean", 0, ground.room, 0);
  ground.rest();
}

// Quick to start, soft to end; the way through several rooms is more even. It goes on with the speed the page has (speed, px per ms).
function glide(room, { from = 1, speed = 0 } = {}) {
  if (slow > 1 && Date.now() - veiled > AGAIN) slower(1);
  const start = scrollY, to = stops[room][from > 0 ? 0 : 1], far = Math.abs(to - start), many = Math.max(1, Math.abs(room - place.room));
  const ms = slow > 1 ? VEIL : many > 1 ? Math.min(2500, GLIDE + 250 * (many - 1)) : GLIDE * clamp(Math.sqrt(far / (innerHeight * .8)), .45, 1);
  soft = null;
  flight = { room, start, to, from, came: place.room, against: 0, many, speed, ms, began: now() - 8, pictures: 0, veiled: slow > 1 };
  spent = true;
  root.classList.add("is-gliding");
  tell("leave", flight.came, room);
  run();
}

function fly(time) {
  const f = flight, t = clamp((time - f.began) / f.ms), way = f.many > 1 ? t * t * (3 - 2 * t) : t * t * (6 - 8 * t + 3 * t * t);
  if (f.veiled) {
    veil.style.opacity = t < .4 ? t / .4 : (1 - t) / .6;
    if (t >= .4) scrollToY(f.to);
  } else {
    const y = f.start + (f.to - f.start) * way + f.speed * f.ms * t * (1 - t) ** 2;
    f.now = (y - (f.last ?? f.start)) / Math.max(time - (f.when ?? f.began), 1); f.last = y; f.when = time;
    scrollToY(y);
    if (f.pictures++ === 0) f.first = time;
  }
  if (t < 1) return true;
  if (f.pictures > 3) weighGlide((time - f.first) / (f.pictures - 1));
  flight = null; spent = true; push.low = push.now; push.arrived = time;
  root.classList.remove("is-gliding");
  where(); tell("arrive", f.room);
  return false;
}

function roll(dt) {
  const y = scrollY + (soft - scrollY) * (1 - Math.exp(-dt / 70)), done = Math.abs(soft - y) < 1;
  scrollToY(done ? soft : y);
  if (done) soft = null;
  return !done;
}

// One px of wheel is one px, also where a wheel counts in lines or pages (Firefox tells that only if one asks before deltaY).
const unit = (e) => (e.deltaMode === 1 ? 100 / 3 : e.deltaMode === 2 ? innerHeight : 1);

// Does something under the pointer scroll by itself in this direction?
function scrollsItself(target, way) {
  for (let e = target; e && e !== document.body && e !== root; e = e.parentElement) {
    if (e.scrollHeight <= e.clientHeight + 1 || !/auto|scroll/.test(getComputedStyle(e).overflowY)) continue;
    if (way > 0 ? e.scrollTop + e.clientHeight < e.scrollHeight - 1 : e.scrollTop > 0) return true;
  }
  return false;
}

/* A push has been used up once it has moved the page. What is left of it, or of the momentum of a trackpad, is swallowed, until there
   was a pause, until large equal steps show a wheel that is still being turned, or until it grows clearly stronger again: more px per
   ms (over the last 50 ms) and larger steps. Only one of the two also happens when the browser is busy and hands over events late. */
let spent = false;
const push = { last: -1e4, now: 0, low: 0, step: 0, before: 0, same: 0, arrived: -1e4 };

function isNew(step, time) {
  const asleep = running ? Math.max(0, time - before - 24) : 0;      // time in which the browser was busy and heard nothing is no pause
  const pause = time - push.last - asleep;
  push.now = push.now * Math.exp(-pause / 50) + step / 50; push.last = time;
  push.same = step >= 50 && Math.abs(step - push.before) < 1 ? push.same + 1 : 0; push.before = step;
  const turned = push.same > 2 && !flight && time - push.arrived > REST;
  const fresh = turned || pause > PAUSE || (push.now > push.low * STRONGER + .3 && step > push.step * STRONGER + 3);
  push.low = fresh ? push.now : Math.min(push.low, push.now);
  push.step = fresh ? step : Math.min(push.step, step);
  return fresh;
}

function onWheel(e) {
  const by = unit(e) * e.deltaY, way = Math.sign(by);
  if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.shiftKey || !by || Math.abs(e.deltaX) > Math.abs(e.deltaY)) return;
  if (isNew(Math.abs(by), now()) && !flight) spent = false;
  if (scrollsItself(e.target, way)) { spent = true; return; }
  e.preventDefault();

  if (spent) run();
  if (flight) {
    // against the glide: back to where it came from
    flight.against = way === flight.from ? 0 : flight.against + Math.abs(by);
    if (flight.against > 60) glide(flight.came, { from: way, speed: flight.now * .5 });
    return;
  }
  if (spent) return;

  const y = ground.dir ? ground.base : soft ?? scrollY, here = restsIn(y);
  if (here < 0) return onwards(y, way);
  const [first, last] = stops[here], edge = way > 0 ? last : first;
  if (Math.abs(edge - y) > 3) {
    soft = clamp(y + by, first, last);
    if (Math.abs(edge - soft) < 4) { soft = edge; spent = true; push.arrived = now(); }
    return run();
  }
  if (!beyond(here, way)) return ground.dir && ground.empty(Math.abs(by));
  ground.push(way, Math.abs(by), edge, here);
}

// From somewhere between two stops to the next one in this direction.
function onwards(y, way) {
  const room = way > 0 ? stops.findIndex(([first]) => first > y) : stops.findLastIndex(([, last]) => last < y);
  if (room >= 0) glide(room, { from: way });
}

function onKey(e) {
  if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey) return;
  if (e.key === "Home" || e.key === "End") return flight && halt();
  const way = { ArrowDown: 1, PageDown: 1, ArrowUp: -1, PageUp: -1, " ": e.shiftKey ? -1 : 1 }[e.key], at = e.target;
  const theirs = at.isContentEditable || at.closest("textarea, select, input:not([type=checkbox])") || (e.key === " " && at.closest("button, summary, label, input"));
  if (!way || theirs || scrollsItself(at, way)) return;
  e.preventDefault();
  if (flight) {
    // once more in the same direction: one room further
    const next = flight.room + way;
    if (!e.repeat && beyond(flight.room, way)) glide(next, { from: way, speed: flight.now });
    return;
  }
  if (ground.until) return e.repeat || (way === ground.dir ? ground.break() : ground.empty());
  ground.rest();
  const y = soft ?? scrollY, here = restsIn(y);
  if (here < 0) return onwards(y, way);
  const [first, last] = stops[here], edge = way > 0 ? last : first;
  if (Math.abs(edge - y) > 3) {
    soft = clamp(y + way * (e.key.startsWith("Arrow") ? 90 : innerHeight * .85), first, last);
    return run();
  }
  if (beyond(here, way)) ground.leave(way, edge, here);
}

// Links to a room glide there.
function onClick(e) {
  const link = e.target.closest?.("a[href^='#']");
  if (!link || e.defaultPrevented || e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
  const room = rooms.findIndex(({ id }) => `#${id}` === link.hash);
  if (room < 0) return;
  e.preventDefault();
  if (location.hash !== link.hash) history.pushState(null, "", link.hash);
  rooms[room].tabIndex = -1;
  rooms[room].focus({ preventScroll: true });
  ground.rest(); glide(room);
}

// The tab key brings the focus into another room: the page settles there, so that all of the room is seen.
function onFocus(e) {
  if (flight || !e.target.matches(":focus-visible")) return;
  const room = rooms.findIndex((r) => r.closest("section, header, footer").contains(e.target));
  setTimeout(() => { if (room >= 0 && stops[room][0] === stops[room][1] && Math.abs(stops[room][0] - scrollY) > 3 && document.activeElement === e.target) glide(room); });
}

/* The ground one leans on. Nothing of it is drawn; one feels it, because the page gives way. Somebody in the room may
   need a moment before the page leaves (ready, in ms): so long it stays bent, and a push against it calls the whole thing off. */
let ready = () => 0;
const ground = {
  dir: 0, base: 0, sum: 0, bent: 0, last: 0, against: 0, give: 0, speed: 0, moves: false, until: 0, kept: null,

  push(dir, by, base, room) {
    if (this.until && dir === this.dir) { this.against = 0; return; }
    const kept = this.kept, was = this.dir || kept?.dir;
    if (was && dir !== was) {
      this.against += by;
      if (this.against < 12) return;      // a finger that trembles
      by = this.against;
    }
    if (dir !== this.dir || !this.moves) Object.assign(this, { dir, base, sum: 0, bent: 0, room, moves: true, until: 0 });
    if (!this.sum && kept?.dir === dir && kept.room === room) this.sum = kept.sum * (1 - clamp((now() - kept.at) / KEEP) ** 2);
    this.kept = null; this.against = 0; this.last = now(); this.sum += by;
    const part = this.sum / (dir > 0 ? DOWN : UP);
    if (part >= 1) return this.break();
    tell("lean", dir, room, part);
    run();
  },

  frame(time, dt) {
    if (this.until && time >= this.until) { this.break(); return true; }
    const need = this.dir > 0 ? DOWN : UP, waits = this.until || (time - this.last < HOLD && this.sum > 0);
    if (!waits && this.sum) { this.kept = { dir: this.dir, room: this.room, sum: this.sum, at: time }; this.sum = 0; tell("lean", 0, this.room, 0); }
    this.bent += (this.sum / need - this.bent) * (1 - Math.exp(-dt / (waits ? 48 : 130)));
    for (let i = 0; i < 4; i++) { this.speed += ((GIVE * this.bent - this.give) * 420 - this.speed * 24) * dt / 4000; this.give += this.speed * dt / 4000; }
    scrollToY(this.base + this.dir * this.give);
    const over = !waits && this.bent < .02 && Math.abs(this.give) < .4 && Math.abs(this.speed) < 12;
    if (over) { scrollToY(this.base); this.rest(); }
    return !over;
  },

  empty(by = 12) {
    this.against += by;
    if (this.against >= 12) { this.until = this.sum = this.against = 0; this.kept = null; tell("lean", 0, this.room, 0); }
    run();
  },
  rest() { Object.assign(this, { dir: 0, sum: 0, bent: 0, against: 0, give: 0, speed: 0, moves: false, until: 0 }); },

  leave(dir, base, room) { Object.assign(this, { dir, base, room, moves: true }); this.break(); },

  break() {
    const { dir, room } = this, speed = clamp(dir * this.speed / 1000, -.4, .4), wait = this.until ? 0 : ready(room, dir);
    if (wait) { this.sum = dir > 0 ? DOWN : UP; this.until = now() + wait; return run(); }
    this.rest();
    glide(room + dir, { from: dir, speed });
  },
};

/* What happens in the rooms is further down; it is told here when one leans on the ground, leaves, arrives, or is somewhere else. */
const listeners = { lean: [], leave: [], arrive: [], here: [] };
const on = (what, f) => listeners[what].push(f);
const tell = (what, ...how) => listeners[what].forEach((f) => f(...how));

function where() {
  const y = scrollY, room = nearest(y);
  place = { room, part: (y - stops[room][0]) / (rooms[room].offsetHeight || 1), rests: restsIn(y) >= 0 };
  if (room !== where.last) { where.last = room; tell("here", room); }
}

let waiting = false;
addEventListener("scroll", () => {
  if (waiting) return;
  waiting = true;
  requestAnimationFrame(() => { waiting = false; where(); });
}, { passive: true });

// Another size: the same room stays in the window.
function settle() {
  const { room, part, rests } = place;
  measure();
  const [first, last] = stops[room], high = rooms[room].offsetHeight;
  if (flight) flight.to = stops[flight.room][flight.from > 0 ? 0 : 1];
  else if (!free()) scrollToY(rests ? first + (last > first ? Math.max(0, part) * high : 0) : first + part * high);
  expected = null;
  where();
}
addEventListener("resize", settle);

function listen() {
  removeEventListener("wheel", onWheel); removeEventListener("keydown", onKey); document.removeEventListener("click", onClick); document.removeEventListener("focusin", onFocus);
  root.style.scrollBehavior = free() ? "" : "auto";
  if (free()) return halt();
  addEventListener("wheel", onWheel, { passive: false }); addEventListener("keydown", onKey); document.addEventListener("click", onClick); document.addEventListener("focusin", onFocus);
}
calm.addEventListener("change", listen); wide.addEventListener("change", listen);
addEventListener("touchstart", halt, { passive: true });
addEventListener("pointerdown", (e) => e.clientX >= root.clientWidth && halt());      // on the scroll bar

listen();
// For the first time right after the browser has laid out the page. Asked before that, it would have to do so at once.
new ResizeObserver(() => { if (!flight) { measure(); where(); } }).observe(document.body);

/* So that the first glide into a room is as smooth as the second, everything is prepared while the page rests. The pictures of
   the rooms below are fetched, unpacked and copied one after the other. Then every room stands behind the present one for a
   moment, where nobody sees it: the browser paints it there for the first time, and that is what takes long. */
const lazy = [...document.images].filter((i) => i.loading === "lazy"), fresh = rooms.slice(1).map((room) => room.closest("section, footer"));
const woken = asks.matches && !calm.matches ? Promise.all($$("img[src*='family/']").map(wake)) : Promise.resolve();
const whenIdle = window.requestIdleCallback ?? ((f) => setTimeout(f, 60));
// A picture obeys the system by itself. To let its rabbit play all the same, it is loaded once more without that rule.
async function wake(img) {
  const text = await (await fetch(img.src)).text();
  img.src = URL.createObjectURL(new Blob([text.replace("prefers-reduced-motion:reduce", "not all")], { type: "image/svg+xml" }));
}
async function prepare() {
  putBack();
  if (!lazy.length && !fresh.length) return weigh();
  if (!flight && !ground.moves) {
    if (lazy.length) { const next = lazy.shift(); next.loading = "eager"; await next.decode().catch(() => {}); freeze(next); }
    else {
      const next = fresh.shift(), { top, bottom } = next.getBoundingClientRect();
      if (top >= innerHeight || bottom <= 0) { behind = next; next.style.translate = `0 ${-top}px`; next.style.zIndex = -1; }
    }
  }
  setTimeout(() => whenIdle(prepare, { timeout: 400 }), behind ? 70 : 20);
}
on("lean", putBack); on("leave", putBack); on("here", putBack);
addEventListener("load", () => (free() ? setTimeout(weigh, 1500) : woken.then(() => setTimeout(prepare, 200))));


/* 2  Copy buttons ---------------------------------------------------------- */

const DONE = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12.5 10 17.5 19 7"/></svg>';

async function copy(text) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    // Pages opened from the disk have no clipboard: the old way still works there.
    const area = Object.assign(document.createElement("textarea"), { value: text });
    document.body.append(area);
    area.select();
    document.execCommand("copy");
    area.remove();
  }
}

for (const button of $$(".copy")) {
  const icon = button.innerHTML;
  button.addEventListener("click", async () => {
    await copy($("code", button.parentElement).textContent);
    button.innerHTML = DONE;
    button.ariaLabel = "Copied";
    setTimeout(() => { button.innerHTML = icon; button.ariaLabel = "Copy"; }, 1800);
  });
}


/* 3  What lives in the rooms ------------------------------------------------ */

const chance = (a, b) => a + Math.random() * (b - a);

// Nothing moves in a room that nobody sees. A room that only touches the edge of the window is not seen.
const seen = new Map();
const watcher = new IntersectionObserver((entries) => {
  for (const { target, isIntersecting: is } of entries) {
    if (seen.get(target) === is) continue;
    seen.set(target, is); target.classList.toggle("is-away", !is); target.dispatchEvent(new Event(is ? "seen" : "unseen"));
  }
  live();
}, { rootMargin: "-8px 0px" });
for (const room of rooms) watcher.observe(room);

// Is somebody there? After three minutes without a sign of life the page sleeps, and wakes with the first one.
const awake = { yes: true, timer: 0, listeners: [] };
function sign() {
  clearTimeout(awake.timer);
  awake.timer = setTimeout(() => { awake.yes = false; awake.listeners.forEach((f) => f(false)); }, 180000);
  if (awake.yes) return;
  awake.yes = true; awake.listeners.forEach((f) => f(true));
}
for (const what of ["pointermove", "pointerdown", "scroll", "keydown", "focus", "resize"]) addEventListener(what, sign, { passive: true });
sign();

// Something that happens now and then, only while its room is seen and somebody is there. small: also where the system asks for less motion.
function nowAndThen(room, from, to, f, small = false) {
  let timer = 0;
  const next = () => { clearTimeout(timer); if (awake.yes) timer = setTimeout(() => { if ((small || !calm.matches) && !document.hidden && !flight) f(); next(); }, chance(from, to)); };
  room.addEventListener("seen", next);
  room.addEventListener("unseen", () => clearTimeout(timer));
  awake.listeners.push((yes) => (yes && seen.get(room) ? next() : clearTimeout(timer)));
}

// The family blinks and knits by itself, and nobody can stop a picture. So a copy that stands still takes its place outside the window,
// while the page glides, and while it sleeps.
const family = $$("main img[src^='family/']");

function freeze(img) {
  const box = img.getBoundingClientRect(), px = (from, to) => Math.round(to * devicePixelRatio) - Math.round(from * devicePixelRatio);
  if (!drawn.matches || !family.includes(img) || !box.width || getComputedStyle(img).visibility === "hidden" || img.nextElementSibling?.matches(".still")) return;
  const still = Object.assign(document.createElement("canvas"), { className: `${img.className} still`, width: px(box.left, box.right), height: px(box.top, box.bottom) });
  still.style.cssText = img.style.cssText;
  still.getContext("2d").drawImage(img, 0, 0, still.width, still.height);
  img.after(still);
}

function live() {
  if (!flight) for (const room of rooms) room.classList.toggle("is-still", !awake.yes || !seen.get(room));
}
on("arrive", live); awake.listeners.push(live);
on("leave", (from, to) => {
  if (slow) rooms[from].classList.add("is-still");
  else if (!from || !to) rooms[1].classList.remove("is-still");      // the father slides already on the way
});

let resized = 0;
addEventListener("resize", () => {
  for (const still of $$(".still")) still.replaceWith();
  clearTimeout(resized); resized = setTimeout(() => { if (free() || lazy.length) return; lazy.push(...family); prepare(); }, 500);
});

// On small screens one scrolls by hand: there a picture is hidden until it is near.
const near = new IntersectionObserver((entries) => {
  for (const { target, isIntersecting } of entries) target.style.visibility = drawn.matches || calm.matches || isIntersecting ? "" : "hidden";
}, { rootMargin: "30% 0px" });
const look = () => { for (const img of family) { img.style.visibility = ""; near.unobserve(img); near.observe(img); } };
look(); drawn.addEventListener("change", look); calm.addEventListener("change", look);


/* 3a  The surface: he ducks, wiggles, and leaps into the hole, and we follow him down the tunnel */

{
  const surface = $("#surface"), hero = $(".hero", surface), sky = $(".sky", surface), faller = $(".faller");
  const DUCK = 710, SOON = 260;       // ms he gets ready before he leaps, and how many it takes at least
  const LEAP = 430, AHEAD = 200;      // ms of the leap, and how many of them he is ahead of the page
  let next = 0, ducked = 0;

  // He lives while he sits, until the page falls asleep.
  const idle = heroRabbit($(".hero__sits", hero));
  idle.start(); awake.listeners.push((yes) => (yes ? idle.start() : idle.rest()));
  function pose(name) {
    if ((hero.dataset.pose ?? "sits") === name) return;
    hero.dataset.pose = name;
    if (name === "crouches") ducked = now();
    if (name !== "sits") idle.stop(); else if (awake.yes) idle.start();
  }

  // Down the tunnel to his place in the second room, and up again. He stays in the window, and the tunnel rushes past him.
  // Each line: ms after his leap or after the start of the glide, where he is, seen from his place in px of the drawing, his size and his turn.
  const FALL = [[430, 132, -703, .5, 0], [600, 122, -388, .62, 9], [700, 80, -211, .82, 12], [800, 34, -88, .94, 8], [900, 8, -20, .99, 3], [1000, 0, 4, 1.01, -1], [1200, 0, 0, 1, 0]];
  const RISE = [[0, 0, 0, 1, 0], [100, 26, -68, .95, 4], [200, 84, -226, .8, 11], [300, 126, -419, .62, 9], [400, 132, -602, .55, 3], [470, 132, -705, .5, 0], [820, 132, -705, .5, 0]];
  function falls(way) {
    if (!drawn.matches || slow) return;      // there he already sits further down
    const u = faller.offsetWidth / 460, delay = way[0][0], duration = way.at(-1)[0] - delay;
    faller.animate(way.map(([at, x, y, size, turn]) => ({ offset: (at - delay) / duration, transform: `translate(${x * u}px, ${y * u}px) rotate(${turn}deg) scale(${size})` })), { delay, duration, fill: "backwards" });
  }

  // He gets ready while one leans on the ground, and nobody leaves before he is.
  on("lean", (dir, room, part) => { if (room === 0) pose(dir > 0 && part > 0 ? "crouches" : "sits"); });
  ready = (room, way) => {
    if (room || way < 0 || slow > 1) return 0;
    pose("crouches");
    return Math.max(0, ducked + DUCK - now());
  };
  // On every way up he runs ahead of us, jumps out of the hole nose first, turns round in the air, and sits before the page stands still.
  function act([ms, name], ...more) {
    next = setTimeout(() => { pose(name); if (more.length) act(...more); else follows(); }, ms);
  }
  const leap = () => { pose("leaps"); act([LEAP, "away"]); };
  on("leave", (from, to) => {
    clearTimeout(next);
    if (calm.matches || slow > 1) return;
    if (from === 0 && to > 0 && scrollY < innerHeight * .3) {
      leap(); flight.began += AHEAD;
      if (to === 1) falls(FALL);
    } else if (to === 0 && (scrollY > innerHeight * .8 || /leaps|away/.test(hero.dataset.pose))) {
      const later = flight.ms - GLIDE, quick = clamp(1 + later / 400, .3);
      if (from) falls(RISE.map(([at, ...where]) => [at * quick + Math.max(0, later), ...where]));
      else for (const slide of faller.getAnimations()) slide.cancel();
      pose("away"); act([Math.max(from && 245, flight.ms - 420), "returns"], [240, "turns"], [130, "sits"]);
    }
  });
  on("arrive", (room) => { if (room) return; clearTimeout(next); pose("sits"); });

  // On a phone the finger moves the page, and it does not wait for him. So he ducks as soon as one goes on from the end of the first screen, leaps
  // while one can still see it, and comes out again on the way back.
  let height = 0, up = false;
  function follows() {
    const y = (scrollY - stops[0][1]) / innerHeight, does = hero.dataset.pose ?? "sits";
    if (calm.matches || slow > 1 || flight || soft !== null || ground.moves || /leaps|returns|turns/.test(does)) return;
    clearTimeout(next);
    if (y > .9) pose("away");
    else if (does === "away") {
      if (up && y < .5) { pose("returns"); act([240, "turns"], [130, "sits"]); }
    } else if (up || y < .01) pose("sits");
    else {
      pose("crouches");
      const wait = ducked + SOON - now();
      if (y < .12) next = setTimeout(() => ground.moves || pose("sits"), HOLD);
      else if (wait > 0) next = setTimeout(follows, wait);
      else leap();
    }
  }
  addEventListener("scroll", () => { up = scrollY < height; height = scrollY; follows(); }, { passive: true });

  // On the way down the sky stays behind, the far clouds most of all.
  let last = -1;
  addEventListener("scroll", () => {
    const y = Math.min(scrollY, innerHeight * 1.1);
    if (y === last || calm.matches || slow) return;
    last = y; sky.style.setProperty("--down", `${y}px`);
  }, { passive: true });

  // The wind dies down when nobody has moved for a while, and comes up again.
  const wind = () => surface.getAnimations({ subtree: true }).filter((a) => /drift|breathe|sway/.test(a.animationName));
  awake.listeners.push((yes) => { for (const [i, rate] of (yes ? [.35, .7, 1] : [.7, .4, .15, 0]).entries()) setTimeout(() => awake.yes === yes && wind().forEach((a) => a.updatePlaybackRate(rate)), i * 500); });

  // Every now and then somebody comes past.
  const guest = make(`<div class="guest"><svg viewBox="-20 -16 40 32"></svg></div>`), wings = $("svg", guest);
  const BUTTERFLY = '<g class="wing"><path d="M0 0C-4-16-20-14-17-3-15 4-6 3 0 0ZM0 0C-7 2-14 8-9 12-4 14 0 7 0 0Z"/></g><g class="wing"><path d="M0 0C4-16 20-14 17-3 15 4 6 3 0 0ZM0 0C7 2 14 8 9 12 4 14 0 7 0 0Z"/></g><path class="belly" d="M0-5V9"/>';
  const BIRD = '<path class="bird" d="M-17-3Q-9-12 0 0 9-12 17-3"/>';
  $(".stage", surface).after(guest);
  nowAndThen(surface, 12000, 45000, () => {
    if (guest.classList.contains("is-out")) return;
    const bird = Math.random() < .5, wide = innerWidth, y = bird ? chance(.12, .4) * innerHeight : chance(.5, .66) * innerHeight, way = Math.random() < .5 ? 1 : -1, steps = bird ? 3 : 9, ms = bird ? chance(6500, 8500) : chance(9000, 12000);
    wings.innerHTML = bird ? BIRD : BUTTERFLY; guest.classList.add("is-out");
    const path = Array.from({ length: steps + 1 }, (_, i) => ({ transform: `translate(${way > 0 ? -40 + (wide + 80) * i / steps : wide + 40 - (wide + 80) * i / steps}px, ${y + (bird ? -30 * Math.sin(Math.PI * i / steps) : (i % 2 ? -1 : 1) * chance(12, 42))}px) rotate(${bird ? way * -4 : way * (i % 2 ? 16 : -6)}deg)`, easing: bird ? "linear" : "ease-in-out" }));
    guest.animate(path, { duration: ms, easing: `steps(${Math.round(ms / 40)})` }).onfinish = () => guest.classList.remove("is-out");
  });
}


/* 3b  The hall: a line of the struct, a root, a field of the form */

{
  const hall = $("#hall"), svg = $(".roots", hall), note = $(".bubble", hall), sheet = $(".sheet", hall), paper = $(".paper", hall);

  const threads = $$("[data-line]", hall).map((element, i) => {
    const group = $$(".root", svg)[i];
    group.insertAdjacentHTML("beforeend", '<path class="root__hairs"/>');
    const [way, from, to, hairs] = group.children;
    return { element, group, way, from, to, hairs, input: $("input", element), field: $(`[data-field=${element.dataset.line}]`, paper), at: 1, goal: 1 };
  });
  const isOn = (t) => !t.input || t.input.checked;
  const n = (v) => v.toFixed(1), mix = (a, b, s) => [a[0] + (b[0] - a[0]) * s, a[1] + (b[1] - a[1]) * s];

  // t.at goes from 0, drawn back into its line, to 1, grown into its field. All in px of the drawing.
  function draw() {
    if (!drawn.matches) return;
    for (const t of threads) t.group.style.display = t.at ? "" : "none";
    if (!threads.some((t) => t.at)) return;
    const box = svg.getBoundingClientRect(), u = box.width / 1440, x0 = (sheet.getBoundingClientRect().right - box.left) / u - 8, x1 = (paper.getBoundingClientRect().left - box.left) / u + 14, bend = (x1 - x0) * .55;
    for (const t of threads) {
      if (!t.at) continue;
      const line = t.element.getBoundingClientRect(), field = t.field.getBoundingClientRect(), y0 = (line.top + line.height / 2 - box.top) / u, y1 = (field.top + 10.5 * field.width / 433 - box.top) / u;
      const s = t.at * t.at * (3 - 2 * t.at), a = [x0, y0], b = [x0 + bend, y0], c = [x1 - bend, y1], d = [x1, y1];
      const at = (s) => { const p = mix(a, b, s), q = mix(b, c, s), r = mix(c, d, s), v = mix(p, q, s), w = mix(q, r, s); return [p, v, mix(v, w, s)]; };
      const [p, v, end] = at(s);
      t.way.setAttribute("d", `M${n(x0)} ${n(y0)}C${[...p, ...v, ...end].map(n).join(" ")}`);
      t.hairs.setAttribute("d", [[.3, 1], [.52, -1], [.72, 1]].filter(([k]) => k < s - .06).map(([k, side]) => { const [x, y] = at(k)[2], [e, f] = at(k + .04)[2], l = Math.hypot(e - x, f - y) || 1, tx = (e - x) / l, ty = (f - y) / l; return `M${n(x)} ${n(y)}q${n((tx - ty * side) * 5)} ${n((ty + tx * side) * 5)} ${n(tx * 7 - ty * side * 11)} ${n(ty * 7 + tx * side * 11)}`; }).join(""));
      t.from.setAttribute("cx", n(x0)); t.from.setAttribute("cy", n(y0)); t.from.setAttribute("r", n(7 * Math.min(1, t.at * 4)));
      t.to.setAttribute("cx", n(end[0])); t.to.setAttribute("cy", n(end[1])); t.to.setAttribute("r", n(8 * Math.min(1, t.at * 3)));
    }
  }

  // The loop runs only while something moves: a root grows for a third of a second and is gone in a fifth; the fields need a little longer.
  let until = 0, before = 0, frame = 0;
  function stir() {
    until = now() + 550;
    if (frame) return;
    before = now();
    frame = requestAnimationFrame(step);
  }
  function step(time) {
    const dt = clamp(time - before, 0, 40);
    before = time;
    for (const t of threads) t.at = t.goal > t.at ? Math.min(1, t.at + dt / 340) : t.goal < t.at ? Math.max(0, t.at - dt / 200) : t.at;
    draw();
    frame = time < until || threads.some((t) => t.at !== t.goal) ? requestAnimationFrame(step) : 0;
  }
  function grow() {
    for (const t of threads) t.goal = isOn(t) ? 1 : 0;
    if (!calm.matches) return stir();
    for (const t of threads) t.at = t.goal;
    draw();
  }

  let last = null;
  function light(lit) {
    last = lit;
    for (const t of threads) for (const e of [t.element, t.group, t.field]) e.classList.toggle("is-lit", t === lit);
    svg.append(lit.group);
    note.textContent = threads.every((t) => !t.input?.checked) ? "Only the title is left. Still a page." : isOn(lit) ? lit.element.dataset.note : "Commented out, and gone.";
  }

  for (const t of threads) {
    t.element.addEventListener("pointermove", (e) => e.pointerType !== "touch" && t !== last && light(t));      // not when the page glides below a pointer that rests
    (t.input ?? t.element).addEventListener("focus", () => light(t));
    t.field.addEventListener("pointermove", () => t !== last && light(t));
    if (t.input) t.input.addEventListener("change", () => { light(t); grow(); setTimeout(freeze, 900, $(".paper__empty", paper)); });
    else t.element.addEventListener("click", () => light(t));
  }
  new ResizeObserver(draw).observe(hall); addEventListener("load", draw); document.fonts.addEventListener("loadingdone", draw);

  // The first time somebody comes in, the roots grow one after the other.
  const mine = rooms.indexOf(hall);
  if (!calm.matches && place.room !== mine) {
    for (const t of threads) t.at = t.goal = 0;
    draw();
    let grown = false;
    const enter = (room) => {
      if (room !== mine || grown || (slow && flight)) return;
      grown = true;
      threads.forEach((t, i) => setTimeout(() => { t.goal = isOn(t) ? 1 : 0; stir(); }, 120 + i * 90));
    };
    on("here", enter); on("arrive", enter);
  }
}


/* 3c  The page tree: a draft can be published, and the light goes on */

{
  const draft = $(".sign--draft"), room = draft.closest(".room");
  const publish = make('<button type="button" class="sign sign--do" aria-label="Publish this draft">Publish</button>');
  publish.addEventListener("click", () => {
    room.classList.add("is-published");
    draft.classList.remove("sign--draft");
    draft.textContent = "Published";
    draft.tabIndex = -1;
    draft.focus({ preventScroll: true });
    setTimeout(freeze, 900, $(".tenant--digger-done"));
    publish.remove();
  });
  draft.after(publish);
}


/* 3d  The review: Ada stamps, Yann jumps, the page is published. After a while it begins again. */

{
  const room = $("#review"), state = $("[data-state]", room), cut = $(".card__in > div", room);
  const button = make('<button type="button" class="approve" aria-label="Approve and publish"></button>'), stamp = make('<span class="stamp" aria-hidden="true">Published</span>');
  let timer = 0, times = 1;
  state.parentElement.setAttribute("role", "status");
  // A picture plays once, from the moment it is seen: for the next time it has to be a new one.
  const afresh = async (img) => {
    const next = img.cloneNode();
    next.src = img.src.startsWith("blob:") ? URL.createObjectURL(await (await fetch(img.src)).blob()) : `${img.src.split("?")[0]}?${times}`;
    img.replaceWith(next);
  };
  const set = (yes) => {
    if (!yes && room.classList.contains("is-approved")) { times++; $$(".figure--yann-glad, .figure--ada-stamps", room).forEach(afresh); }
    clearTimeout(timer);
    room.classList.toggle("is-approved", yes);
    button.setAttribute("aria-pressed", yes);
    state.classList.toggle("sign--ask", !yes);
    state.textContent = yes ? "Published" : "Waiting for review";
    if (yes) timer = setTimeout(() => set(false), 7000);
  };
  button.setAttribute("aria-pressed", false);
  button.addEventListener("click", () => set(!room.classList.contains("is-approved")));
  cut.append(button, stamp);
  room.addEventListener("unseen", () => room.classList.contains("is-approved") && set(false));

  // A ring runs out from the button now and then: it can be pressed.
  let calls = 0;
  room.addEventListener("seen", () => { calls = 0; });
  nowAndThen(room, 1800, 4500, () => { if (calls++ > 3 || room.classList.contains("is-approved")) return; button.classList.remove("is-calling"); void button.offsetWidth; button.classList.add("is-calling"); });
}


/* 3e  The foot: somebody sits there and looks at you */

{
  const foot = $("#end"), him = $(".sitter", foot), eyes = $(".sitter__eyes", him), look = $(".sitter__look", him), ears = $$(".sitter__ear", him), head = $(".sitter__head", him);
  const blink = (twice) => eyes.animate(Array(twice ? 2 : 1).fill([{ transform: "scaleY(1)" }, { transform: "scaleY(.06)" }, { transform: "scaleY(1)" }]).flat(), { duration: twice ? 420 : 190 });
  const twitch = () => { const right = Math.random() < .5, turn = right ? 1 : -1; ears[+right].animate([0, 9, -2, 6, 0].map((a) => ({ transform: `rotate(${a * turn}deg)` })), { duration: 520, easing: "ease-in-out" }); };
  nowAndThen(foot, 1800, 5200, () => (calm.matches || Math.random() < .68 ? blink(Math.random() < .25) : twitch()), true);

  // Now and then he looks to where the pointer is, and after a while back at you.
  let rests = 0, back = 0;
  foot.addEventListener("pointermove", (e) => {
    if (e.pointerType === "touch" || calm.matches || now() < rests) return;
    const box = him.getBoundingClientRect(), dx = e.clientX - box.left - box.width / 2, dy = e.clientY - box.top - box.height * .48, d = Math.max(Math.hypot(dx, dy), 1), near = Math.min(1, d / 160);
    look.style.transform = `translate(${dx / d * 11 * near}px, ${dy / d * 9 * near}px)`; head.style.transform = `rotate(${dx / d * 3.5 * near}deg)`;
    clearTimeout(back); back = setTimeout(() => { look.style.transform = head.style.transform = ""; rests = now() + 2500; }, 1400);
    rests = now() + 120;
  });
}

// Father on the first screen lives while nobody scrolls.
//   const idle = heroRabbit(document.querySelector(".hero-rabbit"));
//   idle.start()  he lives by himself      idle.stop()  he sits still, at once      idle.rest()  he ends what he is doing, then he sits still
//   idle.play("scratches")  one movement, a promise for its end
// Only transform and opacity are moved, and no more pictures are painted than a movement needs.

function heroRabbit(rabbit, tell = () => {}) {
  const elements = {}, part = (name) => (elements[name] ??= [...rabbit.querySelectorAll(".hero-" + name)]);
  const some = (a, b) => a + Math.random() * (b - a), pick = (list) => list[Math.floor(Math.random() * list.length)], maybe = (p) => Math.random() < p;

  /* 1  What he can do. For every part: [ms, turn in degrees, x, y, width, height], in the units of the drawing, seen from the pose at rest;
     each line is a pose, and he glides from one to the next. show and hide: from when to when a part is there or not there.
     blink and nose: when he blinks or sniffs meanwhile. big: only now and then. */

  const beats = (from, step, angles) => angles.map((a, i) => [from + i * step, a]);

  function twitches(many, step = 128, k = 1) {
    const out = [[0]];
    for (let i = 0, t = step * .45; i < many; i++, t += step * some(.92, 1.1)) { const a = k * some(.7, 1.1); out.push([t, -3 * a, -1, -5.5 * a], [t + step * .48, .6 * k, 0, k]); }
    return [...out, [out.at(-1)[0] + step * .5]];
  }

  const moves = {
    // He lifts his head a little and sniffs.
    sniffs() {
      const many = pick([6, 7, 8]), end = many * 128 + 150;
      return { head: [[0], [170, -2.6, 0, -1], [end, -2.1], [end + 280]], far: [[0], [220, 2], [end, 1.5], [end + 260]], nose: [40, many], blink: maybe(.4) && end + 60 };
    },
    // One ear flicks, as if a fly had touched it; or it turns to where there was a sound.
    ear() {
      if (maybe(.36)) { const long = some(900, 1500); return { is: "listens", far: [[0], [230, 10], [300, 9], [long, 9.5], [long + 210, -2.5], [long + 360]], near: [[0], [90], [300, -5], [long + 40, -5], [long + 260, 1.5], [long + 400]], head: [[0], [260, 1.2], [long, 1.2], [long + 300]], blink: long * .6 }; }
      const near = maybe(.6), k = near ? -1 : 1, flick = (t, a) => [[t], [t + 65, 10 * a * k], [t + 145, -6.5 * a * k], [t + 225, 4 * a * k], [t + 305, -2 * a * k], [t + 400]];
      return { [near ? "near" : "far"]: [...flick(0, 1), ...(maybe(.6) ? flick(560, .7) : [])], [near ? "far" : "near"]: [[0], [90, -1.4 * k], [190, .8 * k], [320]], head: [[0], [80, .8 * k], [190, -.5 * k], [360]] };
    },
    // He looks down into the hole and up again.
    looks() {
      const t = some(-250, 500), on = (list) => list.map(([at, ...v]) => [at > 1400 ? at + t : at, ...v]);
      return {
        head: on([[0], [130, -1.6], [520, 9.5, 3, 3], [640, 8.4, 2, 2], [1500, 8.8, 2, 2], [1930, -1.8], [2140]]),
        far: on([[0], [170, 1], [430, -5], [660, 4], [820, 1.5], [1500, 1.5], [1780, 5], [2030, -2.5], [2230]]), near: on([[0], [170, 1], [450, -6], [690, 3.5], [860], [1520], [1810, 4], [2060, -2], [2260]]),
        gaze: on([[0], [90], [330, 0, 4, 4], [1560, 0, 4, 4], [1830]]), light: on([[0], [90], [330, 0, 3, 7], [1560, 0, 3, 7], [1830]]), blink: 940, nose: [1150, 3],
      };
    },
    // His hind foot taps: how about it, are you coming?
    taps() {
      const hits = [420, 650, 880], up = (t) => [[t - 115], [t - 45, -13], [t, 0]], jolt = (k) => hits.flatMap((t) => [[t], [t + 45, k], [t + 120]]);
      return {
        foot: hits.flatMap(up), body: [[0], [300], ...hits.flatMap((t) => [[t - 45, -.35], [t, 0], [t + 50, 0, 0, 1.5], [t + 110]])],
        head: [[0], [260, 5, 1, 2], [1150, 5, 1, 2], [1440, -1], [1580]], far: [[0], [260, -2], ...jolt(-2.4), [1200], [1420, 3], [1600]], near: [[0], [260, -2], ...jolt(-2), [1200], [1440, 2.5], [1640]],
        gaze: [[0], [240, 0, 3, 3], [1150, 0, 3, 3], [1380]], light: [[0], [240, 0, 3, 5], [1150, 0, 3, 5], [1380]], blink: 1130,
      };
    },
    wags() {
      return { tail: beats(70, 80, [-4.5, 7.5, -5, 7, -4.5, 5, -2.5, 0]), body: beats(110, 82, [.35, -.35, .35, -.3, .25, 0]), far: beats(130, 100, [1, -1, .8, 0]), show: { stump: [20, 640] } };
    },
    // He shakes his head, and the ears fly.
    shakes() {
      return { head: beats(90, 82, [-5.5, 5.5, -4.5, 4, -2.5, 1.2, 0]), near: beats(130, 82, [9, -11, 10, -8, 5, -2.5, 0]), far: beats(120, 82, [8, -9, 8, -6, 4, -2, 0]), body: beats(200, 82, [.4, -.4, .3, -.2, 0]), blink: 60 };
    },
    // He scratches himself behind the ear with his hind leg, and shakes his ears afterwards.
    scratches() {
      const one = beats(330, 52, Array.from({ length: 21 }, (_, i) => (i % 2 ? 1 : -1))), two = beats(1650, 52, Array.from({ length: 13 }, (_, i) => (i % 2 ? 1 : -1)));
      const stroke = (rest, k, x = 0, y = 0) => (list) => list.map(([t, a]) => [t, rest[0] + k * a, (rest[1] ?? 0) + x * a, (rest[2] ?? 0) + y * a]);
      const both = (rest, ...k) => [...stroke(rest, ...k)(one), [1440, ...rest], [1600, ...rest], ...stroke(rest, ...k)(two)];
      return {
        big: true, leg: [[120, 116, 8, 34, .66, .8], [185, 60, 8, 12, .84, .9], [260, -5, 0, 0], ...both([0, 0, 0], 6.5, 3, 7), [2320, 2], [2395, 60, 8, 12, .84, .9], [2460, 116, 8, 34, .66, .8]],
        show: { leg: [120, 2460], other: [120, 2460], stump: [120, 2640], shut: [215, 2500] }, hide: { foot: [120, 2460], eye: [215, 2500] },
        eye: [[0], [150], [214, 0, 0, 0, 1, .12], [2500, 0, 0, 0, 1, .12], [2590]],
        head: [[0], [120, 3, 2, 3], [290, -10, -9, 9], ...both([-9.5, -8, 8], 1.1, 0, 1), [2330, -9, -7, 7], [2480, 3, 0, 3], ...beats(2570, 82, [-5.5, 5.5, -4.5, 4, -2.5, 1.2, 0])],
        near: [[0], [120, -3], [290, 5], ...both([-4], 5), [2330, -3], [2480, -9], ...beats(2610, 82, [9, -11, 10, -8, 5, -2.5, 0])],
        far: [[0], [120, -2], [290, 5], ...both([1.5], -1.6), [2330, 1], [2480, -6], ...beats(2600, 82, [8, -9, 8, -6, 4, -2, 0])],
        body: [[0], [120, .9, 0, 3], [290, -1.3, -2, 1], ...both([-1.2, -2, 1], .32), [2330, -1], [2480, .8, 0, 2], [2600], ...beats(2680, 82, [.4, -.4, .3, -.2, 0])],
        tail: [[0], [290, -3], ...both([-2.5], 1), [2330, -2], [2500, 2], [2640]], nose: [1420, 2],
      };
    },
    // He sits up and washes his face with both front paws.
    washes() {
      const many = pick([3, 4]), from = 960, each = 430, end = from + many * each, down = end + 60;
      const strokes = (up, low) => Array.from({ length: many }, (_, i) => [[from + i * each + 150, ...up(i)], [from + (i + 1) * each, ...low(i)]]).flat(), k = (i) => 1 - i * .12;
      const arm = (d) => [[170 + d, 146, -26, -62, .98, .94], [215 + d, 116, -44, -44, 1, .7], [265 + d, 58, -38, -14, 1, .6], [345 + d, -6, 0, -5, 1, 1.03], [410 + d], [560 + d, 1, 0, 6], [690 + d, 0, 0, -4], [820 + d, 1, 0, 6], [from + d, 0, 0, 2], ...strokes((i) => [-7 * k(i), -4, -58 * k(i)], () => [3, 1, 8]).map(([t, ...v]) => [t + d, ...v]),
        [down + d], [down + 85 + d, 58, -38, -14, 1, .6], [down + 135 + d, 116, -44, -44, 1, .7], [down + 185 + d, 146, -26, -62, .98, .94]];
      return {
        big: true, arm: arm(0), arm2: arm(24), show: { arm: [170, down + 185], arm2: [170, down + 185], belly: [170, down + 185], throat: [330, down + 20], shut: [330, down + 130] }, hide: { foreleg: [170, down + 185], eye: [330, down + 130] },
        eye: [[0], [270], [329, 0, 0, 0, 1, .12], [down + 130, 0, 0, 0, 1, .12], [down + 220]],
        body: [[0], [150, .8, 0, 5, 1.012, .98], [330, -3.4, 0, 0, 1, 1.008], [430, -2.4], [down, -2.4], [down + 175, 1, 0, 4, 1.01, .985], [down + 290, -.3], [down + 400]],
        head: [[0], [150, 5, 0, 6], [340, 7, -8, 6], [430, 11, -8, 9], [560, 8, -8, 6], [690, 11.5, -8, 9], [820, 8, -8, 6], [from, 10, -8, 8], ...strokes((i) => [2.5 + i, -8, 1], () => [12, -8, 10]), [down, 8, -6, 6], [down + 190, 5, 0, 5], [down + 330, -2], [down + 460]],
        near: [[0], [170, -4], [360, 5], [520, -1], [from, -1], ...strokes(() => [-4], () => [3.5]).map(([t, a]) => [t + 40, a]), [down + 200, -6], [down + 350, 4], [down + 500]], far: [[0], [170, -3], [350, 4], [520], [from], ...strokes(() => [-3.5], () => [3]).map(([t, a]) => [t + 60, a]), [down + 210, -5], [down + 360, 4], [down + 500]],
        nose: [down + 360, 4],
      };
    },
    // A butterfly takes the tip of his ear for a flower. He looks up and does not dare to move, until it tickles.
    butterfly() {
      const way = [[760, -40], [650, 46], [548, -58], [436, 26], [340, -72], [246, 10], [166, -66], [96, -6], [40, -46], [0, 0]], off = [[-46, -74], [34, -140], [-44, -226], [38, -318], [-30, -410], [44, -520]], T = 1900, twitch = 4500;
      const flap = (from, to, ms, low) => { const out = []; for (let t = from, i = 0; t < to; t += ms, i++) out.push([t, 0, 0, 0, i % 2 ? low : 1, 1]); return out; }, wings = [...flap(0, T, 62, .3), [T, 0, 0, 0, 1, 1], ...flap(T + 260, twitch - 100, 430, .22), ...flap(twitch + 20, twitch + 1500, 58, .3)];
      return {
        big: true, fly: [...way.map(([x, y], i) => [i / 9 * T, i === 9 ? 0 : i % 2 ? 13 : -9, x, y]), [T + 90, 0, -2, 4], [T + 240, 0, -2, 2], [twitch + 40, 0, -2, 2], ...off.map(([x, y], i) => [twitch + 40 + (i + 1) * 235, i % 2 ? 14 : -14, x, y])],
        "wing-l": wings, "wing-r": wings, show: { fly: [0, twitch + 1450] },
        far: [[0], [T], [T + 90, -2.6], [T + 240, -1.6], [twitch, -1.6], [twitch + 65, 10], [twitch + 145, -8], [twitch + 225, 5], [twitch + 310, -2.5], [twitch + 420]], near: [[0], [T - 300], [T + 100, 2], [twitch, 2], [twitch + 85, -3], [twitch + 180, 2], [twitch + 330]],
        head: [[0], [700], [1000, -1.4], [T + 300, -2], [twitch, -2], [twitch + 90, 1], [twitch + 420, -3], [twitch + 1100, -3], [twitch + 1450]],
        gaze: [[0], [420], [620, 0, 3, -4], [1150, 0, 2, -5], [T, 0, -4, -6], [twitch, 0, -4, -6], [twitch + 500, 0, -3, -7], [twitch + 1250, 0, -2, -6], [twitch + 1450]], light: [[0], [420], [620, 0, 3, -5], [1150, 0, -3, -7], [T, 0, -15, -5], [twitch, 0, -15, -5], [twitch + 500, 0, -11, -8], [twitch + 1250, 0, -8, -8], [twitch + 1450]],
        blink: T + 700, nose: [3450, 3],
      };
    },
  };

  /* 2  Acting. Several things go on at once, and what they do to a part adds up. */

  const acts = new Set(), touched = new Map(), SLOWEST = 40, QUICKEST = 12;                      // ms from one picture to the next
  const LONG = { near: 290, far: 270, head: 390, body: 450, tail: 250, leg: 240, arm: 200, arm2: 200, foot: 140, muzzle: 50 }, WIDE = { chest: 300, eye: 38, leg: 240, arm: 200, arm2: 200, "wing-l": 24, "wing-r": 24 };      // how far the end of a part is from its joint
  let timer = 0, asked = 0, before = Infinity, quick = false;                                              // quick: a screen with 120 or 240 pictures a second, far more than he needs

  function act({ show = {}, hide = {}, ...parts }, from = performance.now()) {
    const tracks = Object.entries(parts).map(([part, frames]) => [part, [...frames].sort((a, b) => a[0] - b[0])]);
    const ms = Math.max(...tracks.map(([, f]) => f.at(-1)[0]), ...[show, hide].flatMap((o) => Object.values(o).map(([, to]) => to)));
    const a = { from, ms, tracks, show, hide, out: 0, fade: 140 }; a.over = new Promise((done) => { a.done = done; });
    acts.add(a); soon(); return a;
  }

  const leave = (a, fade) => { if (!a.out) { a.out = performance.now(); a.fade = fade; } };

  // Where a part is at t (turn, x, y, width, height), and how soon the next picture is needed: the faster it moves, the sooner.
  function at(frames, t, name = "") {
    let i = 0; while (i < frames.length && frames[i][0] <= t) i++;
    const a = frames[Math.max(i - 1, 0)], b = frames[Math.min(i, frames.length - 1)], [from, turn = 0, x = 0, y = 0, wide = 1, high = 1] = a, [to, turn2 = 0, x2 = 0, y2 = 0, wide2 = 1, high2 = 1] = b;
    const s = to > from ? (t - from) / (to - from) : 0, k = s * s * (3 - 2 * s), far = Math.abs(turn2 - turn) * .0175 * (LONG[name] ?? 0) + Math.hypot(x2 - x, y2 - y) + Math.max(Math.abs(wide2 - wide), Math.abs(high2 - high)) * (WIDE[name] ?? 0);
    const wait = Math.min(to > t ? to - t : SLOWEST, far > 1 ? Math.min((to - from) * 1.6 / far, SLOWEST) : SLOWEST);
    return { pose: [turn + (turn2 - turn) * k, x + (x2 - x) * k, y + (y2 - y) * k, wide + (wide2 - wide) * k, high + (high2 - high) * k], wait };
  }

  function wear(name, property, value) {
    const key = name + "/" + property; if ((touched.get(key) ?? "") === value) return;
    if (value) touched.set(key, value); else touched.delete(key);
    for (const e of part(name)) e.style[property] = value;
  }

  function picture(stamp = 0) {
    const time = performance.now(), sum = {}, there = {}; let wait = SLOWEST; asked = 0; quick ||= stamp - before < 11 && stamp > before; before = stamp || Infinity;
    if (alive()) decide(time);
    for (const a of acts) {
      const t = time - a.from, k = a.out ? 1 - Math.min((time - a.out) / a.fade, 1) : 1;
      if (t >= a.ms || k <= 0 || (a.out && t < 0)) { acts.delete(a); a.done(); continue; }
      if (t < 0) { wait = Math.min(wait, -t); continue; }
      if (a.out) wait = QUICKEST;
      for (const [name, frames] of a.tracks) {
        const now = at(frames, t, name), [turn, x, y, wide, high] = now.pose, s = (sum[name] ??= [0, 0, 0, 1, 1]), w = /fly|wing/.test(name) ? 1 : k;
        s[0] += turn * w; s[1] += x * w; s[2] += y * w - (name === "fly" ? 70 * (1 - k) : 0); s[3] *= 1 + (wide - 1) * w; s[4] *= 1 + (high - 1) * w; wait = Math.min(wait, now.wait);
      }
      for (const [list, is] of [[a.show, 1], [a.hide, 0]]) for (const [name, [from, to]] of Object.entries(list)) if (t >= from && t < to && (!a.out || name === "fly")) there[name] = name === "fly" ? k : is;       // the butterfly is startled, everything else is back at once
    }
    for (const key of [...touched.keys()]) { const [name, property] = key.split("/"); if (!(name in (property === "opacity" ? there : sum))) wear(name, property, ""); }
    for (const [name, [turn, x, y, wide, high]] of Object.entries(sum)) wear(name, "transform", `translate(${part(name)[0] instanceof SVGElement ? `${x.toFixed(2)}px, ${y.toFixed(2)}px` : `${(x / 5.45).toFixed(3)}%, ${(y / 7.16).toFixed(3)}%`}) rotate(${turn.toFixed(2)}deg) scale(${wide.toFixed(4)}, ${high.toFixed(4)})`);
    for (const [name, value] of Object.entries(there)) wear(name, "opacity", String(value));
    rabbit.classList.toggle("is-alive", acts.size > 0);
    if (acts.size || alive()) again(Math.max(wait, QUICKEST));
  }

  function again(wait) {
    clearTimeout(timer); cancelAnimationFrame(asked); asked = 0;
    if (wait < 29 && !quick) asked = requestAnimationFrame(picture);
    else timer = setTimeout(() => { asked = requestAnimationFrame(picture); }, wait - 5);
  }
  function soon() { if (!asked) again(QUICKEST); }

  /* 3  Living by himself: breath, eyes, nose and ears, each with a time of its own, and something larger every few seconds */

  let wanted = false, seen = true, quiet = true, rests = 0, going = false;
  let attends = null, minds = "ahead", still = 0, patience = 0, keen = 0, tired = 0, blinked = 0, shut = [0, 0], busy = null, next = "", last = "", lastBig = "", lastEar = "", lastMind = "";
  const due = {}, lately = {};
  const alive = () => wanted && seen && quiet && !document.hidden;

  function begin(time) {
    going = true; attends = null; minds = "ahead"; next = ""; shut = [0, 0]; still = time; patience = some(500, 1000);
    Object.assign(due, { breath: time, blink: time + some(500, 1600), nose: time + some(300, 800), ear: time + some(1400, 3200), mind: time + some(900, 2000), move: time + some(2200, 3800), big: time + some(8000, 12000) });
  }

  // What he attends to. He turns to it quickly and stays with it for a while: head, ears, eye and weight.
  const MIND = {
    ahead: { head: [0], light: [0], near: [0], far: [0] },
    hole: { head: [5, 2, 1], gaze: [0, 2, 3], light: [0, 3, 6], near: [2], far: [2], body: [.6] },
    sky: { head: [-5, 0, -1], gaze: [0, 1, -3], light: [0, 1, -6], near: [-2], far: [3], body: [-.6] },
    behind: { head: [-2.4], gaze: [0, -3, -1], light: [0, -10, -3], near: [-6.5], far: [-6], body: [-.3] },
    sharp: { head: [1.6, 1, -1], gaze: [0, 2, 0], light: [0, 4, 0], near: [6], far: [8.5] },
    easy: { head: [2.6, 0, 3], light: [0, -2, 3], near: [-4.5], far: [-7.5], body: [.2] },
  };

  function mind(to, time, ms = some(260, 420)) {
    const k = some(.65, 1.1), tracks = {};
    for (const part of ["head", "gaze", "light", "near", "far", "body"]) {
      const old = attends && !attends.out ? attends.tracks.find(([name]) => name === part)?.[1] : null, now = old ? at(old, time - attends.from).pose : [], [turn = 0, x = 0, y = 0] = MIND[to][part] ?? [], late = part === "near" ? 90 : part === "far" ? 60 : 0;
      const goal = [turn * k, x * k, y * k], over = part === "head" || late ? 1.16 : 1;
      tracks[part] = [[0, ...now], [late, ...now], [late + ms, ...goal.map((v, i) => v + (v - (now[i] ?? 0)) * (over - 1))], [late + ms * 1.7, ...goal], [1e9, ...goal]];
    }
    acts.delete(attends); attends = act(tracks, time); note(attends, ms * 1.5); minds = to;
  }

  function twitch(time, many = pick([3, 4, 4, 5, 6]), k = some(.7, 1)) {
    const a = act({ muzzle: twitches(many, time < keen ? 98 : some(118, 140), k) }, time); due.nose = time + a.ms + (time < keen ? some(500, 1300) : some(1000, 3000)); tell("nose", a.ms); return a;
  }

  function blinks(time) {
    const slow = maybe(.12) ? 1.7 : 1, lid = (t) => [[t], [t + 50 * slow, 0, 0, 0, 1, .07], [t + 90 * slow, 0, 0, 0, 1, .07], [t + 175 * slow]];
    const a = act({ eye: [...lid(0), ...(maybe(.2) ? lid(270) : [])] }, time); blinked = time; due.blink = time + 2000 + 3000 * Math.random() ** 1.3; tell("blink", a.ms); return a;
  }

  function decide(time) {
    if (!going) begin(time);
    const free = !busy || time >= busy.from + busy.ms;
    if (time >= due.breath && !slow) {
      const from = Math.max(due.breath, time - 200), ms = some(3000, 4000) * (time < tired ? .68 : 1), deep = some(.8, 1.2) * (time < tired ? 1.35 : 1), high = ms * some(.38, .46);
      act({ chest: [[0], [high, 0, 0, 0, 1 + .006 * deep, 1 + .0115 * deep], [ms * .88], [ms]], head: [[0], [high, -.35, 0, -3.4 * deep], [ms * .88]], near: [[0], [high + 160, .55], [ms * .92]], far: [[0], [high + 220, -.45], [ms * .94]] }, from);
      due.breath = from + ms;
    }
    if (time >= due.blink) { if (time > shut[0] - 250 && time < shut[1]) due.blink = shut[1] + some(400, 1200); else note(blinks(time)); }
    if (time >= due.nose || time > still + patience) { if (time > shut[0] && time < shut[1]) due.nose = shut[1] + some(300, 900); else { note(twitch(time)); patience = some(700, 1350); } }
    if (time >= due.ear) {
      if (!free) due.ear = time + some(500, 1500);
      else {
        const which = maybe(.75) ? (lastEar === "near" ? "far" : "near") : lastEar || "far", turn = some(2, 4.6) * (maybe(.5) ? 1 : -1), hold = some(200, 1100), quickly = maybe(.3); lastEar = which;
        const a = act({ [which]: quickly ? beats(60, 75, [turn, -turn * .7, turn * .3, 0]) : [[0], [220, turn], [220 + hold, turn * .9], [430 + hold, -turn * .2], [560 + hold]] }, time); note(a); tell(which + " ear", a.ms); due.ear = time + some(3000, 7000);
      }
    }
    if (calm.matches) return;      // breath, eyes, nose and ears are small enough for everybody
    if (time >= due.mind) {
      if (!free) due.mind = time + some(150, 500);
      else {
        const to = pick(["ahead", "ahead", "hole", "hole", "sky", "behind", "sharp", "easy"].filter((m) => m !== minds && m !== lastMind)); lastMind = to; tell("-> " + to, 500); mind(to, time); due.mind = time + some(1700, 4600);
        if (maybe(.35) && time > blinked + 1100) due.blink = Math.min(due.blink, time + 40);
      }
    }
    if (free && time >= Math.min(due.move, due.big)) moveOn(time);
  }

  // Something could be seen until then.
  function note(a, ms = a.ms) { still = Math.max(still, a.from + ms); }

  // What is natural often, what is an event seldom, never the same twice in a row, and what was long ago before what has just been.
  const OFTEN = { sniffs: 3, ear: 3.2, looks: 2.8, taps: 1.3, wags: 1.6, shakes: .9 }, BIG = ["scratches", "washes", "butterfly"];
  const THEN = { listens: ["looks", .5], looks: ["taps", .22], washes: ["shakes", .5], butterfly: ["sniffs", .55], wags: ["looks", .2] };

  function moveOn(time) {
    const large = time >= due.big, fresh = (n) => Math.min((time - (lately[n] ?? -Infinity)) / (large ? 70000 : 20000), 1);
    let name = next;
    if (!name || large) {
      const list = (large ? BIG : Object.keys(OFTEN)).filter((n) => n !== last && n !== lastBig), weigh = list.map((n) => (OFTEN[n] ?? 1) * (.08 + fresh(n)));
      let r = Math.random() * weigh.reduce((a, b) => a + b); name = list.find((n, i) => (r -= weigh[i]) <= 0) ?? list[0];
    }
    next = ""; move(name, time);
  }

  function move(name, time = performance.now()) {
    if (busy) leave(busy, 140);
    const { is = name, big, blink, nose, ...parts } = moves[name]();
    if (attends && minds !== "ahead") mind("ahead", time, 200);
    const a = busy = act(parts, time, 0), end = time + a.ms; note(a); tell(is, a.ms); due.mind = end + some(150, 1400);
    if (blink && time + blink > blinked + 1100) blinks(time + blink);
    if (nose) twitch(time + nose[0], nose[1], 1);
    shut = parts.hide?.eye ? parts.hide.eye.map((t) => time + t) : [0, 0];
    lately[name] = time; last = name; if (big) lastBig = name;
    if (/listens|looks|butterfly/.test(is)) keen = end + 3500; if (name === "scratches") tired = end + 7000;
    due.move = end + some(2200, 5400); if (big) due.big = end + some(12500, 20500);
    const [follows, often] = THEN[is] ?? []; if (follows && maybe(often)) { next = follows; due.move = end + some(120, 480); }
    return a;
  }

  /* 4  What one can ask of him */

  function play(name) {
    if (calm.matches) return Promise.resolve();
    return (name === "blinks" ? blinks(performance.now()) : move(name)).over;
  }

  function halt(fade = 140) {
    going = false;
    if (document.hidden) { for (const a of acts) { acts.delete(a); a.done(); } clearTimeout(timer); cancelAnimationFrame(asked); asked = 0; picture(); }
    for (const a of acts) leave(a, fade);
    if (acts.size) soon();
  }
  const look = () => (alive() ? soon() : going && halt());

  // Who scrolls has all his attention: he sits still, and goes on when it has been quiet for a while.
  function scrolls() { quiet = false; if (going || acts.size) halt(); clearTimeout(rests); rests = setTimeout(() => { quiet = true; look(); }, 900); }

  for (const type of ["wheel", "touchmove", "scroll"]) addEventListener(type, () => wanted && scrolls(), { passive: true });
  document.addEventListener("visibilitychange", look); calm.addEventListener("change", look);
  new IntersectionObserver(([e]) => { seen = e.isIntersecting; look(); }, { threshold: .3 }).observe(rabbit);

  return {
    play, names: ["blinks", ...Object.keys(moves)],
    start() { if (!wanted) { wanted = true; look(); } },
    stop() { wanted = false; halt(); },
    rest() { wanted = going = false; for (const a of acts) if (a !== busy) leave(a, 700); },
  };
}
