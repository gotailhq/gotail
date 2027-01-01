import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { currentSearch, openAdmin } from "../test/admin";
import { answer } from "../test/server";

const named = (...names: string[]) => names.map((label) => ({ value: label.toLowerCase(), label }));
const filters = [
  { name: "status", label: "Status", kind: "select", options: named("Open", "Sent", "Paid") },
  { name: "country", label: "Country", kind: "select", options: named("Austria", "Belgium", "Cuba", "Denmark", "Estonia", "France", "Germany", "Hungary", "Ireland", "Japan", "Kenya", "Latvia", "Ukraine") },
  { name: "customer", label: "Customer", kind: "snippet", snippet_table: "customers" },
  { name: "ordered", label: "Ordered", kind: "datetime" },
  { name: "gift", label: "Gift wrapped", kind: "checkbox" },
  { name: "overdue", label: "Overdue", kind: "own" },
];

beforeEach(() => void vi.useFakeTimers({ now: new Date(2026, 8, 19, 0, 7), toFake: ["Date"] }));
afterEach(() => void vi.useRealTimers());

async function openOrders(address = "", rows = [{ id: 1, cells: ["A-1"] }]) {
  const asked = answer("get", "/snippets/orders", { type_name: "Orders", headers: ["Number"], filters, rows, total: rows.length });
  const customers = [{ id: 7, cells: ["Ada"] }, { id: 8, cells: ["Bo"] }];
  answer("get", "/snippets/customers", ({ query }) => {
    const found = customers.filter(({ id }) => !query.includes("ids=") || query.includes(`ids=${id}`));
    return { type_name: "Customers", headers: ["Name"], filters: [], rows: found, total: found.length };
  });
  answer("get", "/snippet-types", { types: [{ table: "orders", display_name: "Orders", icon: null, direct: true, count: 1 }, { table: "customers", display_name: "Customers", icon: null, direct: true, count: 2 }] });
  const user = await openAdmin(`/snippets/orders${address}`);
  await screen.findByRole("button", { name: /^Filters/ });
  const lastAsked = () => asked.at(-1)!.query.replace(/^\?q=&page=1&per_page=20&?/, "");
  return { user, lastAsked };
}

const box = () => screen.findByRole("dialog", { name: "Filters" });

it("what is chosen is in the address, and the server hears of it", async () => {
  const { user, lastAsked } = await openOrders();
  expect(lastAsked()).toBe("");
  await user.click(screen.getByRole("button", { name: "Filters" }));
  const status = within(await box()).getByRole("group", { name: "Status" });
  await user.click(within(status).getByRole("button", { name: "Open" }));
  await user.click(within(status).getByRole("button", { name: "Sent" }));
  await waitFor(() => expect(lastAsked()).toBe("status=open&status=sent"));
  const gift = within(await box()).getByRole("group", { name: "Gift wrapped" });
  await user.click(within(gift).getByRole("button", { name: "Yes" }));
  await user.click(within(gift).getByRole("button", { name: "No" }));
  await user.click(within(await box()).getByRole("switch", { name: "Overdue" }));
  await waitFor(() => expect(lastAsked()).toBe("status=open&status=sent&gift=no&overdue=1"));
  expect(currentSearch()).toBe("?status=open&status=sent&gift=no&overdue=1");
  await user.click(within(status).getByRole("button", { name: "Open" }));
  await waitFor(() => expect(currentSearch()).toBe("?gift=no&overdue=1&status=sent"));
  await user.click(within(await box()).getByRole("button", { name: "Clear all" }));
  await waitFor(() => expect(currentSearch()).toBe(""));
});

it("many options are a list with a search, and several of them can be chosen", async () => {
  const { user, lastAsked } = await openOrders();
  await user.click(screen.getByRole("button", { name: "Filters" }));
  const country = within(await box()).getByRole("group", { name: "Country" });
  expect(within(country).getAllByRole("button")).toHaveLength(1); // and not one for each
  await user.click(within(country).getByRole("button"));
  await user.type(await screen.findByRole("searchbox", { name: "Search in Country" }), "an");
  await waitFor(() => expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["France", "Germany", "Ireland", "Japan"].filter((name) => name.includes("an"))));
  await user.click(screen.getByRole("option", { name: "Germany" }));
  await user.click(screen.getByRole("option", { name: "Japan" }));
  await waitFor(() => expect(lastAsked()).toBe("country=germany&country=japan"));
});

it("an address with filters says what they are, and each can be taken away", async () => {
  const { user, lastAsked } = await openOrders("?status=paid&status=gone&customer=7&ordered=7-days&overdue=1");
  expect(lastAsked()).toBe("status=paid&status=gone&customer=7&ordered=7-days&overdue=1");
  expect(screen.getByRole("button", { name: "Filters (4)" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Clear Status: Paid, gone" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Clear Ordered: Last 7 days" })).toBeInTheDocument();
  await user.click(await screen.findByRole("button", { name: "Clear Customer: Ada" }));
  await waitFor(() => expect(currentSearch()).toBe("?status=paid&status=gone&ordered=7-days&overdue=1"));
  expect(screen.getByRole("button", { name: "Filters (3)" })).toHaveFocus();
  await user.click(screen.getByRole("button", { name: "Clear Overdue" }));
  await waitFor(() => expect(lastAsked()).toBe("status=paid&status=gone&ordered=7-days"));
});

it("a customer is chosen in the dialog that forms have, but nobody makes a new one there", async () => {
  const { user } = await openOrders();
  await user.click(screen.getByRole("button", { name: "Filters" }));
  await user.click(within(within(await box()).getByRole("group", { name: "Customer" })).getByRole("button", { name: "Any" }));
  const chooser = await screen.findByRole("dialog", { name: "Choose from customers" });
  expect(within(chooser).queryByRole("button", { name: "New entry" })).not.toBeInTheDocument();
  await user.click(await within(chooser).findByRole("option", { name: /Bo/ }));
  await user.click(within(chooser).getByRole("button", { name: "Select entry" }));
  await waitFor(() => expect(currentSearch()).toBe("?customer=8"));
});

it("a list without a match is not an empty one", async () => {
  await openOrders("?status=open", []);
  expect(await screen.findByText("Nothing matches these filters.")).toBeInTheDocument();
  expect(screen.queryByText("No orders yet")).not.toBeInTheDocument();
});
