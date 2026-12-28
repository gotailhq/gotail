import type { Locator, Page } from "@playwright/test";
import { editor, expect, holdAnswers, parts, saveDraft, test, type CMS } from "./site";

const char = (value: string) => ({ type: "char", value });
const cards = (page: Page) => page.locator("[data-block-card]");
const texts = (page: Page) => page.getByRole("textbox", { name: "Short text" }).evaluateAll((all) => all.map((input) => (input as HTMLInputElement).value));
const values = async (cms: CMS, path: string) => JSON.parse(await cms.field(path, "parts")).items.map((b: { value: unknown }) => b.value);

const toTheTop = (card: Locator) => card.evaluate((el) => scrollTo(0, el.getBoundingClientRect().top + scrollY - 120));

const topsOnScreen = (card: Locator) =>
  card.evaluateHandle((el) => {
    const seen: number[] = [];
    const look = () => {
      seen.push(Math.round(el.getBoundingClientRect().top));
      requestAnimationFrame(look);
    };
    look();
    return seen;
  });

// The text editor stands above the blocks and moves them when it arrives.
const openBlocks = async (page: Page, path: string, count: number) => {
  await page.goto(`.${path}`);
  await expect(editor(page)).toBeVisible();
  await expect(cards(page)).toHaveCount(count);
};

// openShared opens a page. changeAs saves a newer version, as somebody else would, and has the page look for it at once.
async function openShared(page: Page, cms: CMS, ...items: { type: string; value: unknown }[]) {
  await page.addInitScript(() => {
    const real = window.setInterval;
    window.setInterval = ((run: () => void, ms: number) => {
      if (ms === 20_000) (window as any).lookForNews = run;
      return real(run, ms);
    }) as typeof window.setInterval;
  });
  const path = await cms.page({ parts: parts(...items) });
  const { fields } = await cms.send("GET", path);
  const values = Object.fromEntries(fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""]));
  await openBlocks(page, path, items.length);
  const changeAs = async (...next: { type: string; value: unknown }[]) => {
    await cms.send("PUT", path, { ...values, parts: parts(...next) });
    await page.evaluate(() => (window as any).lookForNews());
  };
  return { path, changeAs };
}

test("blocks can be reordered with a finger", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts(char("one"), char("two")) });
  await openBlocks(page, path, 2);
  await expect(page.getByRole("textbox", { name: "Price" })).toBeVisible();
  const grips = page.getByTitle("Drag to reorder");
  await grips.first().evaluate((grip) => grip.scrollIntoView({ block: "center" }));
  const [from, to] = await grips.evaluateAll((all) => all.map((grip) => grip.getBoundingClientRect()).map((r) => ({ x: r.x + r.width / 2, y: r.y + r.height / 2 })));
  const session = await page.context().newCDPSession(page);
  const touch = (type: "touchStart" | "touchMove" | "touchEnd", ...touchPoints: { x: number; y: number }[]) =>
    session.send("Input.dispatchTouchEvent", { type, touchPoints });
  
  await touch("touchStart", from);
  for (let i = 1; i <= 10; i++) await touch("touchMove", { x: from.x, y: from.y + ((to.y - from.y + 60) * i) / 10 });
  await expect.poll(() => texts(page)).toEqual(["two", "one"]);
  await touch("touchEnd");
  await saveDraft(page);
  expect(await values(cms, path)).toEqual(["two", "one"]);
});

