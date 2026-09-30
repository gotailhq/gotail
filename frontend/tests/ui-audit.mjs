// Browser checks for the audit log's date filter: one button that opens the
// widget, the presets living *inside* it next to the calendar, and the range
// actually filtering the log. Also checks the Settings entries that lead here.
const BASE = process.argv[2] ?? "http://localhost:8081";
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

let failures = 0;
const check = (name, ok, detail = "") => {
  console.log(`${ok ? "PASS" : "FAIL"}  ${name}${ok || !detail ? "" : ` — ${detail}`}`);
  if (!ok) failures++;
};

const target = await (await fetch("http://127.0.0.1:9333/json/new?about:blank", { method: "PUT" })).json();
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
  if (m.method === "Runtime.exceptionThrown") errors.push(m.params.exceptionDetails?.text ?? "exception");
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
const goto = async (path, settle = 2800) => {
  await send("Page.navigate", { url: `${BASE}${path}` });
  await sleep(settle);
};
const buttonByText = (text) =>
  `[...document.querySelectorAll("button")].find((b) => b.textContent.trim() === ${JSON.stringify(text)})`;

// Buttons inside the open widget. The trigger shares a preset's label once that
// preset is applied, so a plain text lookup could hit the wrong one.
const inWidget = (text) =>
  `(() => {
     const cal = document.querySelector(".range-calendar");
     const root = cal?.closest('[role="dialog"]') ?? cal?.parentElement?.parentElement ?? document;
     return [...root.querySelectorAll("button")].find((b) => b.textContent.trim() === ${JSON.stringify(text)});
   })()`;

const trigger = buttonByText("Any dates");

await send("Runtime.enable");
await send("Page.enable");
// Force a positive-offset timezone: that is where the date filter used to be off
// by a day ("Today" resolving to yesterday just after local midnight).
await send("Emulation.setTimezoneOverride", { timezoneId: process.env.UI_TZ ?? "Europe/Kiev" });
await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false });
await goto("/admin/login", 2500);
await evaluate(`fetch("/admin/api/login", { method: "POST", headers: { "Content-Type": "application/json" }, credentials: "same-origin", body: JSON.stringify({ email: "admin@example.com", password: "secret123" }) })`);

// A project can turn the log off (goTail: Config.DisableAudit). Run against such
// a server with UI_AUDIT_DISABLED=1: Settings must not offer the section, the
// API must be gone, and a bookmark to /admin/audit must explain itself instead
// of rendering an empty log.
if (process.env.UI_AUDIT_DISABLED === "1") {
  await goto("/admin/settings");
  const off = JSON.parse(
    await evaluate(`JSON.stringify({
      auditCard: document.body.textContent.includes("Audit log"),
      auditLink: !!document.querySelector('a[href*="/audit"]'),
      sites: document.body.textContent.includes("Sites"),
      groups: document.body.textContent.includes("Groups"),
      table: !!document.querySelector("table"),
    })`)
  );
  check("Settings does not offer the audit log", off.auditCard === false && off.auditLink === false, JSON.stringify(off));
  check("the rest of Settings is still there", off.sites && off.groups && off.table, JSON.stringify(off));

  const api = JSON.parse(
    await evaluate(`(async () => {
      const status = async (path) => (await fetch(path, { credentials: "same-origin" })).status;
      return JSON.stringify({
        list: await status("/admin/api/audit"),
        actions: await status("/admin/api/audit/actions"),
        exportCSV: await status("/admin/api/audit/export.csv"),
      });
    })()`)
  );
  check(
    "the audit API answers 404",
    api.list === 404 && api.actions === 404 && api.exportCSV === 404,
    JSON.stringify(api)
  );

  await goto("/admin/audit", 3000);
  const deepLink = JSON.parse(
    await evaluate(`JSON.stringify({
      mentionsDisabled: document.body.textContent.includes("audit log is disabled"),
      rows: document.querySelectorAll("tbody tr").length,
    })`)
  );
  check("a bookmarked audit URL explains itself", deepLink.mentionsDisabled === true, JSON.stringify(deepLink));
  check("the audit screen shows no rows when it is off", deepLink.rows === 0, JSON.stringify(deepLink));
  check("no uncaught exception on the audit screen", errors.length === 0, errors.join(" | "));

  await send("Page.close").catch(() => undefined);
  ws.close();
  console.log("");
  console.log(failures === 0 ? "ALL CHECKS PASSED (audit disabled)" : `${failures} CHECK(S) FAILED`);
  process.exit(failures === 0 ? 0 : 1);
}

