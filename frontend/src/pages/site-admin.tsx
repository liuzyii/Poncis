import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { KeyRound, Pause, Play, ShieldPlus, UserPlus } from "lucide-react";
import { api, listAll } from "../lib/api";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { useWorkspace } from "../lib/store";
import { newPasswordError } from "../lib/validation";
import type { User } from "../lib/types";
import { SearchField } from "../components/search-field";
import { CreateAccount } from "../components/create-account";
import { PasswordField } from "../components/auth-fields";
import { Badge, Button, Dialog, ErrorNotice, Loading, SectionTitle, Tooltip, useNotice } from "../components/ui";
import { ActionMenu } from "../components/action-menu";
import "./site-admin.css";

export function SiteAdminPage() {
  const user = useWorkspace(state => state.user);
  if (!user?.admin) return <div className="page site-admin-page"><SectionTitle title="站点管理" /><p role="alert">权限不足，仅站点管理员可访问。</p></div>;
  return <AdminAccounts key={user.id} />;
}

export function AdminAccounts() {
  const client = useQueryClient(),
    notice = useNotice(),
    me = useWorkspace((s) => s.user),
    [search, setSearch] = useState(""),
    [creating, setCreating] = useState(false),
    [confirming, setConfirming] = useState<User | null>(null),
    [promoting, setPromoting] = useState<User | null>(null),
    [resetting, setResetting] = useState<User | null>(null);
  const isAdmin = !!me?.admin;
  const { context, isCurrent, isSameActor } = useCommandContext([]);
  const users = useQuery({
    queryKey: ["users", me?.id],
    // Ordinary members never load the site-wide account list.
    queryFn: ({ signal }) => listAll<User>("/users", signal),
    enabled: isAdmin,
  });
  const toggle = useMutation({
    mutationFn: (sent: CommandContext & { target: User }) =>
      api<User>(`/users/${sent.target.id}`, {
        method: "PATCH",
        body: { disabled: !sent.target.disabled },
      }),
    onSuccess: (_account, sent) => {
      // The global account list belongs to the original session.
      if (!isSameActor(sent)) return;
      void client.invalidateQueries({ queryKey: ["users"] });
      if (!isCurrent(sent)) return;
      setConfirming(null);
    },
  });
  const promote = useMutation({
    mutationFn: (sent: CommandContext & { target: User }) => api<User>(`/users/${sent.target.id}`, {
      method: "PATCH", body: { admin: true },
    }),
    onSuccess: (account, sent) => {
      if (!isSameActor(sent)) return;
      void client.invalidateQueries({ queryKey: ["users"] });
      if (!isCurrent(sent)) return;
      setPromoting(null);
      notice(`已将 ${account.name} 设为站点管理员。`);
    },
  });
  const toggleError = toggle.variables && isSameActor(toggle.variables) ? toggle.error : null;
  const promoteError = promote.variables && isSameActor(promote.variables) ? promote.error : null;
  const changing = toggle.isPending || promote.isPending;
  // A new login session must not inherit another identity's open confirmations or stale result.
  useEffect(() => {
    setConfirming(null);
    setPromoting(null);
    setResetting(null);
    setCreating(false);
    toggle.reset();
    promote.reset();
  }, [context.identity, toggle.reset, promote.reset]);
  const needle = search.trim().toLowerCase();
  const visible =
    users.data?.filter((u) =>
      `${u.name} ${u.email}`.toLowerCase().includes(needle),
    ) || [];
  if (!isAdmin) return null;
  return (
    <div className="page site-admin-page">
      <SectionTitle title="站点管理" />
      <div className="list-toolbar site-admin-toolbar">
        <div className="site-admin-tools">
          <Button variant="outline" size="md" onClick={() => setCreating(true)}><UserPlus size={16} />创建账号</Button>
          <span className="muted small">{users.data ? `${visible.length} 个账号` : "账号"}</span>
        </div>
        <SearchField label="搜索账号" value={search} onValueChange={setSearch}/>
      </div>
      <ErrorNotice error={users.error || (!confirming && toggleError)} />
      {users.isPending ? (
        <Loading label="正在读取账号…" />
      ) : visible.length ? (
        <div className="site-accounts" role="table" aria-label="站点账号">
          <div className="site-account-head" role="row">
            <span role="columnheader">账号</span>
            <span role="columnheader">身份</span>
            <span role="columnheader">状态</span>
            <span role="columnheader">操作</span>
          </div>
          {visible.map((u, i) => {
            const isMe = u.id === me?.id;
            return (
              <div className="site-account-row" role="row" key={u.id}>
                <div className="member-person site-account-person" role="cell">
                  <span className={`avatar avatar-tone-${i % 3}`}>
                    {u.name.slice(0, 1)}
                  </span>
                  <div>
                    <strong>
                      {u.name}
                      {isMe && <small>你</small>}
                    </strong>
                    <span>{u.email}</span>
                  </div>
                </div>
                <span className="site-account-kind" role="cell">
                  {u.admin ? "站点管理员" : "普通账号"}
                  {u.is_placeholder && <Badge>占位</Badge>}
                </span>
                <span className="site-account-state" role="cell"><Badge tone={u.disabled ? "neutral" : "green"}>
                  {u.disabled ? "已停用" : "正常"}
                </Badge></span>
                <span className="site-account-actions" role="cell">
                  {u.is_placeholder ? <Tooltip text="归档占位账号不能登录，无需管理登录凭据。"><span tabIndex={0} className="muted small">不可登录</span></Tooltip> : isMe ? (
                    <Link to="/settings" search={{ panel: "account" }} className="button button-ghost button-sm"><KeyRound size={16} aria-hidden="true" />修改我的密码</Link>
                  ) : <>
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={changing}
                      onClick={() => setResetting(u)}
                    >
                      <KeyRound size={13} />
                      重置密码
                    </Button>
                    <ActionMenu label="管理">
                      {close => <>
                        {!u.admin && !u.disabled && <button type="button" role="menuitem" disabled={changing} onClick={() => { close(); promote.reset(); setPromoting(u); }}><ShieldPlus size={14} />提拔为站点管理员</button>}
                        <button type="button" role="menuitem" disabled={changing} onClick={() => { close(); u.disabled ? toggle.mutate({ ...context, target: u }) : (toggle.reset(), setConfirming(u)); }}>
                          {u.disabled ? <Play size={13} /> : <Pause size={13} />}{u.disabled ? "启用账号" : "停用账号"}
                        </button>
                      </>}
                    </ActionMenu>
                  </>}
                </span>
              </div>
            );
          })}
        </div>
      ) : !users.isError && <p className="site-admin-empty">{needle ? "没有找到账号。" : "暂无账号。"}</p>}
      {promoting && <Dialog open
        onOpenChange={(open) => { if (!open && !promote.isPending) setPromoting(null); }}
        title={`提拔 ${promoting.name}`}>
        <div className="site-account-confirm-person">
          <span className="avatar">{promoting.name.slice(0, 1)}</span>
          <div><strong>{promoting.name}</strong><span>{promoting.email}</span></div>
        </div>
        <p className="site-account-confirm-impact">设为站点管理员后，可管理全站账号，在「成员与权限」中调整团队管理员的角色。该账号需重新登录。</p>
        <ErrorNotice error={promoteError} />
        <div className="dialog-footer">
          <Button variant="ghost" size="md" disabled={promote.isPending} onClick={() => setPromoting(null)}>取消</Button>
          <Button variant="outline" size="md" busy={promote.isPending}
            onClick={() => promote.mutate({ ...context, target: promoting })}><ShieldPlus size={16} />确认提拔</Button>
        </div>
      </Dialog>}
      {confirming && (
        <Dialog
          open
          onOpenChange={(o) => {
            if (!o && !toggle.isPending) setConfirming(null);
          }}
          title={`停用 ${confirming.name}`}
        >
          <div className="site-account-confirm-person">
            <span className="avatar">{confirming.name.slice(0, 1)}</span>
            <div><strong>{confirming.name}</strong><span>{confirming.email}</span></div>
          </div>
          <p className="site-account-confirm-impact">停用后该账号将无法登录或继续操作。原文、译文与修改记录会保留，之后可以在这里重新启用。</p>
          <ErrorNotice error={toggleError} />
          <div className="dialog-footer">
            <Button
              variant="ghost"
              size="md"
              disabled={toggle.isPending}
              onClick={() => setConfirming(null)}
            >
              取消
            </Button>
            <Button
              variant="danger"
              size="md"
              busy={toggle.isPending}
              disabled={confirming.id === me?.id || confirming.is_placeholder}
              onClick={() =>
                toggle.mutate({ ...context, target: confirming })
              }
            >
              确认停用
            </Button>
          </div>
        </Dialog>
      )}
      {resetting && (
        <ResetAccountPassword
          user={resetting}
          onClose={() => setResetting(null)}
        />
      )}
      <CreateAccount open={creating} onOpenChange={setCreating} />
    </div>
  );
}

