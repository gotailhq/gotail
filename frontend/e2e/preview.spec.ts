import { createServer } from "node:http";
import { once } from "node:events";
import type { AddressInfo } from "node:net";
import type { Locator, Page } from "@playwright/test";
import { editor, expect, holdAnswers, parts, saveDraft, saveKey, test } from "./site";

const button = (page: Page) => page.getByRole("button", { name: "Preview", exact: true });
const panel = (page: Page) => page.getByRole("complementary", { name: "Preview" });
const shown = (page: Page) => page.frameLocator('iframe[title^="Preview of"]');
const title = (page: Page) => page.getByRole("textbox", { name: /^Title/ });
const headline = (page: Page) => page.getByRole("textbox", { name: "Headline" });
const size = (page: Page, name: string) => page.getByRole("radio", { name });
const second = (page: Page) => shown(page).getByRole("heading", { level: 2 });

const status = (page: Page) => panel(page).getByRole("status");
const isLocked = (part: Locator) => part.evaluate((el) => !!el.closest("[inert]"));
const focused = (page: Page) => page.evaluate(() => document.activeElement?.tagName);

// pointAt rests the pointer over the preview, as somebody does who scrolls in it.
async function pointAt(page: Page) {
  const { x, y } = (await panel(page).locator("iframe").first().boundingBox())!;
  await page.mouse.move(x + 100, y + 200);
}

// linkOf is the address of the preview, without what only the panel adds to it.
async function linkOf(page: Page) {
  const link = new URL((await panel(page).locator("iframe").first().getAttribute("src"))!, page.url());
  link.searchParams.delete("v");
  return link.href;
}

test("an article without a template and without a front end has no preview", async ({ page, cms }) => {
  await page.addInitScript(() => localStorage.setItem("gotail.preview", "open"));
  await page.goto(`.${await cms.page()}`);
  await expect(headline(page)).toHaveValue("Old");
  await expect(button(page)).toHaveCount(0);
  await expect(panel(page)).toHaveCount(0);
});

