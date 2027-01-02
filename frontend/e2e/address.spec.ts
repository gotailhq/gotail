import { expect, saveDraft, test } from "./site";
import type { Page } from "@playwright/test";

const titleOf = (page: Page) => page.getByRole("textbox", { name: /^Title/ });
const slugOf = (page: Page) => page.getByRole("textbox", { name: /^Slug/ });
const tab = (page: Page, name: string) => page.getByRole("tab", { name: new RegExp(`^${name}`) }).click();

test("the address follows the title until somebody types one, or the page is online", async ({ page, cms }) => {
  const path = await cms.page({ title: "Bridge", slug: "bridge" }, "2");
  await page.goto(`.${path}`);
  await titleOf(page).fill("The new bridge");
  await saveDraft(page);
  expect(await cms.field(path, "slug")).toBe("the-new-bridge");
  await page.reload(); // and it goes on in a form that was opened anew
  await expect(page.locator("#picture")).toHaveCount(0); // of the old one
  await titleOf(page).press("End");
  await titleOf(page).pressSequentially(" opens");
  await tab(page, "Promote");
  await expect(slugOf(page)).toHaveValue("the-new-bridge-opens");
  await slugOf(page).fill("opening");
  await tab(page, "Content");
  await titleOf(page).fill("Opening day");
  await saveDraft(page);
  expect(await cms.field(path, "slug")).toBe("opening");

  await tab(page, "Promote");
  await slugOf(page).fill("opening-day"); // the one that it would have by itself
  await tab(page, "Content");
  await titleOf(page).fill("Opening night");
  await saveDraft(page);
  expect(await cms.field(path, "slug")).toBe("opening-night");
  await cms.send("POST", `${path}/publish`);
  await page.reload();
  await titleOf(page).fill("The night of the opening");
  await saveDraft(page);
  expect(await cms.field(path, "slug")).toBe("opening-night");
});

test("an address that is taken is refused where one can change it", async ({ page, cms }) => {
  await cms.page({ title: "Fog", slug: "fog" }, "2");
  await page.goto(`.${await cms.page({ title: "Rain", slug: "rain" }, "2")}`);
  await titleOf(page).fill("Fog");
  await page.getByRole("button", { name: "Save draft" }).click();
  await expect(page.getByRole("alert").first()).toContainText('Another page here already uses the "fog" slug.');
  await expect(slugOf(page)).toBeFocused();
  await slugOf(page).fill("fog-again");
  await saveDraft(page);
  await expect(page.locator("main").getByText("/fog-again")).toBeVisible();
});
