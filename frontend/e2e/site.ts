// The test object of the browser tests. Every test has a site of its own, so it may change
// anything, and finds nothing that another one has left. page is signed in as a superuser.
import { spawn } from "node:child_process";
import { once } from "node:events";
import { resolve } from "node:path";
import { test as base, expect, request, type APIRequestContext, type BrowserContextOptions, type Page } from "@playwright/test";
import axe from "axe-core";

export { expect };

// siteFlags are the flags of internal/uitest.
export type SiteOptions = { siteFlags: string[] };

type Session = Exclude<BrowserContextOptions["storageState"], string | undefined>;
type Site = { url: string; signIn: (email: string, password?: string) => Promise<Session>; setupLink: () => Promise<string> };

export const SIGNED_OUT = { cookies: [], origins: [] };

type Fixtures = SiteOptions & { site: Site; admin: Session; cms: CMS; pageErrors: string[]; endsOpenToAll: void };

export const test = base.extend<Fixtures>({
  siteFlags: [[], { option: true }],

  site: async ({ siteFlags }, use) => {
    const child = spawn(process.env.GOTAIL_SITE!, siteFlags, { cwd: resolve(import.meta.dirname, "../..") });
    child.stderr.pipe(process.stderr);
    let printed = "";
    child.stdout.on("data", (text) => (printed += text));
    await once(child.stdout, "data");
    const url = printed.split("\n")[0].trim();
    await use({
      url,
      signIn: async (email, password = "secret123") => {
        const api = await request.newContext({ baseURL: url });
        await expect(await api.post("/admin/api/login", { data: { email, password } })).toBeOK();
        const session = await api.storageState();
        await api.dispose();
        return session;
      },
      setupLink: async () => {
        await expect.poll(() => printed).toMatch(/token=\w+/);
        return /http\S+token=\w+/.exec(printed)![0];
      },
    });
    child.stdin.end(); // the site stops and removes its files
    await once(child, "exit");
  },

  admin: async ({ site }, use) => use(await site.signIn("admin@example.com")),

  baseURL: async ({ site }, use) => use(`${site.url}/admin/`),
  storageState: async ({ admin }, use) => use(admin),

  pageErrors: [
    async ({ page }, use) => {
      const errors: string[] = [];
      page.on("pageerror", (err) => errors.push(err.stack ?? err.message));
      await use(errors);
      expect(errors).toEqual([]);
    },
    { auto: true },
  ],

  // What a test leaves on the screen has to be open to all. Colours and distances are for accessibility.spec.ts, because
  // here something may still be moving, or lie half behind the bar.
  endsOpenToAll: [
    async ({ page }, use, info) => {
      await use();
      if (info.status !== info.expectedStatus || page.isClosed() || !new URL(page.url()).pathname.startsWith("/admin")) return;
      if (await page.locator("#picture").count()) return; // it has held back the answers for good
      await page.evaluate(() => performance.now() || Reflect.deleteProperty(performance, "now")); // see waitForScreens
      expect(await barriers(page, "color-contrast", "target-size")).toEqual([]);
    },
    { auto: true },
  ],

  cms: async ({ request }, use) => use(new CMS(request)),
});

// What axe takes for a barrier, and is none. H2 on a button is the picture of a heading, as B is that of bold. The arrow
// keys scroll a list of suggestions while the keyboard stays in the box above it, and it belongs to that box wherever it is drawn.
const NONE = /aria-label="Heading |^(Scrollable region|All page content should be contained by landmarks).*role="listbox"/;

// barriers is what axe finds wrong with the screen for people who do not see it, or who use no mouse. It leaves out the
// texts of an editor, the page in a preview, what React Aria has just said, and a message on its way out.
export async function barriers(page: Page, ...without: string[]) {
  await page.locator("main").waitFor(); // a test may end while the admin is loading
  await page.evaluate(axe.source);
  const found = await page.evaluate(async (without) => {
    const { violations } = await (window as unknown as { axe: typeof axe }).axe.run(
      { exclude: [".ProseMirror > *", "iframe", "[data-live-announcer]", "[data-exiting]"] },
      {
        iframes: false,
        preload: false,
        runOnly: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa", "best-practice"],
        rules: Object.fromEntries(without.map((rule) => [rule, { enabled: false }])),
        resultTypes: ["violations"],
      }
    );
    return violations.flatMap(({ help, nodes }) => nodes.map(({ html, any, all, none }) => `${help}: ${html} ${[...any, ...all, ...none].map((c) => c.message).join(" ")}`));
  }, without);
  return found.filter((text) => !NONE.test(text));
}

