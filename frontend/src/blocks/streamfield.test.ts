import { expect, it } from "vitest";
import { initialBlockValue, parseStreamValue, serializeStreamItems } from "./streamfield";

it("a block that nobody has touched keeps every digit of its number", () => {
  const stored = '{"items":[{"type":"post","value":{"id":1234567890123456789,"text":"1234567890123456789","width":1e+300}},{"type":"integer","value":-9223372036854775808}]}';
  expect(serializeStreamItems(parseStreamValue(stored))).toBe(stored);
});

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
