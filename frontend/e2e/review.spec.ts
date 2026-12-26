import { expect, test } from "./site";

test("an editor asks for a review, gets the page back, and a moderator approves it", async ({ browser, site, cms, baseURL }) => {
  const path = await cms.page({ headline: "Times" });
  const title = await cms.field(path, "title");
  const as = async (role: string, first_name: string) => {
    const email = `${role}@review.example`;
    await cms.send("POST", "/users", { email, password: "secret123", first_name, role, is_active: "1" });
    return (await browser.newContext({ storageState: await site.signIn(email), baseURL })).newPage();
  };
  const editor = await as("editor", "Ines");
  const moderator = await as("moderator", "Tomas");
  const banner = (page: typeof editor) => page.getByRole("region", { name: "Review" });

  await editor.goto(`.${path}`);
  await expect(editor.getByRole("button", { name: "Publishing actions" })).toHaveCount(0);
  await editor.getByRole("textbox", { name: "Headline" }).fill("New times");
  await editor.getByRole("button", { name: "Submit for review" }).click();
  await editor.getByLabel("Note for the reviewer (optional)").fill("Please check the times");
  await editor.getByRole("button", { name: "Submit", exact: true }).click();
  await expect(banner(editor)).toContainText("You asked for a review");
  await expect(editor.getByRole("button", { name: "Submit for review" })).toHaveCount(0);
  expect(await cms.field(path, "headline")).toBe("New times");

  await moderator.goto("./");
  await expect(moderator.getByRole("navigation", { name: "Admin sections" }).getByRole("link", { name: /^Pages ?, 1 waiting for you$/ })).toBeVisible();
  const waiting = moderator.getByRole("table", { name: "Waiting for review" }).getByRole("row").filter({ hasText: title });
  await expect(waiting).toContainText("Ines");
  await expect(waiting).toContainText("Please check the times");
  await waiting.getByRole("link", { name: "Review" }).click();
  await expect(banner(moderator)).toContainText("Ines asks for a review");
  await banner(moderator).getByRole("button", { name: "See what changes" }).click();
  await expect(moderator.getByRole("dialog").getByRole("listitem").filter({ hasText: "Headline" })).toContainText("New times");
  await moderator.getByRole("dialog").getByRole("button", { name: "Close" }).last().click();
  await banner(moderator).getByRole("button", { name: "Send back" }).click();
  const send = moderator.getByRole("dialog").getByRole("button", { name: "Send back" });
  await expect(send).toBeDisabled();
  await moderator.getByLabel("What has to change").fill("The ferry leaves at ten");
  await send.click();
  await expect(banner(moderator)).toContainText("Tomas sent it back");

  await editor.goto("./");
  await editor.getByRole("table", { name: "Sent back to you" }).getByRole("row").filter({ hasText: "The ferry leaves at ten" }).getByRole("link", { name: "Open" }).click();
  await editor.getByRole("textbox", { name: "Headline" }).fill("Ten past ten");
  await banner(editor).getByRole("button", { name: "Submit again" }).click();
  await editor.getByRole("button", { name: "Submit", exact: true }).click();
  await expect(banner(editor)).toContainText("You asked for a review");

  await moderator.reload();
  const approve = banner(moderator).getByRole("button", { name: "Approve and publish" });
  await expect(approve).toBeVisible();
  await editor.getByRole("textbox", { name: "Headline" }).fill("Ten sharp");
  await editor.getByRole("button", { name: "Save draft" }).click();
  await expect(editor.getByText("Draft saved")).toBeVisible();
  await approve.click();
  const question = moderator.getByRole("dialog", { name: "Ines changed this page" });
  await expect(question).toContainText("Look at what is new before you decide.");
  await expect(question.getByRole("listitem")).toHaveText([/^Headline.*sharp$/]);
  await question.getByRole("button", { name: "Show the new version" }).click();
  await expect(moderator.getByRole("textbox", { name: "Headline" })).toHaveValue("Ten sharp");
  await approve.click();
  await expect(moderator.getByText("Approved and published")).toBeVisible();
  await expect(banner(moderator)).toHaveCount(0);
  expect((await cms.send("GET", path)).page.live).toBe(true);

  await moderator.getByRole("link", { name: "History" }).click();
  await expect(moderator.getByRole("list", { name: "Reviews" }).getByRole("listitem")).toHaveText([/^Ines asked for a review .*Tomas approved it/, /^Ines asked for a review .*“Please check the times”Tomas sent it back .*“The ferry leaves at ten”/]);
});
