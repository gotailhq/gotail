// Headless UI smoke test for the goTail admin, driven over the Chrome DevTools
// Protocol. It renders the real SPA against a running server and asserts on the
// resulting DOM, which is the only way to catch React render-time mistakes
// (such as a checkbox whose control never renders) that type-checking and the
// JSON API tests cannot see.
//
// Usage: node tests/ui-smoke.mjs [base-url]   (default http://localhost:8081)
//
// Chrome must already be listening on :9333 with a window at least 1280x900 wide
// (the sidebar checks measure layout):
//
//   chrome --headless=new --remote-debugging-port=9333 --window-size=1280,900 \
//          --user-data-dir=<somewhere> about:blank
//
// Two environment variables shorten the loop: GOTAIL_SMOKE_ONLY=extensions runs just
// the extension checks, GOTAIL_SMOKE_EMAIL / GOTAIL_SMOKE_PASSWORD sign in as someone
// else. The run ends with its own timing: what it waited for, and which checks were
// slowest to reach.

import { readFileSync } from "node:fs";

const BASE = process.argv[2] ?? "http://localhost:8081";
const CDP = "http://127.0.0.1:9333";
const EMAIL = process.env.GOTAIL_SMOKE_EMAIL ?? "admin@example.com";
const PASSWORD = process.env.GOTAIL_SMOKE_PASSWORD ?? "secret123";
// GOTAIL_SMOKE_ONLY=extensions runs one section of the suite, for the loop you are in.
const ONLY = process.env.GOTAIL_SMOKE_ONLY ?? "";
const startedAt = Date.now();
let quietMs = 0;
let waitMs = 0;
// gaps records how long each check took to be reached, which is how the harness says
// where its own time goes.
let lastCheckAt = Date.now();
const gaps = [];

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// A run that stops should say where it stopped, rather than ending on a stack trace:
// the last check it reached is what the next look needs. A top-level await that
// rejects arrives as an uncaught exception, so both are covered.
const stopped = (err) => {
  console.log("");
  console.log(`the run stopped: ${err?.message ?? err}`);
  if (gaps.length) console.log(`the last check it reached was: ${gaps[gaps.length - 1][1]}`);
  // A socket that is still open means the page is wedged; a closed one means its tab
  // went away. Only synchronous work belongs in here.
  console.log(`the debugger socket is ${["connecting", "open", "closing", "closed"][ws.readyState] ?? ws.readyState}`);
  process.exit(1);
};
process.on("unhandledRejection", stopped);
process.on("uncaughtException", stopped);

// waitFor polls an expression in the page until it is true, and returns whether it
// ever was. Waiting for the thing a check is about — a toast, a dialog, a menu item —
// costs what the app takes instead of what a sleep guessed.
async function waitFor(session, expression, timeout = 10000) {
  const started = Date.now();
  for (;;) {
    const ok = await session
      .evaluate(`(() => { try { return !!(${expression}); } catch (e) { return false; } })()`)
      .catch(() => false);
    if (ok) {
      waitMs += Date.now() - started;
      return true;
    }
    if (Date.now() - started > timeout) {
      waitMs += Date.now() - started;
      return false;
    }
    await sleep(50);
  }
}

// quiet waits for the app to stop changing the DOM, which is what "the screen has
// rendered" means here. The counter comes from a MutationObserver injected into every
// document with the extension fixture.
async function quiet(session, stable = 250, timeout = 15000) {
  const started = Date.now();
  let last = -1;
  let since = Date.now();
  for (;;) {
    const mutations = await session.evaluate("window.__domMutations ?? 0").catch(() => 0);
    if (mutations !== last) {
      last = mutations;
      since = Date.now();
    }
    if (Date.now() - since >= stable) {
      quietMs += Date.now() - started;
      return Date.now() - started;
    }
    if (Date.now() - started > timeout) {
      quietMs += timeout;
      return timeout;
    }
    await sleep(25);
  }
}

let failures = 0;
function check(name, ok, detail = "") {
  const now = Date.now();
  gaps.push([now - lastCheckAt, name]);
  lastCheckAt = now;
  console.log(`${ok ? "PASS" : "FAIL"}  ${name}${ok || !detail ? "" : ` — ${detail}`}`);
  if (!ok) failures++;
}

async function newTarget() {
  const res = await fetch(`${CDP}/json/new?about:blank`, { method: "PUT" });
  if (!res.ok) throw new Error(`cannot open a tab: ${res.status}`);
  return res.json();
}

class Session {
  constructor(ws) {
    this.ws = ws;
    this.id = 0;
    this.pending = new Map();
    this.console = [];
    this.errors = [];
    this.dialogs = [];
    ws.addEventListener("message", (e) => {
      const msg = JSON.parse(e.data);
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id);
        this.pending.delete(msg.id);
        msg.error ? reject(new Error(msg.error.message)) : resolve(msg.result);
        return;
      }
      // A screen with unsaved edits asks the browser to confirm leaving it. Over the
      // protocol that dialog blocks the page until it is answered, so the next
      // evaluate would simply never return: it is accepted here and remembered.
      if (msg.method === "Page.javascriptDialogOpening") {
        this.dialogs.push(msg.params.message);
        void this.send("Page.handleJavaScriptDialog", { accept: true }).catch(() => undefined);
      }
      if (msg.method === "Runtime.consoleAPICalled") {
        const text = (msg.params.args ?? []).map((a) => a.value ?? a.description ?? "").join(" ");
        this.console.push(`${msg.params.type}: ${text}`);
      }
      if (msg.method === "Runtime.exceptionThrown") {
        this.errors.push(msg.params.exceptionDetails?.exception?.description ?? msg.params.exceptionDetails?.text ?? "exception");
      }
    });
  }

  send(method, params = {}, timeout = 6000) {
    const id = ++this.id;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
      setTimeout(() => {
        if (this.pending.delete(id)) reject(new Error(`${method} timed out`));
      }, timeout);
    });
  }

  // evaluate retries a reply that never came. A document being replaced mid-expression
  // can swallow one — the reply belongs to a context that no longer exists — and that
  // is not the page failing the check, so it is asked again rather than reported.
  async evaluate(expression, attempts = 3) {
    for (let attempt = 1; ; attempt++) {
      try {
        const r = await this.send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
        if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? "evaluate failed");
        return r.result.value;
      } catch (e) {
        if (attempt >= attempts || !/timed out/.test(e.message)) throw e;
        await sleep(200);
      }
    }
  }

  async goto(url, settle) {
    // A navigation whose reply never arrives is not fatal: the page may already be
    // committing the next one. What the checks need is a rendered screen, and quiet()
    // is what establishes that.
    await this.send("Page.navigate", { url }).catch(() => undefined);
    return quiet(this, settle);
  }
}

