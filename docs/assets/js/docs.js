// GoTail docs. Everything on the pages is there without it.

import "./search.js";

const $ = (what, from = document) => from.querySelector(what);
const $$ = (what, from = document) => [...from.querySelectorAll(what)];
const calm = matchMedia("(prefers-reduced-motion: reduce)");


/* Copy buttons. A block that puts its code together itself says so with its own `text`. */

for (const button of $$(".copy")) button.addEventListener("click", async () => {
  const code = $("code", button.closest(".code"));
  try {
    await navigator.clipboard.writeText(code.text?.() ?? code.textContent);
  } catch {
    getSelection().selectAllChildren(code); document.execCommand("copy"); getSelection().removeAllRanges();
  }
  button.textContent = "Copied"; setTimeout(() => (button.textContent = "Copy"), 1600);
});


/* Examples for several routers or web servers, and pages with two ways through them. One click shows all that is for another one, and an
   example that was clicked stays where it is. */

if ($(".choice")) {
  const page = document.documentElement, tops = $$(".choice").filter((c) => !c.closest("[data-for]")); // those for the whole page
  const press = () => { for (const c of tops) for (const b of $$("button", c)) b.setAttribute("aria-pressed", b.value === page.dataset[c.dataset.of]); };
  const take = (of, name) => { page.dataset[of] = name; press(); dispatchEvent(new Event("scroll")); }; // the list of headlines looks anew
  const same = (box, name) => {
    while (box.previousElementSibling?.dataset.for) box = box.previousElementSibling;
    while (box.dataset.for !== name) box = box.nextElementSibling;
    return box;
  };
  for (const button of $$(".choice button")) button.addEventListener("click", () => {
    const { of } = button.parentElement.dataset; // router, server or way
    if (button.value === page.dataset[of]) return;
    const before = button.getBoundingClientRect().top, box = button.closest("[data-for]");
    take(of, button.value);
    try { localStorage[of] = button.value; } catch { /* then it is for this visit */ }
    const at = new URL(location);
    if (at.searchParams.has(of)) { at.searchParams.set(of, button.value); history.replaceState(null, "", at); }
    if (!box) return;
    const now = $(`button[value="${button.value}"]`, same(box, button.value));
    scrollBy({ top: now.getBoundingClientRect().top - before, behavior: "instant" }); now.focus({ preventScroll: true });
  });
  press();
  const lead = () => { // a link can lead to a headline of the other way
    const to = document.getElementById(location.hash.slice(1)), name = to?.closest("[data-for]")?.dataset.for;
    const top = name && tops.find((c) => $(`button[value="${name}"]`, c));
    if (top && page.dataset[top.dataset.of] !== name) { take(top.dataset.of, name); to.scrollIntoView(); }
  };
  lead(); addEventListener("hashchange", lead);
}


/* Names such as YOUR_SERVER_IP. A click makes a field of one, and what is written there stands in its place on the whole page, and on all
   other pages. */

if ($(".yours")) {
  const last = {}, tidy = {
    YOUR_PROJECT: (text) => text.toLowerCase().replace(/[^a-z0-9_-]+/g, "-").replace(/^[-\d]+|-+$/g, ""), // the name of an account and of files
    YOUR_SERVER_IP: (text) => text.replace(/^\w+:\/\//, "").replace(/[/\s].*/, ""),
    YOUR_DOMAIN: (text) => text.toLowerCase().replace(/^\w+:\/\//, "").replace(/[/\s].*/, ""),
  };
  const show = (name, text) => {
    for (const y of $$(`span[data-name=${name}]`)) { y.textContent = text || name; y.classList.toggle("filled", !!text); }
  };
  const keep = (name, text) => {
    last[name] = text = tidy[name](text.trim()); show(name, text);
    try { text ? (localStorage[name] = text) : localStorage.removeItem(name); } catch { /* then it is for this page */ }
  };
  const write = (y) => {
    const { name } = y.dataset, box = document.createElement("input"), before = last[name] ?? "";
    box.className = "yours"; box.value = before; box.placeholder = name; box.spellcheck = false; box.autocomplete = box.autocapitalize = "off";
    box.setAttribute("aria-label", name.replaceAll("_", " ").toLowerCase());
    const fit = () => (box.style.width = `calc(${box.value.length || name.length}ch + 6px)`); // the font has letters of one width
    box.addEventListener("input", () => { fit(); show(name, box.value.trim()); });
    box.addEventListener("keydown", (e) => {
      if (e.key === "Escape") box.value = before;
      if (e.key === "Escape" || e.key === "Enter") { e.preventDefault(); box.blur(); y.focus({ preventScroll: true }); }
    });
    box.addEventListener("blur", () => { box.replaceWith(y); keep(name, box.value); });
    y.replaceWith(box); fit(); box.focus({ preventScroll: true }); box.select();
  };
  for (const y of $$(".yours")) {
    const { name } = y.dataset;
    y.title = "Write your own"; y.tabIndex = name in last ? -1 : 0; // the keyboard stops at the first of each
    if (!(name in last)) { try { last[name] = localStorage[name]; } catch { last[name] = undefined; } if (last[name]) show(name, last[name]); }
    y.addEventListener("click", () => write(y));
    y.addEventListener("keydown", (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); write(y); } });
  }
}


