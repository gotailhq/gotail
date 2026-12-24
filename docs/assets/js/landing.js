// GoTail, the landing page. Everything can be read and used without this file.
"use strict";

const $ = (what, from = document) => from.querySelector(what);
const $$ = (what, from = document) => [...from.querySelectorAll(what)];
const clamp = (v, a = 0, b = 1) => Math.min(Math.max(v, a), b);
const now = () => performance.now();
const root = document.documentElement;
const calm = matchMedia("(prefers-reduced-motion: reduce)");
const wide = matchMedia("(min-width: 1000px)");
const drawn = matchMedia("(min-width: 1240px)");      // a room is one window, and everything has its place on the drawing

function make(html) {
  const box = document.createElement("template");
  box.innerHTML = html.trim();
  return box.content.firstElementChild;
}


/* 1  The scroll ------------------------------------------------------------

   Every room is a stop, and there the page rests. Who pushes the wheel leans on the ground: it gives way a little and
   springs back. After enough of a push it breaks, and the page glides into the next room. ?scroll=free switches that off. */

const DOWN = 280, UP = 140;       // px of wheel travel until the ground breaks; a notch of a mouse wheel is 100
const GIVE = 14;                  // px it gives way before that
const HOLD = 650;                 // ms it waits for the next push before it springs back
const GLIDE = 820;                // ms from one room to the next
const PAUSE = 130;                // ms without an event: the next one is a new push
const STRONGER = 2;               // or this many times stronger than the dying one before it

const rooms = $$("[data-room]");
const asked = new URLSearchParams(location.search).get("scroll");
const free = () => asked === "free" || !wide.matches || calm.matches;

let stops = [];                   // for each room the first and the last position in which it rests; two only if it is taller than the window
let place = { room: 0, part: 0 }; // where one is: in which room, and how many of its heights below its stop
let flight = null, soft = null;   // a glide, and where the soft scrolling in a tall room goes
let expected = null;              // where we have scrolled to; if the page is somewhere else, somebody else has scrolled
let running = 0, before = 0;
let behind = null;                // a room that is being prepared (see prepare), not in its place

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
const nearest = (y) => stops.reduce((best, [first, last], i) => (Math.abs(clamp(y, first, last) - y) < Math.abs(clamp(y, ...stops[best]) - y) ? i : best), 0);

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
  ground.rest();
}

// Quick to start, soft to end; the way through several rooms is more even. It goes on with the speed the page has (speed, px per ms).
function glide(room, { from = 1, speed = 0 } = {}) {
  const start = scrollY, to = stops[room][from > 0 ? 0 : 1], far = Math.abs(to - start), many = Math.max(1, Math.abs(room - place.room));
  const ms = many > 1 ? Math.min(2500, GLIDE + 250 * (many - 1)) : GLIDE * clamp(Math.sqrt(far / (innerHeight * .8)), .45, 1);
  soft = null;
  flight = { room, start, to, from, came: place.room, against: 0, many, speed, ms, began: now() - 8 };
  spent = true;
  tell("leave", flight.came, room);
  run();
}

function fly(time) {
  const f = flight, t = clamp((time - f.began) / f.ms), way = f.many > 1 ? t * t * (3 - 2 * t) : t * t * (6 - 8 * t + 3 * t * t);
  const y = f.start + (f.to - f.start) * way + f.speed * f.ms * t * (1 - t) ** 2;
  f.now = (y - (f.last ?? f.start)) / Math.max(time - (f.when ?? f.began), 1); f.last = y; f.when = time;
  scrollToY(y);
  if (t < 1) return true;
  flight = null; spent = true; push.low = push.now;
  where(); tell("arrive", f.room);
  return false;
}

function roll(dt) {
  const y = scrollY + (soft - scrollY) * (1 - Math.exp(-dt / 70)), done = Math.abs(soft - y) < 1;
  scrollToY(done ? soft : y);
  if (done) soft = null;
  return !done;
}

// One px of wheel is one px, also where a wheel counts in lines or pages.
const pixels = (e) => e.deltaY * (e.deltaMode === 1 ? 100 / 3 : e.deltaMode === 2 ? innerHeight : 1);

// Does something under the pointer scroll by itself in this direction?
function scrollsItself(target, way) {
  for (let e = target; e && e !== document.body && e !== root; e = e.parentElement) {
    if (e.scrollHeight <= e.clientHeight + 1 || !/auto|scroll/.test(getComputedStyle(e).overflowY)) continue;
    if (way > 0 ? e.scrollTop + e.clientHeight < e.scrollHeight - 1 : e.scrollTop > 0) return true;
  }
  return false;
}