type Values = Record<string, unknown>;
let made = 0;

// CMS fills the site through its API.
export class CMS {
  constructor(private request: APIRequestContext) {}

  async send(method: "GET" | "POST" | "PUT" | "DELETE", path: string, data?: Values) {
    const res = await this.request.fetch(`api${path}`, { method, data });
    expect(res.ok(), `${method} ${path}: ${res.status()} ${await res.text()}`).toBe(true);
    return res.status() === 204 ? null : res.json();
  }

  // page creates an article and returns its path, such as "/pages/5". Below "2", the home page, it is on the site.
  async page(values: Values = {}, parent = "1") {
    const title = `Page ${String(++made).padStart(4, "0")}`; // or a search for the first would find the tenth, and the address of the hundredth would follow its title
    const { id } = await this.send("POST", "/pages", { parent, content_type: "models.Article", title, slug: `page-${made}` });
    const path = `/pages/${id}`;
    const { fields } = await this.send("GET", path);
    const all = Object.fromEntries(fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""]));
    await this.send("PUT", path, { ...all, headline: "Old", notes: "Note", body: "<p>Text</p>", rating: "3", price: "1", ...values });
    return path;
  }

  // snippet creates an entry and returns its path, such as "/snippets/movies/5".
  async snippet(table: string, values: Values) {
    return `/snippets/${table}/${(await this.send("POST", `/snippets/${table}`, values)).id}`;
  }

  // image uploads a picture and returns its path, such as "/media/5".
  async image(name = "quay.png", buffer = PNG) {
    const res = await this.request.post("api/media/upload", { multipart: { file: { name, mimeType: "image/png", buffer } } });
    expect(res.ok(), await res.text()).toBe(true);
    return `/media/${(await res.json()).image.id}`;
  }

  async field(path: string, name: string): Promise<string> {
    const { fields } = await this.send("GET", path);
    return fields.find((f: { name: string }) => f.name === name)?.value ?? "";
  }
}

export const PNG = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==", "base64");

// WIDE is 400 by 200 pixels.
export const WIDE = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAZAAAADIAQAAAADubopPAAAAOklEQVR42u3LIQEAAAwCMPpHISUZLu42v/QsiqIoiqIoiqIoiqIoiqIoiqIoiqIoiqIoiqIoiqL8lAEktPIYsNm1tAAAAABJRU5ErkJggg==", "base64");

// parts is the value of an article's stream field.
export const parts = (...items: { type: string; value: unknown }[]) => JSON.stringify({ items });

export const saveKey = (page: Page) => page.keyboard.press("Control+s");

export async function stored(page: Page, save: () => Promise<void>) {
  const answer = page.waitForResponse((r) => r.request().method() === "PUT");
  await save();
  expect((await answer).ok()).toBe(true);
}

export async function saveDraft(page: Page) {
  await stored(page, () => saveKey(page));
  await expect(page.getByText("Draft saved").first()).toBeVisible();
}

export const editor = (page: Page) => page.getByRole("textbox", { name: "Body" });

// holdAnswers lets the requests of an open page wait until the returned function is called.
export async function holdAnswers(page: Page, path: string | RegExp = "**/admin/api/**") {
  let go = () => {};
  const gate = new Promise<void>((open) => (go = open));
  await page.route(path, async (route) => {
    await gate;
    await route.continue().catch(() => {});
  });
  return () => go();
}

// waitForScreens leaves the old screen up until the next one is complete, and not for 300 ms at most: on a slow
// machine that is too short. The admin measures it with performance.now.
export const waitForScreens = (page: Page) =>
  page.addInitScript(() => {
    performance.now = () => 0;
  });

// holdSaves keeps the answers to PUT requests back until release is called.
export async function holdSaves(page: Page) {
  let release = () => {};
  const gate = new Promise<void>((done) => (release = done));
  let answered = () => {};
  const held = new Promise<void>((done) => (answered = done));
  await page.route("**/admin/api/**", async (route) => {
    if (route.request().method() !== "PUT") return route.fallback();
    const response = await route.fetch();
    answered();
    await gate;
    await route.fulfill({ response });
  });
  return { held, release };
}
