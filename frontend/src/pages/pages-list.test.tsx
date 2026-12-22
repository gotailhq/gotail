import { screen, waitFor, within } from "@testing-library/react";
import { HttpResponse } from "msw";
import { expect, it } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer } from "../../test/server";

it("a refused move keeps the dialog open, and can be tried again", async () => {
  answer("get", "/pages", { rows: [{ id: 5, title: "News", type: "models.Article", live: false, numchild: 0 }], total: 1 });
  answer("post", "/pages/bulk", () => HttpResponse.error());
  const user = await openAdmin("/pages");
  await user.click(await screen.findByRole("checkbox", { name: "Select News" }));
  await user.click(screen.getByRole("button", { name: "Move" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Move 1 page" }));
  await user.click(await dialog.findByRole("button", { name: "Top level" }));
  await user.click(dialog.getByRole("button", { name: "Move here" }));
  expect(await screen.findByText("The action failed")).toBeInTheDocument();

  const sent = answer("post", "/pages/bulk", { results: [{ id: 5, title: "News", ok: true }] });
  await user.click(await dialog.findByRole("button", { name: "Move here" }));
  expect(await screen.findByText("1 page moved")).toBeInTheDocument();
  expect(sent[0].body).toEqual({ action: "move", ids: [5], parent: 0 });
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});