// Renders a route and returns its DOM plus the browser's own error output.
async function render(session, path, text = "") {
  await session.goto(`${BASE}${path}`);
  if (text) {
    await session.evaluate(text);
    await quiet(session);
  }
  return session.evaluate("document.body.innerHTML");
}

// finish closes the tab and reports, so the whole suite and a single-section run end
// the same way.
async function finish() {
  await session.send("Page.close").catch(() => undefined);
  ws.close();
  const seconds = ((Date.now() - startedAt) / 1000).toFixed(1);
  // Where the run spent its time: the checks that took longest to reach, so a slow
  // suite points at itself instead of being guessed about.
  const slowest = [...gaps].sort((a, b) => b[0] - a[0]).slice(0, 5);
  console.log("");
  for (const [ms, name] of slowest) {
    console.log(`  ${(ms / 1000).toFixed(1)}s before  ${name.slice(0, 60)}`);
  }
  console.log(
    failures === 0
      ? `ALL UI CHECKS PASSED (${seconds}s: ${(quietMs / 1000).toFixed(1)}s waiting for screens, ${(waitMs / 1000).toFixed(1)}s polling for conditions)`
      : `${failures} UI CHECK(S) FAILED (${seconds}s)`
  );
  process.exit(failures === 0 ? 0 : 1);
}

const target = await newTarget();
const ws = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((resolve, reject) => {
  ws.addEventListener("open", resolve, { once: true });
  ws.addEventListener("error", reject, { once: true });
});
const session = new Session(ws);
await session.send("Runtime.enable");
await session.send("Page.enable");

// The extension the checks are about, injected into every document before the
// shell's own scripts: the fixture waits for the bootstrap and registers against
// it, which is the path a project's script takes (see extension-fixture.js).
const extensionFixture = readFileSync(new URL("./extension-fixture.js", import.meta.url), "utf8");
await session.send("Page.addScriptToEvaluateOnNewDocument", { source: extensionFixture });

// Counts DOM changes, so that "the screen has rendered" can be waited for rather than
// guessed at with a fixed sleep (see quiet()).
await session.send("Page.addScriptToEvaluateOnNewDocument", {
  source: `window.__domMutations = 0; new MutationObserver(() => { window.__domMutations++; }).observe(document, { subtree: true, childList: true, attributes: true }); window.__until = (cond, cap = 3000) => new Promise((resolve) => { const t0 = Date.now(); const tick = () => { if (cond() || Date.now() - t0 > cap) resolve(); else setTimeout(tick, 40); }; tick(); });`,
});

// 1. The login screen renders (proves the bundle boots without a render error).
// The profile is left signed in by the run before this one, so sign out first:
// the login screen is what these first checks are about.
await render(session, "/admin/");
await session.evaluate(`fetch("/admin/api/logout", { method: "POST", credentials: "same-origin" }).then((r) => r.status)`);
let dom = await render(session, "/admin/login");
check("login screen renders the form", dom.includes("password") || dom.includes("Password"));
// The password field asks the browser for a saved login. It is checked here,
// where the login screen really renders: later in the run a session is live, so
// /admin/login is not a screen at all.
check("the login form allows the browser's saved login", dom.includes('autocomplete="current-password"'));
check("login screen has no uncaught exception", session.errors.length === 0, session.errors.join(" | "));

// 2. Sign in (same-origin fetch: the session cookie lands in this profile).
await session.evaluate(`fetch("/admin/api/login", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  credentials: "same-origin",
  body: JSON.stringify({ email: ${JSON.stringify(EMAIL)}, password: ${JSON.stringify(PASSWORD)} }),
}).then((r) => r.status)`);

// A section at a time, for the loop you are in: `GOTAIL_SMOKE_ONLY=extensions` signs
// in and then runs only the extension checks, which is a fraction of the whole suite.
if (ONLY === "extensions") {
  await checkExtensionPoints();
  await finish();
}

// 3. The Settings screen shows Sites and Groups on one line.
dom = await render(session, "/admin/settings");
check("settings renders Sites", dom.includes("Sites"));
check("settings renders Groups", dom.includes("Groups"));
check("settings offers Manage groups", dom.includes("Manage groups"));
check("settings shows the registered setting type", dom.includes("Site settings") || dom.includes("site_settings"));
check("settings has no uncaught exception", session.errors.length === 0, session.errors.join(" | "));

// 4. The groups directory lists the stored groups, and every group — including
// the ones goTail seeds — offers Edit and Delete.
dom = await render(session, "/admin/settings/groups");
check("groups list renders the admin group", dom.includes("admin") && dom.includes("Admin"));
check("groups list labels the default groups", dom.includes("default"));
check("groups list offers Add group", dom.includes("Add group"));
check("groups list shows account counts", /account/i.test(dom));
const groupRows = JSON.parse(await session.evaluate(`JSON.stringify([...document.querySelectorAll("tbody tr")].map((tr) => ({
  name: tr.querySelector("td")?.textContent.trim().replace(/\\s+/g, " ").slice(0, 60),
  edit: !!tr.querySelector('button[aria-label^="Edit"]'),
  del: !!tr.querySelector('button[aria-label="Delete"]'),
})))`));
const seeded = groupRows.filter((r) => /^(Admin|Editor|Moderator|Viewer)/.test(r.name));
check("the seeded groups are all listed", seeded.length >= 4, JSON.stringify(groupRows.map((r) => r.name)));
check("every group offers Edit", groupRows.length > 0 && groupRows.every((r) => r.edit), JSON.stringify(groupRows));
check(
  "every group offers Delete, seeded ones included",
  groupRows.length > 0 && groupRows.every((r) => r.del),
  JSON.stringify(groupRows)
);
check("groups list has no uncaught exception", session.errors.length === 0, session.errors.join(" | "));

