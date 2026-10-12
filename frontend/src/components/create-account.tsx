import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../lib/api";
import { useWorkspace } from "../lib/store";
import { emailError, nameError, newPasswordError } from "../lib/validation";
import { EmailField, PasswordField, TextField } from "./auth-fields";
import { Button, Dialog, ErrorNotice, useNotice } from "./ui";

export function CreateAccount({ open, onOpenChange }: {
  open: boolean; onOpenChange: (open: boolean) => void;
}) {
  const [name, setName] = useState(""),
    [email, setEmail] = useState(""),
    [password, setPassword] = useState(""),
    client = useQueryClient(),
    notice = useNotice(),
    userId = useWorkspace(state => state.user?.id);
  const create = useMutation({
    mutationFn: (_actorId: string | undefined) =>
      api("/users", {
        method: "POST",
        body: { name: name.trim(), email: email.trim(), password, admin: false },
      }),
    onSuccess: (_result, actorId) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      void client.invalidateQueries({ queryKey: ["users"] });
      setPassword("");
      onOpenChange(false);
      notice("账号已创建。可以邀请这位伙伴加入团队。");
    },
  });
  useEffect(() => {
    setName("");
    setEmail("");
    setPassword("");
    create.reset();
  }, [userId, open, create.reset]);
  const resetKey = `${userId}:${open}`;
  return (
    <Dialog open={open} onOpenChange={onOpenChange} title="为伙伴创建一个账号">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const valid = e.currentTarget.reportValidity();
          if (open && !create.isPending && !nameError(name) && !emailError(email) && !newPasswordError(password) && valid) {
            create.mutate(useWorkspace.getState().user?.id);
          }
        }}
      >
        <TextField label="显示名称" value={name} onChange={(e) => setName(e.target.value)} resetKey={resetKey} />
        <EmailField label="登录邮箱" value={email} onChange={(e) => setEmail(e.target.value)}
          autoComplete="off" resetKey={resetKey} />
        <PasswordField label="初始密码" value={password} onChange={(e) => setPassword(e.target.value)}
          hint="6 到 16 个字符，支持字母、数字和常见半角符号。" validation={newPasswordError} autoComplete="new-password" resetKey={resetKey} />
        <ErrorNotice error={create.error} />
        <div className="dialog-footer">
          <Button type="submit" busy={create.isPending}>
            创建账号
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
