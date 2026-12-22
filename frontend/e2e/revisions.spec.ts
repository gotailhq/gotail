import { expect, saveKey, test } from "./site";

test("an older version can be compared and brought back", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const headline = page.getByRole("textbox", { name: "Headline" });
  const unsaved = page.getByText("Unsaved edits", { exact: true });
  for (const text of ["First", "Second"]) {
    await headline.fill(text);
    await expect(unsaved).toBeVisible();
    await saveKey(page);
    await expect(unsaved).toBeHidden();
  }

  await page.getByRole("button", { name: "Revisions" }).click();
  const versions = page.getByRole("grid", { name: "Revisions" }).getByRole("row").filter({ has: page.getByRole("gridcell") });
  await expect(versions).toHaveCount(4);
  const [second, first, old] = [versions.nth(0), versions.nth(1), versions.nth(2)];
  await expect(second).toContainText("Latest");
  await expect(first).toContainText("Ada Admin");

  const change = page.getByRole("grid", { name: "Diff" }).getByRole("row").filter({ hasText: "headline" }).getByRole("gridcell");
  await first.getByRole("button", { name: "Compare with current" }).click();
  await expect(change).toHaveText(["changed", "Second", "First"]);

  for (const [side, version] of [["Older", old], ["Newer", first]] as const) {
    const id = (await version.getByRole("rowheader").innerText()).trim();
    await page.getByRole("button", { name: `— ${side} revision —` }).click();
    await page.getByRole("option", { name: `${id} ·` }).click();
    await expect(page.getByRole("listbox")).toHaveCount(0);
  }
  await page.getByRole("button", { name: "Compare", exact: true }).click();
  await expect(change).toHaveText(["changed", "Old", "First"]);

  await first.getByRole("button", { name: "Restore" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Restore" }).click();
  await expect(page.getByText("is now the page's draft")).toBeVisible();
  await expect(versions).toHaveCount(5);

  await page.getByRole("button", { name: "Back to page" }).click();
  await expect(headline).toHaveValue("First");
  expect(await cms.field(path, "headline")).toBe("First");
});