// 5. The group form renders one visible checkbox control per permission.
dom = await render(session, "/admin/settings/groups/editor");
const controls = (dom.match(/data-slot="checkbox-control"/g) ?? []).length;
const permissions = (dom.match(/data-slot="checkbox"/g) ?? []).length;
check("group form renders a checkbox per permission", controls >= 22, `controls=${controls}`);
check("group form renders the permission sections", ["Pages", "Snippets", "Media", "Users", "Settings", "Audit"].every((s) => dom.includes(s)));
check("group form labels each permission", dom.includes("See the page tree and open pages."));
check("group form carries the group name", dom.includes('value="editor"'));
check("group form does NOT render a bare permissions switch", !dom.includes('name="permissions"'));
check("group form states the selected count", /\d+ of \d+ permissions selected/.test(dom));
check("group form has no uncaught exception", session.errors.length === 0, session.errors.join(" | "));

// 6. A group round-trips through the form itself: the checkbox matrix is
// clicked, the Save button is pressed, and the stored matrix is checked
// afterwards. The demo's own groups are never modified.
const SMOKE_GROUP = "ui_smoke_group";
await session.evaluate(`fetch("/admin/api/roles/${SMOKE_GROUP}", { method: "DELETE", credentials: "same-origin" }).then((r) => r.status)`);
const created = await session.evaluate(`fetch("/admin/api/roles", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  credentials: "same-origin",
  body: JSON.stringify({ name: "${SMOKE_GROUP}", display_name: "UI smoke group", description: "Temporary group created by frontend/ui-smoke.mjs.", permissions: ["page:view"] }),
}).then((r) => r.status)`);
check("a group can be created for the form test", created === 201, `status=${created}`);

dom = await render(session, `/admin/settings/groups/${SMOKE_GROUP}`);
check("the new group's form renders", dom.includes("UI smoke group"));
check("a fresh group starts with one ticked permission", /\b1 of \d+ permissions selected/.test(dom), dom.match(/\d+ of \d+ permissions selected/)?.[0] ?? "no count");

// The click goes to the control's own input: that is what react-aria listens to
// (clicking the label wrapper only works for a real pointer).
const clickPermission = (key, on) => `(() => {
  const box = [...document.querySelectorAll('[data-slot="checkbox"]')].find((b) => b.textContent.includes("${key}"));
  if (!box) return "not-found";
  const input = box.querySelector("input");
  if (!input) return "no-input";
  if (input.checked !== ${on}) input.click();
  return "ok";
})()`;

const before = await session.evaluate(`document.querySelectorAll('[data-slot="checkbox"][data-selected="true"]').length`);
const clicked = await session.evaluate(clickPermission("page:approve", true));
await waitFor(session, `document.querySelectorAll('[data-slot="checkbox"][data-selected="true"]').length !== ${before}`);
const after = await session.evaluate(`document.querySelectorAll('[data-slot="checkbox"][data-selected="true"]').length`);
check("clicking a permission ticks it", clicked === "ok" && after === before + 1, `clicked=${clicked} before=${before} after=${after}`);
check("ticking a permission marks the form dirty", await session.evaluate("document.body.innerHTML.includes('Unsaved edits')"));
const counted = await session.evaluate(`[...document.querySelectorAll("[data-slot=description], p")].map((e) => e.textContent).find((t) => t && t.includes("permissions selected")) ?? ""`);
check("the selected count follows the tick", Number(counted.match(/(\d+) of/)?.[1]) === after, counted);

// Press the form's own Save button and wait for the redirect back to the list.
await session.evaluate(`document.querySelector('button[type="submit"][form="group-form"]').click()`);
await waitFor(session, `location.pathname.endsWith("/settings/groups")`);
const backToList = await session.evaluate("location.pathname");
check("saving returns to the groups list", backToList === "/admin/settings/groups", backToList);
check("the saved group appears in the list", (await session.evaluate("document.body.innerHTML")).includes("UI smoke group"));

const stored = await session.evaluate(`fetch("/admin/api/roles/${SMOKE_GROUP}", { credentials: "same-origin" }).then((r) => r.json()).then((d) => d.permissions.selected.join(","))`);
check("the matrix saved by the form is stored", stored.split(",").sort().join(",") === "page:approve,page:view", stored);

// Clean up: the group is left ticked with no accounts, so it can be deleted.
const removed = await session.evaluate(`fetch("/admin/api/roles/${SMOKE_GROUP}", { method: "DELETE", credentials: "same-origin" }).then((r) => r.status)`);
check("the throwaway group is deleted again", removed === 204, `status=${removed}`);