// Settings still points at the log.
await goto("/admin/settings");
const settings = await evaluate(`JSON.stringify({
  sentenceGone: !document.body.textContent.includes("there is no list, create or delete screen"),
  auditCard: document.body.textContent.includes("Audit log"),
  hasTable: !!document.querySelector("table"),
})`);
const s = JSON.parse(settings);
check("Settings no longer shows the removed sentence", s.sentenceGone === true, settings);
check("Settings still lists the setting types", s.hasTable === true, settings);
check("Settings still offers the audit log", s.auditCard === true, settings);

// The date filter is one button, and the presets live inside it.
await goto("/admin/audit", 3200);
const closed = JSON.parse(
  await evaluate(`JSON.stringify({
    filterButtons: ["Today", "Last 7 days", "Last 30 days", "Any dates", "Custom"].filter((l) => [...document.querySelectorAll("button")].some((b) => b.textContent.trim() === l)),
    calendarVisible: !!document.querySelector(".range-calendar") && document.querySelector(".range-calendar").getBoundingClientRect().height > 0,
    hasDateTrigger: !!${buttonByText("Any dates")},
    rowCount: document.querySelectorAll("tbody tr").length,
  })`)
);
check("the filter row shows a single date button", closed.hasDateTrigger === true && closed.filterButtons.length === 1, JSON.stringify(closed));
check("the presets are not in the row before opening", !closed.filterButtons.includes("Last 7 days"), JSON.stringify(closed.filterButtons));
check("no calendar is shown until the widget is opened", closed.calendarVisible === false);

// Opening it reveals the presets and the calendar together.
await evaluate(`${buttonByText("Any dates")}?.click()`);
await sleep(1200);
const opened = JSON.parse(
  await evaluate(`(() => {
    const cal = document.querySelector(".range-calendar");
    const inPopover = (label) => {
      const btn = [...document.querySelectorAll("button")].find((b) => b.textContent.trim() === label);
      if (!btn) return null;
      const r = btn.getBoundingClientRect();
      return { w: Math.round(r.width), visible: r.width > 0 && r.height > 0 };
    };
    return JSON.stringify({
      calendarVisible: !!cal && cal.getBoundingClientRect().height > 0,
      dayCells: document.querySelectorAll(".range-calendar__cell, [data-slot=range-calendar-cell]").length,
      presets: { today: inPopover("Today"), week: inPopover("Last 7 days"), month: inPopover("Last 30 days") },
      anyDates: !!${buttonByText("Any dates")},
    });
  })()`)
);
check("opening the widget shows the calendar", opened.calendarVisible === true, JSON.stringify(opened));
check("the calendar renders its days", opened.dayCells > 20, `cells=${opened.dayCells}`);
check(
  "the presets live inside the widget",
  !!opened.presets.today?.visible && !!opened.presets.week?.visible && !!opened.presets.month?.visible,
  JSON.stringify(opened.presets)
);
check("the widget offers clearing the dates", opened.anyDates === true, JSON.stringify(opened));

// The dates the app asks the API for must be *this browser's* local day — that
// is the timezone guarantee, checked through the requests it actually makes.
const sentQuery = await evaluate(`(() => {
  const from = new Date();
  from.setHours(0, 0, 0, 0);
  const to = new Date();
  to.setHours(0, 0, 0, 0);
  to.setDate(to.getDate() + 1);
  return JSON.stringify({ from: from.toISOString(), to: to.toISOString(), localDay: from.getDate() });
})()`);
const expected = JSON.parse(sentQuery);
const requests = [];
const listener = (e) => {
  const m = JSON.parse(e.data);
  if (m.method === "Network.requestWillBeSent") requests.push(m.params.request.url);
};
ws.addEventListener("message", listener);
await send("Network.enable");
await evaluate(`${buttonByText("Today")}?.click()`);
await sleep(1800);
await evaluate(`${inWidget("Today")}?.click()`);
await sleep(1800);
ws.removeEventListener("message", listener);
const auditCall = requests.filter((u) => u.includes("/admin/api/audit?")).pop() ?? "";
const params = new URL(auditCall.replace(/^.*\/admin/, "http://x/admin")).searchParams;
const fromParam = params.get("from") ?? "";
const toParam = params.get("to") ?? "";
check(
  "the Today button asks for this browser's local day",
  fromParam === expected.from && toParam === expected.to,
  `sent from=${fromParam} to=${toParam}, expected from=${expected.from} to=${expected.to}`
);
check("the request is not a bare UTC day", !/^\d{4}-\d{2}-\d{2}$/.test(fromParam), `from=${fromParam}`);

// Reset by reloading the screen: filter state lives in the page, so a fresh load
// is the honest baseline for the next phase.
await goto("/admin/audit", 3000);

