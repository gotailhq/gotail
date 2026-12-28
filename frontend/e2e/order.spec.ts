import type { Page } from "@playwright/test";
import { expect, test, type CMS } from "./site";

const TITLES = "tbody th .font-medium"; // without the address below them
const titles = (page: Page) => page.getByRole("table", { name: "Pages" }).locator(TITLES).allTextContents();
const handles = (page: Page) => page.getByRole("button", { name: /^Move / });

// openLevel makes a section with these pages and opens it to change the order.
async function openLevel(page: Page, cms: CMS, ...names: string[]) {
  const parent = (await cms.page({ title: "Section" })).split("/").at(-1)!;
  for (const title of names) await cms.page({ title }, parent);
  await page.goto(`./pages?section=${parent}`);
  await page.getByRole("button", { name: "Change order" }).click();
  await expect(handles(page)).toHaveCount(names.length);
  const stored = async () => (await cms.send("GET", `/pages?parent_id=${parent}`)).rows.map((r: { title: string }) => r.title);
  return { parent, stored };
}

const centres = (page: Page) =>
  handles(page).evaluateAll((all) => all.map((el) => el.getBoundingClientRect()).map((r) => ({ x: r.x + r.width / 2, y: r.y + r.height / 2 })));

test("a page is dragged to another place, which is saved at once", async ({ page, cms }) => {
  const { stored } = await openLevel(page, cms, "One", "Two", "Three", "Four");
  // Every order that is drawn, from now on.
  await page.evaluate((titles) => {
    const seen: string[] = ((window as any).seen = []);
    const look = () => {
      const now = [...document.querySelectorAll(titles)].map((title) => title.textContent).join(" ");
      if (seen.at(-1) !== now) seen.push(now);
      requestAnimationFrame(look);
    };
    look();
  }, TITLES);
  const [from, , to] = await centres(page);
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(to.x + 200, to.y + 5, { steps: 12 });
  await expect(page.locator(".row-lifted")).toContainText("One");
  expect(await stored()).toEqual(["One", "Two", "Three", "Four"]);
  await page.mouse.up();
  await expect(page.locator(".row-lifted")).toHaveCount(0);
  await expect.poll(stored).toEqual(["Two", "Three", "One", "Four"]);
  await page.getByRole("button", { name: "Done" }).click();
  await expect(page.getByRole("searchbox", { name: "Search all pages by title" })).toBeVisible();
  expect(await titles(page)).toEqual(["Two", "Three", "One", "Four"]);
  const seen: string[] = await page.evaluate(() => (window as any).seen);
  expect(seen.at(-1)).toBe("Two Three One Four");
  expect(new Set(seen).size, `no order comes twice: ${seen}`).toBe(seen.length);
});

