import type { Locator, Page } from "@playwright/test";
import { barriers, editor, expect, holdAnswers, parts, saveDraft, test, type CMS } from "./site";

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

// The kinds that open between two blocks, below the last one, or in an empty list.
const kind = (page: Page, name: string) => page.getByRole("option", { name: new RegExp(`^${name}\\b`) });
const below = (page: Page, name: string) => page.getByRole("button", { name: `Add block below: ${name}`, exact: true });
const atTheEnd = (page: Page) => page.getByRole("button", { name: "Add block", exact: true });
const places = (page: Page) => page.locator(".add-place");

// write types into the block that was just added, as soon as that has the keyboard.
async function write(page: Page, words: string) {
  await expect(cards(page).locator("input:focus")).toHaveValue("");
  await page.keyboard.type(words);
}

// twice is a double click by hand: when the second click comes, something else may be below the mouse.
async function twice(page: Page, at: Locator) {
  await at.scrollIntoViewIfNeeded();
  const { x, y, width, height } = (await at.boundingBox())!;
  await clickTwice(page, x + width / 2, y + height / 2);
}
async function clickTwice(page: Page, x: number, y: number) {
  await page.mouse.click(x, y);
  await page.waitForTimeout(120);
  await page.mouse.down({ clickCount: 2 });
  await page.mouse.up({ clickCount: 2 });
}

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
  await expect.poll(async () => (await seen.jsonValue()).at(-1)! - (await seen.jsonValue())[0]).toBeGreaterThan(0);
  const all = await seen.jsonValue();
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
  await remove.dblclick();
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

test("a script's action is not asked about nothing when somebody else removes its block", async ({ page, cms }) => {
  const complaints: string[] = [];
  page.on("console", (message) => message.type() === "error" && complaints.push(message.text()));
  const { changeAs } = await openShared(page, cms, char("a"), char("b"), char("c"));
  await expect(page.getByRole("button", { name: "Describe: Short text" })).toHaveCount(3);
  await changeAs(char("a"));
  await expect(cards(page)).toHaveCount(1);
  expect(complaints).toEqual([]);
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
  for (let i = 0; i < 2; i++) await page.getByRole("button", { name: "Remove block" }).nth(1).evaluate((el: HTMLElement) => el.click());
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
  for (let i = 0; i < 2; i++) await cards(page).first().getByRole("button", { name: "Remove block" }).evaluate((el: HTMLElement) => el.click());
  await saveDraft(page);
  expect(await values(cms, path)).toEqual(["two"]);
});

test("a removed block comes back to its place, unless nobody has written in it", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts(char("one"), char("two"), char("three")) });
  await page.goto(`.${path}`);
  await cards(page).nth(1).getByRole("button", { name: "Remove block" }).dblclick();
  await expect(cards(page)).toHaveCount(2);
  await cards(page).first().getByRole("textbox").fill("first");
  await page.getByText("Undo", { exact: true }).click();
  await expect(cards(page)).toHaveCount(3);
  await saveDraft(page);
  expect(await values(cms, path)).toEqual(["first", "two", "three"]);

  await atTheEnd(page).click();
  await kind(page, "Short text").click();
  await expect(cards(page)).toHaveCount(4);
  await cards(page).last().getByRole("button", { name: "Remove block" }).dblclick();
  await expect(cards(page)).toHaveCount(3);
  await expect(page.getByText("Block removed")).toHaveCount(0);

  // The offer goes with the page.
  await cards(page).last().getByRole("button", { name: "Remove block" }).dblclick();
  await expect(page.getByText("Block removed")).toBeVisible();
  await saveDraft(page);
  await page.getByRole("link", { name: "Images" }).click();
  await expect(page.getByText("Block removed")).toHaveCount(0);
});

