import { expect, it } from "vitest";
import { isShortcut } from "./keyboard";

it.each([
  ["an English keyboard", { key: "s", code: "KeyS", ctrlKey: true }, true],
  ["a Mac", { key: "s", code: "KeyS", metaKey: true }, true],
  ["with Shift", { key: "S", code: "KeyS", ctrlKey: true }, true],
  ["a Ukrainian keyboard", { key: "\u0456", code: "KeyS", ctrlKey: true }, true],
  ["a Greek keyboard", { key: "\u03c3", code: "KeyS", ctrlKey: true }, true],
  ["Dvorak, where S is elsewhere", { key: "s", code: "Semicolon", ctrlKey: true }, true],
  ["Dvorak, where another letter is on that key", { key: "o", code: "KeyS", ctrlKey: true }, false],
  ["a Polish keyboard, with AltGr", { key: "\u015b", code: "KeyS", ctrlKey: true, altKey: true }, false],
  ["no Ctrl", { key: "s", code: "KeyS" }, false],
  ["another key", { key: "a", code: "KeyA", ctrlKey: true }, false],
])("Ctrl+S on %s", (_, keys, want) => {
  expect(isShortcut(new KeyboardEvent("keydown", keys), "s")).toBe(want);
});