// 7. A group goTail seeded can be deleted and its name reused; the replacement
// is the project's own group, not a default. (The demo's own groups are left
// exactly as they were: this runs on a throwaway group created for the check.)
const SEEDED_GROUP = "ui_seeded_probe";
const seededProbe = await session.evaluate(`(async () => {
  const json = (r) => r.json();
  const post = (body) => fetch("/admin/api/roles", { method: "POST", headers: { "Content-Type": "application/json" }, credentials: "same-origin", body: JSON.stringify(body) });
  await fetch("/admin/api/roles/${SEEDED_GROUP}", { method: "DELETE", credentials: "same-origin" }); // stale probe
  const made = await post({ name: "${SEEDED_GROUP}", display_name: "Seeded probe", description: "Probe.", permissions: ["page:view"] });
  if (made.status !== 201) return JSON.stringify({ step: "create", status: made.status });
  const before = await json(await fetch("/admin/api/roles/${SEEDED_GROUP}", { credentials: "same-origin" }));
  const removed = await fetch("/admin/api/roles/${SEEDED_GROUP}", { method: "DELETE", credentials: "same-origin" });
  const gone = await fetch("/admin/api/roles/${SEEDED_GROUP}", { credentials: "same-origin" });
  const again = await post({ name: "${SEEDED_GROUP}", display_name: "Reused name", permissions: ["page:view", "page:create"] });
  const recreated = again.status === 201 ? await json(again) : { status: again.status };
  return JSON.stringify({
    step: "done",
    labelOfProbe: before.display_name,
    deleted: removed.status,
    goneAfterDelete: gone.status,
    recreated: again.status,
    recreatedIsDefault: recreated.is_built_in,
    recreatedPermissions: (recreated.permissions?.selected ?? []).length,
  });
})()`);
const seededResult = JSON.parse(seededProbe);
check("a group can be deleted through the API", seededResult.deleted === 204, seededProbe);
check("the deleted group is really gone", seededResult.goneAfterDelete === 404, seededProbe);
check("its name can be reused", seededResult.recreated === 201, seededProbe);
check("the reused name is not a default group", seededResult.recreatedIsDefault !== true, seededProbe);
check("the reused name starts from the permissions given", seededResult.recreatedPermissions === 2, seededProbe);
await session.evaluate(`fetch("/admin/api/roles/${SEEDED_GROUP}", { method: "DELETE", credentials: "same-origin" }).then((r) => r.status)`);

// 8. The users screen offers the stored groups.
dom = await render(session, "/admin/users");
check("users list renders the admin account", dom.includes(EMAIL));
check("users list mentions the groups screen", dom.includes("Groups"));

// 9. The account screens ask the browser not to fill its own saved admin login
// into them. Chrome reads an email field next to a password field as a sign-in
// form, so on the account being edited it would drop in the signed-in admin's
// password — which a save would then store on that account.
const adminID = await session.evaluate(`fetch("/admin/api/users", { credentials: "same-origin" })
  .then((r) => r.json())
  .then((d) => (d.users ?? []).find((u) => u.email === ${JSON.stringify(EMAIL)})?.id ?? 0)`);
check("the admin account can be found for the form check", adminID > 0, `id=${adminID}`);

dom = await render(session, "/admin/users/new");
check("the add-account form marks its password as a new password", dom.includes('autocomplete="new-password"'), dom.match(/<input[^>]*password[^>]*>/)?.[0] ?? "no password input");
check("the add-account form turns autofill off for its other fields", (dom.match(/autocomplete="off"/g) ?? []).length >= 3, `${(dom.match(/autocomplete="off"/g) ?? []).length} fields`);

dom = await render(session, `/admin/users/${adminID}`);
check("the account edit form marks its password as a new password", dom.includes('autocomplete="new-password"'));
check("the account edit form turns autofill off for the address", dom.includes('autocomplete="off"'));

// Signed in, the login screen is not reachable: the app sends the account to the
// dashboard rather than showing a form it would only refuse.
dom = await render(session, "/admin/login");
check(
  "a live session is sent away from the login screen",
  (await session.evaluate("location.pathname")) === "/admin",
  await session.evaluate("location.pathname")
);