test("the button that removes a block turns red first, so that a double click removes one block", async ({ page, cms }) => {
  await openBlocks(page, await cms.page({ parts: parts(...[..."abcd"].map(char)) }), 4);
  const remove = cards(page).nth(1).getByRole("button", { name: "Remove block" });
  await remove.click();
  await expect(remove).toHaveClass(/button--danger/);
  await expect(page.getByRole("status").filter({ hasText: "Press again to remove Short text" })).toBeAttached();
  await cards(page).first().getByRole("textbox").hover(); // the mouse has left it
  await expect(remove).not.toHaveClass(/button--danger/);
  await expect(page.getByText("Press again")).toHaveCount(0); // or nobody would hear it the next time
  await expect(cards(page)).toHaveCount(4);

  await remove.dblclick();
  await expect.poll(() => texts(page)).toEqual(["a", "c", "d"]);
  await page.waitForTimeout(300);
  await expect(cards(page)).toHaveCount(3);
  await expect(remove).not.toHaveClass(/button--danger/); // that of the next one, below the mouse
});

test("a new text can be written in at once, also when its editor is still loading", async ({ page, cms }) => {
  const path = await cms.page();
  const go = await holdAnswers(page, "**/editor.js");
  await page.goto(`.${path}`);
  await kind(page, "Text").click();
  await expect(cards(page)).toHaveCount(1);
  await expect(editor(page)).toHaveCount(0);
  go();
  const text = cards(page).getByRole("textbox", { name: "Text", exact: true });
  await expect(text).toBeFocused();
  await page.keyboard.type("Hello there");
  await expect(text).toHaveText("Hello there");
  await expect(cards(page)).toHaveCount(1);
});

test("one can work with the first blocks of a long page while the others are still coming, and Back leads to where one was", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts(...Array.from({ length: 200 }, (_, i) => char(`Text ${i + 1}`))) });
  await page.goto(`.${path}`);
  await cards(page).nth(1).getByRole("button", { name: /^Duplicate/ }).click();
  await expect(cards(page).nth(2).getByRole("textbox")).toBeFocused();
  await expect(cards(page)).toHaveCount(201);
  await saveDraft(page);
  const stored = await values(cms, path);
  expect([stored.length, ...stored.slice(0, 4), stored.at(-1)]).toEqual([201, "Text 1", "Text 2", "Text 2", "Text 3", "Text 200"]);

  await toTheTop(cards(page).nth(150));
  await page.getByRole("link", { name: "Settings" }).first().click();
  await expect(page.getByRole("heading", { level: 1, name: "Settings" })).toBeVisible();
  await page.goBack();
  await expect(cards(page).nth(150)).toBeInViewport();
});

test("on a page with very many texts they get their editors when one comes near them", async ({ page, cms }) => {
  const all = Array.from({ length: 60 }, (_, i) => ({ type: "rich_text", value: `<p>Text ${i + 1}</p>` }));
  all[59].value += "<p>One more line</p>".repeat(60); // so that its copy begins far below the window
  const path = await cms.page({ parts: parts(...all) });
  await openBlocks(page, path, 60);
  const editors = page.locator("[data-block-card] .ProseMirror");
  const text = (i: number) => cards(page).nth(i - 1).getByRole("textbox", { name: "Text", exact: true });
  await expect(editors.first()).toBeVisible();
  expect(await editors.count()).toBeLessThan(40);
  await expect(text(60)).toContainText("Text 60");

  await text(45).focus(); // as with the keyboard, or by a refusal
  await expect(text(45)).toBeFocused();
  await expect(cards(page).nth(44).locator(".ProseMirror")).toBeFocused();
  await page.keyboard.press("End");
  await page.keyboard.type(" and more");
  const last = page.getByRole("button", { name: "Duplicate: Text" }).last();
  await last.evaluate((button) => button.scrollIntoView());
  await expect(cards(page).nth(59).locator(".ProseMirror")).toBeVisible();
  await last.click();
  await expect(cards(page)).toHaveCount(61);
  await expect(cards(page).nth(60).locator(".ProseMirror")).toBeFocused();
  await saveDraft(page);
  const want = all.map((b) => b.value);
  want[44] = "<p>Text 45 and more</p>";
  expect(await values(cms, path)).toEqual([...want, want[59]]);
});

