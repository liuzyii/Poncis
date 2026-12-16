import { useEffect, useRef, useState, type FormEvent } from "react";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowRight } from "lucide-react";
import { api } from "../lib/api";
import { currentPasswordError, emailError } from "../lib/validation";
import { useWorkspace } from "../lib/store";
import type { User } from "../lib/types";
import { Button, ErrorNotice, Logo } from "../components/ui";
import { EmailField, PasswordField } from "../components/auth-fields";
import loginBook from "../assets/login-jiuzhaigou-book.webp";
import "./login.css";
import { loginReturn } from "../lib/login-return";

const previews = import.meta.glob<string>("../assets/login-{workspace,pages}.webp", {
  eager: true, query: "?url", import: "default",
});
const externalPreviews = import.meta.env.VITE_LOGIN_PREVIEWS === "1";
const workspacePreview = externalPreviews ? "/previews/login-workspace.webp" : previews["../assets/login-workspace.webp"];
const pagesPreview = externalPreviews ? "/previews/login-pages.webp" : previews["../assets/login-pages.webp"];

function LoginPreview() {
  const frame = useRef<HTMLDivElement>(null);
  const [showPages, setShowPages] = useState(false);

  useEffect(() => {
    const element = frame.current;
    if (!element) return;
    const reducedMotion = window.matchMedia?.("(prefers-reduced-motion: reduce)");
    const timer = window.setInterval(() => {
      // Let a turn finish before pausing, so the preview always rests on a full page.
      if (document.hidden || reducedMotion?.matches || !element.offsetWidth ||
          element.matches(":hover") || element.closest(".login-shell")?.matches(":focus-within")) return;
      if ([...element.querySelectorAll("img")].every(image => image.naturalWidth > 0)) {
        setShowPages(value => !value);
      }
    }, 7000);
    return () => window.clearInterval(timer);
  }, []);

  return (
    <section className="login-showcase" aria-labelledby="preview-title">
      <div className="login-showcase-inner">
        <h2 id="preview-title">漫画翻译工作台</h2>
        <p>和团队一起对照原稿，逐句翻译、校对。</p>
        <div ref={frame} className="login-screenshot">
          <img src={workspacePreview} width={1920} height={960} loading="lazy"
            alt="翻译工作台中的原稿标记、译文和校对栏" aria-hidden={showPages} />
          <img src={pagesPreview} width={1920} height={960} loading="lazy"
            alt="按页排列的漫画缩略图和对白条目数" aria-hidden={!showPages} />
        </div>
      </div>
    </section>
  );
}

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
      {workspacePreview && pagesPreview ? <LoginPreview /> : (
        <div className="login-artwork" aria-hidden="true">
          <img src={loginBook} width={1729} height={910} alt="" decoding="async" />
        </div>
      )}
    </main>
  );
}