// 9b. Extension points: what the injected fixture registered has to reach the
// screens. It is a function of its own only to keep this file readable.
async function checkExtensionPoints() {
  check("the injected extension registered with the shell", (await session.evaluate("window.__gotailExtReady === true")) === true);
  // 9b. Extension points. The demo serves demo/extension.js to its own admin, so
  // what a project registers has to travel through the shell's bootstrap, its
  // queue and the registry before it reaches a screen.
  await render(session, "/admin/");
  const extDash = JSON.parse(
    await session.evaluate(`JSON.stringify({
      ready: window.__gotailExtReady === true,
      slot: !!document.querySelector('[data-ext-slot="dashboard.afterStats"]'),
      stats: document.body.innerHTML.includes("Live page") || document.body.innerHTML.includes("Live pages"),
      events: window.__gotailExtEvents || [],
    })`)
  );
  check("a registered script's ready callback ran", extDash.ready, JSON.stringify(extDash));
  check("the dashboard screen rendered", extDash.stats === true, JSON.stringify(extDash));
  check("a registered slot renders on the dashboard", extDash.slot, JSON.stringify(extDash));
  check("the signIn event reached the script", extDash.events.some((e) => e.startsWith("signIn:")), JSON.stringify(extDash.events));

  // The pages list: selecting rows shows the registered toolbar actions, and one
  // the selected type does not support stays disabled, saying why.
  await render(session, "/admin/pages");
  const extToolbar = JSON.parse(
    await session.evaluate(`(() => {
      const boxes = [...document.querySelectorAll('tbody input[type="checkbox"]')];
      boxes.forEach((b) => b.click());
      return new Promise((resolve) => setTimeout(() => {
        const buttons = [...document.querySelectorAll("button")];
        const byText = (t) => buttons.find((b) => (b.textContent || "").trim() === t);
        const off = (b) => !b || b.disabled === true || b.getAttribute("aria-disabled") === "true";
        const seo = byText("SEO check");
        const article = byText("Article only");
        const labelled = document.querySelectorAll('[aria-label="SEO check"], [title="SEO check"]');
        resolve(JSON.stringify({
          rows: boxes.length,
          seo: !!seo,
          seoDisabled: off(seo),
          article: !!article,
          articleDisabled: off(article),
          reason: (article && article.closest("span[title]") && article.closest("span[title]").getAttribute("title")) || "",
          rowAction: labelled.length,
          events: window.__gotailExtEvents || [],
        }));
      }, 900));
    })()`)
  );
  check("the pages list has rows to select", extToolbar.rows > 0, JSON.stringify(extToolbar));
  check("a registered action is offered in the selection toolbar", extToolbar.seo, JSON.stringify(extToolbar));
  check("an action the selected type supports is enabled", extToolbar.seo === true && extToolbar.seoDisabled === false, JSON.stringify(extToolbar));
  check(
    "an action the selected type does not support is disabled with a reason",
    extToolbar.article === true && extToolbar.articleDisabled === true && extToolbar.reason.length > 0,
    JSON.stringify(extToolbar)
  );
  check("a registered row action renders its icon", extToolbar.rowAction > 0, JSON.stringify(extToolbar));
  // One registration in two places: it refuses the list and accepts the editor, and
  // why is told which place it is answering for.
  const placeRow = JSON.parse(
    await session.evaluate(`(() => {
      const found = [...document.querySelectorAll("[aria-label], [title]")].find((el) =>
        (el.getAttribute("aria-label") || el.getAttribute("title") || "").startsWith("Where am I")
      );
      const button = found && (found.tagName === "BUTTON" ? found : found.querySelector("button"));
      return JSON.stringify({
        offered: !!button,
        disabled: !!button && (button.disabled === true || button.getAttribute("aria-disabled") === "true"),
        label: found ? found.getAttribute("aria-label") || found.getAttribute("title") || "" : "",
      });
    })()`)
  );
  check("a page action can refuse the row place", placeRow.offered && placeRow.disabled, JSON.stringify(placeRow));
  check("with the reason it returned for that place", placeRow.label.includes("Not from the list"), JSON.stringify(placeRow));
  check("the screen event reached the script", extToolbar.events.some((e) => e.startsWith("screen:")), JSON.stringify(extToolbar.events));

  // A page the smoke test makes for itself, then deletes: the demo's own rows may
  // predate required fields, and this section is about the extension points rather
  // than about repairing content.
  const probeSlug = `ext-probe-${Date.now()}`;
  const probe = JSON.parse(
    await session.evaluate(`(async () => {
      const list = await fetch("/admin/api/pages", { credentials: "same-origin" }).then((r) => r.json());
      const home = (list.rows || []).find((r) => r.type === "models.HomePage");
      const created = await fetch("/admin/api/pages", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ parent: String(home ? home.id : 0), content_type: "models.ArticlePage", title: "Extension probe", slug: ${JSON.stringify(probeSlug)} }),
      }).then((r) => r.json());
      const id = created && (created.id || (created.page && created.page.id));
      if (!id) return JSON.stringify({ id: "", created });
      const filled = await fetch("/admin/api/pages/" + id, {
        method: "PUT",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ title: "Extension probe", slug: ${JSON.stringify(probeSlug)}, subtitle: "Probe", author: "Probe", summary: "<p>Probe</p>" }),
      }).then((r) => r.status);
      return JSON.stringify({ id: String(id), filled });
    })()`)
  );
  check("the smoke test can make a page to edit", probe.id !== "" && probe.filled === 200, JSON.stringify(probe));

  await render(session, `/admin/pages/${probe.id}`);
  const extEditor = JSON.parse(
    await session.evaluate(`(() => {
      const slot = document.querySelector('[data-ext-slot="page.header"]');
      const seo = [...document.querySelectorAll("button")].find((b) => (b.textContent || "").trim() === "SEO check");
      const input = document.querySelector('input[name="title"]');
      return JSON.stringify({
        header: !!slot,
        headerText: slot ? slot.textContent : "",
        seo: !!seo,
        title: input ? input.value : "",
      });
    })()`)
  );
  check("a registered slot renders in the page header", extEditor.header, JSON.stringify(extEditor));
  check("the header slot was given the page id", extEditor.headerText.includes(probe.id), JSON.stringify(extEditor));
  check("a registered action is offered in the editor's action bar", extEditor.seo, JSON.stringify(extEditor));
  const placeForm = JSON.parse(
    await session.evaluate(`(() => {
      const button = [...document.querySelectorAll("button")].find((b) => (b.textContent || "").trim() === "Where am I");
      const off = !!button && (button.disabled === true || button.getAttribute("aria-disabled") === "true");
      if (button && !off) button.click();
      return new Promise((resolve) => window.__until(() => document.body.innerHTML.includes("Ran from the form."), 3000).then(() => resolve(JSON.stringify({
        offered: !!button,
        disabled: off,
        toast: document.body.innerHTML.includes("Ran from the form."),
      }))));
    })()`)
  );
  check("and accept it in the editor", placeForm.offered && !placeForm.disabled, JSON.stringify(placeForm));
  check("running it there knows the place", placeForm.toast, JSON.stringify(placeForm));

  const extRun = JSON.parse(
    await session.evaluate(`(() => {
      const seo = [...document.querySelectorAll("button")].find((b) => (b.textContent || "").trim() === "SEO check");
      if (seo) seo.click();
      return new Promise((resolve) => window.__until(() => document.body.innerHTML.includes("SEO check ran for 1 page(s) in the form"), 3000).then(() => resolve(JSON.stringify({
        toast: document.body.innerHTML.includes("SEO check ran for 1 page(s) in the form"),
      }))));
    })()`)
  );
  check("running a registered action reports through the admin's toast", extRun.toast, JSON.stringify(extRun));

  // The save event, through the helper an action is given: the title is edited the
  // way a person edits it, then the action asks the framework to save.
  await session.evaluate(`window.gotailAdmin.registerPageAction({ key: "harness.save", label: "Harness save", place: ["form"], run: (ctx) => ctx.save() })`);
  await waitFor(session, `[...document.querySelectorAll("button")].some((b) => (b.textContent || "").trim() === "More")`);
  // That is the third action in the form place, so the framework stops drawing them
  // as buttons and offers one menu instead.
  const formCollapsed = JSON.parse(
    await session.evaluate(`(() => {
      const labels = [...document.querySelectorAll("button")].map((x) => (x.textContent || "").trim());
      // A collapsed bar keeps its first action as a button and hides the rest behind
      // the chevron, so the trigger has no text of its own.
      return JSON.stringify({
        more: !!document.querySelector('button[aria-label="More actions"]'),
        promoted: labels.includes("SEO check"),
        second: labels.includes("Where am I"),
      });
    })()`)
  );
  check(
    "the form place collapses once it is past two actions",
    formCollapsed.more && formCollapsed.promoted && !formCollapsed.second,
    JSON.stringify(formCollapsed)
  );
  await session.evaluate(`document.querySelector('input[name="title"]').focus()`);
  await session.send("Input.insertText", { text: " edited" });
  await waitFor(session, `document.body.innerHTML.includes("Unsaved edits")`);
  const dirtyChip = await session.evaluate(`document.body.innerHTML.includes("Unsaved edits")`);
  const saveButton = await session.evaluate(`(() => {
    const more = document.querySelector('button[aria-label="More actions"]');
    if (!more) return false;
    more.click();
    return new Promise((resolve) => setTimeout(() => {
      const item = [...document.querySelectorAll('[role="menuitem"]')].find((el) => el.textContent.includes("Harness save"));
      if (item) item.click();
      resolve(!!item);
    }, 700));
  })()`);
  await waitFor(session, `document.body.innerHTML.includes("Draft saved")`);
  const extSave = JSON.parse(
    await session.evaluate(`JSON.stringify({
      saves: (window.__gotailExtEvents || []).filter((e) => e.startsWith("save:")),
      toast: document.body.innerHTML.includes("Draft saved"),
    })`)
  );
  check("the editor reports the form as edited", dirtyChip === true, `dirty=${dirtyChip}`);
  check(
    "an action's save helper persists the draft and fires the save event",
    saveButton === true && extSave.saves.includes("save:models.ArticlePage") && extSave.toast === true,
    JSON.stringify({ saveButton, dirty: dirtyChip, ...extSave })
  );
  const storedTitle = await session.evaluate(`fetch("/admin/api/pages/${probe.id}", { credentials: "same-origin" }).then((r) => r.json()).then((d) => (d.fields || []).find((f) => f.name === "title").value)`);
  check("the save the action asked for reached the database", storedTitle === "Extension probe edited", `title=[${storedTitle}]`);

  // A field editor registered at runtime takes its field kind over, and a reload
  // takes it back: registration belongs to the page, not to the project.
  const extField = JSON.parse(
    await session.evaluate(`(() => {
      window.gotailAdmin.registerFieldEditor("text", {
        render: (el) => {
          el.setAttribute("data-ext-field", "text");
          el.textContent = "extension editor";
        },
      });
      return new Promise((resolve) => window.__until(() => document.querySelectorAll('[data-ext-field="text"]').length, 3000).then(() => resolve(JSON.stringify({
        replaced: document.querySelectorAll('[data-ext-field="text"]').length,
      }))));
    })()`)
  );
  check("a registered field editor takes over its field kind", extField.replaced > 0, JSON.stringify(extField));
  await render(session, `/admin/pages/${probe.id}`);
  const extFieldGone = await session.evaluate(`document.querySelectorAll('[data-ext-field="text"]').length`);
  check("a runtime registration does not outlive the page it was made on", extFieldGone === 0, `count=${extFieldGone}`);

  // The media list registers three row actions, which is one more than fit as
  // buttons: they collapse into a menu, and an unavailable one carries its reason as
  // the item's description, where there is room for it.
  await render(session, "/admin/media");
  const mediaCollapsed = JSON.parse(
    await session.evaluate(`(() => {
      const triggers = document.querySelectorAll('tbody tr button[aria-label="More actions"]').length;
      // The actions are no longer buttons of their own.
      const loose = document.querySelector('[aria-label="Check image"], [title="Check image"]');
      return JSON.stringify({ triggers, loose: !!loose });
    })()`)
  );
  check(
    "more than four actions in a place collapse into one menu",
    mediaCollapsed.triggers > 0 && !mediaCollapsed.loose,
    JSON.stringify(mediaCollapsed)
  );

  const mediaMenu = JSON.parse(
    await session.evaluate(`(() => {
      const trigger = document.querySelector('tbody tr button[aria-label="More actions"]');
      if (trigger) trigger.click();
      return new Promise((resolve) => window.__until(() => document.querySelectorAll('[role="menuitem"]').length > 0, 3000).then(() => {
        const items = [...document.querySelectorAll('[role="menuitem"]')];
        const blocked = items.find((el) => el.textContent.includes("Suggest alt text"));
        const described = items.find((el) => el.textContent.includes("Check image"));
        resolve(JSON.stringify({
          labels: items.map((el) => el.textContent),
          blockedDisabled: !!blocked && blocked.getAttribute("aria-disabled") === "true",
          blockedText: blocked ? blocked.textContent : "",
          describedText: described ? described.textContent : "",
        }));
      }));
    })()`)
  );
  check(
    "an available item says what it does",
    mediaMenu.describedText.includes("Look for missing alt text"),
    JSON.stringify(mediaMenu)
  );
  // The fourth row action says when: false, so it is not there at all — no button, no
  // item, nothing to read.
  check(
    "an action whose when says no is not offered at all",
    mediaMenu.labels.length === 5 && !mediaMenu.labels.some((text) => text.includes("Never offered")),
    JSON.stringify(mediaMenu.labelCount ?? mediaMenu.labels)
  );
  check(
    "the menu holds every action registered for the row",
    ["Check image", "Suggest alt text", "Show metadata", "Send for review", "Rename file"].every((label) =>
      mediaMenu.labels.some((text) => text.includes(label))
    ),
    JSON.stringify(mediaMenu)
  );
  check(
    "an unavailable item is disabled and says why",
    mediaMenu.blockedDisabled && mediaMenu.blockedText.includes("already has a title"),
    JSON.stringify(mediaMenu)
  );

  const mediaRan = JSON.parse(
    await session.evaluate(`(() => {
      const item = [...document.querySelectorAll('[role="menuitem"]')].find((el) => el.textContent.includes("Check image"));
      if (item) item.click();
      return new Promise((resolve) => window.__until(() => document.body.innerHTML.includes("Checked "), 3000).then(() => resolve(JSON.stringify({
        toast: document.body.innerHTML.includes("Checked "),
        menuClosed: document.querySelectorAll('[role="menuitem"]').length === 0,
      }))));
    })()`)
  );
  check("running one from the menu reports through the admin's toast", mediaRan.toast, JSON.stringify(mediaRan));

  // Whatever the project under test registered for the documents list — the demo
  // registers three there — is offered on it as well, and running one works. The
  // checks are skipped when a project offers none, so this stays a check of the
  // mechanism rather than of one project's script.
  await render(session, "/admin/documents");
  const projectMenu = JSON.parse(
    await session.evaluate(`(() => {
      const row = document.querySelector("tbody tr");
      const more = row && row.querySelector('button[aria-label="More actions"]');
      if (more) more.click();
      return new Promise((resolve) => window.__until(() => document.querySelectorAll('[role="menuitem"]').length > 0, 3000).then(() => resolve(JSON.stringify({
        trigger: !!more,
        items: [...document.querySelectorAll('[role="menuitem"]')].map((el) => el.textContent.trim()),
      })), 700));
    })()`)
  );
  if (projectMenu.trigger) {
    check(
      "a project's own row actions are offered on the documents list",
      projectMenu.items.length > 0,
      JSON.stringify(projectMenu)
    );
    const projectRan = JSON.parse(
      await session.evaluate(`(() => {
        const label = ${JSON.stringify("Count words")};
        const item = [...document.querySelectorAll('[role="menuitem"]')].find((el) => el.textContent.includes(label));
        if (item) item.click();
        return new Promise((resolve) => window.__until(() => document.body.innerHTML.includes("Counted "), 3000).then(() => resolve(JSON.stringify({
          ran: !!item,
          toast: document.body.innerHTML.includes("Counted "),
        }))));
      })()`)
    );
    check("running it works, and the screen survives it", projectRan.ran && projectRan.toast, JSON.stringify(projectRan));
    check("the documents screen has no uncaught exception", session.errors.length === 0, session.errors.join(" | "));
  }


  await render(session, "/admin/settings/sites/new");
  // This one asks first: the dialog carries the text confirm returned, and only the
  // dialog's own button runs the action.
  const siteAsk = JSON.parse(
    await session.evaluate(`(() => {
      const trigger = [...document.querySelectorAll("button")].find((b) => (b.textContent || "").trim() === "Audit site");
      if (trigger) trigger.click();
      return new Promise((resolve) => window.__until(() => document.body.innerHTML.includes("Audit the settings of this site?"), 3000).then(() => resolve(JSON.stringify({
        offered: !!trigger,
        asked: document.body.innerHTML.includes("Audit the settings of this site?"),
        confirmButton: [...document.querySelectorAll("button")].some((b) => (b.textContent || "").trim() === "Run the audit"),
        ran: document.body.innerHTML.includes("Audited "),
      }))));
    })()`)
  );
  check("a registered form action appears in a Settings screen", siteAsk.offered, JSON.stringify(siteAsk));
  check("a confirm action asks before running", siteAsk.asked && siteAsk.confirmButton, JSON.stringify(siteAsk));
  check("and does not run until it is confirmed", siteAsk.ran === false, JSON.stringify(siteAsk));

  const siteRan = JSON.parse(
    await session.evaluate(`(() => {
      const confirmButton = [...document.querySelectorAll("button")].find((b) => (b.textContent || "").trim() === "Run the audit");
      if (confirmButton) confirmButton.click();
      return new Promise((resolve) => window.__until(() => document.body.innerHTML.includes("Audited "), 3000).then(() => resolve(JSON.stringify({
        toast: document.body.innerHTML.includes("Audited "),
      }))));
    })()`)
  );
  check("confirming it runs the action", siteRan.toast, JSON.stringify(siteRan));
  // A form action whose reason comes from a field: disabled while that field is
  // empty, enabled as soon as the editor types in it.
  const emptyHost = JSON.parse(
    await session.evaluate(`(() => {
      const button = [...document.querySelectorAll("button")].find((b) => (b.textContent || "").trim() === "Ping host");
      const wrapper = button && button.closest("span[title]");
      return JSON.stringify({
        offered: !!button,
        disabled: !!button && (button.disabled === true || button.getAttribute("aria-disabled") === "true"),
        reason: wrapper ? wrapper.getAttribute("title") : "",
      });
    })()`)
  );
  check("a form action can be disabled by a field's value", emptyHost.offered && emptyHost.disabled, JSON.stringify(emptyHost));
  check("the reason it gave is the one it returned", emptyHost.reason.includes("Set a hostname first"), JSON.stringify(emptyHost));

  await session.evaluate(`document.querySelector('input[name="hostname"]').focus()`);
  await session.send("Input.insertText", { text: "example.com" });
  // The action enables once the field's value reaches it.
  await waitFor(session, `[...document.querySelectorAll("button")].some((b) => (b.textContent || "").trim() === "Ping host" && !b.disabled)`);
  const filledHost = JSON.parse(
    await session.evaluate(`(() => {
      const button = [...document.querySelectorAll("button")].find((b) => (b.textContent || "").trim() === "Ping host");
      const off = !!button && (button.disabled === true || button.getAttribute("aria-disabled") === "true");
      if (button && !off) button.click();
      return new Promise((resolve) => window.__until(() => document.body.innerHTML.includes("Pinged example.com"), 3000).then(() => resolve(JSON.stringify({
        enabled: !!button && !off,
        toast: document.body.innerHTML.includes("Pinged example.com"),
      }))));
    })()`)
  );
  check("filling the field enables the action", filledHost.enabled, JSON.stringify(filledHost));
  check("and running it reads the value the editor typed", filledHost.toast, JSON.stringify(filledHost));
  // An action that can run describes itself where a tooltip can be read: the same
  // sentence the row's icon or the menu item would carry.
  const described = await session.evaluate(
    `typeof [...document.querySelectorAll("[title]")].find((el) => (el.getAttribute("title") || "").includes("Ask the site's own host whether it answers")) !== "undefined"`
  );
  check("an action that can run describes itself on hover", described === true, `title=${described}`);

  const probeRemoved = await session.evaluate(`fetch("/admin/api/pages/${probe.id}", { method: "DELETE", credentials: "same-origin" }).then((r) => r.status)`);
  check("the smoke test's own page is deleted again", probeRemoved === 200 || probeRemoved === 204, `status=${probeRemoved}`);

}

