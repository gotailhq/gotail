// Checks the admin in a real browser.
//
// Usage: node frontend/tests/admin.mjs [part of a check's name]

import { sleep, start } from "./browser.mjs";

const only = process.argv[2] ?? "";
const checks = [];
const check = (name, fn) => checks.push({ name, fn });

const same = (got, want) => (JSON.stringify(got) === JSON.stringify(want) ? "" : `got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
const value = (page, selector) => page.run((s) => document.querySelector(s)?.value, selector);
const failure = "[data-slot=alert-root], .alert";
const toast = (page, text) => page.until((t) => document.body.innerText.includes(t), text);
const input = (name) => `input[name="${name}"]`;

// hold keeps the answers to PUT requests back until release is called.
const hold = (page) =>
  page.run(() => {
    const real = window.fetch;
    const gate = new Promise((r) => (window.release = r));
    window.held = 0;
    window.fetch = async (url, init) => {
      const answer = await real(url, init);
      if (init?.method === "PUT") {
        window.held++;
        await gate;
      }
      return answer;
    };
  });

async function field(page, path, name) {
  const { body } = await page.api("GET", path);
  return body.fields.find((f) => f.name === name)?.value ?? "";
}

let pages = 0;
async function newPage(page, values = {}) {
  const title = `Page ${++pages}`;
  const made = await page.api("POST", "/pages", { parent: "1", content_type: "models.Article", title, slug: `page-${pages}` });
  if (made.status !== 201) throw new Error(`cannot create a page: ${JSON.stringify(made)}`);
  const path = `/pages/${made.body.id}`;
  const { body } = await page.api("GET", path);
  const all = Object.fromEntries(body.fields.map((f) => [f.name, f.value ?? ""]));
  const saved = await page.api("PUT", path, { ...all, headline: "Old", notes: "Note", body: "<p>Text</p>", rating: "3", price: "1", ...values });
  if (saved.status !== 200) throw new Error(`cannot fill the page: ${JSON.stringify(saved)}`);
  return path;
}

check("a setting can be saved twice", async (page) => {
  await page.open("/settings/options", input("Motto"));
  for (const motto of ["Second", "Third"]) {
    await page.type(input("Motto"), motto);
    await page.save();
    if (!(await page.until(async (m) => (await (await fetch("/admin/api/settings/options")).json()).fields.some((f) => f.value === m), motto))) {
      return `${motto} was not saved`;
    }
    await page.until(() => !document.body.innerText.includes("Unsaved edits"));
  }
  return same(await page.run(() => document.title.includes("Settings — Options")), true);
});

check("a form that cannot be loaded says so", async (page) => {
  for (const path of ["/settings/nothing", "/settings/sites/999", "/settings/groups/nobody", "/settings/redirects/999"]) {
    await page.open(path, "main");
    if (!(await page.until(() => /not found|unknown/i.test(document.querySelector("main").innerText)))) return `${path} shows no error`;
  }
});

check("a script's field editor starts with the value", async (page) => {
  const path = await newPage(page, { notes: "Keep me" });
  await page.open(path, ".plain-editor");
  return same(await value(page, ".plain-editor"), "Keep me");
});

check("a script can register everything inside ready", async (page) => {
  if (!(await page.until(() => document.querySelector(".works")))) return "the dashboard card is missing";
  const card = await page.run(() => document.querySelector(".works").textContent);
  const path = await newPage(page);
  await page.open(path, "[aria-label='Add a signature']");
  return same(card, "true admin@example.com");
});

check("text typed while a save is running is kept", async (page) => {
  const path = await newPage(page);
  await page.open(path, input("headline"));
  await hold(page);
  await page.type(input("headline"), "New");
  await page.save();
  await page.until(() => window.held);
  await page.type(input("headline"), "Newer");
  await page.run(() => window.release());
  await toast(page, "Draft saved");
  await sleep(400);
  return (
    same(await value(page, input("headline")), "Newer") ||
    same(await field(page, path, "headline"), "New") ||
    same(await page.run(() => document.body.innerText.includes("Unsaved edits")), true)
  );
});

check("a saved form never shows the old text again", async (page) => {
  const path = await newPage(page);
  await page.open(path, input("headline"));
  await page.type(input("headline"), "New");
  await page.run((s) => {
    window.seen = new Set();
    const look = () => {
      window.seen.add(document.querySelector(s)?.value);
      requestAnimationFrame(look);
    };
    look();
  }, input("headline"));
  await page.save();
  await toast(page, "Draft saved");
  await sleep(400);
  return same(await page.run(() => [...window.seen]), ["New"]);
});

check("an error goes away once a save works", async (page) => {
  const path = await newPage(page);
  await page.open(path, input("title"));
  await page.type(input("title"), " ");
  await page.save();
  if (!(await page.until((s) => document.querySelector(s), failure))) return "no error for an empty title";
  await page.type(input("title"), "Better");
  await page.save();
  await toast(page, "Draft saved");
  await sleep(300);
  return same(await page.run((s) => !!document.querySelector(s), failure), false);
});

check("a dismissed error comes back when it happens again", async (page) => {
  const path = await newPage(page);
  await page.open(path, input("title"));
  for (let i = 0; i < 2; i++) {
    await page.type(input("title"), i ? "  " : " ");
    await page.save();
    if (!(await page.until((s) => document.querySelector(s), failure))) return `no error at attempt ${i + 1}`;
    await page.click(".alert button");
    await page.until((s) => !document.querySelector(s), failure);
  }
});

check("Ctrl+S saves the number being typed", async (page) => {
  const path = await newPage(page);
  await page.open(path, input("title"));
  await page.type(await page.labelled("Rating"), "4");
  await page.save();
  await toast(page, "Draft saved");
  return same(await field(page, path, "rating"), "4");
});

check("a number outside its range is shown as it is", async (page) => {
  await page.open("/pages", "main");
  const made = await page.api("POST", "/pages", { parent: "1", content_type: "models.Article", title: "Unrated", slug: "unrated" });
  await page.open(`/pages/${made.body.id}`, input("title"));
  return same(await value(page, await page.labelled("Rating")), "0");
});

check("a whole number takes no decimals", async (page) => {
  const path = await newPage(page);
  await page.open(path, input("title"));
  const rating = await page.labelled("Rating");
  await page.type(rating, "2.4");
  return same((await value(page, rating)).includes("."), false);
});

check("a decimal is not rounded", async (page) => {
  const path = await newPage(page, { price: "2" });
  await page.open(path, input("title"));
  await page.type(await page.labelled("Price"), "12.34567");
  await page.key("Tab", "Tab");
  await page.save();
  await toast(page, "Draft saved");
  return same(await field(page, path, "price"), "12.34567");
});

const newSnippet = async (page, table, values) => (await page.api("POST", `/snippets/${table}`, values)).body.id;
const parts = (...items) => JSON.stringify({ items });

check("a decimal does not block the save button", async (page) => {
  const id = await newSnippet(page, "movies", { Name: "Solaris" });
  await page.open(`/snippets/movies/${id}`, input("Name"));
  if (await value(page, await page.labelled("Stars"))) return "an empty number shows a value";
  await page.type(await page.labelled("Price"), "1.5");
  await page.click("Save");
  await page.until(() => location.pathname.endsWith("/movies"));
  return same(await field(page, `/snippets/movies/${id}`, "Price"), "1.5");
});

check("a number out of range is explained", async (page) => {
  const id = await newSnippet(page, "movies", { Name: "Stalker" });
  await page.open(`/snippets/movies/${id}`, input("Name"));
  await page.type(await page.labelled("Stars"), "7");
  await page.click("Save");
  return (await toast(page, "must be at most 5")) ? "" : "no reason given";
});

check("typing while an entry is saved does not lock its form", async (page) => {
  const id = await newSnippet(page, "movies", { Name: "Mirror" });
  await page.open(`/snippets/movies/${id}`, input("Name"));
  await hold(page);
  await page.type(input("Name"), "Mirror 2");
  await page.save();
  await page.until(() => window.held);
  await page.send("Input.insertText", { text: "x" });
  await page.run(() => window.release());
  if (!(await page.until(() => location.pathname.endsWith("/movies")))) return "still on the form";
  return same(await field(page, `/snippets/movies/${id}`, "Name"), "Mirror 2");
});

check("a refused publish does not bring the old text back", async (page) => {
  const path = await newPage(page);
  await page.open(path, input("headline"));
  await page.run(() => {
    const real = window.fetch;
    window.fetch = (url, init) =>
      String(url).endsWith("/publish") ? Promise.resolve(new Response('{"error":"not today"}', { status: 403 })) : real(url, init);
  });
  await page.type(input("headline"), "New");
  await page.click("Publishing actions");
  await page.click("[role=menuitem]");
  if (!(await toast(page, "not today"))) return "no error";
  await page.click("a[href='/admin/pages']");
  await page.until(() => document.querySelector("main table"));
  await page.run((p) => history.pushState({}, "", `/admin${p}`) ?? dispatchEvent(new PopStateEvent("popstate", { state: {} })), path);
  await page.until((s) => document.querySelector(s), input("headline"));
  return same(await value(page, input("headline")), "New");
});

check("a script can change the text and save it", async (page) => {
  for (const source of [false, true]) {
    const path = await newPage(page);
    await page.open(path, ".editor-surface p");
    if (source) await page.click("View source");
    else await page.run(() => getSelection().selectAllChildren(document.querySelector(".editor-surface p")));
    await page.click("Finish");
    if (!(await toast(page, "Draft saved"))) return "it was not saved";
    const problem = same(await field(page, path, "body"), source ? "<p>Text</p>AB" : "<p>AB</p>");
    if (problem) return problem;
  }
});

check("a script action that asks first keeps the selection", async (page) => {
  const path = await newPage(page);
  await page.open(path, ".editor-surface p");
  await page.run(() => getSelection().selectAllChildren(document.querySelector(".editor-surface p")));
  await page.click("Quote");
  await page.until(() => document.querySelector("[role=alertdialog]"));
  await page.click("[role=alertdialog] button:last-of-type");
  const text = await page.until(() => document.querySelector(".editor-surface").textContent.replace("Text", "") && document.querySelector(".editor-surface").textContent);
  return same(text, "[Text]");
});

check("a snippet made two choosers deep is the one that is saved", async (page) => {
  const path = await newPage(page, { parts: parts({ type: "any_snippet", value: { snippet_type: "movies", snippet_id: 0 } }) });
  await page.open(path, "main");
  await page.click("Choose snippet");
  await page.click("Add snippet");
  await page.type(await page.labelled("Name"), "Outer movie");
  await page.click("[role=dialog] form button[type=button]:not([aria-label])");
  await page.until(() => document.querySelectorAll("[role=dialog]").length === 2);
  await page.click("Add snippet");
  await page.until(() => [...document.querySelectorAll("[role=dialog]")].at(-1).querySelector("form input"));
  await page.run(() => [...document.querySelectorAll("[role=dialog]")].at(-1).querySelector("form input").setAttribute("id", "inner-name"));
  await page.type("#inner-name", "Inner author");
  await page.click("Add snippet");
  await sleep(500);
  const count = async (table, q) => (await page.api("GET", `/snippets/${table}?q=${q}`)).body.total;
  return same([await count("authors", "Inner"), await count("movies", "Outer")], [1, 0]);
});

check("a list goes back when its last page is emptied", async (page) => {
  await page.run(async () => {
    for (let i = 0; i < 21; i++) {
      const form = new FormData();
      form.append("file", new File([`text ${i}`], `file-${i}.txt`, { type: "text/plain" }));
      await fetch("/admin/api/documents/upload", { method: "POST", body: form });
    }
  });
  await page.open("/documents", "main table");
  await page.click("[data-slot=pagination-link]:not([data-active=true])");
  if (!(await page.until(() => document.querySelectorAll("main tbody tr").length === 1))) return "page 2 did not open";
  await page.click("main tbody [aria-label^=Delete]");
  await page.click("[role=alertdialog] button:last-of-type");
  return (await page.until(() => document.querySelectorAll("main tbody tr").length === 20)) ? "" : "an empty list is left";
});

check("a value that the server corrects is shown", async (page) => {
  const made = await page.api("POST", "/users", { email: "trim@example.com", password: "secret123", first_name: "Ann" });
  await page.open(`/users/${made.body.id}`, input("first_name"));
  await page.type(input("first_name"), "Ann  ");
  await page.save();
  await toast(page, "Account saved");
  await sleep(300);
  return same(await value(page, input("first_name")), "Ann");
});

check("a snippet made in a chooser does not send the form behind it", async (page) => {
  await page.open("/snippets/movies/new", input("Name"));
  await page.type(input("Name"), "Half done");
  await page.click("Choose snippet");
  await page.click("Add snippet");
  await page.type(`[role=dialog] ${input("Name")}`, "Ann");
  await page.click("[role=dialog] button[type=submit]");
  await page.until(() => !document.querySelector("#snippet-create-form"));
  await sleep(300);
  const { body } = await page.api("GET", "/snippets/movies");
  return same(body.rows.some((r) => r.cells[0] === "Half done"), false) || same(await page.run(() => location.pathname), "/admin/snippets/movies/new");
});

check("cancelling a chooser keeps the choice", async (page) => {
  const id = await newSnippet(page, "authors", { Name: "Kept" });
  const path = await newPage(page, { parts: parts({ type: "any_snippet", value: { snippet_type: "authors", snippet_id: id } }) });
  await page.open(path, input("title"));
  await page.click("Change snippet");
  await page.click("[role=dialog] [data-slot=select-trigger], [role=dialog] .select__trigger");
  await page.click("Movies");
  if (!(await page.until(() => document.querySelector("[role=dialog] .select__value").innerText.includes("Movies")))) return "the type did not change";
  await page.click("Cancel");
  await sleep(300);
  return same(await page.run(() => document.body.innerText.includes("Unsaved edits")), false);
});

check("a formatting button in source view keeps the source", async (page) => {
  const path = await newPage(page);
  await page.open(path, "[aria-label='View source']");
  await page.click("View source");
  await page.type(".editor-toolbar + div + textarea", "<p>From the source</p>");
  if (await page.run(() => !document.querySelector("[aria-label=Bold]").disabled)) await page.click("Bold");
  await page.save();
  await toast(page, "Draft saved");
  return same(await field(page, path, "body"), "<p>From the source</p>");
});

check("lines typed in the rich text editor stay apart", async (page) => {
  const path = await newPage(page, { body: "<br>" });
  await page.open(path, ".editor-surface");
  await page.run(() => document.querySelector(".editor-surface").focus());
  for (const key of ["a", "Enter", "b"]) await page.key(key, key === "Enter" ? key : `Key${key.toUpperCase()}`);
  await page.click("Bulleted list");
  await page.key("c", "KeyC");
  await page.save();
  await toast(page, "Draft saved");
  return same(await field(page, path, "body"), "<p>a</p><ul><li>bc</li></ul>");
});

check("a link typed without https leads to the site", async (page) => {
  const got = [];
  for (const typed of ["example.com/a", "/about/", "a@example.com", "https://b.example"]) {
    const path = await newPage(page);
    await page.open(path, ".editor-surface p");
    await page.run(() => getSelection().selectAllChildren(document.querySelector(".editor-surface p")));
    page.answer = typed;
    await page.click("Insert link");
    await page.save();
    await toast(page, "Draft saved");
    got.push((await field(page, path, "body")).match(/href="([^"]*)"/)?.[1]);
  }
  return same(got, ["https://example.com/a", "/about/", "mailto:a@example.com", "https://b.example"]);
});

check("a block whose type is gone can be removed", async (page) => {
  const { body } = await page.api("GET", "/pages?flat=true&q=Old%20blocks");
  const path = `/pages/${body.rows[0].id}`;
  await page.open(path, "[aria-label='Remove block']");
  await page.click("[aria-label='Remove block']");
  await toast(page, "Unsaved edits");
  await page.save();
  if (!(await toast(page, "Draft saved"))) return page.run(() => "not saved: " + document.querySelector("main").innerText);
  return same(JSON.parse(await field(page, path, "parts")).items, [{ type: "char", value: "Stays" }]);
});

check("the year of a date can be typed again", async (page) => {
  const path = await newPage(page, { starts: "2024-03-14" });
  await page.open(path, "[data-type=year]");
  await page.run(() => document.querySelector("[data-type=year]").focus());
  for (const digit of "2025") await page.key(digit, `Digit${digit}`);
  await page.save();
  await toast(page, "Draft saved");
  return same((await field(page, path, "starts")).slice(0, 10), "2025-03-14");
});

check("an old block shows what is stored, not today's default", async (page) => {
  const path = await newPage(page, { parts: parts({ type: "struct.card", value: { title: "Old" } }) });
  await page.open(path, input("title"));
  const shown = await page.run(() => [...document.querySelectorAll("input")].map((i) => i.value));
  return same([shown.includes("Old"), shown.includes("calm")], [true, false]);
});

check("a search that finds nothing keeps its box", async (page) => {
  await newSnippet(page, "movies", { Name: "Alien" });
  await page.open("/snippets/movies", "input[type=search]");
  await page.type("input[type=search]", "zzz");
  if (!(await page.until(() => document.body.innerText.includes("No match for")))) return "no message about the empty result";
  return same(await page.run(() => [document.activeElement.type, document.activeElement.value]), ["search", "zzz"]);
});

check("the global search opens what is shown", async (page) => {
  const alpha = await newSnippet(page, "movies", { Name: "Alphaville" });
  const beta = await newSnippet(page, "movies", { Name: "Betamax" });
  const box = "[role=dialog] input";
  await page.click("Search all content");
  await page.type(box, "alphaville");
  if (!(await page.until(() => document.querySelector("[role=listbox] button")?.innerText.includes("Alphaville")))) return "Alphaville was not found";
  await page.type(box, "betamax");
  await page.key("Enter", "Enter");
  await page.until(() => document.querySelector("[role=listbox] button")?.innerText.includes("Betamax"));
  if (await page.run((id) => location.pathname.endsWith(`/${id}`), alpha)) return "Enter opened a result of the last search";
  await page.key("Enter", "Enter");
  return (await page.until((id) => location.pathname.endsWith(`/movies/${id}`), beta)) ? "" : "Enter did not open Betamax";
});

check("the sidebar marks one entry", async (page) => {
  const id = await newSnippet(page, "movies", { Name: "Marked" });
  for (const [path, want] of [[`/snippets/movies/${id}`, "Movies"], ["/snippets/authors", "Snippets"]]) {
    await page.open(path, "main h2");
    await page.until(() => document.querySelector("#admin-sidebar [aria-current=page]"));
    const got = await page.run(() => [...document.querySelectorAll("#admin-sidebar [aria-current=page]")].map((a) => a.textContent));
    const problem = same(got, [want]);
    if (problem) return `${path}: ${problem}`;
  }
});

check("a refused move keeps the dialog open", async (page) => {
  const path = await newPage(page);
  await page.open("/pages", "main table");
  await page.click(`[aria-label="Select ${await page.run(async (p) => (await (await fetch(`/admin/api${p}`)).json()).page.breadcrumbs.at(-1).label, path)}"]`);
  await page.click("Move");
  await page.click("Top level");
  await page.run(() => (window.fetch = () => Promise.reject(new Error("offline"))));
  await page.click("Move here");
  await toast(page, "The action failed");
  return same(await page.run(() => !!document.querySelector("[role=dialog]")), true);
});

check("deleting several pages asks first", async (page) => {
  const path = await newPage(page);
  const title = await field(page, path, "title");
  await page.open("/pages", "main table");
  await page.click(`[aria-label="Select ${title}"]`);
  await page.click("Delete");
  if (!(await page.until(() => document.querySelector("[role=alertdialog]")))) return "no question";
  return same((await page.api("GET", path)).status, 200);
});

check("a screen that breaks leaves the sidebar", async (page) => {
  await page.run(() => {
    const real = window.fetch;
    window.fetch = (url, init) => (String(url).startsWith("/admin/api/pages") ? Promise.resolve(new Response("{}")) : real(url, init));
  });
  await page.click("Pages");
  await page.until(() => document.body.innerText.includes("Something went wrong") || document.body.innerText.includes("Unexpected"));
  page.errors = [];
  return same(await page.run(() => !!document.querySelector("main")?.innerText.includes("Something went wrong on this screen")), true);
});

check("an account without access can sign out", async (page, newTab) => {
  const other = await newTab({ own: true });
  await other.open("/login", "input");
  await page.api("POST", "/roles", { name: "readers", permissions: [] });
  await page.api("POST", "/users", { email: "reader@example.com", password: "secret123", role: "readers", is_active: "1" });
  const { status } = await other.api("POST", "/login", { email: "reader@example.com", password: "secret123" });
  if (status !== 200) return `sign-in answered ${status}`;
  await other.open("/", "button");
  await other.click("Sign out");
  return (await other.until(() => location.pathname === "/admin/login" && document.querySelector("input[type=password]"))) ? "" : "still on the same screen";
});

check("a script's row action asks before it runs", async (page) => {
  await newSnippet(page, "authors", { Name: "Zoe" });
  await page.open("/snippets/authors", "main table");
  await page.click("Greet");
  if (!(await page.until(() => /Greet \w+\?/.test(document.querySelector("[role=alertdialog]")?.innerText)))) return "no question";
  if (await page.run(() => document.body.innerText.includes("Hello "))) return "it ran before the answer";
  await page.click("[role=alertdialog] button:last-of-type");
  return (await toast(page, "Hello ")) ? "" : "it did not run";
});

check("script actions show in every form they are registered for", async (page) => {
  const author = await newSnippet(page, "authors", { Name: "Max" });
  const { body } = await page.api("GET", "/me");
  for (const [path, label] of [[`/snippets/authors/${author}`, "Greet"], [`/users/${body.user.id}`, "Print a badge"], ["/settings/redirects/new", "Try it"]]) {
    await page.open(path, ".action-bar");
    if (!(await page.until((l) => document.querySelector(`.action-bar [aria-label="${l}"]`), label))) return `${label} is missing on ${path}`;
  }
});

check("a script's block action knows the page and the form", async (page) => {
  const path = await newPage(page, { parts: parts({ type: "char", value: "shown" }, { type: "char", value: "secret" }) });
  await page.open(path, "[aria-label=Describe]");
  if ((await page.run(() => document.querySelectorAll("[aria-label=Describe]").length)) !== 1) return "applies was not asked";
  await page.type(input("headline"), "Unsaved");
  await page.click("Describe");
  return (await toast(page, "models.Article / Unsaved / shown")) ? "" : "the action was not told";
});

check("blocks can be reordered with a finger", async (page) => {
  const path = await newPage(page, { parts: parts({ type: "char", value: "one" }, { type: "char", value: "two" }) });
  await page.open(path, "[data-drag-grip]");
  await sleep(300);
  const [from, to] = await page.run(() => {
    const grips = [...document.querySelectorAll("[data-drag-grip]")];
    grips[0].scrollIntoView({ block: "center" });
    return grips.map((g) => g.getBoundingClientRect()).map((r) => ({ x: r.x + r.width / 2, y: r.y + r.height / 2 }));
  });
  const touch = (type, ...touchPoints) => page.send("Input.dispatchTouchEvent", { type, touchPoints });
  await touch("touchStart", from);
  for (let i = 1; i <= 10; i++) {
    await touch("touchMove", { x: from.x, y: from.y + ((to.y - from.y + 60) * i) / 10 });
    await sleep(20);
  }
  await touch("touchEnd");
  await sleep(400);
  await page.save();
  await toast(page, "Draft saved");
  return same(JSON.parse(await field(page, path, "parts")).items.map((b) => b.value), ["two", "one"]);
});

const { newTab, stop } = await start();
let failures = 0;
try {
  const first = await newTab();
  await first.open("/login", "input");
  await first.api("POST", "/login", { email: "admin@example.com", password: "secret123" });

  const waiting = checks.filter((c) => c.name.includes(only));
  const worker = async () => {
    for (let c; (c = waiting.shift()); ) {
      const page = await newTab();
      let problem;
      try {
        await page.open("/", "main");
        problem = (await c.fn(page, newTab)) || page.errors.join(" | ");
      } catch (err) {
        problem = err.message;
      }
      console.log(`${problem ? "FAIL" : "PASS"}  ${c.name}${problem ? ` — ${problem}` : ""}`);
      if (problem) failures++;
      await page.send("Page.close").catch(() => undefined);
    }
  };
  await Promise.all([worker(), worker(), worker(), worker()]);
} finally {
  await stop();
}
console.log(failures ? `${failures} FAILED` : "ALL PASSED");
process.exit(failures ? 1 : 0);