/* The list of all pages: the bite is in view, also when the window is lower than the list */

{
  const list = $("#pages"), here = $("[aria-current]", list), close = () => list.matches(":popover-open") && list.hidePopover();
  const show = () => { if (!here) return; const low = Math.min(list.getBoundingClientRect().bottom, innerHeight) - 24; list.scrollTop += Math.max(0, here.getBoundingClientRect().bottom - low); };
  show(); list.addEventListener("toggle", (e) => e.newState === "open" && show());
  const cut = () => list.classList.toggle("cut", list.scrollTop > 0); // then it fades out at the top
  list.addEventListener("scroll", cut, { passive: true }); new ResizeObserver(cut).observe(list);
  addEventListener("pagehide", close); // or it lies over the page again when one comes back
  matchMedia("(min-width: 861px)").addEventListener("change", close); // it has a place of its own there
}


/* Where one is on this page */

if ($(".toc")) {
  const links = $$(".toc a"), parts = links.map((a) => $(a.hash));
  const here = () => {
    const end = scrollY + innerHeight >= document.documentElement.scrollHeight - 4; // the last part may be too short to get to the top
    const isHere = (p) => p.offsetParent, isReached = (p) => isHere(p) && (end || p.getBoundingClientRect().top < Math.min(innerHeight * 0.4, 400)); // without those of the other way
    const now = Math.max(parts.findIndex(isHere), parts.findLastIndex(isReached));
    links.forEach((a, i) => (i === now ? a.setAttribute("aria-current", "true") : a.removeAttribute("aria-current")));
  };
  addEventListener("scroll", here, { passive: true }); here();
}

/* Find a setting. The headline of its group counts too, so "history" finds all that is below it. */

if ($(".finder")) {
  const box = $("#find"), said = $(".nothing"), jump = $(".jump"), layers = $$(".layer:has(.setting)");
  $(".finder").hidden = false;

  const find = () => {
    const words = box.value.toLowerCase().split(/\s+/).filter(Boolean); let found = 0;
    for (const layer of layers) {
      const group = $("h2", layer).textContent; let hits = 0;
      for (const setting of $$(".setting", layer)) {
        const text = `${group} ${setting.textContent}`.toLowerCase(), hit = words.every((w) => text.includes(w));
        setting.hidden = !hit; if (hit) hits++;
      }
      layer.hidden = !hits; found += hits;
    }
    jump.hidden = words.length > 0; said.classList.toggle("unseen", found > 0);
    said.textContent = !words.length ? "" : found ? `${found} found.` : `No setting has “${box.value.trim()}” in it.`;
  };
  box.addEventListener("input", find);
  $(".finder").addEventListener("submit", (e) => { e.preventDefault(); if (box.value.trim()) $(".setting:not([hidden]) input")?.focus(); }); // and a phone puts its keyboard away
  addEventListener("keydown", (e) => { if (e.key === "/" && !e.ctrlKey && !e.metaKey && e.target !== box) { e.preventDefault(); box.focus(); } });
}

/* The settings that are switched on, put together to a Config */

if ($(".config")) compose($(".config"));

