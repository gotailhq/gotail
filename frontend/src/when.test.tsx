import { act, render } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { seen } from "../test/admin";
import { formatDateTime } from "./format";
import { When } from "./ui";

afterEach(() => void vi.useRealTimers());

it("the words for a time change by themselves, also after the computer has slept", () => {
  vi.useFakeTimers({ now: new Date("2026-12-28T06:34:10Z") });
  const { container, unmount } = render(
    <>
      <When at="2026-12-28T07:00:00Z" isPlanned />, <When at="2026-12-28T06:33:20Z" />
    </>
  );
  const at = (time: string) => {
    act(() => vi.advanceTimersByTime(+new Date(`2026-12-28T${time}Z`) - Date.now()));
    return seen(container);
  };
  expect(container).toHaveTextContent(`in 25 minutes, just now, ${formatDateTime("2026-12-28T06:33:20Z")}`); // the second one by ear
  expect(at("06:34:20")).toBe("in 25 minutes, 1 minute ago");
  expect(at("06:35:00")).toBe("in 25 minutes, 1 minute ago");
  expect(at("06:35:01")).toBe("in 24 minutes, 1 minute ago");
  expect(at("06:59:00")).toBe("in 1 minute, 25 minutes ago");
  expect(at("06:59:59")).toBe("in less than a minute, 26 minutes ago");
  expect(at("07:00:00")).toBe("any moment now, 26 minutes ago");
  expect(vi.getTimerCount()).toBe(1); // for both

  vi.setSystemTime(new Date("2026-12-28T15:00:00Z"));
  act(() => vi.advanceTimersByTime(1000));
  expect(container).toHaveTextContent("any moment now, 8 hours ago");
  unmount();
  expect(vi.getTimerCount()).toBe(0);
});
