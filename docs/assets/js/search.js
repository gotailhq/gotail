// Search. All pages are in one file, which is fetched when somebody wants to search.

const dialog = document.querySelector(".search"), box = dialog.querySelector("input"), list = dialog.querySelector("ol"), said = dialog.querySelector("[role=status]");
const plain = (s) => s.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();
const apart = (s) => s + " " + (s.match(/\w*[a-z][A-Z]\w*/g) ?? []).join(" ").replace(/([a-z])([A-Z])/g, "$1 $2"); // "upload size" finds MaxUploadSize
const words = (s) => plain(s).match(/[\p{L}\d]+/gu) ?? [];
const small = new Set("a an and are as at be by can do does for from get how i if in is it its make me my of on or so that the there this to use was what when where which who why will with you your".split(" "));
const weight = { "Get started": 1.15, Tutorial: 1.15, Guides: 1.1 };

let pieces, known;
const load = () => (pieces ??= fetch(dialog.dataset.index).then((r) => (r.ok ? r.json() : Promise.reject(r.status))).then((all) => {
  known = new Set(all.flatMap((p) => words(apart(`${p.head} ${p.page} ${p.text} ${p.also}`))).filter((w) => w.length > 3));
  return all.map((p) => ({ ...p, inHead: plain(apart(p.head)), inPage: plain(p.page), inText: plain(apart(p.text)), inAlso: plain(p.also) }));
}).catch(() => { pieces = undefined; return null; }));

/* 0 not there, 1 inside a word, 2 at the beginning of one, 3 a whole word */
function at(text, word) {
  let best = 0;
  for (let i = text.indexOf(word); i >= 0 && best < 3; i = text.indexOf(word, i + 1)) {
    const starts = i === 0 || !/[\p{L}\d]/u.test(text[i - 1]), ends = !/[\p{L}\d]/u.test(text[i + word.length] ?? " ");
    best = Math.max(best, starts ? (ends ? 3 : 2) : 1);
  }
  return best;
}

function rank(piece, asked) {
  let sum = 0;
  for (const w of asked) {
    const here = Math.max(10 * at(piece.inHead, w), (piece.head ? 3 : 10) * at(piece.inPage, w), 8 * at(piece.inAlso, w), 2 * at(piece.inText, w));
    if (!here) return 0;
    sum += here;
  }
  const phrase = asked.join(" ");
  if (piece.inHead.includes(phrase)) sum += 12; else if (asked.length > 1 && piece.inText.includes(phrase)) sum += 6;
  return sum * (weight[piece.part] ?? 1);
}

function find(all, asked) {
  const perPage = {};
  return all.map((piece) => ({ piece, sum: rank(piece, asked) })).filter((h) => h.sum).sort((a, b) => b.sum - a.sum)
    .filter((h) => (perPage[h.piece.page] = (perPage[h.piece.page] ?? 0) + 1) <= 3).slice(0, 12).map((h) => h.piece);
}

/* How many letters one has to change */
function apartBy(a, b) {
  let row = Array.from({ length: b.length + 1 }, (_, i) => i);
  for (let i = 1; i <= a.length; i++) {
    const next = [i];
    for (let j = 1; j <= b.length; j++) next[j] = Math.min(next[j - 1] + 1, row[j] + 1, row[j - 1] + (a[i - 1] !== b[j - 1]));
    row = next;
  }
  return row[b.length];
}
const meant = (word) => [...known].some((k) => k.includes(word)) ? word : [...known].filter((k) => Math.abs(k.length - word.length) < 3).map((k) => [apartBy(word, k), k]).filter(([n]) => n <= (word.length > 6 ? 2 : 1)).sort((a, b) => a[0] - b[0])[0]?.[1] ?? word;

