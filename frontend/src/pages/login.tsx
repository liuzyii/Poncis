import { useState, type FormEvent } from "react";
import { useNavigate } from "@tanstack/react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, Feather } from "lucide-react";
import { api } from "../lib/api";
import { currentPasswordError, emailError } from "../lib/validation";
import { useWorkspace } from "../lib/store";
import type { User } from "../lib/types";
import { Button, ErrorNotice, Logo } from "../components/ui";
import { EmailField, PasswordField } from "../components/auth-fields";

export function LoginPage() {
  const [email, setEmail] = useState(""),
    [password, setPassword] = useState(""),
    navigate = useNavigate(),
    client = useQueryClient();
  const login = useMutation({
    mutationFn: () =>
      api<{ user: User }>("/auth/login", {
        method: "POST",
        body: { email: email.trim(), password },
      }),
    onSuccess: ({ user }) => {
      client.clear();
      useWorkspace.getState().setUser(user);
      client.setQueryData(["me"], user);
      void navigate({ to: "/overview" });
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (login.isPending) return;
    const form = e.currentTarget as HTMLFormElement;
    if (!form.reportValidity() || emailError(email) || currentPasswordError(password)) {
      form.querySelector<HTMLInputElement>("input:invalid")?.focus();
      return;
    }
    useWorkspace.getState().reset();
    login.mutate();
  };
  return (
    <div className="login-page">
      <section className="login-art">
        <Logo />
        <div className="login-story">
          <h1>漫画翻译工作台</h1>
        </div>
        <div className="book-illustration" aria-hidden="true">
          <div className="book-spine" />
          <div className="book-cover">
            <div className="book-border">
              <Feather size={55} strokeWidth={0.8} />
              <span>粉 本</span>
              <small>PONCIS</small>
              <div className="book-rule" />
            </div>
          </div>
          <div className="book-shadow" />
        </div>
      </section>
      <section className="login-form-wrap">
        <div className="login-form">
          <div className="login-mobile-brand">
            <Logo />
          </div>
          <h2>登录</h2>
          <form onSubmit={submit} noValidate>
            <EmailField label="邮箱"
                autoComplete="username"
                placeholder="you@example.com"
                required
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                disabled={login.isPending}
              />
            <PasswordField label="密码"
                autoComplete="current-password"
                placeholder="输入你的密码"
                required
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                disabled={login.isPending}
              />
            <ErrorNotice error={login.error} />
            <Button
              type="submit"
              busy={login.isPending}
              className="login-submit"
            >
              进入工作空间
              <ArrowRight size={17} />
            </Button>
          </form>
        </div>
        <footer>粉本 Poncis</footer>
      </section>
    </div>
  );
}
