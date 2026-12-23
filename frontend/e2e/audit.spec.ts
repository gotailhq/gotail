import { readFile } from "node:fs/promises";
import type { Page } from "@playwright/test";
import { expect, test } from "./site";

test.use({ timezoneId: "Europe/Kiev" });

const entries = (page: Page) =>
  page.getByRole("grid", { name: "Audit log" }).getByRole("row").filter({ has: page.getByRole("gridcell") });

test("the search finds an action by the words that a person would use", async ({ page, cms }) => {
  await cms.send("POST", `${await cms.page()}/publish`);
  await page.goto("./settings");
  await page.getByRole("link", { name: /^Audit log/ }).click();
  await expect(entries(page).filter({ hasText: "Page: create" }).first()).toBeVisible();
  await page.getByRole("searchbox").fill("publish page");

  const { rows } = await cms.send("GET", "/audit?q=publish+page&page=1&per_page=25");
  expect(rows[0].action).toBe("page.publish");
  await expect(entries(page)).toHaveCount(rows.length);
  for (const [i, { action, summary }] of rows.entries()) {
    expect(action).toContain("publish");
    await expect(entries(page).nth(i).getByRole("rowheader")).toContainText(summary);
  }
});

test("the dates and the CSV work with the real log", async ({ page, cms }) => {
  await cms.page();
  await page.goto("./audit");
  await page.getByRole("button", { name: "Any dates" }).click();
  const today = page.waitForResponse((r) => r.url().includes("/audit?") && r.url().includes("from="));
  await page.getByRole("dialog").getByRole("button", { name: "Today", exact: true }).click();
  expect((await today).status()).toBe(200);
  await page.getByRole("button", { name: /Every action/ }).click();
  await page.getByRole("option", { name: "Page: create" }).click();
  await expect(entries(page).filter({ hasNotText: "Page: create" })).toHaveCount(0);
  await expect(entries(page).first()).toBeVisible();

  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "Download CSV" }).click();
  const file = await download;
  expect(file.suggestedFilename()).toMatch(/\.csv$/);
  const [header, ...lines] = (await readFile(await file.path(), "utf8")).trim().split("\n");
  expect(header).toContain("created_at,user,action");
  expect(lines.length).toBeGreaterThan(0);
  expect(lines.filter((line) => !line.includes(",page.create,"))).toEqual([]);
});
