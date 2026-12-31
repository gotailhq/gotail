import { expect, holdAnswers, saveDraft, test } from "./site";

test("an older version can be compared and brought back", async ({ page, cms }) => {
  const path = await cms.page();
  await cms.send("POST", `${path}/publish`);
  await page.goto(`.${path}`);
  const headline = page.getByRole("textbox", { name: "Headline" });
  const dialog = page.getByRole("dialog");
  const change = dialog.getByRole("listitem").filter({ hasText: "Headline" });
  for (const text of ["The first ferry", "The last ferry"]) {
    await headline.fill(text);
    await saveDraft(page);
    await expect(page.getByText("Unsaved edits", { exact: true })).toBeHidden();
    await expect(page.getByText("Draft saved")).toBeHidden();
  }
  await page.getByRole("button", { name: "Unpublished changes" }).click();
  await expect(change.locator("del")).toHaveText("Old");
  await expect(change.locator("ins")).toHaveText("The last ferry");
  await dialog.getByRole("button", { name: "Close" }).last().click();

  await page.getByRole("link", { name: "History" }).click();
  const versions = page.getByRole("table", { name: "Versions" }).getByRole("row").filter({ has: page.getByRole("cell") });
  await expect(versions).toHaveCount(4);
  await expect(versions.first()).toContainText("Current");
  await expect(versions.first()).toContainText("Ada Admin");
  await expect(versions.nth(2)).toContainText("Published");

  await versions.first().getByRole("button", { name: "Changes" }).click();
  await expect(change).toHaveText("HeadlineThe removed: first added: last unchanged: ferry");
  await dialog.getByRole("button", { name: "Close" }).last().click();
  for (const i of [2, 0]) await versions.nth(i).getByRole("checkbox").check({ force: true });
  await page.getByRole("button", { name: "Compare", exact: true }).click();
  await expect(change.locator("del")).toHaveText("Old");
  await dialog.getByRole("button", { name: "Close" }).last().click();

  await versions.nth(1).getByRole("button", { name: "Restore" }).click();
  await expect(change).toHaveText("HeadlineThe removed: last added: first unchanged: ferry");
  await dialog.getByRole("button", { name: "Restore this version" }).click();
  await expect(page).toHaveURL(new RegExp(`${path}$`));
  await expect(headline).toHaveValue("The first ferry");
  expect(await cms.field(path, "headline")).toBe("The first ferry");
});

test("the form of a restored version never shows what was there before, also on a slow line", async ({ page, cms }) => {
  const path = await cms.page({ headline: "The first ferry" });
  await page.goto(`.${path}`);
  const headline = page.getByRole("textbox", { name: "Headline" });
  await headline.fill("The last ferry");
  await saveDraft(page);
  await page.getByRole("link", { name: "History" }).click();
  await page.getByRole("button", { name: /^Restore/ }).first().click();
  const arrive = await holdAnswers(page, new RegExp(`api${path}$`));
  await page.getByRole("dialog").getByRole("button", { name: "Restore this version" }).click();
  await expect(page).toHaveURL(new RegExp(`${path}$`));
  await page.waitForTimeout(500);
  await expect(headline).toHaveCount(0);
  arrive();
  await expect(headline).toHaveValue("The first ferry");
});
