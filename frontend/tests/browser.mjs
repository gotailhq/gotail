// Starts the site of internal/uitest and a headless Chrome, both gone when the run ends.
// CHROME names the browser when it is not in one of the usual places.

import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const root = resolve(import.meta.dirname, "../..");
const CHROMES = [
  process.env.CHROME,
  "C:/Program Files/Google/Chrome/Application/chrome.exe",
  "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  "/usr/bin/google-chrome",
  "/usr/bin/chromium",
];

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// firstMatch waits for output of a process that matches a pattern.
function firstMatch(child, stream, pattern) {
  return new Promise((done, fail) => {
    let text = "";
    child[stream].on("data", (chunk) => {
      text += chunk;
      const m = text.match(pattern);
      if (m) done(m[1]);
    });
    child.on("exit", (code) => fail(new Error(`${child.spawnfile} ended with ${code}: ${text}`)));
    setTimeout(() => fail(new Error(`${child.spawnfile} did not start: ${text}`)), 30000).unref();
  });
}

export async function start() {
  const dir = mkdtempSync(join(tmpdir(), "gotail-browser-"));
  const exe = join(dir, "site.exe");
  const built = spawnSync("go", ["build", "-ldflags=-w", "-o", exe, "./internal/uitest"], { cwd: root, encoding: "utf8" });
  if (built.status !== 0) throw new Error(built.stderr);
  const site = spawn(exe, { cwd: root });
  const chrome = spawn(CHROMES.find((p) => p && existsSync(p)) ?? "chrome", [
    "--headless=new", "--remote-debugging-port=0", "--no-first-run", "--window-size=1280,1000",
    `--user-data-dir=${join(dir, "profile")}`, "about:blank",
  ]);
  const base = await firstMatch(site, "stdout", /(http:\S+)\s/);
  const debug = await firstMatch(chrome, "stderr", /ws:\/\/([^/]+)\//);
  const browser = await Page.connect((await (await fetch(`http://${debug}/json/version`)).json()).webSocketDebuggerUrl);
  // Every tab acts as if it had the focus, so that several can be used at the same time.
  // One with own set shares no session with the others.
  const newTab = async ({ own = false } = {}) => {
    const context = own ? await browser.send("Target.createBrowserContext") : {};
    const { targetId } = await browser.send("Target.createTarget", { url: "about:blank", ...context });
    const page = await Page.connect(`ws://${debug}/devtools/page/${targetId}`);
    page.base = base;
    await page.send("Runtime.enable");
    await page.send("Page.enable");
    await page.send("Emulation.setFocusEmulationEnabled", { enabled: true });
    return page;
  };
  const stop = async () => {
    site.stdin.end();
    await browser.send("Browser.close").catch(() => undefined);
    await sleep(500);
    try {
      rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
    } catch {
      console.log(`left behind: ${dir}`);
    }
  };
  return { newTab, stop };
}

class Page {
  static async connect(url) {
    const page = new Page();
    page.errors = [];
    page.waiting = new Map();
    page.ws = new WebSocket(url);
    await new Promise((done, fail) => {
      page.ws.onopen = done;
      page.ws.onerror = fail;
    });
    page.ws.onmessage = (e) => page.#receive(JSON.parse(e.data));
    return page;
  }

  #receive(msg) {
    if (msg.id) {
      const { done, fail } = this.waiting.get(msg.id);
      this.waiting.delete(msg.id);
      msg.error ? fail(new Error(msg.error.message)) : done(msg.result);
    } else if (msg.method === "Page.javascriptDialogOpening") {
      this.send("Page.handleJavaScriptDialog", { accept: true, promptText: this.answer });
    } else if (msg.method === "Runtime.exceptionThrown") {
      const d = msg.params.exceptionDetails;
      this.errors.push(d.exception?.description ?? d.text);
    }
  }

  send(method, params = {}) {
    const id = (this.sent = (this.sent ?? 0) + 1);
    return new Promise((done, fail) => {
      this.waiting.set(id, { done, fail });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  // run evaluates a function in the page and returns its result.
  async run(fn, ...args) {
    const expression = `Promise.resolve((${fn})(...${JSON.stringify(args)})).then((v) => (v instanceof Node ? true : v))`;
    const r = await this.send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? "evaluate failed");
    return r.result.value;
  }

  // until waits for a function to return something true, and returns it.
  async until(fn, ...args) {
    for (let end = Date.now() + 8000; Date.now() < end; await sleep(40)) {
      const v = await this.run(fn, ...args).catch(() => undefined);
      if (v) return v;
    }
    return undefined;
  }

  // open loads an admin screen and waits for an element of it.
  async open(path, selector) {
    await this.send("Page.navigate", { url: `${this.base}/admin${path}` });
    const ok = await this.until((s, p) => location.pathname.endsWith(p) && document.querySelector(s), selector, path.split("?")[0]);
    if (!ok) throw new Error(`${path} never showed ${selector}: ${await this.run(() => document.body.innerText.slice(0, 300))}`);
  }

  // labelled returns a selector for the input with this label.
  async labelled(text) {
    const found = await this.until((t) => {
      const label = [...document.querySelectorAll("label, [data-slot=label]")].find((l) => l.textContent.trim().startsWith(t));
      const box = label?.control ?? label?.parentElement.querySelector("input:not([type=hidden]), textarea");
      box?.setAttribute("data-label", t);
      return !!box;
    }, text);
    if (!found) throw new Error(`no input labelled ${text}`);
    return `[data-label="${text}"]`;
  }

  api(method, path, body) {
    return this.run(async (m, p, b) => {
      const r = await fetch(`/admin/api${p}`, { method: m, headers: { "Content-Type": "application/json" }, body: b && JSON.stringify(b) });
      const text = await r.text();
      return { status: r.status, body: text ? JSON.parse(text) : null };
    }, method, path, body);
  }

  // type replaces what an input holds, with real key events.
  async type(selector, text) {
    const found = await this.until((s) => {
      const el = document.querySelector(s);
      el.scrollIntoView({ block: "center" });
      el.focus();
      el.select?.();
      return true;
    }, selector);
    if (!found) throw new Error(`nothing to type in: ${selector}`);
    await this.send("Input.insertText", { text });
  }

  async key(key, code, modifiers = 0) {
    const windowsVirtualKeyCode = key.length === 1 ? key.toUpperCase().charCodeAt(0) : { Enter: 13, Tab: 9, Escape: 27, Backspace: 8 }[key];
    const text = key === "Enter" ? "\r" : key.length === 1 && !modifiers ? key : undefined;
    await this.send("Input.dispatchKeyEvent", { type: "keyDown", key, code, modifiers, windowsVirtualKeyCode, text });
    await this.send("Input.dispatchKeyEvent", { type: "keyUp", key, code, modifiers, windowsVirtualKeyCode });
  }

  // click presses the mouse on the first match, or on the button with that text.
  async click(target) {
    const at = await this.until((t) => {
      let el;
      try {
        el = document.querySelector(t);
      } catch {}
      el ??= [...document.querySelectorAll("button, a, [role=menuitem], [role=option], [role=tab]")]
        .filter((b) => b.checkVisibility())
        .findLast((b) => b.textContent.trim() === t || b.getAttribute("aria-label") === t);
      if (!el) return undefined;
      el.scrollIntoView({ block: "center" });
      const { x, y, width, height } = el.getBoundingClientRect();
      const still = window.lastSpot === `${t} ${x} ${y}`; // not while the screen is moving
      window.lastSpot = `${t} ${x} ${y}`;
      const moves = (a) => a.playState === "running" && a.timeline instanceof DocumentTimeline && a.effect?.target?.contains(el);
      if (!width || !still || document.getAnimations().some(moves)) return undefined;
      const at = { x: x + width / 2, y: y + height / 2 };
      const hit = document.elementFromPoint(at.x, at.y);
      return el.contains(hit) || hit?.closest("label")?.contains(el) ? at : undefined;
    }, target);
    if (!at) throw new Error(`nothing to click: ${target}`);
    await this.send("Input.dispatchMouseEvent", { type: "mouseMoved", ...at });
    await this.send("Input.dispatchMouseEvent", { type: "mousePressed", button: "left", clickCount: 1, ...at });
    await this.send("Input.dispatchMouseEvent", { type: "mouseReleased", button: "left", clickCount: 1, ...at });
  }

  save() {
    return this.key("s", "KeyS", 2);
  }
}
