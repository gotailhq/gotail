import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { HttpResponse } from "msw";
import { afterEach, expect, it, vi } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer, superuser } from "../../test/server";

afterEach(() => void vi.useRealTimers());

// tree answers for a section with this many pages, and really puts them in another order.
function tree(count: number, refuse?: () => Response | undefined, listed?: (screen: number, size: number) => Response | undefined) {
  const pages = Array.from({ length: count }, (_, i) => ({ id: i + 1, title: `Page ${i + 1}`, type: "models.Article", type_label: "Article", live: true, numchild: 0 }));
  answer("get", "/pages", ({ query }) => {
    const p = new URLSearchParams(query);
    const [page, size] = [Number(p.get("page")), Number(p.get("per_page"))];
    const failure = listed?.(page, size);
    if (failure) return failure;
    return { rows: pages.slice((page - 1) * size, page * size), total: count, page, per_page: size, crumbs: [{ label: "Pages" }] };
  });
  const saved: string[] = [];
  for (const page of [...pages]) {
    answer("put", `/pages/${page.id}/position`, ({ body }) => {
      saved.push(`${page.title} to ${body.index}`);
      const refusal = refuse?.();
      if (refusal) return refusal;
      pages.splice(pages.indexOf(page), 1);
      pages.splice(body.index, 0, page);
      return new HttpResponse(null, { status: 204 });
    });
  }
  return saved;
}

const shown = () => within(screen.getByRole("table")).getAllByRole("rowheader").map((c) => c.textContent!.match(/^Page \d+/)?.[0]); // without the address below it
const handle = (n: number) => screen.findByRole("button", { name: `Move Page ${n}` });
const changeOrder = () => screen.findByRole("button", { name: "Change order" });
const says = (text: string) => waitFor(() => expect(within(screen.getByRole("main")).getByRole("status")).toHaveTextContent(text));

it("the keyboard takes a page, moves it and puts it down, and hears where it is", async () => {
  const saved = tree(4);
  const user = await openAdmin("/pages");
  await user.click(await changeOrder());
  expect(await handle(1)).toHaveFocus();
  expect(screen.queryByRole("searchbox")).not.toBeInTheDocument();
  await user.keyboard("{ArrowDown}"); // of a page that nobody has taken
  await user.keyboard(" ");
  await says("Page 1 is taken, 1 of 4");
  expect(await handle(1)).toHaveAttribute("aria-pressed", "true");
  await user.keyboard("{ArrowDown}");
  await says("Page 1, 2 of 4");
  expect(shown()).toEqual(["Page 2", "Page 1", "Page 3", "Page 4"]);
  expect(await handle(1)).toHaveFocus();
  await user.keyboard("{End}{ArrowDown}{ArrowUp}");
  await says("Page 1, 3 of 4");
  expect(saved).toEqual([]);
  await user.keyboard(" ");
  await says("Page 1 is put down, 3 of 4");
  await waitFor(() => expect(saved).toEqual(["Page 1 to 2"]));

  await user.keyboard("{Enter}{Home}{Enter}");
  await waitFor(() => expect(saved).toEqual(["Page 1 to 2", "Page 1 to 0"]));
  await user.click(screen.getByRole("button", { name: "Done" }));
  expect(await changeOrder()).toHaveFocus();
  expect(shown()).toEqual(["Page 1", "Page 2", "Page 3", "Page 4"]);
});

it("Escape brings a page back that is taken, and is Done otherwise", async () => {
  const saved = tree(3);
  const user = await openAdmin("/pages");
  await user.click(await changeOrder());
  await handle(1);
  await user.keyboard(" {ArrowDown}{ArrowDown}{Escape}");
  await says("Page 1 is back, 1 of 3");
  expect(shown()).toEqual(["Page 1", "Page 2", "Page 3"]);
  await user.keyboard("{Escape}");
  expect(await screen.findByRole("searchbox")).toBeInTheDocument();
  expect(saved).toEqual([]);
});