test("a new block comes where one asks for it: between two others, at the top, or at the end", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts(char("one"), char("two")) });
  await openBlocks(page, path, 2);
  for (const [plus, words] of [[below(page, "Short text").first(), "between"], [page.getByRole("button", { name: "Add block at the top" }), "top"], [atTheEnd(page), "end"]] as const) {
    await plus.click();
    await kind(page, "Short text").click();
    await expect(places(page)).toHaveCount(0);
    await write(page, words); // it has the keyboard
  }
  expect(await texts(page)).toEqual(["top", "one", "between", "two", "end"]);
  await expect(page.getByRole("status").filter({ hasText: "Short text added, 5 of 5" })).toBeAttached();
  await saveDraft(page);
  expect(await values(cms, path)).toEqual(["top", "one", "between", "two", "end"]);
});

test("a click beside the kinds takes them away, and still does what it is for", async ({ page, cms }) => {
  await openBlocks(page, await cms.page({ parts: parts(char("one"), char("two"), char("three")) }), 3);
  const plus = below(page, "Short text").first();
  await plus.click();
  await expect(kind(page, "Short text")).toBeFocused();
  await cards(page).nth(1).getByRole("textbox").click();
  await page.keyboard.type("!");
  await expect(places(page)).toHaveCount(0);
  expect(await texts(page)).toEqual(["one", "two!", "three"]);

  await plus.click();
  await cards(page).last().getByRole("button", { name: "Remove block" }).dblclick();
  await expect(places(page)).toHaveCount(0);
  await expect.poll(() => texts(page)).toEqual(["one", "two!"]);

  await plus.click();
  await page.locator("main").click({ position: { x: 3, y: 3 } }); // nothing there wants the keyboard
  await expect(places(page)).toHaveCount(0);
  await expect(plus).toBeFocused();

  // One place at a time. The same plus closes its own.
  await plus.click();
  await atTheEnd(page).click();
  await expect(places(page)).toHaveCount(1);
  await expect(cards(page).last().locator("xpath=following::*[@role='listbox']").first()).toBeVisible();
  await plus.click();
  await expect(places(page)).toHaveCount(1);
  await plus.click();
  await expect(places(page)).toHaveCount(0);
});

test("what is above a new place stays where it is while that opens and closes", async ({ page, cms }) => {
  await openBlocks(page, await cms.page({ parts: parts(...[..."abcdefghijkl"].map(char)) }), 12);
  await toTheTop(cards(page).nth(6));
  const [above, next] = [await topsOnScreen(cards(page).nth(6)), await topsOnScreen(cards(page).nth(7))];
  await below(page, "Short text").nth(6).click();
  await expect(kind(page, "Short text")).toBeFocused();
  await page.waitForTimeout(300);
  await page.keyboard.press("Escape");
  await expect(places(page)).toHaveCount(0);
  await expect.poll(async () => (await next.jsonValue()).at(-1) === (await next.jsonValue())[0]).toBe(true); // it takes longer on a busy computer
  expect(new Set(await above.jsonValue()).size).toBe(1);
  const tops = await next.jsonValue();
  const furthest = Math.max(...tops);
  expect(furthest - tops[0]).toBeGreaterThan(80);
  expect(tops.at(-1)).toBe(tops[0]);
  expect(new Set(tops).size).toBeGreaterThan(6); // it moves, in both directions
  const [there, back] = [tops.slice(0, tops.indexOf(furthest)), tops.slice(tops.lastIndexOf(furthest))];
  expect(there).toEqual([...there].sort((a, b) => a - b));
  expect(back).toEqual([...back].sort((a, b) => b - a));
});

