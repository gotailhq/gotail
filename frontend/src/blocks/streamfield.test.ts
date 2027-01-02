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

it("a block that may be missing in a new one is missing, as it is once the server has it", () => {
  const button = { type: "button", label: "Button", kind: "struct", fields: [{ name: "words", label: "Words", kind: "text" }] };
  const video = { type: "video", label: "Video", kind: "embed" };
  const fields = [
    { name: "button", label: "Button", optional: true, default: { words: "Read more" }, block: button },
    { name: "video", label: "Video", optional: true, block: video },
    { name: "trailer", label: "Trailer", optional: true, default: "https://vimeo.com/1", block: video },
    { name: "link", label: "Link", block: button },
  ];
  expect(initialBlockValue({ kind: "struct", fields })).toEqual({ button: null, video: null, trailer: "https://vimeo.com/1", link: { words: "" } });
});