it("a page that is taken stays where it is when somebody goes on", async () => {
  const saved = tree(3);
  const user = await openAdmin("/pages");
  await user.click(await changeOrder());
  await handle(1);
  await user.keyboard(" {ArrowDown}{Tab}");
  await waitFor(() => expect(saved).toEqual(["Page 1 to 1"]));
  expect(await handle(1)).toHaveAttribute("aria-pressed", "false");
  await user.click(await handle(3)); // a click alone takes nothing
  expect(await handle(3)).toHaveAttribute("aria-pressed", "false");
});

it("a page goes back when the server refuses its new place", async () => {
  let isRefused = true;
  const saved = tree(3, () => (isRefused ? HttpResponse.json({ error: "Not today" }, { status: 400 }) : undefined));
  const user = await openAdmin("/pages");
  await user.click(await changeOrder());
  await handle(1);
  await user.keyboard(" {End} ");
  expect(await screen.findByText("Not today")).toBeInTheDocument();
  await waitFor(() => expect(shown()).toEqual(["Page 1", "Page 2", "Page 3"]));
  await says("Page 1 was not moved, 1 of 3");
  isRefused = false;
  await user.keyboard(" {ArrowDown} ");
  await waitFor(() => expect(saved).toEqual(["Page 1 to 2", "Page 1 to 1"]));
  expect(shown()).toEqual(["Page 2", "Page 1", "Page 3"]);
});

it("a page gets to any place of a long level, also on another screen", async () => {
  const saved = tree(250);
  const user = await openAdmin("/pages?page=6");
  await user.click(await changeOrder());
  expect(await handle(101)).toHaveFocus(); // the sixth page of the list begins with it
  expect(shown()).toHaveLength(100);

  await user.keyboard(" ");
  const taken = await handle(101);
  for (const key of ["ArrowUp", "ArrowUp", "Escape"]) fireEvent.keyDown(taken, { key }); // the first one opens the other screen
  await says("Page 101, 100 of 250");
  await waitFor(async () => expect(await handle(101)).toHaveFocus());
  expect(shown().at(-1)).toBe("Page 101");
  await user.keyboard("{End}");
  await says("Page 101, 250 of 250");
  await waitFor(async () => expect(await handle(101)).toHaveFocus());
  expect(shown().at(-1)).toBe("Page 101");
  await user.keyboard("{Escape}");
  await says("Page 101 is back, 101 of 250");
  await waitFor(() => expect(shown()[0]).toBe("Page 101"));
  expect(await handle(101)).toHaveFocus();
  expect(saved).toEqual(["Page 101 to 99", "Page 101 to 249", "Page 101 to 100"]);

  await user.click(screen.getByRole("button", { name: "3" }));
  await user.click(await handle(201));
  await user.keyboard(" {ArrowDown} ");
  await waitFor(() => expect(saved.at(-1)).toBe("Page 201 to 201"));
}, 20_000);

it("a page that the server does not bring back is not said to be back", async () => {
  let isRefused = false;
  const saved = tree(250, () => (isRefused ? HttpResponse.json({ error: "Not today" }, { status: 400 }) : undefined));
  const user = await openAdmin("/pages");
  await user.click(await changeOrder());
  await handle(1);
  await user.keyboard(" {End}");
  await waitFor(async () => expect(await handle(1)).toHaveFocus());
  await waitFor(() => expect(shown()).toHaveLength(50));
  isRefused = true;
  await user.keyboard("{Escape}");
  expect(await screen.findByText("Not today")).toBeInTheDocument();
  await says("Page 1 was not moved, 250 of 250");
  expect(await handle(1)).toHaveAttribute("aria-pressed", "false");
  expect(saved).toEqual(["Page 1 to 249", "Page 1 to 0"]);
}, 20_000);

it("a page stays where the server has it when the next screen does not load", async () => {
  const saved = tree(250, undefined, (screen, size) => (size === 100 && screen === 3 ? HttpResponse.json({ error: "The list is away" }, { status: 400 }) : undefined));
  const user = await openAdmin("/pages");
  await user.click(await changeOrder());
  await handle(1);
  await user.keyboard(" {End}");
  expect(await screen.findByText("The list is away")).toBeInTheDocument(); // and not the first screen again
  await user.click(screen.getByRole("button", { name: "Done" }));
  await screen.findByRole("searchbox");
  expect(saved).toEqual(["Page 1 to 249"]);
}, 20_000);

