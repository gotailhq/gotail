// Headless check that the admin hides what an account's group cannot open, and
// that a deep link to a hidden screen explains itself instead of failing.
//
// It signs in as a throwaway account whose group holds only media:view and
// asserts:
//   - the sidebar offers Media and Documents, and not Pages, Snippets or Settings
//   - the Users section is gone, while the account's own profile still opens
//   - /admin/pages, /admin/settings and /admin/users render the "No access" screen
//   - the API refuses those routes anyway (the SPA is not the authority)
//   - /admin/settings/groups is refused and therefore has no sidebar entry
//
// Usage: node tests/ui-permissions.mjs [base-url]   (Chrome must listen on :9333)

const BASE = process.argv[2] ?? "http://localhost:8081";
const CDP = "http://127.0.0.1:9333";
const ADMIN = {
  email: process.env.GOTAIL_SMOKE_EMAIL ?? "admin@example.com",
  password: process.env.GOTAIL_SMOKE_PASSWORD ?? "secret123",
};
const GROUP = "ui_permission_probe";
const USER = "ui-permission-probe@example.com";
const PASSWORD = "pw-probe-12345";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let failures = 0;
function check(name, ok, detail = "") {
  console.log(`${ok ? "PASS" : "FAIL"}  ${name}${ok || !detail ? "" : ` — ${detail}`}`);
  if (!ok) failures++;
}

const target = await (await fetch(`${CDP}/json/new?about:blank`, { method: "PUT" })).json();
const ws = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((r) => ws.addEventListener("open", r, { once: true }));
let id = 0;
const pending = new Map();
const errors = [];
ws.addEventListener("message", (e) => {
  const m = JSON.parse(e.data);
  if (m.id && pending.has(m.id)) {
    const p = pending.get(m.id);
    pending.delete(m.id);
    m.error ? p.reject(new Error(m.error.message)) : p.resolve(m.result);
    return;
  }
  if (m.method === "Runtime.exceptionThrown") {
    errors.push(m.params.exceptionDetails?.exception?.description ?? m.params.exceptionDetails?.text ?? "exception");
  }
});
const send = (method, params = {}) =>
  new Promise((resolve, reject) => {
    const i = ++id;
    pending.set(i, { resolve, reject });
    ws.send(JSON.stringify({ id: i, method, params }));
    setTimeout(() => { if (pending.delete(i)) reject(new Error(`${method} timed out`)); }, 30000);
  });
const evaluate = async (expression) => {
  const r = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
  if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? "evaluate failed");
  return r.result.value;
};
const api = (path, init = {}) =>
  evaluate(`fetch("${path}", ${JSON.stringify({ credentials: "same-origin", ...init })}).then(async (r) => ({ status: r.status, body: await r.text() }))`);

await send("Runtime.enable");
await send("Page.enable");
await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });

async function signIn(email, password) {
  await send("Page.navigate", { url: `${BASE}/admin/login` });
  await sleep(2200);
  const status = await evaluate(
    `fetch("/admin/api/login", { method: "POST", headers: { "Content-Type": "application/json" }, credentials: "same-origin", body: JSON.stringify({ email: ${JSON.stringify(email)}, password: ${JSON.stringify(password)} }) }).then((r) => r.status)`
  );
  return status;
}
async function render(path) {
  await send("Page.navigate", { url: `${BASE}${path}` });
  await sleep(2600);
  return evaluate("document.body.innerHTML");
}
const sidebarText = (dom) => (dom.match(/<nav[^>]*aria-label="Admin sections"[\s\S]*?<\/nav>/) ?? [""])[0];

// --- Arrange: a media-only group and an account in it -----------------------
check("admin can sign in", (await signIn(ADMIN.email, ADMIN.password)) === 200);

await api(`/admin/api/roles/${GROUP}`, { method: "DELETE" }); // stale probe from an earlier run
const groupRes = await api("/admin/api/roles", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify({ name: GROUP, display_name: "Media only", description: "Probe group: media only.", permissions: ["media:view"] }),
});
check("probe group created", groupRes.status === 201, `status=${groupRes.status} ${groupRes.body}`);

