// What a screen reader says of a screen, for people who do not see it: names, descriptions, and what is told by itself.
import type { Page } from "@playwright/test";
import { expect, parts, saveDraft, saveKey, test } from "./site";

const headline = (page: Page) => page.getByRole("textbox", { name: "Headline" });

const publishing = async (page: Page, name: RegExp) => {
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name }).click();
};

test("a dialog says more than its title when it opens", async ({ page, context, cms }) => {
  const path = await cms.page();
  await cms.send("POST", `${path}/publish`, {});
  await page.goto(`.${path}`);
  await headline(page).fill("New");
  await saveDraft(page);

  const says = async (role: "dialog" | "alertdialog", name: string, text: RegExp) => {
    await expect(page.getByRole(role, { name })).toHaveAccessibleDescription(text);
    await page.keyboard.press("Escape");
    await expect(page.getByRole(role, { name })).toHaveCount(0);
  };
  await page.getByRole("button", { name: "Delete" }).click();
  await says("alertdialog", "Delete this page?", /goes to the trash bin/);
  await publishing(page, /^Discard draft/);
  await says("alertdialog", "Discard the draft?", /goes back to the version that visitors see/);
  await publishing(page, /^Publish later/);
  await says("dialog", "Publish later", /An edit before then cancels that/);
  await page.getByRole("button", { name: "Unpublished changes" }).click();
  await says("dialog", "Not published yet", /This is what publishing would change/);
  await headline(page).fill("Newer");
  await page.getByRole("link", { name: "Back" }).click();
  await says("alertdialog", "Unsaved changes", /Leaving now discards them/);
  await context.clearCookies();
  await headline(page).focus();
  await saveKey(page);
  await expect(page.getByRole("dialog", { name: "You have been signed out" })).toHaveAccessibleDescription(/What you have typed is still here/);
});

test("a field says how much room is left in it", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "a".repeat(190) }) })}`);
  const text = page.getByRole("textbox", { name: "Char" });
  const said = page.getByRole("listitem").filter({ has: text }).getByRole("status");
  await expect(text).toHaveAccessibleDescription("10 characters left");
  await text.press("End");
  await text.pressSequentially("bcd");
  await expect(text).toHaveAccessibleDescription("7 characters left");
  await expect(said).toHaveText("7 characters left");
  await text.fill("a".repeat(202));
  await expect(said).toHaveText("2 characters too many");
  await text.fill("Short");
  await expect(said).toHaveText("");
  await expect(text).toHaveAccessibleDescription("");
});