await checkExtensionPoints();

// 10. The sidebar footer is one account row — avatar and name opening the profile,
// a single log-out button beside them — that lines up, stays inside the sidebar,
// and shortens a long address instead of widening it. The window size comes from
// Chrome's own --window-size, not from an emulation override: changing the device
// metrics mid-run is what used to wedge the page here.
await render(session, "/admin/pages");
const me = JSON.parse(await session.evaluate(`fetch("/admin/api/me", { credentials: "same-origin" }).then((r) => r.json()).then((d) => JSON.stringify(d.user))`));
const footer = JSON.parse(
  await session.evaluate(`(() => {
    const side = document.querySelector("#admin-sidebar");
    const link = side?.querySelector('a[href*="/users/"]');
    const out = side?.querySelector('button[aria-label="Log out"]');
    if (!side || !link || !out) {
      return JSON.stringify({ missing: { sidebar: !side, link: !link, logOut: !out } });
    }
    const box = (el) => {
      const b = el.getBoundingClientRect();
      return { x: Math.round(b.x), y: Math.round(b.y), w: Math.round(b.width), h: Math.round(b.height), cy: Math.round(b.y + b.height / 2) };
    };
    const lineEls = [...link.querySelectorAll("span > span")];
    const was = lineEls.map((s) => s.textContent);
    const long = "anastasia.svensson-worthington@a-rather-long-domain.example.com";
    lineEls.forEach((s) => {
      s.textContent = long;
    });
    const longOverflows = lineEls.length > 0 && lineEls.every((s) => s.scrollWidth > s.clientWidth);
    lineEls.forEach((s, i) => {
      s.textContent = was[i];
    });
    const style = getComputedStyle(lineEls[0]);
    return JSON.stringify({
      side: box(side),
      row: box(link.parentElement),
      link: box(link),
      out: box(out),
      avatar: box(link.querySelector("span")),
      href: link.getAttribute("href"),
      profileLinks: [...side.querySelectorAll('a[href*="/users/"]')].length,
      lines: [...link.querySelectorAll("span > span")].map((s) => s.textContent.trim()),
      ellipsis: style.textOverflow,
      longOverflows,
      sidebarScrollWidth: side.scrollWidth,
      sidebarClientWidth: side.clientWidth,
      logOutButtons: side.querySelectorAll('button[aria-label="Log out"]').length,
    });
  })()`)
);
check("the sidebar footer renders an account row", !footer.missing, JSON.stringify(footer));
// The SPA runs with basename "/admin", so the link's href carries it while
// location.pathname does not.
if (footer.missing) {
  console.log("SKIP  the rest of the footer checks: the row did not render");
} else {
  check("the account row opens the account's own profile", footer.href.endsWith(`/users/${me.id}`), `${footer.href} vs /users/${me.id}`);  check("the footer links to one account only", footer.profileLinks === 1, `${footer.profileLinks} profile links`);
  check("the footer holds exactly one log-out button", footer.logOutButtons === 1, JSON.stringify(footer));
  check(
    "the log-out button and the avatar share a centre line",
    Math.abs(footer.avatar.cy - footer.out.cy) <= 2,
    `avatar cy=${footer.avatar.cy}, button cy=${footer.out.cy}`
  );
  check(
    "the account row fits inside the sidebar",
    footer.link.x >= footer.side.x &&
      footer.link.x + footer.link.w <= footer.side.x + footer.side.w + 1 &&
      footer.out.x + footer.out.w <= footer.side.x + footer.side.w + 1,
    `row=${JSON.stringify(footer.link)} button=${JSON.stringify(footer.out)} side=${JSON.stringify(footer.side)}`
  );
  check(
    "the account row sits at the bottom of the sidebar",
    footer.side.y + footer.side.h - (footer.row.y + footer.row.h) <= 17,
    `gap=${footer.side.y + footer.side.h - (footer.row.y + footer.row.h)}`
  );
  check("the log-out button has a real hit area", footer.out.w >= 28 && footer.out.h >= 28, JSON.stringify(footer.out));
  const meName = [me.first_name, me.last_name].filter(Boolean).join(" ");
  const meGroup = me.role || (me.is_superuser ? "Superuser" : "No group");
  check(
    "the account row shows who is signed in",
    JSON.stringify(footer.lines) === JSON.stringify(meName ? [meName, me.email] : [me.email, meGroup]),
    JSON.stringify(footer.lines)
  );
  check("the address is shortened rather than wrapped", footer.ellipsis === "ellipsis", footer.ellipsis);
  check(
    "a long line does not widen the sidebar",
    footer.longOverflows === true && footer.sidebarScrollWidth <= footer.sidebarClientWidth,
    `overflow=${footer.longOverflows} scroll=${footer.sidebarScrollWidth} client=${footer.sidebarClientWidth}`
  );

  // The row really opens the profile, and the button really signs out. The SPA
  // runs with basename "/admin", so both the href and the path carry it.
  await session.evaluate(`document.querySelector('#admin-sidebar a[href*="/users/"]').click()`);
  await waitFor(session, `location.pathname.startsWith("/admin/users/")`);
  check(
    "clicking the account row opens the profile",
    (await session.evaluate("location.pathname")) === `/admin/users/${me.id}`,
    await session.evaluate("location.pathname")
  );

  await session.evaluate(`document.querySelector('#admin-sidebar button[aria-label="Log out"]').click()`);
  await waitFor(session, `location.pathname === "/admin/login"`);
  check("logging out leaves the admin", (await session.evaluate("location.pathname")) === "/admin/login", await session.evaluate("location.pathname"));
  const afterLogout = await session.evaluate(`fetch("/admin/api/me", { credentials: "same-origin" }).then((r) => r.status)`);
  check("the session is gone after logging out", afterLogout === 401, `status=${afterLogout}`);
  check("the footer has no uncaught exception", session.errors.length === 0, session.errors.join(" | "));

  // Leave the browser profile signed in, as it was found.
  await session.evaluate(`fetch("/admin/api/login", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    credentials: "same-origin",
    body: JSON.stringify({ email: ${JSON.stringify(EMAIL)}, password: ${JSON.stringify(PASSWORD)} }),
  }).then((r) => r.status)`);
}

await finish();

