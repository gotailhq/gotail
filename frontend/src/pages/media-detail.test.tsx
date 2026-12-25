import { screen, waitFor } from "@testing-library/react";
import { expect, it } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer } from "../../test/server";

const image = { id: 5, title: "Crane", alt_text: "", width: 400, height: 200, size: 9, mime: "image/png", file_url: "/crane.png", thumb_url: "", position: "50% 50%" };
const fields = [
  { name: "title", label: "Title", kind: "text", value: "Crane", required: true },
  { name: "alt_text", label: "Alt text", kind: "text", value: "" },
  { name: "focal_point", label: "Focal point", kind: "focal_point", value: "300,40" },
  { name: "credit", label: "Credit", kind: "text", value: "", required: true }, // of the project's own model
];

it("sends what was edited, and what is required and still empty", async () => {
  answer("get", "/media/5", { image, fields });
  const saved = answer("put", "/media/5", { image });
  const user = await openAdmin("/media/5");
  await user.type(await screen.findByRole("textbox", { name: "Alt text" }), "A crane");
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(saved).toHaveLength(1));
  expect(saved[0].body).toEqual({ alt_text: "A crane", credit: "" });
  await waitFor(() => expect(screen.queryByText("Unsaved edits")).not.toBeInTheDocument());

  await user.click(screen.getByRole("button", { name: "Use the middle" }));
  await user.type(screen.getByRole("textbox", { name: /^Credit/ }), "Yann");
  await user.keyboard("{Control>}s{/Control}");
  await waitFor(() => expect(saved).toHaveLength(2));
  expect(saved[1].body).toEqual({ focal_point: "", credit: "Yann" });
});
