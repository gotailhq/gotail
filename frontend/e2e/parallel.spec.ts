import { editor, expect, parts, saveKey, test } from "./site";

test("two people at one page: the second one is told, and keeps what both have written", async ({ page, browser, site, cms, baseURL }) => {
  const path = await cms.page({ headline: "Times", parts: parts({ type: "char", value: "one" }, { type: "char", value: "two" }) });
  await cms.send("POST", "/users", { email: "ines@parallel.example", password: "secret123", first_name: "Ines", role: "editor", is_active: "1" });
  const ines = await (await browser.newContext({ storageState: await site.signIn("ines@parallel.example"), baseURL })).newPage();
  const block = (who: typeof page, n: number) => who.getByRole("textbox", { name: "Char" }).nth(n);
  const headline = (who: typeof page) => who.getByRole("textbox", { name: "Headline" });

  await page.clock.install();
  await page.goto(`.${path}`);
  await ines.goto(`.${path}`);
  await expect(headline(page)).toHaveValue("Times");
  await headline(ines).fill("New times");
  await saveKey(ines);
  await expect(ines.getByText("Draft saved")).toBeVisible();
  await page.mouse.move(200, 200);
  await page.clock.fastForward(21_000);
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
  await expect(question.getByRole("listitem")).toHaveText([/^Title/, /^Parts › Char/]);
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
  await expect(page.getByText("Unsaved edits", { exact: true })).toHaveCount(0);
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
