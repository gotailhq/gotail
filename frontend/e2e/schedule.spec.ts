import { type Browser, type Page } from "@playwright/test";
import { expect, saveDraft, test, type CMS } from "./site";

test.use({ timezoneId: "Europe/Berlin", locale: "en-GB" });

const at = (ms: number) => new Date(ms).toISOString().replace(/\.\d+/, "");
const MINUTE = 60_000;

const banner = (page: Page) => page.getByRole("region", { name: "Schedule" });
const headline = (page: Page) => page.getByRole("textbox", { name: "Headline" });
const scheduleOf = async (cms: CMS, path: string) => (await cms.send("GET", path)).page.schedule;

async function publishLater(page: Page) {
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name: /^Publish later/ }).click();
  return page.getByRole("dialog", { name: "Publish later" });
}

test("a page is published later, and an edit cancels that until it is scheduled again", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await headline(page).fill("Lights on the pier");
  const dialog = await publishLater(page);
  await expect(dialog.getByRole("button", { name: "Tomorrow, 9:00" })).toHaveAttribute("aria-pressed", "true");
  await expect(dialog).toContainText(/in \d+ (minutes|hours)\s*Central European Time/);
  // A day and a time are typed one after the other. In July the clocks are two hours before UTC.
  await dialog.getByRole("spinbutton", { name: /^day/ }).click();
  await page.keyboard.type("03072095");
  await page.keyboard.type("0930");
  await expect(dialog).toContainText(/in \d+ years/);
  await dialog.getByRole("button", { name: "Publish later" }).click();
  await expect(banner(page)).toContainText(/Goes live in \d+ years/);
  await expect(banner(page)).toContainText(/Sunday,? 3 July 2095 at 09:30\. You set this just now, .*\. An edit cancels it\./);
  await expect(dialog).toHaveCount(0);
  expect((await scheduleOf(cms, path)).at).toBe("2095-07-03T07:30:00Z");
  expect(await cms.field(path, "headline")).toBe("Lights on the pier");

  await headline(page).fill("Forty lamps");
  await saveDraft(page);
  await expect(page.getByText("It no longer goes live on 3 Jul 2095, 09:30.")).toBeVisible();
  await expect(banner(page)).toHaveCount(0);
  expect(await scheduleOf(cms, path)).toBeUndefined();
  await headline(page).pressSequentially(" and half a sen");
  await page.getByRole("button", { name: "Schedule again" }).click();
  await expect(banner(page)).toContainText(/Goes live in \d+ years/);
  expect((await scheduleOf(cms, path)).at).toBe("2095-07-03T07:30:00Z");
  expect(await cms.field(path, "headline")).toBe("Forty lamps");
  await expect(headline(page)).toHaveValue("Forty lamps and half a sen");
  await saveDraft(page);

  await cms.send("POST", `${path}/schedule`, { at: "2095-07-03T07:30:00Z" });
  await page.reload();
  await banner(page).getByRole("button", { name: "Change time" }).click();
  await dialog.getByRole("button", { name: "Tomorrow, 9:00" }).click();
  await dialog.getByRole("button", { name: "Publish later" }).click();
  await expect(banner(page)).not.toContainText("2095");

  await banner(page).getByRole("button", { name: "Cancel schedule" }).click();
  await expect(banner(page)).toHaveCount(0);
  expect((await cms.send("GET", path)).page.live).toBe(false);
});

test("the keyboard goes on from the title when a banner is gone", async ({ page, cms }) => {
  const path = await cms.page();
  await cms.send("POST", `${path}/schedule`, { at: "2095-01-03T08:00:00Z" });
  await page.goto(`.${path}`);
  await banner(page).getByRole("button", { name: "Cancel schedule" }).press("Enter");
  await expect(banner(page)).toHaveCount(0);
  await expect(page.getByRole("heading", { name: await cms.field(path, "title") })).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("tab", { name: "Content" })).toBeFocused();
});

for (const width of [1360, 390]) {
  test(`the dialog keeps its size while somebody types, ${width} pixels wide`, async ({ page, cms }) => {
    await page.setViewportSize({ width, height: 850 });
    await page.goto(`.${await cms.page()}`);
    const dialog = await publishLater(page);
    const seen: string[] = [];
    const look = async () => seen.push(`${await dialog.evaluate((d: HTMLElement) => d.offsetHeight)} ${(await dialog.getByRole("alert").allInnerTexts()).join()}`.trim());
    await look();
    await dialog.getByRole("spinbutton", { name: /^year/ }).click();
    for (const key of "2020") {
      await page.keyboard.press(key);
      await expect(dialog.getByRole("button", { name: "Publish later" })).toBeDisabled();
      await look();
    }
    const [height] = seen;
    expect(seen).toEqual([height, height, height, height, `${height} This time is over already.`]);
  });
}

