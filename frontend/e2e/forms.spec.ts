import { expect, holdSaves, saveKey, test } from "./site";

test("text typed while a save is running is kept", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const { held, release } = await holdSaves(page);
  const headline = page.getByLabel("Headline");
  await headline.fill("New");
  await saveKey(page);
  await held;
  await headline.fill("Newer");
  release();
  await expect(page.getByText("Draft saved")).toBeVisible();
  await expect(headline).toHaveValue("Newer");
  await expect(page.getByText("Unsaved edits", { exact: true })).toBeVisible();
  expect(await cms.field(path, "headline")).toBe("New");
});
