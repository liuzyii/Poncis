import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../lib/api";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { useWorkspace } from "../lib/store";
import { emailError, nameError, newPasswordError } from "../lib/validation";
import { EmailField, PasswordField, TextField } from "./auth-fields";
import { Button, Dialog, ErrorNotice, useNotice } from "./ui";

type CreateAccountInput = CommandContext & { name: string; email: string; password: string };

export function CreateAccount({ open, onOpenChange }: {
  open: boolean; onOpenChange: (open: boolean) => void;
}) {
  const [name, setName] = useState(""),
    [email, setEmail] = useState(""),
    [password, setPassword] = useState(""),
    client = useQueryClient(),
    notice = useNotice(),
    userId = useWorkspace(state => state.user?.id);
  const { context, isCurrent, isSameActor } = useCommandContext([]);
  const create = useMutation({
    mutationFn: (sent: CreateAccountInput) =>
      api("/users", {
        method: "POST",
        body: { name: sent.name, email: sent.email, password: sent.password, admin: false },
      }),
    onSuccess: (_result, sent) => {
      // The site-wide account list belongs to the original session; refresh it there.
      if (!isSameActor(sent)) return;
      void client.invalidateQueries({ queryKey: ["users"] });
      if (!isCurrent(sent)) return;
      setPassword("");
      onOpenChange(false);
      notice("账号已创建。");
    },
  });
  useEffect(() => {
    setName("");
    setEmail("");
    setPassword("");
    create.reset();
  }, [userId, context.identity, open, create.reset]);
  const resetKey = `${userId}:${context.identity}:${open}`;
  return (
    <Dialog open={open} onOpenChange={value => { if (!create.isPending) onOpenChange(value); }} title="创建账号">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const valid = e.currentTarget.reportValidity();
          if (open && !create.isPending && !nameError(name) && !emailError(email) && !newPasswordError(password) && valid) {
            create.mutate({ ...context, name: name.trim(), email: email.trim(), password });
          }
        }}
      >
        <TextField label="显示名称" value={name} onChange={(e) => setName(e.target.value)} disabled={create.isPending} resetKey={resetKey} />
        <EmailField label="登录邮箱" value={email} onChange={(e) => setEmail(e.target.value)}
          autoComplete="off" disabled={create.isPending} resetKey={resetKey} />
        <PasswordField label="初始密码" value={password} onChange={(e) => setPassword(e.target.value)}
          hint="6 到 16 个字符，支持字母、数字和常见半角符号。" validation={newPasswordError} autoComplete="new-password" disabled={create.isPending} resetKey={resetKey} />
        <ErrorNotice error={create.error} />
        <div className="dialog-footer">
          <Button type="button" variant="ghost" disabled={create.isPending} onClick={() => onOpenChange(false)}>取消</Button>
          <Button type="submit" variant="primary" busy={create.isPending}>
            创建账号
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
