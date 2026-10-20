import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { Marker } from "./marker";
import type { Source } from "../lib/types";

const source: Source = { id: "source", page_id: "file", raw: "原文", order: 1, x: 0.5, y: 0.5, position_type: "inside" };
beforeEach(() => {
  class TestPointerEvent extends MouseEvent {
    pointerId: number;
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerId = init.pointerId ?? 1; }
  }
  vi.stubGlobal("PointerEvent", TestPointerEvent);
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ x: 100, y: 100, left: 100, top: 100, right: 500, bottom: 900, width: 400, height: 800, toJSON: () => ({}) });
});
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });
function show(onMove = vi.fn(async () => {}), editable = true) {
  render(<div className="image-sheet"><Marker source={source} number={1} selected={false} editable={editable} onMove={onMove} onSelect={vi.fn()}/></div>);
  const button = screen.getByRole("button", { name: "定位第 1 条原文" });
  button.setPointerCapture = vi.fn();
  return { button, onMove };
}
it("keeps the badge-to-anchor offset while dragging and saves image-relative coordinates", async () => {
  const { button, onMove } = show();
  // The pointer starts above the saved anchor (300, 500), on the raised badge.
  fireEvent.pointerDown(button, { clientX: 300, clientY: 480, pointerId: 1, button: 0 });
  fireEvent.pointerMove(button, { clientX: 340, clientY: 520, pointerId: 1 });
  expect(button.style.left).toBe("60%");
  expect(Number.parseFloat(button.style.top)).toBeCloseTo(55);
  fireEvent.pointerUp(button, { clientX: 340, clientY: 520, pointerId: 1 });
  await waitFor(() => expect(onMove).toHaveBeenCalledWith(0.6, 0.55));
});
it("clamps an off-page drag and restores the original position after a failed save", async () => {
  const onMove = vi.fn(async () => { throw new Error("409"); });
  const { button } = show(onMove);
  fireEvent.pointerDown(button, { clientX: 300, clientY: 480, pointerId: 1, button: 0 });
  fireEvent.pointerUp(button, { clientX: 1100, clientY: -320, pointerId: 1 });
  await waitFor(() => expect(onMove).toHaveBeenCalledWith(1, 0));
  await waitFor(() => expect(button.style.top).toBe("50%"));
  expect(button.style.left).toBe("50%");
});
it("does not write on a click or cancelled gesture", () => {
  const { button, onMove } = show();
  fireEvent.pointerDown(button, { clientX: 300, clientY: 480, pointerId: 1, button: 0 });
  fireEvent.pointerUp(button, { clientX: 301, clientY: 481, pointerId: 1 });
  fireEvent.pointerDown(button, { clientX: 300, clientY: 480, pointerId: 1, button: 0 });
  fireEvent.pointerMove(button, { clientX: 340, clientY: 520, pointerId: 1 });
  fireEvent.pointerCancel(button, { pointerId: 1 });
  expect(button.style.top).toBe("50%");
  expect(onMove).not.toHaveBeenCalled();
});
it("does not move a read-only marker", () => {
  const { button, onMove } = show(undefined, false);
  fireEvent.pointerDown(button, { clientX: 300, clientY: 480, pointerId: 1, button: 0 });
  fireEvent.pointerMove(button, { clientX: 340, clientY: 520, pointerId: 1 });
  fireEvent.pointerUp(button, { clientX: 340, clientY: 520, pointerId: 1 });
  expect(button.style.top).toBe("50%");
  expect(onMove).not.toHaveBeenCalled();
});

it("writes four decimal coordinates for a drag on an uneven image size", async () => {
  vi.mocked(Element.prototype.getBoundingClientRect).mockReturnValue({ x: 100, y: 100, left: 100, top: 100, right: 433, bottom: 877, width: 333, height: 777, toJSON: () => ({}) });
  const { button, onMove } = show();
  fireEvent.pointerDown(button, { clientX: 300, clientY: 480, pointerId: 1, button: 0 });
  fireEvent.pointerUp(button, { clientX: 343, clientY: 538, pointerId: 1 });
  await waitFor(() => expect(onMove).toHaveBeenCalledWith(.6291, .5746));
});