test("Escape during a drag brings the page back, and the next one is Done", async ({ page, cms }) => {
  const { stored } = await openLevel(page, cms, "One", "Two", "Three");
  const [from, , to] = await centres(page);
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(to.x, to.y, { steps: 12 });
  await expect.poll(() => titles(page)).toEqual(["Two", "Three", "One"]);
  await page.keyboard.press("Escape");
  await expect.poll(() => titles(page)).toEqual(["One", "Two", "Three"]);
  await page.mouse.up();
  await expect(page.getByRole("button", { name: "Done" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("button", { name: "Change order" })).toBeFocused();
  expect(await stored()).toEqual(["One", "Two", "Three"]);
});

test("the list scrolls while a page is held near the edge of the window", async ({ page, cms }) => {
  await page.setViewportSize({ width: 1280, height: 500 });
  const names = Array.from({ length: 12 }, (_, i) => `Leaf ${i + 1}`);
  const { stored } = await openLevel(page, cms, ...names);
  const [from] = await centres(page);
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x, 490, { steps: 5 }); // and there it stays
  await expect.poll(() => titles(page)).toEqual([...names.slice(1), "Leaf 1"]);
  await page.mouse.up();
  await expect.poll(stored).toEqual([...names.slice(1), "Leaf 1"]);
});

test("the keyboard keeps the page in view that it moves", async ({ page, cms }) => {
  await page.setViewportSize({ width: 1280, height: 500 });
  const names = Array.from({ length: 12 }, (_, i) => `Leaf ${i + 1}`);
  const { stored } = await openLevel(page, cms, ...names);
  await expect(handles(page).first()).toBeFocused();
  await page.keyboard.press("Space");
  for (let i = 0; i < 11; i++) await page.keyboard.press("ArrowDown");
  await expect(page.getByRole("status").filter({ hasText: "Leaf 1, 12 of 12" })).toHaveCount(1);
  await expect(page.getByRole("button", { name: "Move Leaf 1", exact: true })).toBeInViewport();
  await page.keyboard.press("Space");
  await expect.poll(stored).toEqual([...names.slice(1), "Leaf 1"]);
});

test("on a phone a finger moves a page and does not scroll", async ({ browser, admin, baseURL, cms }) => {
  const phone = await browser.newContext({ storageState: admin, baseURL, viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  const page = await phone.newPage();
  const { stored } = await openLevel(page, cms, "One", "Two", "Three", "Four", "Five", "Six", "Seven");
  await expect(page.getByText("take one with Space")).toBeHidden();
  const [from, to] = await centres(page);
  const session = await phone.newCDPSession(page);
  const touch = (type: "touchStart" | "touchMove" | "touchEnd", ...touchPoints: { x: number; y: number }[]) =>
    session.send("Input.dispatchTouchEvent", { type, touchPoints });
  await touch("touchStart", from);
  for (let i = 1; i <= 10; i++) await touch("touchMove", { x: from.x, y: from.y + ((to.y - from.y + 20) * i) / 10 });
  await expect.poll(() => titles(page)).toEqual(["Two", "One", "Three", "Four", "Five", "Six", "Seven"]);
  expect(await page.evaluate(() => scrollY)).toBe(0);
  await touch("touchEnd");
  await expect.poll(async () => (await stored()).slice(0, 2)).toEqual(["Two", "One"]);
  await phone.close();
});

test("a second finger does not take the page away from the first one", async ({ browser, admin, baseURL, cms }) => {
  const phone = await browser.newContext({ storageState: admin, baseURL, viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  const page = await phone.newPage();
  const { stored } = await openLevel(page, cms, "One", "Two", "Three", "Four");
  const [from, to, , last] = await centres(page);
  const session = await phone.newCDPSession(page);
  const touch = (type: "touchStart" | "touchMove" | "touchEnd", ...touchPoints: { x: number; y: number; id: number }[]) =>
    session.send("Input.dispatchTouchEvent", { type, touchPoints });
  const first = (y: number) => ({ x: from.x, y, id: 1 });
  await touch("touchStart", first(from.y));
  for (let i = 1; i <= 10; i++) await touch("touchMove", first(from.y + ((to.y - from.y + 15) * i) / 10));
  await expect.poll(() => titles(page)).toEqual(["Two", "One", "Three", "Four"]);
  const held = first(to.y + 15);
  const handle = { ...last, id: 2 }; // of another page
  await touch("touchStart", held, handle);
  await touch("touchMove", held, { ...handle, y: handle.y + 20 });
  await touch("touchEnd", { ...handle, y: handle.y + 20 }); // only the second one goes
  await expect(page.locator(".row-lifted")).toContainText("One");
  expect(await titles(page)).toEqual(["Two", "One", "Three", "Four"]);
  expect(await stored()).toEqual(["One", "Two", "Three", "Four"]);
  await touch("touchEnd", held);
  await expect.poll(stored).toEqual(["Two", "One", "Three", "Four"]);
  await phone.close();
});

test("two people change the order of the same pages", async ({ page, cms, browser, site, baseURL }) => {
  const { parent, stored } = await openLevel(page, cms, "One", "Two", "Three", "Four");
  await cms.send("POST", "/users", { email: "yann@order.example", password: "secret123", first_name: "Yann", role: "editor", is_active: "1" });
  const other = await (await browser.newContext({ storageState: await site.signIn("yann@order.example"), baseURL })).newPage();
  await other.goto(`./pages?section=${parent}`);
  await other.getByRole("button", { name: "Change order" }).click();
  await other.getByRole("button", { name: "Move Four" }).press("Space");
  await other.keyboard.press("Home");
  await other.keyboard.press("Space");
  await expect.poll(stored).toEqual(["Four", "One", "Two", "Three"]);

  await page.getByRole("button", { name: "Move Three" }).press("Space");
  await page.keyboard.press("ArrowUp");
  await page.keyboard.press("Space");
  await expect.poll(() => titles(page)).toEqual(["Four", "One", "Three", "Two"]); // behind One, where it was put down
  expect(await stored()).toEqual(["Four", "One", "Three", "Two"]);
});

test("a search that is cleared after Done keeps the focus", async ({ page, cms }) => {
  await openLevel(page, cms, "One", "Two");
  await page.getByRole("button", { name: "Done" }).click();
  await expect(page.getByRole("button", { name: "Change order" })).toBeFocused();
  const search = page.getByRole("searchbox", { name: "Search all pages by title" });
  await search.click();
  await page.keyboard.type("O");
  await expect(page.getByRole("button", { name: "Change order" })).toHaveCount(0);
  await page.keyboard.press("Backspace");
  await expect(page.getByRole("button", { name: "Change order" })).toBeVisible();
  await page.keyboard.type("Two");
  await expect(search).toHaveValue("Two");
});

test("Done does not wait for a server that does not answer", async ({ page, cms }) => {
  await page.clock.install();
  await openLevel(page, cms, "One", "Two");
  const asked = page.waitForRequest("**/position");
  await page.route("**/position", () => {});
  await handles(page).first().press("Space");
  await page.keyboard.press("End");
  await page.keyboard.press("Space");
  await asked;
  await page.getByRole("button", { name: "Done" }).click();
  await page.clock.fastForward(5000);
  await expect(page.getByRole("searchbox", { name: "Search all pages by title" })).toBeVisible();
});

test("Escape that closes the navigation on a phone is not Done", async ({ page, cms }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openLevel(page, cms, "One", "Two");
  await page.getByRole("button", { name: "Open navigation" }).click();
  await expect(page.getByRole("button", { name: "Close navigation" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("button", { name: "Close navigation" })).toBeHidden();
  await expect(page.getByRole("button", { name: "Done" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("button", { name: "Change order" })).toBeVisible();
});