// Picking a preset filters the log and renames the button.
await evaluate(`${buttonByText("Any dates")}?.click()`);
await sleep(900);
await evaluate(`${inWidget("Last 7 days")}?.click()`);
await sleep(1500);
const filtered = JSON.parse(
  await evaluate(`(() => {
    const trigger = [...document.querySelectorAll("button")].find((b) => b.textContent.trim() === "Last 7 days");
    return JSON.stringify({
      buttonRenamed: !!trigger,
      calendarClosed: !(document.querySelector(".range-calendar")?.getBoundingClientRect().height > 0),
      rows: document.querySelectorAll("tbody tr").length,
    });
  })()`)
);
check("choosing a preset renames the button", filtered.buttonRenamed === true, JSON.stringify(filtered));
check("choosing a preset closes the widget", filtered.calendarClosed === true, JSON.stringify(filtered));
check("choosing a preset keeps the log rendered", filtered.rows > 0, `rows=${filtered.rows}`);

// "Any dates" clears it again.
await evaluate(`[...document.querySelectorAll("button")].find((b) => b.textContent.trim() === "Last 7 days")?.click()`);
await sleep(900);
await evaluate(`${inWidget("Any dates")}?.click()`);
await sleep(1500);
const cleared = JSON.parse(
  await evaluate(`JSON.stringify({
    backToAny: !!${buttonByText("Any dates")},
    widgetClosed: !(document.querySelector(".range-calendar")?.getBoundingClientRect().height > 0),
    rows: document.querySelectorAll("tbody tr").length,
  })`)
);
check("clearing the dates returns the button to Any dates", cleared.backToAny === true, JSON.stringify(cleared));
check("clearing the dates closes the widget", cleared.widgetClosed === true, JSON.stringify(cleared));

// The search reads word by word, and actions are shown as they are stored.
await goto("/admin/audit", 3000);
const searched = JSON.parse(
  await evaluate(`(async () => {
    const auth = { credentials: "same-origin" };
    const actions = await (await fetch("/admin/api/audit/actions", auth)).json();
    // A stored action with a separator in it, searched the way a person speaks.
    const stored = (actions.actions || []).find((a) => a.includes(".")) || "";
    const spoke = stored.replace(/[._]/g, " ");
    const one = await (await fetch("/admin/api/audit?q=" + encodeURIComponent(spoke.split(" ")[0]) + "&per_page=50", auth)).json();
    const two = await (await fetch("/admin/api/audit?q=" + encodeURIComponent(spoke) + "&per_page=50", auth)).json();
    // Type it into the search box the way a person would.
    const input = document.querySelector('input[type="search"]');
    const setValue = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value").set;
    setValue.call(input, spoke);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    return JSON.stringify({ stored, spoke, oneWord: one.total, twoWords: two.total, expected: two.rows || [] });
  })()`)
);
await sleep(2000);
const shown = JSON.parse(
  await evaluate(`JSON.stringify([...document.querySelectorAll("tbody tr")].map((tr) => {
    const cells = [...tr.querySelectorAll("td")];
    return {
      action: cells[2]?.textContent.trim() ?? "",
      // Only the sentence: the cell also carries the object below it.
      happened: cells[3]?.querySelector("span")?.textContent.trim() ?? "",
    };
  }))`)
);
check("a stored action exists to search for", !!searched.stored, JSON.stringify(searched));
check(
  "the same word alone still matched something",
  searched.oneWord > 0,
  `q=${searched.spoke.split(" ")[0]} → ${searched.oneWord}`
);
check("the two-word search finds the entries", searched.twoWords > 0, `q=${searched.spoke} → ${searched.twoWords}`);
check(
  "the screen shows what the API returned",
  shown.length === Math.min(searched.twoWords, 25) && shown.length > 0,
  `rows=${shown.length}, api=${searched.twoWords}`
);
check(
  "every action is shown the way it is stored",
  shown.length > 0 && shown.every((r) => searched.expected.some((e) => e.action === r.action)),
  JSON.stringify(shown.map((r) => r.action))
);
check(
  "what happened shows the action key when there is no sentence",
  shown.length > 0 &&
    shown.every((r, i) => {
      const e = searched.expected[i];
      return r.happened === (e.summary || e.action);
    }),
  JSON.stringify(shown.slice(0, 3))
);

check("no uncaught exception on the audit screen", errors.length === 0, errors.join(" | "));

await send("Page.close").catch(() => undefined);
ws.close();
console.log("");
console.log(failures === 0 ? "ALL CHECKS PASSED" : `${failures} CHECK(S) FAILED`);
process.exit(failures === 0 ? 0 : 1);
