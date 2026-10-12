import { useState } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { EmailField, PasswordField } from "./auth-fields";
import { newPasswordError } from "../lib/validation";

it("keeps the password masked by default and toggles with an accessible non-submit button", async () => {
  const submit = vi.fn(event => event.preventDefault());
  render(<form onSubmit={submit}><PasswordField label="密码" value="unchanged-pass" readOnly autoComplete="current-password" /></form>);
  const input = screen.getByLabelText("密码") as HTMLInputElement;
  expect(input.type).toBe("password");
  expect(input.autocomplete).toBe("current-password");
  const eye = screen.getByRole("button", { name: "显示密码" });
  expect(eye.getAttribute("aria-controls")).toBe(input.id);
  eye.focus();
  await userEvent.keyboard("{Enter}");
  expect(input.type).toBe("text");
  expect(input.value).toBe("unchanged-pass");
  expect(screen.getByRole("button", { name: "隐藏密码" }).getAttribute("aria-pressed")).toBe("true");
  await userEvent.keyboard(" ");
  expect(input.type).toBe("password");
  expect(submit).not.toHaveBeenCalled();
});

it("remasks a cleared password and an input moving to a new account", () => {
  const { rerender } = render(<PasswordField label="密码" value="first-password" readOnly resetKey="first" />);
  fireEvent.click(screen.getByRole("button", { name: "显示密码" }));
  rerender(<PasswordField label="密码" value="second-password" readOnly resetKey="second" />);
  expect((screen.getByLabelText("密码") as HTMLInputElement).type).toBe("password");
  fireEvent.click(screen.getByRole("button", { name: "显示密码" }));
  rerender(<PasswordField label="密码" value="" readOnly resetKey="second" />);
  expect((screen.getByLabelText("密码") as HTMLInputElement).type).toBe("password");
});

it("shows a linked inline email error on blur and removes it as the value becomes valid", () => {
  function Form() {
    const [value, setValue] = useState("invalid@");
    return <EmailField label="邮箱" hint="用于登录" value={value} onChange={event => setValue(event.target.value)} />;
  }
  render(<Form />);
  const input = screen.getByLabelText("邮箱") as HTMLInputElement;
  expect(screen.queryByText("请输入有效的邮箱地址。")).toBeNull();
  fireEvent.blur(input);
  const error = screen.getByText("请输入有效的邮箱地址。");
  expect(input.getAttribute("aria-invalid")).toBe("true");
  expect(input.getAttribute("aria-describedby")?.split(" ")).toContain(error.id);
  expect(input.validity.valid).toBe(false);
  fireEvent.change(input, { target: { value: "reader+tag@example.com" } });
  expect(screen.queryByText("请输入有效的邮箱地址。")).toBeNull();
  expect(input.getAttribute("aria-invalid")).toBeNull();
  expect(input.validity.valid).toBe(true);
});

it("reports required fields when submitting without exposing the browser validation bubble", () => {
  render(<EmailField label="邮箱" value="" onChange={() => {}} />);
  const input = screen.getByLabelText("邮箱") as HTMLInputElement;
  act(() => { expect(input.reportValidity()).toBe(false); });
  expect(screen.getByText("请输入邮箱。")).toBeTruthy();
});

it("explains nonbreaking spaces that native email validation does not remove", () => {
  render(<EmailField label="邮箱" value={"\u00a0reader@example.com\u00a0"} onChange={() => {}} />);
  const input = screen.getByLabelText("邮箱") as HTMLInputElement;
  act(() => { expect(input.reportValidity()).toBe(false); });
  expect(screen.getByText("请去掉邮箱地址前后的空格。")).toBeTruthy();
  expect(input.getAttribute("aria-invalid")).toBe("true");
});

it("rejects emoji and accepts letters, numbers and half-width symbols", () => {
  function Form() {
    const [value, setValue] = useState("🙂".repeat(6));
    return <PasswordField label="新密码" value={value} validation={newPasswordError} onChange={event => setValue(event.target.value)} />;
  }
  render(<Form />);
  const input = screen.getByLabelText("新密码") as HTMLInputElement;
  fireEvent.blur(input);
  expect(screen.getByText("密码只允许英文字母、数字和常见半角符号，不含空格。")).toBeTruthy();
  fireEvent.change(input, { target: { value: "Safe&pass123!" } });
  expect(input.validity.valid).toBe(true);
  expect(input.maxLength).toBe(-1);
});
