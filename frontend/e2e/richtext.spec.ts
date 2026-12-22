import { editor, expect, saveDraft, test } from "./site";

test("lines typed in the rich text editor stay apart", async ({ page, cms }) => {
  const path = await cms.page({ body: "<br>" });
  await page.goto(`.${path}`);
  await editor(page).click();
  await page.keyboard.type("a\nb");
  await page.getByRole("button", { name: "Bulleted list" }).click();
  await page.keyboard.type("c");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<p>a</p><ul><li>bc</li></ul>");
});

for (const [typed, link] of [
  ["example.com/a", "https://example.com/a"],
  ["/about/", "/about/"],
  ["a@example.com", "mailto:a@example.com"],
  ["https://b.example", "https://b.example"],
]) {
  test(`a link typed as ${typed} leads to ${link}`, async ({ page, cms }) => {
    const path = await cms.page();
    await page.goto(`.${path}`);
    await editor(page).getByText("Text").selectText();
    page.on("dialog", (dialog) => dialog.accept(typed));
    await page.getByRole("button", { name: "Insert link" }).click();
    await saveDraft(page);
    expect(await cms.field(path, "body")).toBe(`<p><a href="${link}">Text</a></p>`);
  });
}

test("formatting buttons are off in the source view, which keeps its text", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await page.getByRole("button", { name: "View source" }).click();
  await page.getByRole("textbox", { name: "Body" }).fill("<p>From the source</p>");
  for (const name of ["Bold", "Italic", "Heading", "Bulleted list", "Insert link", "Clear formatting"]) {
    await expect(page.getByRole("button", { name, exact: true })).toBeDisabled();
  }
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<p>From the source</p>");
});
