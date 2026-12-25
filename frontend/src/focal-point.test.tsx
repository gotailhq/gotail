import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { FocalPointPicker, positionFor } from "./focal-point";
import { useFormState } from "./formstate";
import type { MediaImage } from "./types";

// The same crops as in core/media/focal_point_test.go: 400 by 200 pixels, with the point at 300, 20.
test("the samples show what the server cuts out", () => {
  const picture = { width: 400, height: 200 };
  expect(positionFor(1, picture, { x: 300, y: 20 })).toBe("100% 50%"); // the right half
  expect(positionFor(1, picture, { x: 220, y: 20 })).toBe("60% 50%");
  expect(positionFor(8, picture, { x: 300, y: 20 })).toBe("50% 0%"); // the upper 50
  expect(positionFor(8, picture, { x: 300, y: 100 })).toBe("50% 50%");
  expect(positionFor(2, picture, { x: 300, y: 20 })).toBe("50% 50%"); // all of it
  expect(positionFor(0.5, picture, { x: 0, y: 0 })).toBe("0% 50%");
});

test("an image that code has stored without its size is only shown", () => {
  const image: MediaImage = { id: 1, title: "Crane", alt_text: "A crane", width: 0, height: 0, size: 1, mime: "image/png", file_url: "/crane.png", thumb_url: "", position: "50% 50%" };
  const Form = () => <FocalPointPicker image={image} form={useFormState([])} />;
  render(<Form />);
  expect(screen.getByRole("img", { name: "A crane" })).toBeInTheDocument();
  expect(screen.queryByRole("slider")).not.toBeInTheDocument();
});
