import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useWorkspace } from "../lib/store";
import type { User } from "../lib/types";
import { LoginPage } from "./login";

const routing = vi.hoisted(() => ({ navigate: vi.fn() }));
vi.mock("@tanstack/react-router", () => ({ useNavigate: () => routing.navigate, useSearch: () => ({}) }));
beforeEach(() => { localStorage.clear(); useWorkspace.getState().reset(); routing.navigate.mockReset(); });
afterEach(() => vi.restoreAllMocks());

function setup({ email = "reader@example.invalid", password = "isolated-test-password", submit = true } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  client.setQueryData(["projects", "previous-team"], [{ id: "old" }]);
  render(<QueryClientProvider client={client}><LoginPage /></QueryClientProvider>);
  fireEvent.change(screen.getByLabelText("邮箱"), { target: { value: email } });
  fireEvent.change(screen.getByLabelText("密码"), { target: { value: password } });
  if (submit) fireEvent.submit(screen.getByLabelText("邮箱").closest("form")!);
  return client;
}

it("opens the team overview after authenticating and clears the prior account's query data", async () => {
  const user: User = { id: "reader", name: "读者", email: "reader@example.invalid", admin: false, disabled: false, is_placeholder: false };
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ user })));
  const client = setup();
  await waitFor(() => expect(routing.navigate).toHaveBeenCalledExactlyOnceWith({ to: "/overview" }));
  expect(useWorkspace.getState().user).toEqual(user);
  expect(client.getQueryData(["me"])).toEqual(user);
  expect(client.getQueryData(["projects", "previous-team"])).toBeUndefined();
  expect(fetch.mock.calls[0][0]).toBe("/api/auth/login");
  expect(fetch.mock.calls[0][1]?.method).toBe("POST");
});

it.each(["", "invalid", "reader@", "reader..name@example.com", "\u00a0reader@example.com\u00a0"])("blocks invalid sign-in email %j before requesting authentication", (email) => {
  const fetch = vi.spyOn(globalThis, "fetch");
  setup({ email });
  expect(fetch).not.toHaveBeenCalled();
  const input = screen.getByLabelText("邮箱") as HTMLInputElement;
  expect(input.getAttribute("aria-invalid")).toBe("true");
  expect(document.activeElement).toBe(input);
});

it("requires a password before submitting", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  setup({ password: "" });
  expect(fetch).not.toHaveBeenCalled();
  expect(screen.getByText("请输入密码。")).toBeTruthy();
});

it("can reveal the password without submitting the login form", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  setup({ submit: false });
  const input = screen.getByLabelText("密码") as HTMLInputElement;
  expect(input.type).toBe("password");
  fireEvent.click(screen.getByRole("button", { name: "显示密码" }));
  expect(input.type).toBe("text");
  fireEvent.click(screen.getByRole("button", { name: "隐藏密码" }));
  expect(input.type).toBe("password");
  expect(fetch).not.toHaveBeenCalled();
});

it("preserves a legacy password and its surrounding spaces without imposing the new-password policy", async () => {
  const user: User = { id: "reader", name: "读者", email: "reader@example.invalid", admin: false, disabled: false, is_placeholder: false };
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ user })));
  setup({ email: " reader@example.invalid ", password: " old " });
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ email: "reader@example.invalid", password: " old " });
});

it("keeps failed sign-in on the login form without navigating to a team", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ error: { code: "unauthorized", message: "Invalid email or password" } }), { status: 401 }));
  setup();
  await screen.findByText("邮箱或密码不正确。");
  expect(screen.queryByText("登录已过期，请重新登录。")).toBeNull();
  expect(routing.navigate).not.toHaveBeenCalled();
  expect(useWorkspace.getState().user).toBeNull();
});
it("does not admit another login while the first response is pending",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(()=>{}));
 setup();
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 const form=screen.getByLabelText("邮箱").closest("form")!;
 fireEvent.submit(form);fireEvent.submit(form);
 await Promise.resolve();
 expect(fetch).toHaveBeenCalledOnce();
});
