import { expect, test } from "./site";

test("a field with choices is a menu, and an optional one can be empty again", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const column = page.getByRole("button", { name: /Column/ });
  await expect(column).toContainText("None");
  await column.click();
  await expect(page.getByRole("listbox", { name: "Column" }).getByRole("option")).toHaveText(["None", "News", "Sport", "Weather"]);
  await page.getByRole("option", { name: "Sport" }).click();
  await page.getByRole("button", { name: "Save draft" }).click();
  await expect(page.getByText("Draft saved").first()).toBeVisible();
  await page.reload();
  await expect(column).toContainText("Sport");
  await column.click();
  await page.getByRole("option", { name: "None" }).click();
  await expect(column).toContainText("None");
});

test("a field for a page offers those that are online, and not the page itself", async ({ page, cms }) => {
  for (const [title, publish] of [["The first ferry", true], ["A draft of a ferry", false]] as const) {
    const path = await cms.page({ title }, "2");
    if (publish) await cms.send("POST", `${path}/publish`);
  }
  const own = await cms.page({ title: "The second ferry" }, "2");
  await cms.send("POST", `${own}/publish`);
  await page.goto(`.${own}`);
  const related = page.getByRole("group", { name: "Related" });
  await related.getByRole("button", { name: "Choose page" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByPlaceholder("Search pages").fill("ferry");
  await expect(dialog.getByRole("row")).toHaveCount(3); // with the head of the table
  await expect(dialog.getByTitle("This is the page you are editing.")).toContainText("The second ferry");
  await dialog.getByText("The first ferry").click();
  await dialog.getByRole("button", { name: "Select page" }).click();
  await expect(related).toContainText("The first ferry");
  await page.getByRole("button", { name: "Save draft" }).click();
  await expect(page.getByText("Draft saved").first()).toBeVisible();
  await page.reload();
  await expect(related).toContainText("The first ferry");
});
