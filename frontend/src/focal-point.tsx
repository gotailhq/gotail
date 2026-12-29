// The focal point of an image. A click on the picture says what a crop has to keep in view, and
// a few samples show at once what that means.

import { useId, useRef, type KeyboardEvent, type PointerEvent } from "react";
import { Button } from "@heroui/react";
import { SVG } from "./format";
import { useFieldValue, type FormState } from "./formstate";
import type { MediaImage } from "./types";

export const FOCAL_POINT = "focal_point"; // the name of the field, and its kind

type Point = { x: number; y: number }; // in pixels of the original
type Size = { width: number; height: number };

const within = (n: number, max: number) => Math.min(Math.max(n, 0), max);

// The value of the field is "820,410", or "" for the middle.
function pointOf(value: string | undefined, { width, height }: Size): Point {
  const [x, y] = (value || `${width / 2},${height / 2}`).split(",").map(Number);
  return { x, y };
}

const SAMPLES = { Wide: 16 / 7, Square: 1, Tall: 3 / 4 };

// positionFor lets object-fit: cover cut off what a "fill-" filter does (Go: frame.through).
export function positionFor(ratio: number, { width, height }: Size, { x, y }: Point): string {
  const share = (at: number, all: number, kept: number) => (all > kept ? within((at - kept / 2) / (all - kept), 1) * 100 : 50);
  return `${share(x, width, Math.min(width, height * ratio))}% ${share(y, height, Math.min(height, width / ratio))}%`;
}

export function FocalPointPicker({ image, form }: { image: MediaImage; form: FormState }) {
  const value = useFieldValue(form, FOCAL_POINT);
  const point = pointOf(value, image);
  const box = useRef<HTMLDivElement>(null);
  const marker = useRef<HTMLSpanElement>(null);
  const grip = useRef({ x: 0, y: 0, dx: 0, dy: 0, isDragged: false }); // where the marker was taken, and how far that is from its middle
  const hint = useId();
  const { width, height } = image;
  const [left, top] = [(point.x / width) * 100, (point.y / height) * 100];
  const [across, down] = [Math.round(left), Math.round(top)];

  const move = (x: number, y: number) => form.setValue(FOCAL_POINT, `${Math.round(within(x, width))},${Math.round(within(y, height))}`);
  function moveTo(clientX: number, clientY: number) {
    const { left, top, width: w, height: h } = box.current!.getBoundingClientRect();
    move(((clientX - left) / w) * width, ((clientY - top) / h) * height);
  }
  function take(e: PointerEvent<HTMLElement>) {
    if (e.button) return; // not the first one
    const { left, top, width: w, height: h } = e.currentTarget.getBoundingClientRect();
    grip.current = { x: e.clientX, y: e.clientY, dx: e.clientX - left - w / 2, dy: e.clientY - top - h / 2, isDragged: false };
    e.currentTarget.setPointerCapture(e.pointerId);
  }
  function drag(e: PointerEvent<HTMLElement>) {
    if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
    if (!e.buttons) return e.currentTarget.releasePointerCapture(e.pointerId); // it was let go outside of the window
    const { x, y, dx, dy } = grip.current;
    grip.current.isDragged ||= Math.hypot(e.clientX - x, e.clientY - y) > 3; // a hand is never quite still
    if (grip.current.isDragged) moveTo(e.clientX - dx, e.clientY - dy);
  }
  function press(e: KeyboardEvent) {
    const step = e.shiftKey ? 0.1 : 0.01;
    const [dx, dy] = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[e.key] ?? [0, 0];
    if (!dx && !dy) return;
    e.preventDefault();
    move(point.x + dx * Math.max(1, width * step), point.y + dy * Math.max(1, height * step));
  }

  // An SVG is never cropped, and an image that code has stored may have no size.
  if (image.mime === SVG || !width || !height)
    return <img src={image.file_url} alt={image.alt_text ?? ""} className="drawing max-h-[60dvh] w-full rounded-lg object-contain ring-1 ring-border" />;

  const ring = `absolute size-9 -translate-1/2 rounded-full border-2 border-white shadow-[0_0_0_1px_rgb(0_0_0/0.45),0_1px_6px_rgb(0_0_0/0.5),inset_0_0_0_1px_rgb(0_0_0/0.45)] ${value ? "" : "opacity-60"}`;
  const dot = <span className="absolute inset-0 m-auto size-1.5 rounded-full bg-white shadow-[0_0_0_1px_rgb(0_0_0/0.45)]" />;
  return (
    <div className="group space-y-3">
      {/* As large as there is room, so that a click is where it seems to be. */}
      <div
        ref={box}
        className={`relative mx-auto ${form.readOnly ? "" : "cursor-crosshair"}`}
        style={{ aspectRatio: `${width} / ${height}`, width: `min(100%, ${(60 * width) / height}dvh)` }}
        onClick={form.readOnly ? undefined : (e) => moveTo(e.clientX, e.clientY)}
      >
        <img src={image.file_url} alt={image.alt_text ?? ""} draggable={false} className="size-full rounded-lg bg-surface-secondary ring-1 ring-border" />
        {form.readOnly ? (
          value && <span className={ring} style={{ left: `${left}%`, top: `${top}%` }} children={dot} />
        ) : (
          <span
            ref={marker}
            role="slider"
            tabIndex={0}
            aria-label="Focal point"
            aria-describedby={hint}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={across}
            aria-valuetext={`${across}% from the left, ${down}% from the top`}
            className={`${ring} cursor-grab touch-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus active:cursor-grabbing`}
            style={{ left: `${left}%`, top: `${top}%` }}
            onPointerDown={take}
            onPointerMove={drag}
            onClick={(e) => grip.current.isDragged && e.stopPropagation()} // or else it is meant for the picture
            onKeyDown={press}
          >
            {dot}
          </span>
        )}
      </div>
      {(value || !form.readOnly) && (
        <div>
          <div className="flex min-h-8 items-center justify-between gap-2">
            <p className="text-sm font-medium">Focal point</p>
            {value && !form.readOnly && (
              <Button
                size="sm"
                variant="ghost"
                className="-mr-3"
                onPress={() => {
                  form.setValue(FOCAL_POINT, "");
                  marker.current?.focus({ preventScroll: true }); // the button is about to go
                }}
              >
                Use the middle
              </Button>
            )}
          </div>
          <p id={hint} className="text-sm text-muted">
            {form.readOnly ? "It stays in view wherever the picture is cropped." : "Click on what matters most, and it stays in view wherever the picture is cropped."}
            {!form.readOnly && <span className="sr-only group-has-[[role=slider]:focus-visible]:not-sr-only"> The arrow keys move it, and with Shift in larger steps.</span>}
          </p>
          <div className="mt-3 flex gap-3" aria-hidden="true">
            {Object.entries(SAMPLES).map(([label, ratio]) => (
              <figure key={label} style={{ flex: ratio }}>
                <img
                  src={image.thumb_url || image.file_url}
                  alt=""
                  draggable={false}
                  className="w-full rounded-md bg-surface-secondary object-cover"
                  style={{ aspectRatio: ratio, objectPosition: positionFor(ratio, image, point) }}
                />
                <figcaption className="mt-1 text-xs text-muted">{label}</figcaption>
              </figure>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
