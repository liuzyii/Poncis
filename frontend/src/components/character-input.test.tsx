import { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { CharacterInput, CharacterTextarea } from "./character-input";

it.each(["input", "textarea"] as const)("preserves emoji input and validates Unicode characters in a %s", async kind => {
  const submit = vi.fn();
  function Form() {
    const [value, setValue] = useState("");
    const Component = kind === "input" ? CharacterInput : CharacterTextarea;
    return <form onSubmit={event => { event.preventDefault(); if (event.currentTarget.reportValidity()) submit(value); }}>
      <label>名称<Component value={value} maxCharacters={100} characterLabel="名称" aria-label="名称"
        onChange={event => setValue(event.target.value)} /></label><button type="submit">保存</button>
    </form>;
  }
  render(<Form/>);
  const input = screen.getByRole("textbox", { name: "名称" }) as HTMLInputElement | HTMLTextAreaElement;
  expect(input.maxLength).toBe(-1);
  const user = userEvent.setup();
  input.focus();
  const emoji = "🙂".repeat(100);
  await user.paste(emoji);
  expect(input.value).toBe(emoji);
  expect(input.validity.valid).toBe(true);
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(submit).toHaveBeenCalledExactlyOnceWith(emoji);
  fireEvent.change(input, { target: { value: emoji + "中" } });
  expect(input.value).toBe(emoji + "中");
  const error = screen.getByRole("alert");
  expect(error.textContent).toBe("名称最多 100 个字符。");
  expect(input.getAttribute("aria-invalid")).toBe("true");
  expect(input.getAttribute("aria-describedby")).toBe(error.id);
  await user.click(screen.getByRole("button", { name: "保存" }));
  fireEvent.submit(input.closest("form")!);
  expect(submit).toHaveBeenCalledTimes(1);
  fireEvent.change(input, { target: { value: "中".repeat(100) } });
  expect(input.validity.valid).toBe(true);
  expect(screen.queryByRole("alert")).toBeNull();
});
