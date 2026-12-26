// What a screen reader says of a screen, for people who do not see it: names, descriptions, and what is told by itself.
import type { Page } from "@playwright/test";
import { expect, parts, PNG, saveDraft, saveKey, test } from "./site";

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

test("a chooser says what it has found, which file it was given, and what is chosen now", async ({ page, cms }) => {
  for (const name of ["quay.png", "ferry.png"]) await cms.image(name);
  await page.goto(`.${await cms.page()}`);
  const cover = page.getByRole("group", { name: "Cover" });
  await expect(cover.getByRole("button", { name: "Choose image" })).toHaveAccessibleDescription("No image chosen");
  await cover.getByRole("button", { name: "Choose image" }).click();
  const dialog = page.getByRole("dialog", { name: "Choose image" });
  const said = (text: string) => dialog.getByRole("status").getByText(text, { exact: true });
  await expect(said("2 images")).toBeAttached();
  await dialog.getByRole("searchbox").fill("quay");
  await expect(said("1 image")).toBeAttached();
  await dialog.getByRole("searchbox").fill("whale");
  await expect(dialog.getByRole("status").filter({ hasText: "No images match “whale”." })).toBeVisible();
  await dialog.locator("input[type=file]").setInputFiles({ name: "boat.png", mimeType: "image/png", buffer: PNG });
  await expect(dialog.getByRole("status").filter({ hasText: "boat.png" })).toBeVisible();
  await dialog.getByRole("button", { name: "Upload" }).click();
  await expect(said("Uploaded and selected")).toBeAttached();
  await expect(dialog.getByRole("button", { name: "Select image" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(cover.getByRole("button", { name: "Change image" })).toHaveAccessibleDescription("boat");
});

test("in the tree of a chooser one hears which level is open", async ({ page, cms }) => {
  await cms.page({}, "2");
  await page.goto("./settings/redirects/new");
  await page.getByRole("button", { name: "Choose page" }).click();
  const dialog = page.getByRole("dialog", { name: "Choose page" });
  await expect(dialog.getByRole("status")).toHaveText("2 pages");
  await dialog.getByRole("button", { name: "Open Home: 1 page" }).click();
  await expect(dialog.getByRole("status")).toHaveText("Home: 1 page");
  await expect(dialog.getByRole("navigation", { name: "Page location" }).locator("[aria-current]")).toHaveText("Home");
});
