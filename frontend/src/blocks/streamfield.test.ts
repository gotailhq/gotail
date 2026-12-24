import { expect, it } from "vitest";
import { initialBlockValue } from "./streamfield";

it("every field of a new block starts with a value of its own kind", () => {
  const image = { type: "image", label: "Image", kind: "image_chooser" };
  const fields = [
    { name: "content", label: "Content", kind: "textarea" },
    { name: "day", label: "Day", kind: "date" },
    { name: "count", label: "Count", kind: "number" },
    { name: "wide", label: "Wide", kind: "checkbox" },
    { name: "color", label: "Color", kind: "text", default: "red" },
    { name: "picture", label: "Picture", block: image },
  ];
  expect(initialBlockValue({ kind: "struct", fields })).toEqual({ content: "", day: "", count: null, wide: false, color: "red", picture: 0 });
});
