import { screen, waitFor, within } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer } from "../../test/server";
import { formatDateTime } from "../format";

const row = (id: number, action: string, summary = "") => ({
  id,
  action,
  summary,
  created_at: "2026-09-18T21:05:00Z",
  user: "ada@example.com",
  status: 200,
  failed: false,
});

// The local day is the 19th; in UTC it is still the 18th.
beforeEach(() => void vi.useFakeTimers({ now: new Date(2026, 8, 19, 0, 7), toFake: ["Date"] }));
afterEach(() => void vi.useRealTimers());

async function openLog() {
  const asked = answer("get", "/audit", { rows: [row(1, "page.publish", "Published Home"), row(2, "page.update")], total: 60, page: 1, per_page: 25 });
  answer("get", "/audit/actions", { actions: ["page.publish", "page.update"] });
  answer("get", "/snippet-types", { types: [] });
  answer("get", "/settings-types", { types: [] });
  const user = await openAdmin("/audit");
  await screen.findByText("Published Home");
  const lastAsked = () => {
    const { per_page, ...params } = Object.fromEntries(new URLSearchParams(asked.at(-1)!.query));
    return Object.fromEntries(Object.entries(params).filter(([, value]) => value));
  };
  return { user, lastAsked };
}

const log = () => screen.findByRole("table", { name: "Audit log" });

const dates = (label: string) => screen.findByRole("button", { name: label });

async function openDates(user: UserEvent, label = "Any dates") {
  await user.click(await dates(label));
  return within(await screen.findByRole("dialog"));
}

async function expectClosed(label: string) {
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await dates(label)).toBeVisible();
  expect(within(await log()).getByText("Published Home")).toBeVisible();
}

it("names the action in words, also when an entry has no sentence", async () => {
  await openLog();
  expect(screen.getAllByRole("rowheader").map((c) => c.textContent)).toEqual(["Published HomePage: publish", "Page: update"]);
});

it("shows a time in an entry as the one of whoever reads it", async () => {
  answer("get", "/audit/actions", { actions: [] });
  answer("get", "/audit", { rows: [row(1, "page.schedule", "Scheduled page “News” for 2026-12-28T07:00:00Z")], total: 1, page: 1, per_page: 25 });
  await openAdmin("/audit");
  expect(await screen.findByText(`Scheduled page “News” for ${formatDateTime("2026-12-28T07:00:00Z")}`)).toBeInTheDocument();
});

it("shows one action, and only what failed", async () => {
  const { user, lastAsked } = await openLog();
  await user.click(screen.getByRole("button", { name: /Every action/ }));
  await user.click(await screen.findByRole("option", { name: "Page: publish" }));
  await user.click(screen.getByRole("switch", { name: "Only what failed" }));
  await waitFor(() => expect(lastAsked()).toEqual({ page: "1", action: "page.publish", failed: "1" }));
});

describe("the date filter", () => {
  it("shows its presets and its calendar only when it is opened", async () => {
    const { user } = await openLog();
    await dates("Any dates");
    expect(screen.queryByRole("button", { name: /Today|Last \d+ days/ })).toBeNull();
    expect(screen.queryByRole("grid", { name: /2026/ })).toBeNull();

    const filter = await openDates(user);
    for (const name of ["Today", "Last 7 days", "Last 30 days", "Any dates"]) {
      expect(filter.getByRole("button", { name })).toBeVisible();
    }
    expect(within(filter.getByRole("grid", { name: "September 2026" })).getAllByRole("gridcell").length).toBeGreaterThanOrEqual(30);
  });

  it.each([
    ["Today", "2026-09-18T21:00:00.000Z"],
    ["Last 7 days", "2026-09-12T21:00:00.000Z"],
    ["Last 30 days", "2026-08-20T21:00:00.000Z"],
  ])("%s asks for whole days of the reader, closes and names the button", async (name, from) => {
    const { user, lastAsked } = await openLog();
    await user.click((await openDates(user)).getByRole("button", { name }));
    await expectClosed(name);
    await waitFor(() => expect(lastAsked()).toEqual({ page: "1", from, to: "2026-09-19T21:00:00.000Z" }));
  });

  it("takes two days from the calendar", async () => {
    const { user, lastAsked } = await openLog();
    const filter = await openDates(user);
    await user.click(filter.getByRole("button", { name: /September 1, 2026/ }));
    await user.click(filter.getByRole("button", { name: /September 3, 2026/ }));
    await expectClosed("1 Sep – 3 Sep");
    await waitFor(() => expect(lastAsked()).toEqual({ page: "1", from: "2026-08-31T21:00:00.000Z", to: "2026-09-03T21:00:00.000Z" }));
  });

  it("goes back to any dates", async () => {
    const { user, lastAsked } = await openLog();
    await user.click((await openDates(user)).getByRole("button", { name: "Last 7 days" }));
    await expectClosed("Last 7 days");
    await user.click((await openDates(user, "Last 7 days")).getByRole("button", { name: "Any dates" }));
    await expectClosed("Any dates");
    await waitFor(() => expect(lastAsked()).toEqual({ page: "1" }));
  });

  it("starts at the first page again", async () => {
    const { user, lastAsked } = await openLog();
    await user.click(screen.getByRole("button", { name: "3" }));
    await waitFor(() => expect(lastAsked()).toEqual({ page: "3" }));
    await user.click((await openDates(user)).getByRole("button", { name: "Today" }));
    await expectClosed("Today");
    await waitFor(() => expect(lastAsked()).toMatchObject({ page: "1" }));
  });
});