test("a list with only one kind of block adds it at once", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts({ type: "struct.box", value: { title: "Title", parts: { items: [char("one")] } } }) });
  await openBlocks(page, path, 2);
  const box = cards(page).first();
  await box.getByRole("button", { name: "Add block", exact: true }).click();
  await write(page, "two");
  await below(page, "Short text").first().click();
  await write(page, "between");
  await saveDraft(page);
  expect((await values(cms, path))[0].parts.items).toEqual([char("one"), char("between"), char("two")]);
});

test("a double click opens, adds and copies no more than one click does", async ({ page, cms }) => {
  const box = { type: "struct.box", value: { title: "Box", parts: { items: [char("in")] } } };
  await openBlocks(page, await cms.page({ parts: parts(box, char("one"), char("two")) }), 4);
  await twice(page, below(page, "Short text").last());
  await expect(places(page)).toHaveCount(1);
  await expect(kind(page, "Short text")).toBeFocused();
  await twice(page, kind(page, "Short text"));
  await expect(cards(page)).toHaveCount(5);
  await expect(cards(page).nth(3).getByRole("textbox")).toBeFocused();
  await page.keyboard.type("new");

  await twice(page, atTheEnd(page).last()); // the kinds come where the button was
  await expect(places(page)).toHaveCount(1);
  await page.keyboard.press("Escape");
  await twice(page, page.getByRole("button", { name: "Duplicate: Short text" }).last());
  await expect.poll(() => texts(page)).toEqual(["in", "one", "new", "two", "two"]);

  await twice(page, atTheEnd(page).first()); // in the box, where there is only one kind
  await twice(page, below(page, "Short text").first());
  await expect.poll(() => texts(page)).toEqual(["in", "", "", "one", "new", "two", "two"]);
});

test("what one clicks below the kinds stays below the mouse while they go", async ({ page, cms }) => {
  await openBlocks(page, await cms.page({ parts: parts(...[..."abcdefgh"].map((letter) => char(`${letter} word`))) }), 8);
  await toTheTop(cards(page).nth(2));
  await below(page, "Short text").nth(2).click();
  await page.waitForTimeout(300);
  const field = cards(page).nth(4).getByRole("textbox");
  const { x, y } = (await field.boundingBox())!;
  await clickTwice(page, x + 40, y + 15);
  await expect(places(page)).toHaveCount(0);
  await expect(field).toBeFocused();
  expect(await field.evaluate((el: HTMLInputElement) => el.value.slice(el.selectionStart!, el.selectionEnd!).trim())).toBe("word");
  await expect.poll(async () => Math.abs((await field.boundingBox())!.y - y)).toBeLessThan(2);

  // A calendar does not follow its button, so there the kinds stay.
  await atTheEnd(page).click();
  const calendar = page.getByRole("button", { name: "Calendar" }).first();
  await calendar.click();
  const [button, dialog] = [(await calendar.boundingBox())!, (await page.getByRole("dialog").boundingBox())!];
  expect(Math.min(Math.abs(dialog.y - button.y - button.height), Math.abs(button.y - dialog.y - dialog.height))).toBeLessThan(20);
});