/* The words around the first hit, with all hits marked */
function around(text, asked) {
  const low = plain(text), first = Math.min(...asked.map((w) => low.indexOf(w)).filter((i) => i >= 0));
  let from = Number.isFinite(first) ? Math.max(0, first - 50) : 0; if (from) from = text.indexOf(" ", from) + 1;
  let part = text.slice(from, from + 150); if (from + 150 < text.length) part = part.slice(0, part.lastIndexOf(" ")) + " …";
  return mark((from ? "… " : "") + part, asked);
}
function mark(text, asked) {
  const out = document.createDocumentFragment(), low = plain(text); let done = 0;
  if (low.length !== text.length) return document.createTextNode(text); // letters that fell apart
  for (const hit of low.matchAll(new RegExp([...asked].sort((a, b) => b.length - a.length).join("|"), "g"))) {
    out.append(text.slice(done, hit.index)); const m = document.createElement("mark"); m.textContent = text.slice(hit.index, done = hit.index + hit[0].length); out.append(m);
  }
  out.append(text.slice(done)); return out;
}

let now = -1;
const go = (to) => {
  const hits = [...list.children]; if (!hits.length) return;
  now = (to + hits.length) % hits.length;
  hits.forEach((li, i) => li.setAttribute("aria-selected", i === now)); hits[now].scrollIntoView({ block: "nearest" }); box.setAttribute("aria-activedescendant", hits[now].id);
};

const show = async () => {
  const all = await load(), typed = box.value.trim(), every = [...new Set(words(typed))], big = every.filter((w) => !small.has(w));
  let asked = big.length ? big : every;
  if (!all) { said.textContent = "The search did not load. Try again in a moment."; return; }
  let hits = asked.length ? find(all, asked) : [], instead = "";
  if (asked.length && !hits.length) { const guess = asked.map(meant); if (guess.join() !== asked.join()) { asked = guess; hits = find(all, asked); instead = hits.length ? `Nothing for “${typed}”. Here is “${guess.join(" ")}”.` : ""; } }
  list.replaceChildren(...hits.map((p, i) => {
    const li = document.createElement("li"), a = document.createElement("a"), where = document.createElement("small"), head = document.createElement("strong"), text = document.createElement("span");
    li.id = `hit-${i}`; li.role = "option"; a.href = p.url; a.tabIndex = -1;
    where.textContent = p.head ? `${p.part} · ${p.page}` : p.part; head.append(mark(p.head || p.page, asked)); text.append(around(p.text, asked));
    a.append(where, head, text); li.append(a); li.addEventListener("pointermove", () => now !== i && go(i)); return li;
  }));
  now = -1; box.setAttribute("aria-expanded", hits.length > 0); box.removeAttribute("aria-activedescendant"); if (hits.length) go(0); list.scrollTop = 0;
  said.textContent = instead || (asked.length && !hits.length ? `Nothing down here about “${typed}”.` : ""); said.classList.toggle("alone", !hits.length);
};

const open = () => { if (dialog.open) return; document.querySelector("#pages:popover-open")?.hidePopover(); dialog.showModal(); box.select(); load(); };
for (const button of document.querySelectorAll(".ask")) button.addEventListener("click", open);
box.addEventListener("input", show);
box.addEventListener("keydown", (e) => {
  if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); go(now + (e.key === "ArrowDown" ? 1 : -1)); }
  if (e.key === "Enter") { e.preventDefault(); list.children[now]?.firstChild.click(); }
});
list.addEventListener("click", (e) => e.target.closest("a") && !e.ctrlKey && !e.metaKey && !e.shiftKey && dialog.close());
dialog.addEventListener("click", (e) => e.target === dialog && dialog.close()); // beside it
addEventListener("keydown", (e) => {
  if (e.key.toLowerCase() === "k" && (e.ctrlKey || e.metaKey) || e.key === "/" && !e.ctrlKey && !e.metaKey && !document.querySelector(".finder") && !e.target.closest("input, textarea")) { e.preventDefault(); open(); }
});
addEventListener("pagehide", () => dialog.close());
if (/Mac|iP/.test(navigator.platform)) for (const key of document.querySelectorAll(".ask kbd")) key.textContent = "⌘ K";
