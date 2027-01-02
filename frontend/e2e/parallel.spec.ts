import type { Page, Route } from "@playwright/test";
import { type CMS, editor, expect, parts, saveDraft, saveKey, test } from "./site";

async function passes(page: Page) {
  await page.mouse.move(200 + Math.random() * 50, 200);
  await page.clock.fastForward(21_000);
}

// saveWithoutAnswer stores the page, but the admin does not hear of it.
async function saveWithoutAnswer(page: Page) {
  const lose = async (route: Route) => {
    await route.fetch();
    await route.abort();
  };
  await page.route("**/api/pages/*", lose, { times: 1 });
  await saveKey(page);
  await expect(page.getByRole("region", { name: "Actions" }).getByRole("alert")).toContainText("The server does not answer.");
}

test("two people at one page: the second one is told, and keeps what both have written", async ({ page, browser, site, cms, baseURL }) => {
  const path = await cms.page({ headline: "Times", parts: parts({ type: "char", value: "one" }, { type: "char", value: "two" }) });
  await cms.send("POST", "/users", { email: "ines@parallel.example", password: "secret123", first_name: "Ines", role: "editor", is_active: "1" });
  const ines = await (await browser.newContext({ storageState: await site.signIn("ines@parallel.example"), baseURL })).newPage();
  const block = (who: typeof page, n: number) => who.getByRole("textbox", { name: "Short text" }).nth(n);
  const headline = (who: typeof page) => who.getByRole("textbox", { name: "Headline" });

  await page.clock.install();
  await page.goto(`.${path}`);
  await ines.goto(`.${path}`);
  await expect(headline(page)).toHaveValue("Times");
  await headline(ines).fill("New times");
  await saveKey(ines);
  await expect(ines.getByText("Draft saved")).toBeVisible();
  await passes(page);
  await expect(page.getByText("Ines changed this page. This is the new version.")).toBeVisible();
  await expect(headline(page)).toHaveValue("New times");

  await editor(page).click();
  await page.keyboard.press("Control+End");
  await page.keyboard.type(" Mine.");
  await block(page, 1).fill("two, by me");
  await ines.getByRole("textbox", { name: "Title" }).fill("From Ines");
  await block(ines, 0).fill("one, by Ines");
  await saveKey(ines);
  await expect(ines.getByText("Draft saved").first()).toBeVisible();
  await expect.poll(() => cms.field(path, "title")).toBe("From Ines");

  await saveKey(page);
  const question = page.getByRole("dialog", { name: "Ines changed this page" });
  await expect(question.getByRole("listitem")).toHaveText([/^Title/, /^Parts › Short text/]);
  await expect(question).toContainText("None of this touches your edits.");
  await question.getByRole("button", { name: "Keep my edits" }).click();
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue("From Ines");
  await expect(editor(page)).toContainText("Text Mine.");
  await saveKey(page);
  await expect(page.getByText("Draft saved")).toBeVisible();
  expect(await cms.field(path, "body")).toContain("Mine.");
  expect(await cms.field(path, "title")).toBe("From Ines");
  expect(JSON.parse(await cms.field(path, "parts")).items.map((b: { value: unknown }) => b.value)).toEqual(["one, by Ines", "two, by me"]);
});

for (const [what, make, field, save] of [
  ["page", (cms: CMS) => cms.page(), "Headline", "Draft saved"],
  ["entry", (cms: CMS) => cms.snippet("movies", { Name: "Dune" }), "Name", "Entry saved"],
  ["image", (cms: CMS) => cms.image(), "Title", "Image saved"],
] as const)
  test(`somebody writes on, and somebody else deletes the ${what}: it comes back from the trash bin with one button`, async ({ page, cms }) => {
    const path = await make(cms);
    await page.goto(`.${path}`);
    const box = page.getByRole("textbox", { name: field });
    await box.fill("Typed on");
    await cms.send("DELETE", path);
    await saveKey(page);
    await expect(page.getByText(`This ${what} is in the trash bin. Restore it to save your edits.`)).toBeVisible();
    await page.getByRole("button", { name: "Restore" }).press("Enter");
    await expect(page.getByText("It is back")).toBeVisible();
    await expect(page.getByText("is in the trash bin")).toHaveCount(0);
    await expect(box).toHaveValue("Typed on");
    await saveKey(page);
    await expect(page.getByText(save)).toBeVisible();
    await page.reload();
    await expect(box).toHaveValue("Typed on");
  });

test("an entry that was changed in another window", async ({ page, context, cms }) => {
  const path = await cms.snippet("movies", { Name: "Dune", Price: "1", Stars: "", Maker: "" });
  await page.goto(`.${path}`);
  const other = await context.newPage();
  await other.goto(`.${path}`);
  await other.getByRole("textbox", { name: "Name" }).fill("Dune: Part One");
  await other.getByRole("button", { name: "Save" }).click();
  await expect(other.getByText("Entry saved")).toBeVisible();

  await page.getByRole("textbox", { name: "Name" }).fill("Dune 1");
  await page.getByRole("button", { name: "Save" }).click();
  const question = page.getByRole("dialog", { name: "You changed this entry in another window" });
  await expect(question).toContainText("You have also changed Name.");
  await question.getByRole("button", { name: "Discard my edits" }).click();
  await expect(page.getByRole("textbox", { name: "Name" })).toHaveValue("Dune: Part One");
  await expect(page.getByText("Unsaved edits", { exact: true })).toBeHidden();
});