/* A push has been used up once it has moved the page. What is left of it, or of the momentum of a trackpad, is swallowed,
   until there was a pause, or until it grows clearly stronger again: more px per ms (over the last 50 ms) and larger steps.
   Only one of the two also happens when the browser is busy and hands over several events late, or as one. */
let spent = false;
const push = { last: -1e4, now: 0, low: 0, step: 0 };

function isNew(step, time) {
  const asleep = running ? Math.max(0, time - before - 24) : 0;      // time in which the browser was busy and heard nothing is no pause
  const pause = time - push.last - asleep;
  push.now = push.now * Math.exp(-pause / 50) + step / 50; push.last = time;
  const fresh = pause > PAUSE || (push.now > push.low * STRONGER + .3 && step > push.step * STRONGER + 3);
  push.low = fresh ? push.now : Math.min(push.low, push.now);
  push.step = fresh ? step : Math.min(push.step, step);
  return fresh;
}

function onWheel(e) {
  if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.shiftKey || !e.deltaY || Math.abs(e.deltaX) > Math.abs(e.deltaY)) return;
  const by = pixels(e), way = Math.sign(by);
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
    if (Math.abs(edge - soft) < 4) { soft = edge; spent = true; }
    return run();
  }
  if (!beyond(here, way)) return ground.dir && ground.empty();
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
  ground.rest();
  const y = soft ?? scrollY, here = restsIn(y);
  if (here < 0) return onwards(y, way);
  const [first, last] = stops[here], edge = way > 0 ? last : first;
  if (Math.abs(edge - y) > 3) {
    soft = clamp(y + way * (e.key.startsWith("Arrow") ? 90 : innerHeight * .85), first, last);
    return run();
  }
  if (beyond(here, way)) glide(here + way, { from: way });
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

