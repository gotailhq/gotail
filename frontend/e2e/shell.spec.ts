import { expect, holdAnswers, test } from "./site";

test("the sidebar marks one entry", async ({ page, cms }) => {
  const marked = page.getByRole("navigation", { name: "Admin sections" }).locator("[aria-current=page]");
  for (const [path, entry] of [
    [await cms.snippet("movies", { Name: "Marked" }), "Movies"],
    ["/snippets/authors", "Snippets"],
  ]) {
    await page.goto(`.${path}`);
    await expect(marked).toHaveText([entry]);
  }
});

test("the global search opens what is shown", async ({ page, cms }) => {
  await cms.snippet("movies", { Name: "Alphaville" });
  const beta = await cms.snippet("movies", { Name: "Betamax" });
  await page.goto("./");
  await page.getByRole("button", { name: "Search all content" }).click();
  const dialog = page.getByRole("dialog", { name: "Search" });
  const box = dialog.getByRole("searchbox");
  await box.fill("alphaville");
  await expect(dialog.getByRole("button", { name: "Alphaville" })).toBeVisible();
  const go = await holdAnswers(page);
  await box.fill("betamax");
  await page.keyboard.press("Enter"); // there is no result yet
  go();
  await expect(dialog.getByRole("button", { name: "Betamax" })).toBeVisible();
  await expect(page).toHaveURL(/\/admin\/?$/);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`${beta}$`));
});
