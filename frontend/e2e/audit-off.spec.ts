import { expect, test } from "./site";

test.use({ siteFlags: ["-no-audit"] });

test("an old link to the audit log says that it is off", async ({ page }) => {
  await page.goto("./audit");
  await expect(page.getByText("The audit log is disabled.")).toBeVisible();
  await expect(page.getByRole("row")).toHaveCount(0);
});