test("somebody else sees at once that a page is scheduled, and whose edit has cancelled it", async ({ page, cms, browser, site, baseURL }) => {
  const path = await cms.page();
  await cms.send("POST", "/users", { email: "ines@schedule.example", password: "secret123", first_name: "Ines", role: "editor", is_active: "1" });
  const editor = await (await browser.newContext({ storageState: await site.signIn("ines@schedule.example"), baseURL, timezoneId: "Europe/Berlin", locale: "en-GB" })).newPage();
  await editor.goto(`.${path}`); // before the page is scheduled
  await expect(headline(editor)).toHaveValue("Old");
  await cms.send("POST", `${path}/schedule`, { at: "2095-01-03T08:00:00Z" });

  await headline(editor).fill("New");
  await saveDraft(editor);
  await expect(editor.getByText("It no longer goes live on 3 Jan 2095, 09:00.")).toBeVisible();
  await expect(editor.getByRole("button", { name: "Schedule again" })).toHaveCount(0); // that is for whoever may publish

  await cms.send("POST", `${path}/schedule`, { at: "2095-01-03T08:00:00Z" });
  await editor.reload();
  await expect(banner(editor)).toContainText(/Ada Admin set this just now, .*\. An edit cancels it\./);
  await expect(banner(editor).getByRole("button")).toHaveCount(0);

  const title = await cms.field(path, "title");
  await page.goto("./");
  const row = page.getByRole("table", { name: "Goes live next" }).getByRole("row").filter({ hasText: title });
  await expect(row).toContainText(/in \d+ years/);
  await expect(row).toContainText("3 Jan 2095, 09:00");
  await page.goto("./pages");
  await expect(page.getByRole("row").filter({ hasText: title }).getByTitle("3 Jan 2095, 09:00, set by Ada Admin")).toContainText(/Live in \d+ years/);
});

// watch opens a page as somebody in another country, whose clock the test moves on.
async function watch(browser: Browser, options: object, path: string, now: number) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 1000 }, ...options });
  const page = await context.newPage();
  await page.clock.install({ time: now });
  await page.goto(`.${path}`);
  await banner(page).waitFor();
  const asked: string[] = [];
  page.on("request", (r) => asked.push(r.url()));
  const form = page.getByRole("tablist", { name: "Page fields" });
  const place = async () => (await form.boundingBox())!.y;
  return { page, asked, place, before: await place() };
}

test("everybody sees how long it takes, and their own time", async ({ cms, browser, admin, baseURL }) => {
  const path = await cms.page();
  const now = Date.now();
  const then = Math.ceil(now / MINUTE) * MINUTE + 150 * MINUTE;
  await cms.send("POST", `${path}/schedule`, { at: at(then) });
  const signedIn = { storageState: admin, baseURL };
  const kyiv = await watch(browser, { ...signedIn, locale: "uk-UA", timezoneId: "Europe/Kyiv" }, path, now);
  const newYork = await watch(browser, { ...signedIn, locale: "en-US", timezoneId: "America/New_York" }, path, now);

  const clock = (locale: string, timeZone: string) => new Date(then).toLocaleTimeString(locale, { timeZone, timeStyle: "short" });
  await expect(banner(kyiv.page)).toContainText(` at ${clock("en-GB", "Europe/Kyiv")}.`);
  await expect(banner(newYork.page)).toContainText(` at ${clock("en-US", "America/New_York")}.`);
  expect(await banner(kyiv.page).innerText()).toMatch(/^[\x20-\x7e\s]*$/); // in one language

  for (const { page, asked, place, before } of [kyiv, newYork]) {
    await expect(banner(page)).toContainText("Goes live in 2 hours");
    for (const [left, words] of [
      [119.5, "in 119 minutes"],
      [25.5, "in 25 minutes"],
      [1.5, "in 1 minute"],
      [0.5, "in less than a minute"],
      [-0.1, "any moment now"],
    ] as const) {
      if (left > 0) expect(asked).toEqual([]);
      await page.clock.fastForward(then - left * MINUTE - (await page.evaluate(() => Date.now())));
      await expect(banner(page)).toContainText(`Goes live ${words}`);
      expect(await place()).toBe(before);
    }
    await page.clock.runFor(5000);
    expect(asked).toContain(`${baseURL}api${path}`); // whether it is live, though nobody has touched the screen for hours
  }
});

test("a page goes live at its time before everybody's eyes, and one that cannot says why", async ({ page, cms, site, browser, baseURL }) => {
  test.slow(); // the server looks every ten seconds
  const { id } = await cms.send("POST", "/users", { email: "yann@schedule.example", password: "secret123", first_name: "Yann", role: "moderator", is_active: "1" });
  const yann = (await browser.newContext({ storageState: await site.signIn("yann@schedule.example"), baseURL })).request;
  const good = await cms.page({}, "2");
  const bad = await cms.page();
  const soon = at(Date.now() + 10_000); // when both screens are open
  await cms.send("POST", `${good}/schedule`, { at: soon });
  expect((await yann.post(`api${bad}/schedule`, { data: { at: soon } })).ok()).toBe(true);
  await cms.send("PUT", `/users/${id}`, { email: "yann@schedule.example", first_name: "Yann", role: "editor", is_active: "1" });

  await page.goto(`.${good}`);
  const form = page.getByRole("tablist", { name: "Page fields" });
  await expect(banner(page)).toContainText("Goes live");
  const place = await form.boundingBox();
  const list = await page.context().newPage();
  await list.goto("./pages?section=2");
  const title = await cms.field(good, "title");
  const row = list.getByRole("row").filter({ hasText: title });
  await expect(row).toContainText(/Live (in less than a minute|any moment now)/);
  // Both find out by themselves.
  await expect(row).toContainText("Published", { timeout: 30_000 });
  await page.bringToFront();
  await expect(banner(page)).toContainText("Went live", { timeout: 30_000 });
  await expect(banner(page)).toContainText("Visitors see it now.");
  expect(await form.boundingBox()).toEqual(place);
  await expect(page.getByText("Published", { exact: true })).toBeVisible();

  await page.goto(`.${bad}`);
  await expect(banner(page)).toContainText("Could not go live on");
  await expect(banner(page)).toContainText("Yann set this time, and may not publish any more. Somebody else has to publish the page or choose another time.");
  await banner(page).getByRole("button", { name: "Publish now" }).click();
  await expect(page.getByText("Page published")).toBeVisible();
  await expect(banner(page)).toHaveCount(0);
});