it("a page that is not on the next screen any more is no longer taken", async () => {
  const pages = (from: number, count: number) => Array.from({ length: count }, (_, i) => ({ id: from + i, title: `Page ${from + i}`, type: "models.Article", type_label: "Article", live: true, numchild: 0 }));
  // Somebody else moves it to the first screen again, before the last one is here.
  const saved = tree(250, undefined, (screen, size) => (size === 100 && screen === 3 ? HttpResponse.json({ rows: pages(201, 50), total: 250, page: 3, per_page: 100 }) : undefined));
  const user = await openAdmin("/pages");
  await user.click(await changeOrder());
  await handle(1);
  await user.keyboard(" {End}");
  expect(await screen.findByText("Somebody else has moved “Page 1” meanwhile.")).toBeInTheDocument();
  await waitFor(async () => expect(await handle(201)).toHaveFocus());
  await user.keyboard("{Escape}");
  await screen.findByRole("searchbox");
  expect(saved).toEqual(["Page 1 to 249"]);
}, 20_000);

it("a list that cannot be loaded is reported once", async () => {
  const failed = new Set<number>();
  let isAway = false;
  tree(3, undefined, (_, size) => {
    if (!isAway) return;
    failed.add(size);
    return HttpResponse.json({ error: "The list is away" }, { status: 400 });
  });
  const user = await openAdmin("/pages");
  await user.click(await changeOrder());
  await handle(1);
  isAway = true;
  await user.keyboard(" {End} ");
  await waitFor(() => expect(failed.size).toBe(2)); // the list behind it is read again, too
  await says("Page 1 is put down");
  await screen.findByText("The list is away");
  expect(screen.getAllByText("The list is away")).toHaveLength(1);
});

it("one page has no order", async () => {
  tree(1);
  await openAdmin("/pages");
  await screen.findByRole("rowheader", { name: /^Page 1/ });
  expect(screen.queryByRole("button", { name: "Change order" })).not.toBeInTheDocument();
});

it("what a search has found has no order", async () => {
  tree(2);
  const user = await openAdmin("/pages");
  await changeOrder();
  await user.type(screen.getByRole("searchbox"), "Page");
  expect(screen.queryByRole("button", { name: "Change order" })).not.toBeInTheDocument();
  await screen.findByText("2 pages found");
  expect(screen.queryByRole("button", { name: "Change order" })).not.toBeInTheDocument();
  await user.clear(screen.getByRole("searchbox"));
  expect(await changeOrder()).toBeInTheDocument();
});

it("somebody who may not move pages does not see the button", async () => {
  tree(3);
  await openAdmin("/pages", { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view", "page:edit"] });
  await screen.findByRole("rowheader", { name: /^Page 1/ });
  expect(screen.queryByRole("button", { name: "Change order" })).not.toBeInTheDocument();
});

it("says by itself that a page has gone live, but not while a page is taken", async () => {
  const at = new Date(Date.now() - 1000).toISOString();
  let isLive = false;
  const row = (id: number, more = {}) => ({ id, title: `Page ${id}`, type: "models.Article", type_label: "Article", live: false, numchild: 0, ...more });
  const asked = answer("get", "/pages", () => ({
    rows: [row(1, isLive ? { live: true } : { schedule: { at, set_by: "Ada", set_at: at, own: true } }), row(2)], total: 2, page: 1, per_page: 100, crumbs: [{ label: "Pages" }],
  }));
  const user = await openAdmin("/pages");
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  await user.click(await changeOrder());
  await handle(1);
  await user.keyboard(" ");
  isLive = true;
  const seen = () => asked.filter((r) => r.query.includes("per_page=100")).length;
  const before = seen();
  await act(() => vi.advanceTimersByTimeAsync(5000));
  expect(seen()).toBe(before);
  await user.keyboard("{Escape}");
  await act(() => vi.advanceTimersByTimeAsync(5000));
  expect(await screen.findByText("Published")).toBeInTheDocument();
  expect(screen.queryByText(/any moment now/)).not.toBeInTheDocument();
});