function compose(block) {
  const code = $("code", block), said = $("[role=status]", block), layers = block.parentElement, pull = $(".pull", block), part = $("#config-code");
  const settings = $$(".setting").map((e) => ({ e, input: $("input", e), name: $("input", e).name, value: $("input", e).value }));
  const row = (name) => $(`[data-name="${name}"]`, code);

  /* gofmt puts all values of a list in one column */
  const write = () => {
    const on = settings.filter((s) => s.input.checked), wide = Math.max(...on.map((s) => s.name.length));
    const span = (className, ...inside) => { const e = document.createElement("span"); e.className = className; e.append(...inside); return e; };
    const line = (name, ...inside) => { const e = span("row", ...inside); e.dataset.name = name; return e; };
    const rows = on.flatMap((s) => [line(s.name, "\t" + (s.name + ":").padEnd(wide + 2), span("", span(s.value[0] === '"' ? "s" : "", s.value), ",")), "\n"]);
    code.replaceChildren("app, err := gotail.", span("t", "New"), "(gotail.", span("t", "Config"), "{\n", ...rows, line("end", "})"));
    block.classList.toggle("long", Math.max(...code.textContent.split("\n").map((l) => l.replace("\t", "  ").length)) > 46);
  };
  code.text = () => code.textContent + "\n";

  /* What was there glides to its new place, what is new comes in from the left. */
  const glide = (change) => {
    const copy = $(".copy", block), places = () => new Map([...$$(".row", code), copy].map((e) => [e.dataset.name, { e, y: e.offsetTop, x: $("span", e)?.offsetLeft }]));
    const tall = block.offsetHeight, before = places(); change(); if (calm.matches) return;
    const how = { duration: 260, easing: "cubic-bezier(.2, .8, .3, 1)" }, from = (e, x, y) => (x || y) && e.animate([{ transform: `translate(${x}px, ${y}px)` }, { transform: "none" }], how);
    for (const [name, { e, y, x }] of places()) {
      const old = before.get(name);
      if (!old) e.animate([{ opacity: 0, transform: "translateX(-14px)" }, { opacity: 1, transform: "none" }], how);
      else { from(e, 0, old.y - y); if (x) from($("span", e), old.x - x, 0); }
    }
    if (tall < block.offsetHeight && getComputedStyle(pull).display === "none") block.animate([{ clipPath: `inset(0 0 ${block.offsetHeight - tall}px round 18px)` }, { clipPath: "inset(0 round 18px)" }], how);
  };

  let quiet;
  const say = (text) => {
    said.textContent = text; clearTimeout(quiet);
    quiet = setTimeout(() => { const n = settings.filter((s) => s.input.checked).length; said.textContent = n === 1 ? "One setting. It would do." : n === settings.length ? "All of them. You are thorough." : `${n} settings.`; }, 2600);
  };
  const light = (name) => { for (const s of settings) { s.e.classList.toggle("lit", s.name === name); row(s.name)?.classList.toggle("lit", s.name === name); } };

  for (const s of settings) {
    s.input.addEventListener("click", (e) => {
      if (!s.input.hasAttribute("aria-disabled")) return;
      e.preventDefault(); say(`${s.name} is required. It stays.`);
      if (!calm.matches) s.input.animate([{ transform: "none" }, { transform: "translateX(-5px)" }, { transform: "translateX(4px)" }, { transform: "none" }], 240);
    });
    s.input.addEventListener("change", () => {
      glide(write); light(s.name); say(`${s.name} is ${s.input.checked ? "in" : "out"}.`);
      if (s.input.checked && part.scrollHeight > part.clientHeight) part.scrollTop = row(s.name).offsetTop - part.clientHeight / 2;
      if (!calm.matches && getComputedStyle(pull).display !== "none") block.animate([{ translate: "0 0" }, { translate: "0 -9px" }, { translate: "0 0" }], { duration: 260, easing: "ease-out" }); // the bar nods
    });
    s.e.addEventListener("pointerenter", (e) => e.pointerType !== "touch" && light(s.name)); s.e.addEventListener("pointerleave", () => light());
    s.e.addEventListener("focusin", () => light(s.name)); s.e.addEventListener("focusout", () => light());
  }
  code.addEventListener("pointerover", (e) => light(e.target.closest(".row")?.dataset.name)); code.addEventListener("pointerleave", () => light());

  /* On a small screen: how much of it is below the edge, up and down again, and whether it lies in its own place */
  const lift = (yes) => { block.classList.toggle("up", yes); pull.setAttribute("aria-expanded", yes); $(".unseen", pull).textContent = yes ? "Hide the code" : "Show the code"; };
  pull.addEventListener("click", () => lift(!block.classList.contains("up")));
  block.addEventListener("keydown", (e) => { if (e.key === "Escape" && block.classList.contains("up")) { lift(false); pull.focus(); } });
  new ResizeObserver(() => layers.style.setProperty("--tall", block.offsetHeight + "px")).observe(block);
  new IntersectionObserver(([e]) => { block.classList.toggle("down", e.isIntersecting); if (e.isIntersecting) lift(false); }, { rootMargin: "0px 0px -78px" }).observe($("#example"));

  write(); addEventListener("pageshow", write); // after going back Chrome sets the switches as they were, but later than this script
}
