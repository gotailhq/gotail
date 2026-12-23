import { expect, test } from "./site";

test("a tab left open still works after an update of the site", async ({ page, cms }) => {
  const path = await cms.page();
  const loaded = page.waitForResponse("**/shared-controls.js");
  await page.goto("./");
  await (await loaded).finished();
  await page.route("**/admin/assets/**", (route) => route.fulfill({ status: 404 }));
  await page.getByRole("link", { name: "Pages", exact: true }).click();
  await page.locator(`a[href="/admin${path}"]`).first().click();
  await expect(page.getByRole("textbox", { name: "Rating" })).toHaveValue("3");
  await expect(page.getByText("The editor could not be loaded. Reload the page to try again.")).toBeVisible();
});
