import { editor, expect, parts, test } from "./site";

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

test("a field with several choices has a box for each, on a page and in a block", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts({ type: "struct.columns", value: { left: { items: [] }, right: { items: [] }, days: [] } }) });
  await page.goto(`.${path}`);
  for (const [group, first, second] of [["Columns", "Weather", "News"], ["Days", "Sunday", "Saturday"]] as const) {
    const field = page.getByRole("group", { name: group, exact: true });
    await field.getByText(first).click();
    await field.getByText(second).click();
    await expect(field.getByRole("checkbox", { checked: true })).toHaveCount(2);
  }
  await page.getByRole("button", { name: "Save draft" }).click();
  await expect(page.getByText("Draft saved").first()).toBeVisible();
  expect(await cms.field(path, "columns")).toBe('["News","Weather"]'); // in the order in which they are offered
  expect(await cms.field(path, "parts")).toContain('"days":[6,7]');
  await page.reload();
  const columns = page.getByRole("group", { name: "Columns", exact: true });
  await expect(columns.getByRole("checkbox", { name: "Weather" })).toBeChecked();
  await expect(columns.getByRole("checkbox", { name: "Sport" })).toBeDisabled(); // there are two already
  await expect(columns.getByText("at most 2")).toBeVisible();
  await columns.getByText("News").click();
  await expect(columns.getByRole("checkbox", { name: "Sport" })).toBeEnabled();
  await expect(page.getByRole("group", { name: "Days", exact: true }).getByRole("checkbox", { name: "Sunday" })).toBeChecked();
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

test("a page is chosen from the section that the edited page is in, and from there one gets everywhere", async ({ page, cms }) => {
  const section = await cms.page({ title: "Ferries" }, "2");
  await cms.send("POST", `${section}/publish`);
  const id = section.split("/").pop();
  await cms.send("POST", `${await cms.page({ title: "The night ferry" }, id)}/publish`);
  await cms.page({ title: "A draft of a ferry" }, id);
  const own = await cms.page({ title: "The day ferry" }, id);
  const dialog = page.getByRole("dialog");
  const here = dialog.getByRole("navigation", { name: "Page location" }).locator("[aria-current]");
  const search = dialog.getByRole("searchbox");
  await page.goto(`.${own}`);
  const related = page.getByRole("group", { name: "Related" });
  await related.getByRole("button", { name: "Choose page" }).click();
  await expect(here).toHaveText("Ferries");
  await expect(dialog.getByTitle("Only published pages can be chosen here.")).toHaveText("A draft of a ferry");
  await expect(search).toBeFocused();
  await search.pressSequentially("x");
  await expect(here).toHaveCount(0); // the result has replaced the tree
  await search.press("Backspace");
  await expect(here).toHaveText("Ferries");
  await expect(search).toBeFocused(); // and one can go on typing
  await dialog.getByText("The night ferry").click();
  await dialog.getByRole("button", { name: "Select page" }).click();
  await expect(related).toContainText("The night ferry");

  await related.getByRole("button", { name: "Change page" }).click();
  await dialog.getByRole("button", { name: "All pages" }).click();
  await expect(here).toHaveText("All pages");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await related.getByRole("button", { name: "Change page" }).click();
  await expect(here).toHaveText("Ferries");
  await dialog.getByRole("button", { name: "Cancel" }).click();

  await editor(page).click();
  await page.getByRole("toolbar").getByRole("button", { name: "Link", exact: true }).click();
  await expect(here).toHaveText("Ferries");
});