/* The ground one leans on. Nothing of it is drawn; one feels it, because the page gives way. */
const ground = {
  dir: 0, base: 0, sum: 0, bent: 0, last: 0, against: 0, give: 0, speed: 0, moves: false,

  push(dir, by, base, room) {
    if (this.dir && dir !== this.dir) {
      this.against += by;
      if (this.against < 12) return;      // a finger that trembles
      by = this.against;
    }
    if (dir !== this.dir || !this.moves) Object.assign(this, { dir, base, sum: 0, bent: 0, room, moves: true });
    this.against = 0; this.last = now(); this.sum += by;
    const part = this.sum / (dir > 0 ? DOWN : UP);
    if (part >= 1) return this.break();
    tell("lean", dir, room, part);
    run();
  },

  frame(time, dt) {
    const need = this.dir > 0 ? DOWN : UP, waits = time - this.last < HOLD && this.sum > 0;
    if (!waits && this.sum) { this.sum = 0; tell("lean", 0, this.room, 0); }
    this.bent += (this.sum / need - this.bent) * (1 - Math.exp(-dt / (waits ? 48 : 130)));
    for (let i = 0; i < 4; i++) { this.speed += ((GIVE * this.bent - this.give) * 420 - this.speed * 24) * dt / 4000; this.give += this.speed * dt / 4000; }
    scrollToY(this.base + this.dir * this.give);
    const over = !waits && this.bent < .02 && Math.abs(this.give) < .4 && Math.abs(this.speed) < 12;
    if (over) { scrollToY(this.base); this.rest(); }
    return !over;
  },

  empty() { this.sum = 0; run(); },
  rest() { Object.assign(this, { dir: 0, sum: 0, bent: 0, against: 0, give: 0, speed: 0, moves: false }); },

  break() {
    const { dir, room } = this, speed = clamp(dir * this.speed / 1000, -.4, .4);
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

measure(); where(); listen();
new ResizeObserver(() => { if (!flight) { measure(); where(); } }).observe(document.body);
addEventListener("load", () => { measure(); where(); });

/* So that the first glide into a room is as smooth as the second, everything is prepared while the page rests. The pictures of
   the rooms below are fetched and unpacked one after the other. Then every room stands behind the present one for a moment,
   where nobody sees it: the browser paints it there for the first time, and that is what takes long. */
const lazy = [...document.images].filter((i) => i.loading === "lazy"), fresh = rooms.slice(1).map((room) => room.closest("section, footer"));
const whenIdle = window.requestIdleCallback ?? ((f) => setTimeout(f, 60));
async function prepare() {
  putBack();
  if (!lazy.length && !fresh.length) return;
  if (!flight && !ground.moves) {
    if (lazy.length) { const next = lazy.shift(); next.loading = "eager"; await next.decode().catch(() => {}); }
    else {
      const next = fresh.shift(), { top, bottom } = next.getBoundingClientRect();
      if (top >= innerHeight || bottom <= 0) { behind = next; next.style.translate = `0 ${-top}px`; next.style.zIndex = -1; }
    }
  }
  setTimeout(() => whenIdle(prepare, { timeout: 400 }), behind ? 70 : 20);
}
on("lean", putBack); on("leave", putBack); on("here", putBack);
if (!free()) addEventListener("load", () => setTimeout(prepare, 200));


/* 2  Copy buttons ---------------------------------------------------------- */

const icon = (d) => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${d}"/></svg>`;
const COPY = icon("M9 9V5.5A1.5 1.5 0 0 1 10.5 4h8A1.5 1.5 0 0 1 20 5.5v8a1.5 1.5 0 0 1-1.5 1.5H15M5.5 9h8a1.5 1.5 0 0 1 1.5 1.5v8a1.5 1.5 0 0 1-1.5 1.5h-8A1.5 1.5 0 0 1 4 18.5v-8A1.5 1.5 0 0 1 5.5 9z");
const DONE = icon("M5 12.5 10 17.5 19 7");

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

for (const box of $$(".command, .code")) {
  const button = Object.assign(document.createElement("button"), { type: "button", className: "copy", innerHTML: COPY, ariaLabel: "Copy" });
  button.addEventListener("click", async () => {
    await copy($("code", box).textContent);
    button.innerHTML = DONE;
    button.ariaLabel = "Copied";
    setTimeout(() => { button.innerHTML = COPY; button.ariaLabel = "Copy"; }, 1800);
  });
  box.append(button);
}


/* 3  What lives in the rooms ------------------------------------------------ */

const chance = (a, b) => a + Math.random() * (b - a);

// Nothing moves in a room that nobody sees. A room that only touches the edge of the window is not seen.
const seen = new Map();
const watcher = new IntersectionObserver((entries) => {
  for (const { target, intersectionRatio } of entries) {
    const is = intersectionRatio > .005;
    if (seen.get(target) === is) continue;
    seen.set(target, is); target.classList.toggle("is-away", !is); target.dispatchEvent(new Event(is ? "seen" : "unseen"));
  }
}, { threshold: [0, .01] });
for (const room of rooms) watcher.observe(room);

// Is somebody there? After a while without a sign of life the page sleeps, and wakes with the first one.
const awake = { yes: true, timer: 0, listeners: [] };
function sign() {
  clearTimeout(awake.timer);
  awake.timer = setTimeout(() => { awake.yes = false; awake.listeners.forEach((f) => f(false)); }, 20000);
  if (awake.yes) return;
  awake.yes = true; awake.listeners.forEach((f) => f(true));
}
for (const what of ["pointermove", "pointerdown", "scroll", "keydown", "focus", "resize"]) addEventListener(what, sign, { passive: true });
sign();

// Something small that happens now and then, only while its room is seen and somebody is there.
function nowAndThen(room, from, to, f) {
  let timer = 0;
  const next = () => { clearTimeout(timer); if (awake.yes) timer = setTimeout(() => { if (!calm.matches && !document.hidden && !flight) f(); next(); }, chance(from, to)); };
  room.addEventListener("seen", next);
  room.addEventListener("unseen", () => clearTimeout(timer));
  awake.listeners.push((yes) => (yes && seen.get(room) ? next() : clearTimeout(timer)));
}

// The family blinks and knits by itself, and nobody can stop a picture. So in a sleeping page a copy that stands still takes its place.
const stills = [];
awake.listeners.push((yes) => {
  for (const [img, still] of stills.splice(0)) { still.replaceWith(); img.style.visibility = ""; }
  if (yes || !drawn.matches) return;
  for (const img of $$("img[src^='family/']")) {
    const box = img.getBoundingClientRect();
    if (!img.complete || !box.width || box.bottom < -innerHeight || box.top > 2 * innerHeight || getComputedStyle(img).visibility === "hidden") continue;      // the browser also paints what is just outside
    const still = Object.assign(document.createElement("canvas"), { className: img.className, width: Math.round(box.width * devicePixelRatio), height: Math.round(box.height * devicePixelRatio) });
    still.style.cssText = img.style.cssText;
    still.getContext("2d").drawImage(img, 0, 0, still.width, still.height);
    img.after(still); img.style.visibility = "hidden"; stills.push([img, still]);
  }
});


/* 3a  The surface: he leaps into the hole, and we follow him down the tunnel */

{
  const surface = $("#surface"), hero = $(".hero", surface), sky = $(".sky", surface), faller = $(".faller");
  let leap = 0;
  const pose = (name) => { if ((hero.dataset.pose ?? "sits") !== name) hero.dataset.pose = name; };

  // Down the tunnel to his place in the second room, and up again. He stays in the window, and the tunnel rushes past him.
  // Each line: ms after the start of the glide, where he is, seen from his place in px of the drawing, his size and his turn.
  const FALL = [[320, 126, -703, .55, 0], [400, 119, -528, .64, 6], [500, 70, -311, .76, 13], [600, 20, -141, .88, 10], [700, 4, -35, .96, 4], [800, -2, 12, 1.01, -1], [1000, 0, 0, 1, 0]];
  const RISE = [[0, 0, 0, 1, 0], [100, 8, -68, .98, 3], [200, 45, -226, .88, 9], [300, 98, -419, .74, 12], [400, 121, -602, .62, 5], [470, 126, -705, .55, 0], [820, 126, -705, .55, 0]];
  function falls(way) {
    const u = faller.offsetWidth / 460, delay = way[0][0], duration = way.at(-1)[0] - delay;
    faller.animate(way.map(([at, x, y, size, turn]) => ({ offset: (at - delay) / duration, transform: `translate(${x * u}px, ${y * u}px) rotate(${turn}deg) scale(${size})` })), { delay, duration, fill: "backwards" });
  }

  // He gets ready while one leans on the ground, and leaps when it breaks.
  on("lean", (dir, room, part) => { if (room === 0 && !leap) pose(dir > 0 && part > 0 ? "crouches" : "sits"); });
  on("leave", (from, to) => {
    if (calm.matches || !drawn.matches) return;
    if (from === 0 && to > 0 && scrollY < innerHeight * .3) {
      const ready = hero.dataset.pose === "crouches";
      pose("crouches"); clearTimeout(leap);
      leap = setTimeout(() => pose("leaps"), ready ? 0 : 50);
      if (to === 1) falls(FALL);
    } else if (from === 1 && to === 0) { pose("away"); falls(RISE); clearTimeout(leap); leap = setTimeout(() => pose("returns"), 480); }
  });
  on("arrive", (room) => { clearTimeout(leap); leap = 0; if (room === 0) pose("sits"); else if (hero.dataset.pose === "leaps") pose("away"); });
  on("here", (room) => { if (room === 0 && !flight) { clearTimeout(leap); leap = 0; pose("sits"); } });

  // On the way down the sky stays behind, the far clouds most of all.
  let last = -1;
  addEventListener("scroll", () => {
    const y = Math.min(scrollY, innerHeight * 1.1);
    if (y === last || calm.matches) return;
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
    const box = svg.getBoundingClientRect(), u = box.width / 1440, x0 = (sheet.getBoundingClientRect().right - box.left) / u - 8, x1 = (paper.getBoundingClientRect().left - box.left) / u + 14, bend = (x1 - x0) * .55;
    for (const t of threads) {
      t.group.style.display = t.at ? "" : "none";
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
  function run() {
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
    if (!calm.matches) return run();
    for (const t of threads) t.at = t.goal;
    draw();
  }

  function light(lit) {
    for (const t of threads) for (const e of [t.element, t.group, t.field]) e.classList.toggle("is-lit", t === lit);
    svg.append(lit.group);
    note.textContent = threads.every((t) => !t.input?.checked) ? "Only the title is left. Still a page." : isOn(lit) ? lit.element.dataset.note : "Commented out, and gone.";
  }

  for (const t of threads) {
    t.element.addEventListener("pointerenter", (e) => e.pointerType !== "touch" && light(t));
    (t.input ?? t.element).addEventListener("focus", () => light(t));
    t.field.addEventListener("pointerenter", () => light(t));
    if (t.input) t.input.addEventListener("change", () => { light(t); grow(); });
    else t.element.addEventListener("click", () => light(t));
  }
  new ResizeObserver(draw).observe(hall); addEventListener("load", draw); document.fonts.ready.then(draw);

  // The first time somebody comes in, the roots grow one after the other.
  const mine = rooms.indexOf(hall);
  if (!calm.matches && place.room !== mine) {
    for (const t of threads) t.at = t.goal = 0;
    draw();
    let grown = false;
    on("here", (room) => {
      if (room !== mine || grown) return;
      grown = true;
      threads.forEach((t, i) => setTimeout(() => { t.goal = isOn(t) ? 1 : 0; run(); }, 120 + i * 90));
    });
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
  const afresh = (img) => { const next = img.cloneNode(); next.src = `${img.src.split("?")[0]}?${times}`; img.replaceWith(next); };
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
  nowAndThen(foot, 1800, 5200, () => (Math.random() < .68 ? blink(Math.random() < .25) : twitch()));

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
