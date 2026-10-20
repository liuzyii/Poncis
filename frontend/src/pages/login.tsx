import { useState, type FormEvent } from "react";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowRight } from "lucide-react";
import { api } from "../lib/api";
import { currentPasswordError, emailError } from "../lib/validation";
import { useWorkspace } from "../lib/store";
import type { User } from "../lib/types";
import { Button, ErrorNotice, Logo } from "../components/ui";
import { EmailField, PasswordField } from "../components/auth-fields";
import "./login.css";
import { loginReturn } from "../lib/login-return";

export function LoginPage() {
  const search = useSearch({ strict: false }) as { returnTo?: string };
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
      const destination = loginReturn(search.returnTo);
      if (destination) void navigate({ href: destination, replace: true });
      else void navigate({ to: "/overview" });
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
    <main className="login-shell">
      <header className="login-page-header">
        <Logo />
      </header>
      <div className="login-content">
        <section className="login-intro" aria-label="粉本漫画翻译工作台">
          <p className="login-kicker">PONCIS WORKSPACE</p>
          <h2>漫画翻译工作台</h2>
          <p className="login-description">从原文标记到翻译校对，让团队在同一页协作。</p>
          <p className="login-workflow"><span>原文标记</span><span>翻译与校对</span><span>团队协作</span></p>
        </section>
        <section className="login-panel" aria-labelledby="login-heading">
          <div className="login-form-content">
            <header className="login-heading">
              <h1 id="login-heading">登录</h1>
            </header>
            <form onSubmit={submit} noValidate>
              <EmailField
                label="邮箱"
                autoComplete="username"
                placeholder="you@example.com"
                required
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                disabled={login.isPending}
              />
              <PasswordField
                label="密码"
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
                variant="primary"
                busy={login.isPending}
                className="login-primary-action"
              >
                进入工作空间
                <ArrowRight size={17} />
              </Button>
            </form>
          </div>
        </section>
      </div>
      <footer className="login-footer">
        <p>账号问题请联系站点管理员。</p>
        <span>粉本 · Poncis</span>
      </footer>
    </main>
  );
}
