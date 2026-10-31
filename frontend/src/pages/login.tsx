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
import loginHero from "../assets/login-jiuzhaigou-book.webp";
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
      <div className="login-artwork" aria-hidden="true">
        <img src={loginHero} width={1729} height={910} alt="" decoding="async" />
      </div>
      <div className="login-content">
        <header className="login-page-header">
          <Logo />
        </header>
        <section className="login-panel" aria-labelledby="login-heading">
          <div className="login-form-content">
            <header className="login-heading">
              <h1 id="login-heading">登录</h1>
            </header>
            <form onSubmit={submit} noValidate>
              <EmailField
                label="邮箱"
                autoComplete="username"
                required
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                disabled={login.isPending}
              />
              <PasswordField
                label="密码"
                autoComplete="current-password"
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
                {!login.isPending && <ArrowRight size={18} className="login-action-arrow" aria-hidden="true" />}
              </Button>
            </form>
          </div>
        </section>
        <footer className="login-footer">
          <p>账号问题请联系站点管理员。</p>
        </footer>
      </div>
    </main>
  );
}
