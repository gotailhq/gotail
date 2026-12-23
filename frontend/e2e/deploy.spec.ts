import { editor, expect, test } from "./site";

test("a tab left open still works after an update of the site", async ({ page, cms }) => {
  const path = await cms.page();
  const loaded = ["shared-controls.js", "editor.js"].map((file) => page.waitForResponse(`**/${file}`));
  await page.goto("./");
  for (const file of loaded) await (await file).finished();
  await page.route("**/admin/assets/**", (route) => route.fulfill({ status: 404 }));
  await page.getByRole("link", { name: "Pages", exact: true }).click();
  await page.locator(`a[href="/admin${path}"]`).first().click();
  await expect(page.getByRole("textbox", { name: "Rating" })).toHaveValue("3");
  await expect(editor(page)).toHaveText("Text");
});

test("a text editor that cannot be loaded says so, and the rest of the form works", async ({ page, cms }) => {
  await page.route("**/editor.js", (route) => route.fulfill({ status: 404 }));
  await page.goto(`.${await cms.page()}`);
  await expect(page.getByText("The editor could not be loaded. Reload the page to try again.")).toBeVisible();
  await page.getByLabel("Headline").fill("New");
  await expect(page.getByText("Unsaved edits", { exact: true })).toBeVisible();
});
