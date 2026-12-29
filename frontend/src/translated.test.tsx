import { render } from "@testing-library/react";
import { expect, it } from "vitest";
import "./translated";

const Found = ({ count, of }: { count: number; of?: string }) => (
  <p>
    {of && `of ${of}: `}
    {count} pages
    {of && " found"}
  </p>
);

it("a screen goes on when the browser has translated its texts", () => {
  const { container, rerender } = render(<Found count={2} of="News" />);
  for (const text of [...container.querySelector("p")!.childNodes]) {
    const font = document.createElement("font"); // as Google does
    font.textContent = `«${text.textContent}»`;
    text.replaceWith(font);
  }
  rerender(<Found count={3} />);
  rerender(<Found count={4} of="Events" />);
  expect(container).toHaveTextContent("Events");
});