test("the blocks below a text that grows do not twitch", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "rich_text", value: "<p>One</p>" }, char("two")) })}`);
  await toTheTop(cards(page).first());
  await page.getByText("One", { exact: true }).click();
  const seen = await topsOnScreen(cards(page).last());
  for (let i = 0; i < 3; i++) {
    await page.keyboard.press("Enter");
    await page.keyboard.type("more");
  }
  const all = await seen.jsonValue();
  expect(all.at(-1)).toBeGreaterThan(all[0]);
  expect(all).toEqual([...all].sort((a, b) => a - b));
});

test("the view stays where it is when a block is moved", async ({ page, cms }) => {
  await openBlocks(page, await cms.page({ parts: parts(...[..."abcdefghijkl"].map(char)) }), 12);
  await toTheTop(cards(page).nth(6));
  const seen = await topsOnScreen(cards(page).nth(9));
  await cards(page).nth(6).getByRole("button", { name: "Move up" }).click();
  await expect.poll(() => texts(page)).toEqual([..."abcdegfhijkl"]);
  await page.waitForTimeout(300); // the slide
  expect(new Set(await seen.jsonValue()).size).toBe(1);
});

test("the view stays where it is when a block low in the window is removed", async ({ page, cms }) => {
  await openBlocks(page, await cms.page({ parts: parts(...[..."abcdefghijkl"].map(char)) }), 12);
  const remove = cards(page).nth(6).getByRole("button", { name: "Remove block" });
  await remove.evaluate((el) => scrollBy(0, el.getBoundingClientRect().bottom - innerHeight + 90)); // just above the bar
  const before = await page.evaluate(() => scrollY);
  await remove.click();
  await expect(cards(page)).toHaveCount(11);
  await expect(cards(page).nth(6).getByRole("button", { name: "Short text", exact: true })).toBeFocused();
  await page.waitForTimeout(300);
  expect(await page.evaluate(() => scrollY)).toBe(before);
});

test("the view stays where it is when somebody else adds a block above it", async ({ page, cms }) => {
  const items = [..."abcdefghijkl"].map(char);
  const { changeAs } = await openShared(page, cms, ...items);
  await toTheTop(cards(page).nth(6));
  const seen = await topsOnScreen(cards(page).nth(9));
  await changeAs(char("new"), ...items);
  await expect(cards(page)).toHaveCount(13);
  await page.waitForTimeout(300);
  expect(new Set(await seen.jsonValue()).size).toBe(1);
});

test("Escape during a drag keeps what somebody else has changed meanwhile", async ({ page, cms }) => {
  const { path, changeAs } = await openShared(page, cms, char("a"), char("b"), char("c"));
  const grip = page.getByTitle("Drag to reorder").nth(1);
  await toTheTop(cards(page).first());
  await grip.hover();
  await page.mouse.down();
  const { x, y } = (await grip.boundingBox())!;
  await page.mouse.move(x + 20, y + 20, { steps: 3 });
  await expect(cards(page).nth(1)).toHaveCSS("position", "fixed");
  await changeAs(char("a, by Ines"), char("b"), char("c"), char("d, by Ines"));
  await expect(cards(page)).toHaveCount(4);
  await page.keyboard.press("Escape");
  await page.mouse.up();
  await page.getByLabel("Headline").fill("Mine");
  await saveDraft(page);
  expect(await values(cms, path)).toEqual(["a, by Ines", "b", "c", "d, by Ines"]);
});

test("what is typed while a block of an inner list goes is kept", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts({ type: "struct.box", value: { title: "Title", parts: { items: [char("one"), char("two")] } } }) });
  await page.goto(`.${path}`);
  const title = cards(page).first().getByRole("textbox", { name: "Title" });
  await title.click();
  await page.keyboard.press("End");
  await page.getByRole("button", { name: "Remove block" }).nth(1).evaluate((el: HTMLElement) => el.click());
  await page.keyboard.type("!");
  await expect(cards(page)).toHaveCount(2);
  await expect(title).toHaveValue("Title!");
  await saveDraft(page);
  expect(await values(cms, path)).toEqual([{ title: "Title!", parts: { items: [char("two")] } }]);
});

test("a block is out of the form the moment it is removed", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts(char("one"), char("two")) });
  await page.goto(`.${path}`);
  await expect(cards(page)).toHaveCount(2);
  await cards(page).first().getByRole("button", { name: "Remove block" }).evaluate((el: HTMLElement) => el.click());
  await saveDraft(page);
  expect(await values(cms, path)).toEqual(["two"]);
});

test("a removed block comes back to its place, unless nobody has written in it", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts(char("one"), char("two"), char("three")) });
  await page.goto(`.${path}`);
  await cards(page).nth(1).getByRole("button", { name: "Remove block" }).click();
  await expect(cards(page)).toHaveCount(2);
  await cards(page).first().getByRole("textbox").fill("first");
  await page.getByText("Undo", { exact: true }).click();
  await expect(cards(page)).toHaveCount(3);
  await saveDraft(page);
  expect(await values(cms, path)).toEqual(["first", "two", "three"]);

  await page.getByRole("button", { name: "Add block" }).click();
  await cards(page).last().getByRole("button", { name: "Remove block" }).click();
  await expect(cards(page)).toHaveCount(3);
  await expect(page.getByText("Block removed")).toHaveCount(0);

  // The offer goes with the page.
  await cards(page).last().getByRole("button", { name: "Remove block" }).click();
  await expect(page.getByText("Block removed")).toBeVisible();
  await saveDraft(page);
  await page.getByRole("link", { name: "Images" }).click();
  await expect(page.getByText("Block removed")).toHaveCount(0);
});

test("a new text can be written in at once, also when its editor is still loading", async ({ page, cms }) => {
  const path = await cms.page();
  const go = await holdAnswers(page, "**/editor.js");
  await page.goto(`.${path}`);
  await page.getByRole("button", { name: /^Short text/ }).click();
  await page.getByRole("option", { name: "Text", exact: true }).click();
  await page.getByRole("button", { name: "Add block" }).click();
  await expect(cards(page)).toHaveCount(1);
  await expect(editor(page)).toHaveCount(0);
  go();
  const text = cards(page).getByRole("textbox", { name: "Text" });
  await expect(text).toBeFocused();
  await page.keyboard.type("Hello there");
  await expect(text).toHaveText("Hello there");
  await expect(cards(page)).toHaveCount(1);
});