test("a block can be dragged while the kinds are open further up, and lands where one lets go", async ({ page, cms }) => {
  await openBlocks(page, await cms.page({ parts: parts(...[..."abcdefghijkl"].map(char)) }), 12);
  await toTheTop(cards(page).nth(1));
  await below(page, "Short text").nth(1).click();
  await expect(kind(page, "Short text")).toBeFocused();
  await page.waitForTimeout(300);
  await toTheTop(cards(page).nth(6)); // the kinds are out of sight, and have the keyboard
  const [grip, height] = [page.getByTitle("Drag to reorder").nth(7), (await cards(page).nth(7).boundingBox())!.height + 12];
  const { x, y } = (await grip.boundingBox())!;
  await page.mouse.move(x + 8, y + 8);
  await page.mouse.down();
  await page.mouse.move(x + 8, y + 14, { steps: 3 });
  await expect(cards(page).nth(7)).toHaveCSS("position", "fixed");
  await page.waitForTimeout(300);
  expect(await texts(page)).toEqual([..."abcdefghijkl"]);
  expect(Math.abs((await grip.boundingBox())!.y - y - 6)).toBeLessThan(2); // it is still below the mouse
  await page.mouse.move(x + 8, y + 8 + height, { steps: 8 });
  await page.mouse.up();
  expect(await texts(page)).toEqual([..."abcdefgihjkl"]);
  await expect(places(page)).toHaveCount(0);
});

test("a copy of a block stands below it, and is a block of its own", async ({ page, cms }) => {
  const card = (title: string) => ({ type: "struct.card", value: { title, tone: "calm" } });
  const path = await cms.page({ parts: parts(card("Ferry"), char("last")) });
  await openBlocks(page, path, 2);
  await page.getByRole("button", { name: "Duplicate: Card" }).click();
  await expect(cards(page)).toHaveCount(3);
  await expect(cards(page).nth(1).getByRole("textbox", { name: "Title" })).toBeFocused();
  await page.keyboard.press("End");
  await page.keyboard.type(", again");
  await expect(page.getByRole("status").filter({ hasText: "Card copied, 2 of 3" })).toBeAttached();
  await saveDraft(page);
  expect(await values(cms, path)).toEqual([card("Ferry").value, card("Ferry, again").value, "last"]);
});

test("folded blocks say what is in them, and all of them fold with one button", async ({ page, cms }) => {
  const [, , , author] = (await cms.snippet("authors", { Name: "Ines Moreau" })).split("/");
  const items = [{ type: "rich_text", value: "<h2>Fog</h2><p>It came &amp; went.</p>" }, { type: "any_snippet", value: { snippet_type: "authors", snippet_id: Number(author) } }, { type: "struct.card", value: { title: "", tone: "calm" } }, char("")];
  await openBlocks(page, await cms.page({ parts: parts(...items) }), 4);
  const head = (name: string) => cards(page).getByRole("button", { name, exact: true });
  await head("Card").click();
  await expect(head("Card calm")).toHaveAttribute("aria-expanded", "false");
  expect(await barriers(page, "target-size")).toEqual([]);
  await page.getByRole("button", { name: "Fold all" }).click();
  for (const name of ["Text Fog It came & went.", "Any snippet Ines Moreau", "Card calm", "Short text"]) await expect(head(name)).toHaveAttribute("aria-expanded", "false");
  await page.getByRole("button", { name: "Unfold all" }).click();
  await expect(head("Card")).toHaveAttribute("aria-expanded", "true");
});