test.describe("with a template", () => {
  test.use({ siteFlags: ["-templates"], viewport: { width: 1600, height: 900 } });

  test("the preview follows what is typed, and saves nothing", async ({ page, cms }) => {
    const path = await cms.page({ headline: "Fog", parts: parts({ type: "char", value: "one" }) });
    await page.goto(`.${path}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    await expect(shown(page).getByText("A draft")).toBeVisible();

    await headline(page).fill("Fog and rain");
    await expect(second(page)).toHaveText("Fog and rain");
    await editor(page).click();
    await page.keyboard.press("Control+End");
    await page.keyboard.type(" The boats stay in.");
    await expect(shown(page).getByText("Text The boats stay in.")).toBeVisible();
    await page.getByRole("textbox", { name: "Short text" }).fill("two");
    await expect(shown(page).locator("main")).toContainText("two");
    await expect(page.getByText("Unsaved edits", { exact: true })).toBeVisible();
    expect(await cms.field(path, "headline")).toBe("Fog");

    await button(page).click();
    await expect(panel(page)).toHaveCount(0);
  });

  test("the keyboard is in the form again when the preview is closed", async ({ page, cms }) => {
    await page.goto(`.${await cms.page()}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Old");
    await title(page).focus();
    await panel(page).getByRole("button", { name: "Close the preview" }).press("Enter");
    await expect(panel(page)).toHaveCount(0);
    await expect(title(page)).toBeFocused();
  });

  test("a number is in the preview while it is typed", async ({ page, cms }) => {
    await page.goto(`.${await cms.page({ price: "10" })}`);
    await button(page).click();
    const [price, shownPrice] = [page.getByRole("textbox", { name: "Price" }), shown(page).getByRole("status")];
    await expect(shownPrice).toHaveText("10");
    await price.click();
    await page.keyboard.press("Control+a");
    await page.keyboard.type("1234.");
    await expect(shownPrice).toHaveText("1234");
    await expect(price).toHaveValue("1234."); // it is not tidied up before it is finished
    await page.keyboard.type("5");
    await expect(shownPrice).toHaveText("1234.5");
    await page.keyboard.press("Tab");
    await expect(price).toHaveValue("1,234.5");
    await price.fill("-");
    await expect(shownPrice).toHaveText("1234.5");
    await price.blur();
    await expect(price).toHaveValue("1,234.5");
  });

  test("a word of an input method is shown when it is written", async ({ page, context, cms }) => {
    await page.clock.install();
    await page.goto(`.${await cms.page({ headline: "Fog " })}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    await headline(page).click();
    await page.keyboard.press("End");
    await page.clock.pauseAt(Date.now() + 60_000);
    let sent = 0;
    page.on("request", (request) => void (request.url().endsWith("/preview") && sent++));
    const keyboard = await context.newCDPSession(page);
    for (const text of ["n", "に", "にほん"]) {
      await keyboard.send("Input.imeSetComposition", { text, selectionStart: text.length, selectionEnd: text.length });
      await page.clock.runFor(1000);
    }
    expect(sent).toBe(0);
    await keyboard.send("Input.insertText", { text: "日本" });
    await page.clock.runFor(1000);
    await expect(second(page)).toHaveText("Fog 日本");
    await expect(headline(page)).toHaveValue("Fog 日本");
    await page.clock.resume();
  });

  test("the panel and its size stay from one page to the next", async ({ page, cms }) => {
    const [one, another] = [await cms.page({ headline: "First" }), await cms.page({ headline: "Second" })];
    await page.goto(`.${one}`);
    await button(page).click();
    for (const [name, width] of Object.entries({ Phone: "small", Tablet: "medium", Desktop: "wide" })) {
      await size(page, name).click();
      await expect.poll(() => shown(page).locator("i").evaluate((i) => getComputedStyle(i, "::after").content), name).toBe(`"${width}"`);
    }
    await page.goto(`.${another}`);
    await expect(second(page)).toHaveText("Second");
    await expect(size(page, "Desktop")).toBeChecked();
    await page.getByRole("button", { name: "Close the preview" }).click();
    await page.reload();
    await expect(headline(page)).toHaveValue("Second");
    await expect(panel(page)).toHaveCount(0);
  });

  test("a new version takes the place of the old one at the same height, without a gap", async ({ page, cms }) => {
    await page.goto(`.${await cms.page()}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Old");
    const scrolled = () => shown(page).locator("html").evaluate((html) => html.scrollTop);
    await shown(page).locator("html").evaluate((html) => (html.scrollTop = 700));
    // Somebody watches the panel: at every moment a finished page has to be there.
    await page.evaluate(() => {
      const seen = ((window as unknown as { gaps: number }).gaps = 0);
      const look = () => {
        const frame = document.querySelector<HTMLIFrameElement>('iframe[title^="Preview of"]');
        if (!frame?.contentDocument?.querySelector("h2") || frame.classList.contains("invisible")) (window as unknown as { gaps: number }).gaps++;
        requestAnimationFrame(look);
      };
      requestAnimationFrame(look);
      return seen;
    });
    for (const text of ["One", "Two", "Three"]) {
      await headline(page).fill(text);
      await expect(second(page)).toHaveText(text);
      expect(await scrolled()).toBe(700);
    }
    expect(await page.evaluate(() => (window as unknown as { gaps: number }).gaps)).toBe(0);
    await expect(headline(page)).toBeFocused();
  });

  test("nothing leads away from a preview", async ({ page, cms, site }) => {
    await page.goto(`.${await cms.page()}`);
    await button(page).click();
    const other = page.waitForEvent("popup");
    await shown(page).getByRole("link", { name: "Another page" }).click();
    expect((await other).url()).toBe(`${site.url}/other`);
    const next = page.waitForEvent("popup");
    await shown(page).getByRole("link", { name: "Page 2" }).click();
    expect((await next).url()).toMatch(/\?page=2#end$/);
    await shown(page).getByRole("link", { name: "Down" }).click();
    await expect(shown(page).getByText("The end")).toBeInViewport();
    await shown(page).getByRole("textbox", { name: "Email" }).fill("ada@example.com");
    await shown(page).getByRole("button", { name: "Send" }).click();
    await expect(page.getByText("Nothing was sent: this is only a preview.")).toBeVisible();
    await expect(second(page)).toHaveText("Old");

    await headline(page).fill("Saved from there");
    await expect(second(page)).toHaveText("Saved from there");
    await shown(page).getByRole("textbox", { name: "Email" }).click();
    await page.keyboard.press("Control+s");
    await expect(page.getByText("Draft saved")).toBeVisible();
  });

  test("a copied link works without an account, until the page is published", async ({ page, context, browser, cms }) => {
    const path = await cms.page({ headline: "Fog" }, "2");
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    await page.goto(`.${path}`);
    await button(page).click();
    await headline(page).fill("Fog and rain");
    await expect(second(page)).toHaveText("Fog and rain");
    const asked = page.waitForRequest(/\/preview\?share$/); // the link lives longer from now on
    await page.getByRole("button", { name: "Copy link" }).click();
    await asked;
    await expect(page.getByText(/^Link copied/)).toBeVisible();
    const link = await page.evaluate(() => navigator.clipboard.readText());

    const stranger = await (await browser.newContext()).newPage();
    await stranger.goto(link);
    await expect(stranger.getByRole("heading", { level: 2 })).toHaveText("Fog and rain");
    const own = page.waitForEvent("popup");
    await page.getByRole("button", { name: "Open in a new tab" }).click();
    await expect((await own).getByRole("heading", { level: 2 })).toHaveText("Fog and rain");

    const before = await linkOf(page);
    await page.getByRole("button", { name: "Publishing actions" }).click();
    await page.getByRole("menuitem", { name: /^Publish(?! later)/ }).click();
    await expect(page.getByText("Page published")).toBeVisible();
    await expect.poll(() => linkOf(page)).not.toBe(before);
    await headline(page).fill("Secret");
    await expect(second(page)).toHaveText("Secret");
    await stranger.goto(link);
    await expect(stranger.getByRole("heading")).toHaveText("This preview has ended");
    await stranger.getByRole("link", { name: "Go to the page that is online" }).click();
    await expect(stranger.getByRole("heading", { level: 2 })).toHaveText("Fog and rain");
  });

  test("without HTTPS there is no clipboard, and the link comes in a window", async ({ page, browser, cms }) => {
    await page.addInitScript(() => Object.defineProperty(navigator, "clipboard", { value: undefined }));
    const path = await cms.page({ headline: "Fog" }, "2");
    await page.goto(`.${path}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    let link = "";
    // Before the click, which does not end while the window is open.
    page.once("dialog", (dialog) => {
      link = dialog.defaultValue();
      void dialog.dismiss();
    });
    await page.getByRole("button", { name: "Copy link" }).click();
    await expect.poll(() => link).not.toBe("");
    const stranger = await (await browser.newContext()).newPage();
    await stranger.goto(link);
    await expect(stranger.getByRole("heading", { level: 2 })).toHaveText("Fog");
    await cms.send("DELETE", path);
    await page.getByRole("button", { name: "Copy link" }).click();
    await expect(page.getByText("There is no link: This page no longer exists.")).toBeVisible();
  });

  test("a link that cannot be had says why", async ({ page, cms }) => {
    const path = await cms.page();
    await page.goto(`.${path}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Old");
    await cms.send("DELETE", path);
    for (const [i, name] of ["Copy link", "Open in a new tab"].entries()) {
      await page.getByRole("button", { name }).click();
      await expect(page.getByText("There is no link: This page no longer exists.")).toHaveCount(i + 1);
    }
  });

  test("the preview goes on after signing in again", async ({ page, context, cms }) => {
    await page.goto(`.${await cms.page({ headline: "Fog" })}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    await context.clearCookies();
    await headline(page).fill("Fog and rain");
    const dialog = page.getByRole("dialog", { name: "You have been signed out" });
    const password = dialog.getByRole("textbox", { name: /^Password/ });
    await password.press("Escape");
    await expect(dialog).toHaveCount(0);
    await page.getByRole("button", { name: "Copy link" }).click(); // whoever clicks is asked again
    await password.fill("secret123");
    await dialog.getByRole("button", { name: "Sign in" }).click();
    await expect(second(page)).toHaveText("Fog and rain");
    await expect(status(page)).toHaveText("as you type");
  });

  test("a link that somebody else has ended is not copied again", async ({ page, context, browser, cms }) => {
    const path = await cms.page({ headline: "Fog" }, "2");
    await cms.send("POST", `${path}/publish`);
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    await page.goto(`.${path}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    const before = await linkOf(page);
    await cms.send("POST", `${path}/publish`); // nothing on this screen changes by it
    await page.getByRole("button", { name: "Copy link" }).click();
    await expect(page.getByText(/^Link copied/)).toBeVisible();
    const link = await page.evaluate(() => navigator.clipboard.readText());
    expect(link).not.toBe(before);
    const stranger = await (await browser.newContext()).newPage();
    await stranger.goto(link);
    await expect(stranger.getByRole("heading", { level: 2 })).toHaveText("Fog");
    await expect.poll(() => linkOf(page)).toBe(link);
  });

  test("edits that are thrown away are gone from the link too", async ({ page, browser, cms }) => {
    const path = await cms.page({ headline: "Fog" });
    await page.goto(`.${path}`);
    await button(page).click();
    await headline(page).fill("Not for others");
    await expect(second(page)).toHaveText("Not for others");
    const link = await linkOf(page);
    const stranger = await (await browser.newContext()).newPage();
    const seen = async () => {
      await stranger.goto(link);
      return stranger.getByRole("heading", { level: 2 }).textContent();
    };
    expect(await seen()).toBe("Not for others");
    const discard = async () => {
      await page.getByRole("navigation", { name: "Breadcrumbs" }).getByRole("link", { name: "Pages" }).click();
      await page.getByRole("button", { name: "Discard" }).click();
      await expect(page.getByRole("heading", { name: "Pages" })).toBeVisible();
    };
    const taken = page.waitForRequest(/\/preview\?version=\w+$/);
    await discard();
    await taken;
    await expect.poll(seen).toBe("Fog");

    // Also when the server is slow, and Copy link still waits for it.
    await page.goto(`.${path}`);
    await headline(page).fill("Not yet");
    await expect(second(page)).toHaveText("Not yet");
    const go = await holdAnswers(page, /\/preview$/);
    const held = page.waitForRequest(/\/preview$/);
    await headline(page).fill("Fog");
    await held;
    await headline(page).fill("Not for others");
    const shared = page.waitForResponse(/\/preview\?share$/);
    await page.getByRole("button", { name: "Copy link" }).click();
    await discard();
    go();
    await shared;
    await expect.poll(seen).toBe("Fog");

    await page.goto(`.${path}`);
    await headline(page).fill("Not for others");
    await expect(second(page)).toHaveText("Not for others");
    page.on("dialog", (dialog) => void dialog.accept());
    await page.goto("about:blank");
    await expect.poll(seen).toBe("Fog");
  });

  test("a link goes on following the form when the panel is closed", async ({ page, browser, cms }) => {
    await page.setViewportSize({ width: 1100, height: 740 }); // there it has to be closed before one can type
    const blocks = parts(...Array.from({ length: 12 }, (_, i) => ({ type: "char", value: `block ${i}` })));
    await page.goto(`.${await cms.page({ headline: "Fog", parts: blocks })}`);
    await headline(page).fill("Secret");
    await page.evaluate(() => scrollTo(0, 500));
    const { x, y, width, height } = (await button(page).boundingBox())!;
    await page.mouse.click(x + width / 2, y + height / 2); // Playwright's own click would scroll
    await expect(second(page)).toHaveText("Secret");
    expect(await page.evaluate(() => scrollY)).toBe(500);
    const link = await linkOf(page);
    await page.keyboard.press("Escape");
    await expect(panel(page)).toHaveCount(0);
    expect(await page.evaluate(() => scrollY)).toBe(500);

    const stranger = await (await browser.newContext()).newPage();
    const seen = async () => {
      await stranger.goto(link);
      return stranger.getByRole("heading", { level: 2 }).textContent();
    };
    await headline(page).fill("Fog");
    await expect(page.getByText("Unsaved edits", { exact: true })).toBeHidden();
    await expect.poll(seen).toBe("Fog");
    await headline(page).fill("Rain");
    await expect.poll(seen).toBe("Rain");
    await button(page).click();
    await expect(second(page)).toHaveText("Rain");
  });

  test("closing the panel closes it for windows of every size", async ({ page, cms }) => {
    const resize = async (width: number) => {
      await page.setViewportSize({ width, height: 800 });
      await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => setTimeout(done))));
    };
    await page.goto(`.${await cms.page()}`);
    await resize(1000);
    await button(page).click();
    await expect(panel(page)).toBeVisible();
    for (const width of [1600, 1000]) { // it was opened for the small window, until that got wider
      await resize(width);
      await expect(panel(page), `${width}`).toHaveCount(0);
    }
    await resize(1600);
    await button(page).click();
    await page.getByRole("button", { name: "Close the preview" }).click();
    await resize(1000);
    await expect(panel(page)).toHaveCount(0);
    expect(await isLocked(page.locator("#admin-main"))).toBe(false);
  });

  test("a page that does not come is tried again, and the old version stays until then", async ({ page, cms }) => {
    await page.clock.install();
    await page.goto(`.${await cms.page()}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Old");
    await page.route(/content_type=/, (route) => route.abort());
    await headline(page).fill("New");
    await page.clock.runFor(1000);
    await expect(status(page)).toHaveText("not up to date");
    await expect(second(page)).toHaveText("Old");
    await page.unroute(/content_type=/);
    await page.clock.runFor(6000);
    await expect(second(page)).toHaveText("New");
    await expect(status(page)).toHaveText("as you type");
  });

  test("without an answer the preview says so, and goes on when it can", async ({ page, cms }) => {
    await page.clock.install();
    await page.goto(`.${await cms.page()}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Old");
    await page.route("**/preview", (route) => route.abort());
    await headline(page).fill("New");
    await page.clock.runFor(1000);
    await expect(status(page)).toHaveText("not up to date");
    await expect(second(page)).toHaveText("Old");
    await page.unroute("**/preview");
    await page.clock.runFor(6000);
    await expect(second(page)).toHaveText("New");
    await expect(status(page)).toHaveText("as you type");
  });

  test("a page that waits for a picture is shown all the same", async ({ page, cms }) => {
    await page.goto(`.${await cms.page()}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Old");
    await page.route("**/never.png", () => {});
    await page.route(/content_type=/, async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, body: (await response.text()).replace("</main>", '<img src="/never.png"></main>') });
    });
    await headline(page).fill("New");
    await expect(second(page)).toHaveText("New");
  });

  test("whoever is in the preview stays there when a new version comes", async ({ page, cms }) => {
    await page.goto(`.${await cms.page()}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Old");
    const ways = {
      "with a click": () => shown(page).getByRole("textbox", { name: "Email" }).click(),
      "with the keyboard": async () => {
        await page.mouse.move(20, 20);
        await page.getByRole("button", { name: "Close the preview" }).focus();
        await page.keyboard.press("Tab");
      },
    };
    for (const [way, enter] of Object.entries(ways)) {
      const go = await holdAnswers(page, /content_type=/);
      await headline(page).fill(way);
      await enter();
      expect(await focused(page), way).toBe("IFRAME");
      go();
      await expect(second(page)).toHaveText(way);
      await expect(panel(page).locator("iframe")).toHaveCount(1);
      await page.waitForTimeout(100); // for the guard of the keyboard
      expect(await focused(page), way).toBe("IFRAME");
      await page.unroute(/content_type=/);
    }
  });

  test("after a refusal the next answer brings the preview up to date", async ({ page, cms }) => {
    await page.goto(`.${await cms.page()}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Old");
    await page.route("**/preview", (route) => route.fulfill({ status: 403, json: { error: "Not now." } }));
    await headline(page).fill("New");
    await expect(status(page)).toHaveText("not up to date");
    await page.getByRole("button", { name: "Copy link" }).click(); // to /preview?share
    await expect(second(page)).toHaveText("New");
    await expect(status(page)).toHaveText("as you type");
  });

  test("what is typed while a save is on its way stays in the preview", async ({ page, cms }) => {
    const path = await cms.page({ headline: "Fog" });
    await page.goto(`.${path}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    let arrive = () => {};
    const onItsWay = new Promise<void>((done) => (arrive = done));
    await page.route((url) => url.pathname.endsWith(path) && url.searchParams.has("version"), async (route) => {
      await onItsWay;
      await route.continue();
    });
    await headline(page).fill("Fog and rain");
    await Promise.all([page.waitForRequest((r) => r.url().includes("?version=")), saveKey(page)]);
    await headline(page).fill("Fog and sun");
    await expect(second(page)).toHaveText("Fog and sun");
    const link = await linkOf(page);
    const saved = page.waitForResponse((r) => r.url().includes("?version="));
    arrive(); // with it the server puts what is saved into the preview
    await saved;
    await expect.poll(async () => (await page.request.get(link)).text()).toContain("Fog and sun");
  });

  test("the preview stays as it is while nobody does anything", async ({ page, cms }) => {
    await page.clock.install();
    const path = await cms.page({ headline: "Fog" });
    let asked = 0;
    let sent = 0;
    page.on("request", (r) => {
      if (r.url().endsWith("/preview")) sent++;
      else if (r.method() === "GET" && r.url().endsWith(`/api${path}`)) asked++;
    });
    await page.goto(`.${path}`);
    await button(page).click();
    await headline(page).fill("Fog and rain");
    await expect(second(page)).toHaveText("Fog and rain");
    const [asks, sends] = [asked, sent];
    for (let i = 0; i < 3; i++) await page.clock.runFor(21_000); // the screen asks whether somebody else has changed the page
    await expect.poll(() => asked).toBeGreaterThan(asks);
    await page.clock.runFor(2_000);
    expect(sent).toBe(sends);
  });

  test("typing does not wait for a slow preview", async ({ page, cms }) => {
    await page.goto(`.${await cms.page()}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Old");
    const go = await holdAnswers(page, /content_type=/);
    for (const text of ["One", "Two", "Three"]) {
      await headline(page).fill(text);
      await page.waitForResponse((r) => r.url().endsWith("/preview"));
    }
    await expect(panel(page).locator("iframe")).toHaveCount(2); // the old one, and one that is coming
    await expect(second(page)).toHaveText("Old");
    go();
    await expect(second(page)).toHaveText("Three");
    await expect(panel(page).locator("iframe")).toHaveCount(1);
  });

  test("an account that may only look sees the saved draft", async ({ browser, site, cms, baseURL }) => {
    const path = await cms.page({ headline: "Fog" });
    await cms.send("POST", "/roles", { name: "readers", permissions: ["admin:access", "page:view"] });
    await cms.send("POST", "/users", { email: "rae@example.com", password: "secret123", first_name: "Rae", role: "readers", is_active: "1" });
    const page = await (await browser.newContext({ storageState: await site.signIn("rae@example.com"), baseURL, viewport: { width: 1600, height: 900 } })).newPage();
    await page.goto(`.${path}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    await expect(status(page)).toHaveText("as it is saved");
  });

  test("on a phone the preview lies over the form, and gives it back", async ({ page, cms }) => {
    await page.setViewportSize({ width: 390, height: 800 });
    await page.addInitScript(() => localStorage.setItem("gotail.preview", "open"));
    await page.goto(`.${await cms.page()}`);
    await headline(page).fill("On the way");
    await expect(panel(page)).toHaveCount(0);
    await button(page).click();
    await expect(second(page)).toHaveText("On the way");
    for (const part of ["#admin-main", "#admin-sidebar"]) expect(await isLocked(page.locator(part)), part).toBe(true);
    await page.keyboard.press("Escape");
    await expect(panel(page)).toHaveCount(0);
    await expect(button(page)).toBeFocused();
    expect(await isLocked(page.locator("#admin-sidebar"))).toBe(false);
    await headline(page).fill("There");
    await saveDraft(page);
  });

  test("a second person publishes: the link of the first one is another then", async ({ page, cms }) => {
    const path = await cms.page({ headline: "Fog" });
    await cms.send("POST", `${path}/publish`); // so that only the time of it changes
    await page.clock.install();
    await page.goto(`.${path}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    const before = await linkOf(page);
    await cms.send("POST", `${path}/publish`);
    await page.mouse.move(300, 300);
    await page.clock.fastForward(21_000);
    await expect.poll(() => linkOf(page)).not.toBe(before);
    await expect(second(page)).toHaveText("Fog");
  });
});

test.describe("with a page that does a lot by itself", () => {
  test.use({ siteFlags: ["-templates", "-restless"], viewport: { width: 1600, height: 900 } });

  test("it does not take the keyboard from whoever is typing", async ({ page, cms }) => {
    await page.goto(`.${await cms.page({ headline: "Fog" })}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    await headline(page).click();
    await page.keyboard.press("End");
    await pointAt(page);
    const taken = await page.evaluateHandle(() => {
      const times: number[] = [];
      window.addEventListener("blur", () => times.push(performance.now()));
      return times;
    });
    for (const text of [" and", " rain", " in the"]) {
      await page.keyboard.type(text);
      await expect(second(page)).toHaveText(await headline(page).inputValue());
      await page.waitForTimeout(400); // it takes the focus several times
    }
    await page.keyboard.type(" harbour");
    await expect(headline(page)).toHaveValue("Fog and rain in the harbour");
    await editor(page).click();
    await page.keyboard.press("Control+End");
    for (const text of [" One", " two", " three."]) {
      await page.keyboard.type(text);
      await expect(shown(page).locator("main")).toContainText(text);
    }
    await expect(editor(page)).toHaveText("Text One two three.");
    expect(await taken.jsonValue()).toEqual([]); // not even for a moment
    await shown(page).locator("html").evaluate((html) => {
      html.id = "old";
      location.reload();
    });
    const takes = () =>
      page.evaluate(() => {
        const search = document.querySelector("iframe")!.contentDocument?.querySelector("html:not(#old) input") as HTMLElement | null;
        let times = search ? 0 : NaN; // it is still loading
        const count = () => void times++;
        window.addEventListener("blur", count);
        search?.focus();
        window.removeEventListener("blur", count);
        return times;
      });
    await expect.poll(takes).toBe(0);

    // Whoever goes there on purpose can write there.
    await shown(page).getByRole("textbox", { name: "Search" }).click();
    await page.keyboard.type("whale");
    await expect(shown(page).getByRole("textbox", { name: "Search" })).toHaveValue("whale");
  });

  test("a dialog that it opens gives the keyboard back", async ({ page, cms }) => {
    await page.clock.install();
    await page.goto(`.${await cms.page()}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Old");
    await title(page).click();
    await page.keyboard.press("End");
    await pointAt(page);
    await page.clock.pauseAt(Date.now() + 60_000);
    await page.keyboard.type(" is");
    await shown(page).locator("dialog").evaluate((dialog: HTMLDialogElement) => dialog.showModal());
    expect(await focused(page)).toBe("IFRAME");
    await page.keyboard.press("x"); // faster than the admin
    await page.clock.runFor(100);
    await page.keyboard.type(" still mine");
    await expect(title(page)).toHaveValue(/ is still mine$/);

    await shown(page).getByRole("button", { name: "Yes" }).click(); // it can be used all the same
    await page.clock.runFor(100);
    expect(await focused(page)).toBe("IFRAME");
    await page.clock.resume();
  });

  test("a timer in it opens no tabs while somebody types", async ({ page, context, cms }) => {
    await page.goto(`.${await cms.page({ headline: "Leads on" })}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Leads on");
    await title(page).click();
    await page.keyboard.type(" and some more words", { delay: 80 });
    await page.waitForTimeout(500);
    expect(context.pages()).toHaveLength(1);
    await expect(second(page)).toHaveText("Leads on");
  });

  test("its boxes stay where they are scrolled to", async ({ page, cms }) => {
    await page.goto(`.${await cms.page({ headline: "Fog" })}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    const box = shown(page).locator(".box");
    await box.evaluate((div) => (div.scrollTop = 300));
    await headline(page).fill("Rain");
    await expect(second(page)).toHaveText("Rain");
    expect(await box.evaluate((div) => div.scrollTop)).toBe(300);
  });

  test("what leads away opens in a tab, or brings the page back", async ({ page, cms, site }) => {
    const path = await cms.page({ headline: "Fog" });
    await page.goto("./");
    await page.goto(`.${path}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    const links: [Locator, string][] = [
      [shown(page).getByRole("link", { name: "Down" }), "/#end"], // it has a <base>, so visitors leave the page too
      [shown(page).locator("svg a"), "/other"],
      [shown(page).getByRole("button", { name: "Card" }), "/other"], // a script
    ];
    for (const [link, address] of links) {
      const other = page.waitForEvent("popup");
      await link.click();
      expect((await other).url()).toBe(site.url + address);
      await expect(second(page)).toHaveText("Fog");
    }
    await page.goBack(); // none of this was a step
    await expect(page).toHaveURL(/\/admin\/$/);
  });

  test("a browser that cannot stop a script brings the page back", async ({ page, cms }) => {
    await page.addInitScript(() => Object.defineProperty(window, "navigation", { value: undefined }));
    await page.goto(`.${await cms.page({ headline: "Fog" })}`);
    await button(page).click();
    await expect(second(page)).toHaveText("Fog");
    for (let i = 0; i < 2; i++) {
      const gone = page.waitForResponse((r) => r.url().endsWith("/other"));
      await shown(page).getByRole("button", { name: "Card" }).click();
      await gone;
      await expect(second(page)).toHaveText("Fog");
    }
    await headline(page).fill("Rain");
    await expect(second(page)).toHaveText("Rain");
  });
});

// A front end on another origin. It asks GoTail's API for the page that its address is about.
const frontEnd = (api: string, isLive: boolean) => `<!doctype html><body style="min-height:3000px"><h2></h2><p>Loaded <b>${isLive ? "once" : "again"}</b></p><script>
  const show = async () => {
    const answer = await fetch("${api}/api/preview" + location.search);
    document.querySelector("h2").textContent = answer.ok ? (await answer.json()).headline : "It has ended.";
  };
  show();
  ${isLive ? 'addEventListener("message", (e) => e.data === "gotail:preview" && show()); parent.postMessage("gotail:preview", "*");' : ""}
</script>`;

for (const isLive of [false, true]) {
  test.describe(isLive ? "with a front end that fetches by itself" : "with a front end", () => {
    let api = "";
    let loaded = 0;
    const server = createServer((request, response) => {
      if (request.url?.startsWith("/preview")) loaded++;
      response.setHeader("Content-Type", "text/html").end(frontEnd(api, isLive));
    });
    test.use({
      viewport: { width: 1600, height: 900 },
      siteFlags: async ({}, use) => {
        if (!server.listening) await once(server.listen(0, "127.0.0.1"), "listening");
        await use(["-preview-url", `http://127.0.0.1:${(server.address() as AddressInfo).port}/preview?lang=en`]);
      },
    });
    test.afterAll(() => void server.close());

    test("the preview is there, and follows what is typed", async ({ page, cms, site }) => {
      [api, loaded] = [site.url, 0];
      await page.goto(`.${await cms.page({ headline: "Fog" })}`);
      await button(page).click();
      await expect(shown(page).getByRole("heading")).toHaveText("Fog");
      const link = new URL(await linkOf(page));
      expect([link.pathname, link.searchParams.get("lang"), link.searchParams.get("content_type")]).toEqual(["/preview", "en", "models.Article"]);
      await shown(page).locator("html").evaluate((html) => (html.scrollTop = 500));
      for (const text of ["Rain", "Snow"]) {
        await headline(page).fill(text);
        await expect(shown(page).getByRole("heading")).toHaveText(text);
      }
      expect(loaded).toBe(isLive ? 1 : 3);
      expect(await shown(page).locator("html").evaluate((html) => html.scrollTop)).toBe(isLive ? 500 : 0);

      await page.getByRole("button", { name: "Publishing actions" }).click();
      await page.getByRole("menuitem", { name: /^Publish(?! later)/ }).click();
      await expect(page.getByText("Page published")).toBeVisible();
      await expect.poll(async () => (await linkOf(page)) !== link.href).toBe(true);
      await headline(page).fill("Later");
      await expect(shown(page).getByRole("heading")).toHaveText("Later");
    });
  });
}
