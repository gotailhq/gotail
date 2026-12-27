import { act, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { openAdmin, seen } from "../test/admin";
import { answer, superuser } from "../test/server";
import { setZone } from "./zone";

beforeEach(() => void answer("get", "/dashboard", { images: 1, documents: 0 }));
afterEach(() => (setZone(), void vi.useRealTimers()));

const top = () => screen.getByRole("heading", { level: 1 });
const words = () => seen(top())?.trim();

it("greets by the clock of the account, also when the dashboard stays open", async () => {
  const at = (time: string) => {
    vi.setSystemTime(new Date(`${time}+09:00`));
    act(() => void vi.advanceTimersByTime(1000));
    return words();
  };
  vi.useFakeTimers({ now: new Date("2026-12-27T23:59:50+09:00"), toFake: ["Date", "setInterval", "clearInterval"] });
  await openAdmin("/", { ...superuser, time_zone: "Asia/Tokyo" });
  await screen.findByText("Image");
  expect(top()).toHaveAccessibleName("Dashboard. Good evening, Ada");
  expect(screen.getByText(/^Sunday,? (27 December|December 27)$/)).toBeInTheDocument();

  act(() => void vi.advanceTimersByTime(10_000));
  expect(words()).toBe("Working late, Ada?");
  expect(screen.getByText(/^Monday,? (28 December|December 28)$/)).toBeInTheDocument();
  expect(at("2026-12-28T04:59:58")).toBe("Working late, Ada?");
  expect(at("2026-12-28T04:59:59")).toBe("Good morning, Ada");
  expect(at("2026-12-28T11:59:58")).toBe("Good morning, Ada");
  expect(at("2026-12-28T11:59:59")).toBe("Good afternoon, Ada");
  expect(at("2026-12-28T17:59:58")).toBe("Good afternoon, Ada");
  expect(at("2026-12-28T17:59:59")).toBe("Good evening, Ada");
  expect(at("2026-12-28T23:59:58")).toBe("Good evening, Ada");
  expect(at("2026-12-28T23:59:59")).toBe("Working late, Ada?");
});

it("greets an account without a name", async () => {
  vi.useFakeTimers({ now: new Date("2026-12-28T09:00:00Z"), toFake: ["Date", "setInterval", "clearInterval"] });
  await openAdmin("/", { ...superuser, first_name: "", time_zone: "UTC" });
  await screen.findByText("Image");
  expect(words()).toBe("Good morning");
  vi.setSystemTime(new Date("2026-12-29T02:00:00Z"));
  act(() => void vi.advanceTimersByTime(1000));
  expect(words()).toBe("Working late?");
});
