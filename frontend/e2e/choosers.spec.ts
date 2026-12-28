import { expect, parts, test, type CMS } from "./site";

const count = async (cms: CMS, table: string, q: string) => (await cms.send("GET", `/snippets/${table}?q=${q}`)).total;

test("a snippet made two choosers deep is the one that is saved", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "movies", snippet_id: 0 } }) })}`);
  const dialog = page.getByRole("dialog").last();
  const add = dialog.getByRole("button", { name: "Add snippet" });
  await page.getByRole("button", { name: "Choose snippet" }).click();
  await add.click();
  await dialog.getByLabel("Name").fill("Outer movie");
  await dialog.getByRole("button", { name: "Choose snippet" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(2);
  await add.click();
  await dialog.getByLabel("Name").fill("Inner author");
  await add.click();
  await expect(page.getByRole("dialog")).toHaveCount(1);
  await expect(dialog.getByText("Inner author", { exact: true })).toBeVisible();
  expect([await count(cms, "authors", "Inner"), await count(cms, "movies", "Outer")]).toEqual([1, 0]);
});

test("a snippet made in a chooser is chosen, and does not send the form behind it", async ({ page, cms }) => {
  for (let i = 0; i < 21; i++) await cms.snippet("authors", { Name: `Before her ${i}` }); // so that she is not on the first page
  await page.goto("./snippets/movies/new");
  const dialog = page.getByRole("dialog");
  await page.getByLabel("Name").fill("Half done");
  await page.getByRole("button", { name: "Choose snippet" }).click();
  await dialog.getByRole("button", { name: "Add snippet" }).click();
  await dialog.getByLabel("Name").fill("Ann");
  await dialog.getByRole("button", { name: "Add snippet" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText("Ann", { exact: true })).toBeVisible();
  await expect(page.getByLabel("Name")).toHaveValue("Half done");
  expect(await count(cms, "movies", "Half")).toBe(0);
});

test("a click beside a chooser leaves what was typed in it, and Escape asks first", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "authors", snippet_id: 0 } }) })}`);
  const [dialog, question] = [page.getByRole("dialog", { name: "Choose snippet" }), page.getByRole("alertdialog", { name: "Discard what you have typed?" })];
  const beside = () => page.mouse.click(5, 5);
  await page.getByRole("button", { name: "Choose snippet" }).click();
  await dialog.getByRole("button", { name: "Add snippet" }).click();
  const name = dialog.getByLabel("Name");
  await name.pressSequentially("Ines Mor");
  await beside();
  await page.waitForTimeout(300);
  await expect(name).toHaveValue("Ines Mor");
  await name.press("Escape");
  await question.getByRole("button", { name: "Cancel" }).click();
  await expect(question).toHaveCount(0);
  await expect(name).toHaveValue("Ines Mor");
  await name.press("Escape");
  await question.getByRole("button", { name: "Discard" }).click();
  await expect(dialog).toHaveCount(0);

  // With nothing typed both close it at once.
  await page.getByRole("button", { name: "Choose snippet" }).click();
  await dialog.getByRole("button", { name: "Add snippet" }).click();
  await expect(name).toHaveValue("");
  await beside();
  await expect(dialog).toHaveCount(0);
});

test("cancelling a chooser keeps the choice", async ({ page, cms }) => {
  const id = Number((await cms.snippet("authors", { Name: "Kept" })).split("/").pop());
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "authors", snippet_id: id } }) })}`);
  await page.getByRole("button", { name: "Change snippet" }).click();
  const dialog = page.getByRole("dialog", { name: "Choose snippet" });
  await dialog.getByRole("button", { name: "Authors" }).click();
  await page.getByRole("option", { name: "Movies" }).click();
  await expect(dialog.getByRole("button", { name: "Movies" })).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText("Kept", { exact: true })).toBeVisible();
  await expect(page.getByText("Unsaved edits", { exact: true })).toBeHidden();
});

test("on a phone a long name stays on one line, and what is chosen can be opened", async ({ page, cms }) => {
  const id = Number((await cms.snippet("authors", { Name: "Wilhelmina Vandenberg" })).split("/").pop());
  await page.setViewportSize({ width: 390, height: 800 });
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "authors", snippet_id: id } }) })}`);
  const name = page.getByText("Wilhelmina Vandenberg", { exact: true });
  await expect(name).toBeVisible();
  expect(await name.evaluate((e) => e.clientHeight / parseFloat(getComputedStyle(e).lineHeight))).toBe(1);
  await expect(page.getByRole("button", { name: "Change snippet" })).toBeVisible();
  const [tab] = await Promise.all([page.waitForEvent("popup"), page.getByRole("link", { name: "View snippet in a new tab" }).click()]);
  await expect(tab.getByLabel("Name")).toHaveValue("Wilhelmina Vandenberg");
});