export function ResetAccountPassword({
  user,
  onClose,
}: {
  user: User;
  onClose: () => void;
}) {
  const [password, setPassword] = useState(""),
    client = useQueryClient(),
    notice = useNotice();
  const { context, isCurrent, isSameActor } = useCommandContext([user.id]);
  const reset = useMutation({
    mutationFn: (sent: CommandContext & { targetId: string; password: string }) =>
      api<User>(`/users/${sent.targetId}`, {
        method: "PATCH",
        body: { password: sent.password },
      }),
    onSuccess: (_out, sent) => {
      // The global account list belongs to the original session.
      if (!isSameActor(sent)) return;
      void client.invalidateQueries({ queryKey: ["users"] });
      if (!isCurrent(sent)) return;
      setPassword("");
      notice(`已为 ${user.name} 设置新密码。`);
      onClose();
    },
  });
  const resetError = reset.variables && isSameActor(reset.variables) ? reset.error : null;
  useEffect(() => {
    setPassword("");
    reset.reset();
  }, [user.id, context.identity, reset.reset]);
  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o && !reset.isPending) onClose();
      }}
      title={`重置 ${user.name} 的密码`}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const valid = e.currentTarget.reportValidity();
          if (!reset.isPending && !newPasswordError(password) && valid) reset.mutate({ ...context, targetId: user.id, password });
        }}
      >
        <p className="muted small">
          设置后该账号在所有设备上的登录都会失效，请通过安全渠道把新密码交给本人。
        </p>
        <PasswordField label="新密码" hint="6 到 16 个字符，支持字母、数字和常见半角符号。" value={password}
          onChange={(e) => setPassword(e.target.value)} validation={newPasswordError}
          autoComplete="new-password" disabled={reset.isPending} resetKey={`${context.actorId}:${user.id}`} />
        <ErrorNotice error={resetError} />
        <div className="dialog-footer">
          <Button type="button" variant="ghost" disabled={reset.isPending} onClick={onClose}>取消</Button>
          <Button
            type="submit"
            variant="primary"
            busy={reset.isPending}
          >
            确认重置
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
