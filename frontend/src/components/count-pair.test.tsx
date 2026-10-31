import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { CountPair } from "./count-pair";

it("announces the pair with its complete description as counts change", () => {
  const { rerender } = render(<CountPair label="校对条目数" value={0} total={8} valueText="已校对 0 条，共 8 条"/>);
  expect(screen.getByRole("group", { name: "校对条目数，已校对 0 条，共 8 条" }).textContent).toBe("08");
  rerender(<CountPair label="校对条目数" value={8} total={8} valueText="已校对 8 条，共 8 条"/>);
  expect(screen.getByRole("group", { name: "校对条目数，已校对 8 条，共 8 条" }).textContent).toBe("88");
  expect(screen.queryByRole("progressbar")).toBeNull();
});

it("distinguishes unavailable counts from zero without inventing progress", () => {
  const { rerender } = render(<CountPair label="页码"/>);
  expect(screen.getByRole("group", { name: "页码，未知，共 未知" }).textContent).toBe("——");
  rerender(<CountPair label="页码" value={0} total={0}/>);
  expect(screen.getByRole("group", { name: "页码，0，共 0" }).textContent).toBe("00");
  rerender(<CountPair label="页码" value={NaN} total={Infinity}/>);
  expect(screen.getByRole("group", { name: "页码，未知，共 未知" }).textContent).toBe("——");
});
