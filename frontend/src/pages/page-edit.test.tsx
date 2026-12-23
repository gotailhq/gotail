import { fireEvent, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer } from "../../test/server";

const news = (headline: string) => ({
  page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: false, numchild: 0 },
  crumbs: [{ label: "All pages", url: "/pages" }, { label: "News" }],
  fields: [{ name: "headline", label: "Headline", kind: "text", value: headline }],
});

it("a refused publish does not bring the old text back", async () => {
  let headline = "Old";
  answer("get", "/pages/5", () => news(headline));
  answer("get", "/pages", { rows: [{ id: 5, title: "News", type: "models.Article", live: false, numchild: 0 }], total: 1 });
  answer("put", "/pages/5", ({ body }) => {
    headline = body.headline;
    return {};
  });
  answer("post", "/pages/5/publish", { error: "not today" }, 403);

  const user = await openAdmin("/pages/5");
  await user.clear(await screen.findByLabelText("Headline"));
  await user.type(screen.getByLabelText("Headline"), "New");
  await user.click(screen.getByRole("button", { name: "Publishing actions" }));
  await user.click(await screen.findByRole("menuitem", { name: /^Publish/ }));
  expect(await screen.findByText("not today")).toBeInTheDocument();

  await user.click(screen.getByRole("link", { name: "All pages" }));
  await user.click(await screen.findByRole("link", { name: "News" }));
  expect(await screen.findByLabelText("Headline")).toHaveValue("New");
});

it("asks about an edit also when a link is pressed in the same moment", async () => {
  answer("get", "/pages/5", news("Old"));
  await openAdmin("/pages/5");
  const headline = await screen.findByLabelText("Headline");
  fireEvent.change(headline, { target: { value: "New" } });
  fireEvent.click(screen.getByRole("link", { name: "All pages" }));
  expect(await screen.findByRole("alertdialog", { name: "Unsaved changes" })).toBeInTheDocument();
  expect(headline).toHaveValue("New");
});
