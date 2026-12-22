import { editor, expect, parts, test } from "./site";

test("a script can register everything inside ready", async ({ page, cms }) => {
  await page.goto("./");
  await expect(page.getByText("true admin@example.com")).toBeVisible();
  await page.goto(`.${await cms.page()}`);
  await expect(page.getByRole("button", { name: "Add a signature" })).toBeVisible();
});

test("a script's field editor starts with the value", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ notes: "Keep me" })}`);
  await expect(page.getByRole("tabpanel", { name: "Content" }).locator(".plain-editor")).toHaveValue("Keep me");
});

test("a script can change the selected text and save it", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await editor(page).getByText("Text").selectText();
  await page.getByRole("button", { name: "Finish" }).click();
  await expect(page.getByText("Draft saved")).toBeVisible();
  expect(await cms.field(path, "body")).toBe("<p>AB</p>");
});

test("a script can change the source and save it", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await page.getByRole("button", { name: "View source" }).click();
  await page.getByRole("button", { name: "Finish" }).click();
  await expect(page.getByText("Draft saved")).toBeVisible();
  expect(await cms.field(path, "body")).toBe("<p>Text</p>AB");
});

test("a script action that asks first keeps the selection", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  await editor(page).getByText("Text").selectText();
  await page.getByRole("button", { name: "Quote" }).click();
  const question = page.getByRole("alertdialog");
  await question.getByText("Quote it?").click();
  await question.getByRole("button", { name: "Quote" }).click();
  await expect(editor(page)).toHaveText("[Text]");
});

test("a script's row action asks before it runs", async ({ page, cms }) => {
  await cms.snippet("authors", { Name: "Zoe" });
  await page.goto("./snippets/authors");
  await page.getByRole("row", { name: "Zoe" }).getByRole("button", { name: "Greet" }).click();
  const question = page.getByRole("alertdialog");
  await expect(question).toContainText("Greet Zoe?");
  await expect(page.getByText("Hello Zoe")).toBeHidden();
  await question.getByRole("button", { name: "Greet" }).click();
  await expect(page.getByText("Hello Zoe")).toBeVisible();
});

test("script actions show in every form they are registered for", async ({ page, cms }) => {
  const { user } = await cms.send("GET", "/me");
  for (const [path, action] of [
    [await cms.snippet("authors", { Name: "Max" }), "Greet"],
    [`/users/${user.id}`, "Print a badge"],
    ["/settings/redirects/new", "Try it"],
  ]) {
    await page.goto(`.${path}`);
    await expect(page.locator(".action-bar").getByRole("button", { name: action })).toBeVisible();
  }
});

test("a script's block action knows the page and the form", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "shown" }, { type: "char", value: "secret" }) })}`);
  const describe = page.getByRole("button", { name: "Describe" });
  await expect(describe).toHaveCount(1);
  await page.getByLabel("Headline").fill("Unsaved");
  await describe.click();
  await expect(page.getByText("models.Article / Unsaved / shown")).toBeVisible();
});