test("when the answer to a save gets lost, the next one just saves again", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await page.getByRole("textbox", { name: "Headline" }).fill("Fog in the harbour");
  await saveWithoutAnswer(page);
  expect(await cms.field(path, "headline")).toBe("Fog in the harbour");
  await saveKey(page);
  await expect(page.getByText("Draft saved")).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByText("Unsaved edits", { exact: true })).toBeHidden();
});

// The server writes a chosen number as 6, and here it is "6". A new button without words is nothing there.
test("when the answer to a save gets lost, nobody else has changed the blocks, and a new one is not there twice", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts({ type: "struct.columns", value: { left: { items: [] }, right: { items: [] }, days: [] } }) });
  const count = async () => JSON.parse(await cms.field(path, "parts")).items.length;
  const cards = page.locator("[data-block-card]");
  const addColumns = async () => {
    await page.getByRole("button", { name: "Add block", exact: true }).last().click();
    await page.getByRole("option", { name: /^Columns/ }).click();
  };
  await page.goto(`.${path}`);
  await page.getByRole("group", { name: "Days" }).getByText("Saturday").click();
  await page.getByRole("button", { name: /Opens/ }).click();
  await page.getByRole("option", { name: "Sunday" }).click();
  await addColumns();
  await expect(cards).toHaveCount(2);
  await saveWithoutAnswer(page);
  await saveKey(page);
  await expect(page.getByText("Draft saved")).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(await count()).toBe(2);

  await cards.first().getByRole("group", { name: "Days" }).getByText("Sunday").click();
  await addColumns();
  await expect(cards).toHaveCount(3);
  await saveWithoutAnswer(page);
  const { fields } = await cms.send("GET", path);
  await cms.send("PUT", path, { ...Object.fromEntries(fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""])), headline: "From another window" });
  await saveKey(page);
  await page.getByRole("dialog").getByRole("button", { name: "Keep my edits" }).click();
  await expect(page.getByRole("textbox", { name: "Headline" })).toHaveValue("From another window");
  await expect(cards).toHaveCount(3);
  await saveDraft(page);
  expect(await count()).toBe(3);
});

test("a page that was deleted does not open from the browser's memory", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await page.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete page" }).click();
  await expect(page.getByText("Page deleted")).toBeVisible();
  await page.goBack();
  await expect(page.getByText("This page does not exist")).toBeVisible();
});

test("a newer version reaches the field that is being written in, its source, and the editor of a script", async ({ page, cms }) => {
  const path = await cms.page({ body: "<p>The ferry leaves at tem.</p>", notes: "Old" });
  const { fields } = await cms.send("GET", path);
  const values = Object.fromEntries(fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""]));
  const change = (next: object) => cms.send("PUT", path, { ...values, ...next });
  await page.clock.install();
  await page.goto(`.${path}`);
  await editor(page).getByText("The ferry").click();
  await page.keyboard.press("End");
  await change({ body: "<p>The ferry leaves at ten.</p>", notes: "From Tomas" });
  await passes(page);
  await expect(editor(page)).toHaveText("The ferry leaves at ten.");
  await expect(editor(page)).toBeFocused();
  await expect(page.locator(".plain-editor").first()).toHaveValue("From Tomas");
  await page.keyboard.press("End");
  await page.keyboard.type(" Bring a coat.");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<p>The ferry leaves at ten. Bring a coat.</p>");

  await page.getByRole("button", { name: "Edit the HTML" }).click();
  await change({ body: "<p>At noon.</p>", notes: "From Tomas" });
  await passes(page);
  await expect(editor(page)).toHaveValue("<p>At noon.</p>");
});

test("an open dialog in a block stays when somebody else adds a block", async ({ page, cms }) => {
  const [first, second] = [{ type: "struct.card", value: { title: "Card", tone: "calm" } }, { type: "struct.byline", value: { author: null } }];
  const path = await cms.page({ parts: parts(first, second) });
  const { fields } = await cms.send("GET", path);
  const values = Object.fromEntries(fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""]));
  await page.clock.install();
  await page.goto(`.${path}`);
  await page.getByRole("button", { name: "Choose", exact: true }).click();
  const search = page.getByRole("dialog").getByRole("searchbox");
  await search.fill("Ferry");
  await cms.send("PUT", path, { ...values, parts: parts({ type: "char", value: "new" }, first, second) });
  await passes(page);
  await expect(page.getByRole("textbox", { name: "Short text", includeHidden: true })).toHaveValue("new");
  await expect(search).toHaveValue("Ferry");
});