test.describe("on a phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });

  const act = async (page: Page, card: Locator, name: string) => {
    await card.getByRole("button", { name: /^Actions: / }).tap();
    await page.getByRole("menuitem", { name, exact: true }).tap();
    await expect(page.getByRole("menu")).toHaveCount(0);
  };

  test("the menu of a block has all that one can do with it, in one row with its name", async ({ page, cms }) => {
    const path = await cms.page({ parts: parts(char("one"), char("two")) });
    await openBlocks(page, path, 2);
    for (const button of [below(page, "Short text"), page.getByRole("button", { name: "Add block at the top" }), cards(page).first().getByRole("button", { name: "Remove block: Short text" })]) await expect(button).toBeHidden();
    await act(page, cards(page).first(), "Add below");
    await expect(kind(page, "Short text")).toBeFocused();
    await kind(page, "Short text").tap();
    await write(page, "between");
    await act(page, cards(page).first(), "Add above");
    await kind(page, "Short text").tap();
    await write(page, "top");
    await act(page, cards(page).last(), "Add below");
    await kind(page, "Short text").tap();
    await write(page, "end");
    await expect.poll(() => texts(page)).toEqual(["top", "one", "between", "two", "end"]);
    await cards(page).first().getByRole("button", { name: "Move down: Short text" }).tap();
    await expect.poll(() => texts(page)).toEqual(["one", "top", "between", "two", "end"]);
    await act(page, cards(page).nth(2), "Duplicate");
    await expect(cards(page).nth(3).getByRole("textbox")).toBeFocused();
    await act(page, cards(page).last(), "Remove block");
    await expect.poll(() => texts(page)).toEqual(["one", "top", "between", "between", "two"]);

    // A tap beside the kinds takes them away, and so does Close, which gives the keyboard back.
    await act(page, cards(page).first(), "Add below");
    await expect(places(page)).toHaveCount(1);
    await cards(page).first().getByRole("textbox").tap();
    await expect(places(page)).toHaveCount(0);
    await act(page, cards(page).first(), "Add below");
    await places(page).getByRole("button", { name: "Close", exact: true }).tap();
    await expect(places(page)).toHaveCount(0);
    await expect(cards(page).first().getByRole("button", { name: "Actions: Short text" })).toBeFocused();
    await expect(cards(page).first().getByRole("button", { name: "Actions: Short text" })).toBeInViewport();

    await page.setViewportSize({ width: 320, height: 700 });
    for (const head of await page.locator("[data-block-header]").all()) expect((await head.boundingBox())!.height).toBeLessThan(40);
    await page.getByRole("button", { name: "Fold all" }).tap();
    await expect(cards(page).first().locator("p").filter({ hasText: "one" })).toBeVisible();
    await saveDraft(page);
    expect(await values(cms, path)).toEqual(["one", "top", "between", "between", "two"]);
  });
});

for (const [locale, width] of [["en-US", 320], ["en-US", 360], ["de-DE", 320]] as const)
  test.describe(`on a phone in ${locale}, ${width} pixels wide`, () => {
    test.use({ viewport: { width, height: 740 }, isMobile: true, hasTouch: true, locale });

    test("a date with a time has room for all its parts and the calendar", async ({ page, cms }) => {
      await page.goto(`.${await cms.page({ parts: parts({ type: "struct.columns", value: { meets: "2026-03-29T15:30:00" } }) })}`);
      const field = page.getByRole("group", { name: "Meets" }).and(page.locator(".date-input-group"));
      await expect(field.getByRole("spinbutton").nth(3)).toBeVisible();
      const ends = async (at: Locator) => at.evaluate((el) => el.getBoundingClientRect().right);
      const calendar = field.getByRole("button");
      expect(await ends(field.getByRole("spinbutton").last())).toBeLessThanOrEqual((await calendar.boundingBox())!.x);
      expect(await ends(calendar)).toBeLessThan(await ends(field));
      for (const part of await field.getByRole("spinbutton").all()) expect((await part.boundingBox())!.width).toBeGreaterThanOrEqual(24);
    });
  });

// A tablet has the room, and nothing to point with.
test.describe("on a tablet", () => {
  test.use({ viewport: { width: 1024, height: 1366 }, hasTouch: true, isMobile: true });

  test("the plus between two blocks is always there, and needs no room of its own", async ({ page, cms }) => {
    await openBlocks(page, await cms.page({ parts: parts(char("one"), char("two")) }), 2);
    const signs = page.locator(".add-here svg");
    await expect(signs).toHaveCount(2);
    for (const sign of await signs.all()) await expect(sign).toHaveCSS("opacity", "1");
    const [first, second] = await cards(page).evaluateAll((all) => all.map((el) => el.getBoundingClientRect().toJSON()));
    expect(second.top - first.bottom).toBe(12);
    await below(page, "Short text").tap();
    await kind(page, "Quote").tap();
    await expect(cards(page)).toHaveCount(3);
  });
});
