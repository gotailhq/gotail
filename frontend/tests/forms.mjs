// Checks the admin's forms in a real browser.
//
// Usage: node frontend/tests/forms.mjs [part of a check's name]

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
        problem = (await c.fn(page)) || page.errors.join(" | ");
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