const created = await api("/admin/api/users", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify({ email: USER, password: PASSWORD, first_name: "Media", last_name: "Only", role: GROUP, is_active: "1" }),
});
check("probe account created", created.status === 201, `status=${created.status} ${created.body}`);
const probeID = created.status === 201 ? JSON.parse(created.body).id : 0;
check("probe account has an id", probeID > 0, `id=${probeID}`);

// --- Act: sign in as the media-only account ---------------------------------
check("probe account can sign in", (await signIn(USER, PASSWORD)) === 200);
const me = JSON.parse(await evaluate(`fetch("/admin/api/me", { credentials: "same-origin" }).then((r) => r.text())`));
check("its permissions are exactly media:view", JSON.stringify(me.user.permissions) === JSON.stringify(["media:view"]), JSON.stringify(me.user.permissions));

// --- Assert: the sidebar only offers what the group can open ----------------
let dom = await render("/admin/");
let nav = sidebarText(dom);
check("sidebar keeps the dashboard", nav.includes("Dashboard"));
check("sidebar offers Documents", nav.includes("Documents"));
check("sidebar leaves out Pages", !nav.includes("Pages"));
check("sidebar leaves out Snippets", !nav.includes("Snippets"));
check("sidebar leaves out Settings", !nav.includes("Settings"));
check("sidebar leaves out the Users section", !nav.includes("Users"));
check("no uncaught exception while rendering", errors.length === 0, errors.join(" | "));

// --- Assert: hidden screens explain themselves, and the API still refuses ---
dom = await render("/admin/pages");
check("/pages shows the no-access screen", dom.includes("You do not have access to this section"));
check("/pages does not render the page tree", !dom.includes("Add child page") && !dom.includes("root.RootPage"));
const usersAPI = await api("/admin/api/users");
check("the API refuses the users list for this account", usersAPI.status === 403, `status=${usersAPI.status}`);
const mediaWrite = await api("/admin/api/media/99999", { method: "DELETE" });
check("the API refuses a media delete for this account", mediaWrite.status === 403, `status=${mediaWrite.status}`);

dom = await render("/admin/settings");
check("/settings shows the no-access screen", dom.includes("You do not have access to this section"));
check("/settings offers a way back to the dashboard", dom.includes("Back to the dashboard"));
const groupsAPI = await api("/admin/api/roles");
check("the API refuses the groups list for this account", groupsAPI.status === 403, `status=${groupsAPI.status}`);

dom = await render("/admin/users");
check("/users (list) shows the no-access screen", dom.includes("You do not have access to this section"));

dom = await render("/admin/snippets");
check("/snippets shows the no-access screen", dom.includes("You do not have access to this section"));

// The one screen that stays open: its own profile, reached from the sidebar
// footer. It must render (the API allows self-access) and must not offer the
// group picker.
dom = await render(`/admin/users/${probeID}`);
check("its own profile still renders", dom.includes(USER));
check("its own profile has no group picker", !dom.includes("Settings → Groups") && !dom.includes("Manage groups"));

// Media, the one section it holds, really works.
dom = await render("/admin/media");
check("/media renders for this account", !dom.includes("You do not have access to this section"));
const mediaAPI = await api("/admin/api/media");
check("the API serves the media list to this account", mediaAPI.status === 200, `status=${mediaAPI.status}`);

// --- Clean up: back to the admin, remove the probe --------------------------
check("admin can sign back in", (await signIn(ADMIN.email, ADMIN.password)) === 200);
const movedUser = await api(`/admin/api/users/${probeID}`, {
  method: "PUT",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify({ email: USER, first_name: "Media", last_name: "Only", role: "", is_active: "1" }),
});
check("probe account freed from the probe group", movedUser.status === 200, `status=${movedUser.status}`);
const removedUser = await api(`/admin/api/users/${probeID}`, { method: "DELETE" });
check("probe account deleted", removedUser.status === 204, `status=${removedUser.status}`);
const removedGroup = await api(`/admin/api/roles/${GROUP}`, { method: "DELETE" });
check("probe group deleted", removedGroup.status === 204, `status=${removedGroup.status}`);

await send("Page.close").catch(() => undefined);
ws.close();

console.log("");
console.log(failures === 0 ? "ALL PERMISSION UI CHECKS PASSED" : `${failures} CHECK(S) FAILED`);
process.exit(failures === 0 ? 0 : 1);
