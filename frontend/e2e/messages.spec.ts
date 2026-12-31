import type { Locator, Page } from "@playwright/test";
import { expect, holdAnswers, saveDraft, saveKey, test } from "./site";

const inMessage = (page: Page, name: string) => page.locator(".toast").getByText(name, { exact: true });

// isInReach is false for a button below something else, such as another message.
const isInReach = (button: Locator) =>
  button.evaluate((b) => {
    const { x, y, width, height } = b.getBoundingClientRect();
    return b.contains(document.elementFromPoint(x + width / 2, y + height / 2));
  });

for (const width of [1360, 390]) {
  test(`the button of a message stays in reach when others come after it, ${width} pixels wide`, async ({ page, cms }) => {
    await page.setViewportSize({ width, height: 844 });
    const path = await cms.page();
    await cms.send("POST", `${path}/schedule`, { at: "2095-01-03T08:00:00Z" });
    await page.goto(`.${path}`);
    await page.getByRole("textbox", { name: "Headline" }).fill("New");
    await saveDraft(page);
    const nothingToSave = page.getByText("No changes to save");
    await expect(async () => {
      await saveKey(page); // too early while the first is still being saved
      await expect(nothingToSave).toBeVisible({ timeout: 500 });
    }).toPass();
    for (let i = 0; i < 3; i++) await saveKey(page);
    await expect(nothingToSave).toHaveCount(1);
    await expect.poll(() => isInReach(inMessage(page, "Schedule again"))).toBe(true);
    if (width < 640) await page.getByRole("button", { name: "More", exact: true }).click();
    await page.getByRole("button", { name: "Delete" }).click();
    await page.getByRole("alertdialog").getByRole("button", { name: "Delete page" }).click();
    await expect.poll(() => isInReach(inMessage(page, "Undo"))).toBe(true);
    expect(await isInReach(inMessage(page, "Schedule again"))).toBe(true);
    await inMessage(page, "Undo").click();
    await expect(page.getByText("It is back")).toBeVisible();
  });
}

test("on a small phone a message with the long name of a file stays in its frame", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 700 });
  await page.goto("./media");
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await page.getByLabel("choose files").setInputFiles({ name: "Haushaltssatzung_2027_Entwurf_final_v3.png", mimeType: "image/png", buffer: Buffer.from("no image") });
  await page.getByRole("button", { name: "Open navigation" }).click();
  await page.getByRole("link", { name: "Documents", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Documents", level: 1 })).toBeVisible(); // or the library itself would still say it
  release();
  const message = page.locator(".toast__content").filter({ hasText: "Haushaltssatzung_2027_Entwurf_final_v3.png was not uploaded" });
  await expect(message).toBeVisible();
  expect(await message.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
});

test("on a phone messages do not cover a menu or a question", async ({ page, cms }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const path = await cms.page({ title: "The ferry" });
  await cms.send("POST", `${path}/schedule`, { at: "2095-01-03T08:00:00Z" });
  await page.goto(`.${path}`);
  await page.getByRole("textbox", { name: "Headline" }).fill("New");
  await saveDraft(page);
  await saveKey(page);
  await expect.poll(() => isInReach(inMessage(page, "Schedule again"))).toBe(true);
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await expect.poll(() => isInReach(page.getByRole("menuitem", { name: /^Submit for review/ }))).toBe(true);
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "More", exact: true }).click();
  for (const button of [page.getByRole("link", { name: "History" }), page.getByRole("button", { name: "Delete" })]) await expect.poll(() => isInReach(button)).toBe(true);
  await page.getByRole("button", { name: "Delete" }).click();
  await expect.poll(() => isInReach(page.getByRole("heading", { name: "Delete “The ferry”?" }))).toBe(true);
  await expect(inMessage(page, "Schedule again")).toBeVisible();
});
