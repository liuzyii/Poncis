import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { Inbox, Plus, UserRound, UsersRound, type LucideIcon } from "lucide-react";
import { api } from "../lib/api";
import { useMe, useMyTeam } from "../lib/queries";
import { useWorkspace } from "../lib/store";
import { confirmPasswordError, currentPasswordError, emailError, nameError, newPasswordError } from "../lib/validation";
import type { ScopeAccess, SettingsPanel, Team, User } from "../lib/types";
import {
  Button,
  Dialog,
  ErrorNotice,
  Field,
  Loading,
  SectionTitle,
  useNotice,
} from "../components/ui";
import { CreateTeamDialog } from "../components/create-team";
import { CharacterInput, CharacterTextarea } from "../components/character-input";
import { MembershipInbox } from "../components/membership-requests";
import { EmailField, PasswordField, TextField } from "../components/auth-fields";
import { useFormDraft } from "../lib/form-drafts";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import "./settings.css";

const teamCapabilities = [
  { label: "查看", permissions: [["project.read", "查看项目"], ["file.read", "查看原稿"]] },
  { label: "编辑", permissions: [["source.edit", "编辑原文"], ["translation.edit", "编辑译文"], ["translation.select", "校对译文"], ["translation.prefill", "自动预填"], ["comment.edit_own", "编辑自己的评论"], ["comment.edit_others", "管理评论"]] },
  { label: "管理", permissions: [["project.create", "新建项目"], ["project.manage", "管理团队与项目"], ["file.edit", "管理原稿"], ["members.manage", "成员与角色"], ["file.export", "导出项目"]] },
];

function TeamAccessSummary({ access }: { access: ScopeAccess }) {
  const groups = teamCapabilities.map(group => ({
    label: group.label,
    permissions: group.permissions.filter(([key]) => access.permissions.includes(key)).map(([, label]) => label),
  })).filter(group => group.permissions.length > 0);
  const status = access.membership ? access.membership.active ? "在团队中" : "已停用" : "管理员访问";
  return <section className="team-access" aria-label="我的权限">
    <div className="team-access-heading"><h3>我的权限</h3><span className="team-access-status">{status}</span></div>
    {groups.length ? <dl className="team-access-list">{groups.map(group => <div key={group.label} className="team-access-group">
      <dt>{group.label}</dt><dd>{group.permissions.map(label => <span key={label}>{label}</span>)}</dd>
    </div>)}</dl> : <p className="team-access-empty">暂无团队权限</p>}
  </section>;
}

export function SettingsPage() {
  const search = useSearch({ strict: false }) as { panel?: SettingsPanel };
  const requestedPanel = search.panel === "team" || search.panel === "requests" ? search.panel : "account";
  const navigate = useNavigate();
  const me = useMe(),
    team = useMyTeam(),
    [teamOpen, setTeamOpen] = useState(false);
  const teamId = team.data?.id || "";
  const access = useQuery({
    queryKey: ["access", "teams", teamId],
    queryFn: () => api<ScopeAccess>(`/teams/${teamId}/access`),
    enabled: !!teamId,
  });
  const panels: [SettingsPanel, string, LucideIcon][] = [
    ["account", "账号", UserRound],
    ["team", "当前团队", UsersRound],
    ["requests", "加入与邀请", Inbox],
  ];
  const activePanel = requestedPanel;
  if (me.isPending) return <Loading />;
  return (
    <div className="page settings-page">
      <SectionTitle title="设置" />
      <div className="settings-layout">
        <nav className="settings-menu" aria-label="设置分类">
          {panels.map(([key, label, Icon]) => (
            <button
              key={key}
              aria-current={activePanel === key ? "true" : undefined}
              className={activePanel === key ? "active" : ""}
              onClick={() => void navigate({ to: "/settings", search: { panel: key } })}
            >
              <Icon size={16} aria-hidden="true" />
              {label}
            </button>
          ))}
        </nav>
        <div className="settings-body">
          {activePanel === "account" && <AccountSettings />}
          {activePanel === "team" && (
            <>
              {team.isPending || (teamId && access.isPending) ? (
                <Loading label="正在读取团队资料…" />
              ) : team.data && access.data ? (
                /* Remount per team so no panel keeps a previous team's form state. */
                <TeamSettings
                  key={team.data.id}
                  team={team.data}
                  access={access.data}
                />
              ) : (
                <section className="settings-section settings-team-empty"><h2>当前团队</h2><p className="muted">当前账号还没有加入任何团队。</p></section>
              )}
              <ErrorNotice error={access.error} />
              <div className="settings-team-actions">
                <Button variant="outline" onClick={()=>setTeamOpen(true)}><Plus size={15}/>新建团队</Button>
              </div>
              <CreateTeamDialog open={teamOpen} onOpenChange={setTeamOpen} />
            </>
          )}
          {activePanel === "requests" && <MembershipInbox />}
        </div>
      </div>
    </div>
  );
}

export function AccountSettings() {
  const user = useWorkspace((s) => s.user),
    setUser = useWorkspace((s) => s.setUser),
    client = useQueryClient(),
    navigate = useNavigate(),
    notice = useNotice(),
    [emailCurrent, setEmailCurrent] = useState(""),
    [current, setCurrent] = useState(""),
    [password, setPassword] = useState(""),
    [repeat, setRepeat] = useState("");
  const { context, isCurrent, isSameActor } = useCommandContext(["account-profile"]);
  const { value: form, setValue: setForm, dirty, accept, reset, beginSave } = useFormDraft(`account:${user?.id || ""}:profile`, { name: user?.name || "", email: user?.email || "" });
  const { name, email } = form;
  const emailChanged =
    email.trim().toLowerCase() !== (user?.email || "").toLowerCase();
  const profile = useMutation({
    mutationFn: (sent: CommandContext & { form: typeof form; currentPassword?: string;acceptReceipt:typeof accept;endSave:()=>void }) =>
      api<User>("/me", {
        method: "PATCH",
        body: {
          name: sent.form.name.trim(),
          email: sent.form.email.trim(),
          // Only the login address changes here; the backend proves it with the current password.
          ...(sent.currentPassword !== undefined ? { current_password: sent.currentPassword } : {}),
        },
      }),
    onSuccess: (updated, sent) => {
      if(!isSameActor(sent))return;
      sent.acceptReceipt({ name: updated.name, email: updated.email }, sent.form);
      client.setQueryData(["me"], updated);
      setUser(updated);
      if(isCurrent(sent)){setEmailCurrent(value=>value===sent.currentPassword?"":value);notice("账号资料已更新。");}
    },
    onSettled: (_out,_error,sent)=>sent.endSave(),
  });
  const change = useMutation({
    mutationFn: (_sent: CommandContext) =>
      api("/me/password", {
        method: "POST",
        body: { current_password: current, password },
      }),
    onSuccess: async (_result, sent) => {
      if (!isSameActor(sent)) return;
      // Every session of this account is revoked, so clear local state and sign in again.
      useWorkspace.getState().reset();
      client.clear();
      await navigate({ to: "/login", replace: true });
    },
  });
  useEffect(() => {
    setEmailCurrent("");
    setCurrent("");
    setPassword("");
    setRepeat("");
    profile.reset();
    change.reset();
  }, [user?.id, profile.reset, change.reset]);
  return (
    <div className="settings-section">
      <h2>账号</h2>
      <section className="invite-identity settings-account-identity" aria-label="账号 ID">
        <div><h3>账号 ID</h3><p>供管理员邀请你加入团队。</p></div>
        <div className="invite-identity-actions">
          <code className="account-id">{user?.id || "—"}</code>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={!user?.id}
            onClick={async () => {
              const id = user?.id;
              if (!id) return;
              try {
                await navigator.clipboard.writeText(id);
                if (useWorkspace.getState().user?.id === id) notice("账号 ID 已复制。");
              } catch {
                if (useWorkspace.getState().user?.id === id) notice("复制失败，请手动选择账号 ID。");
              }
            }}
          >
            复制 ID
          </Button>
        </div>
      </section>
      <form
        className="settings-form"
        onSubmit={(e) => {
          e.preventDefault();
          const valid = e.currentTarget.reportValidity();
          if (!valid || nameError(name) || emailError(email) || (emailChanged && currentPasswordError(emailCurrent))) return;
          if (user && dirty && !profile.isPending && !change.isPending) profile.mutate({ ...context, form: { ...form }, acceptReceipt:accept, endSave:beginSave(), ...(emailChanged ? { currentPassword: emailCurrent } : {}) });
        }}
      >
        <h3>个人资料</h3>
        <TextField label="显示名称" value={name} onChange={(e) => setForm({ ...form, name: e.target.value })} resetKey={user?.id} />
        <EmailField label="登录邮箱"
          value={email} onChange={(e) => setForm({ ...form, email: e.target.value })} maxLength={254} autoComplete="off" resetKey={user?.id} />
        {emailChanged && (
          <PasswordField label="当前密码" hint="修改登录邮箱需确认当前密码。"
            value={emailCurrent} onChange={(e) => setEmailCurrent(e.target.value)} autoComplete="current-password" resetKey={user?.id} />
        )}
        <ErrorNotice error={profile.error} />
        <div className="settings-actions">
          <Button
            type="submit"
            size="md"
            variant={dirty ? "primary" : "outline"}
            busy={profile.isPending}
            disabled={change.isPending || !dirty || !name.trim() || !email.trim() || (emailChanged && !emailCurrent)}
          >
            保存资料
          </Button>
          {dirty && <Button type="button" variant="ghost" size="md" disabled={profile.isPending} onClick={() => { reset(); setEmailCurrent(""); profile.reset(); }}>撤销修改</Button>}
        </div>
      </form>
      <form
        className="settings-form"
        onSubmit={(e) => {
          e.preventDefault();
          const valid = e.currentTarget.reportValidity();
          if (!valid || currentPasswordError(current) || newPasswordError(password) || confirmPasswordError(repeat, password)) return;
          if (user && !change.isPending && !profile.isPending) change.mutate(context);
        }}
      >
        <h3>修改密码</h3>
        <p className="muted small">
          修改成功后本账号在所有设备上的登录都会失效，需要用新密码重新登录。
        </p>
        <PasswordField label="当前密码" value={current} onChange={(e) => setCurrent(e.target.value)}
          autoComplete="current-password" resetKey={user?.id} />
        <div className="form-row">
          <PasswordField label="新密码" hint="6 到 16 个字符，支持英文字母、数字和半角符号。" value={password} onChange={(e) => setPassword(e.target.value)}
            validation={newPasswordError} autoComplete="new-password" resetKey={user?.id} />
          <PasswordField label="再输入一次" value={repeat} onChange={(e) => setRepeat(e.target.value)}
            validation={(value) => confirmPasswordError(value, password)} autoComplete="new-password" resetKey={user?.id} />
        </div>
        <ErrorNotice error={change.error} />
        <div className="settings-actions">
          <Button
            type="submit"
            size="md"
            variant="outline"
            busy={change.isPending}
            disabled={profile.isPending || !current || !password || !repeat}
          >
            修改密码并重新登录
          </Button>
        </div>
      </form>
    </div>
  );
}

export function TeamSettings({
  team,
  access,
}: {
  team: Team;
  access: ScopeAccess;
}) {
  const client = useQueryClient(),
    notice = useNotice(),
    [leaving, setLeaving] = useState(false);
  const { context, isCurrent, isSameActor } = useCommandContext([team.id]);
  const {value:form,setValue:setForm,dirty,accept,reset,beginSave}=useFormDraft(`team:${team.id}:metadata`,{name:team.name,description:team.description,join_policy:team.join_policy,version:team.version});
  const {name,description,join_policy,version:baseVersion}=form;
  const editable = access.permissions.includes("project.manage"),
    stale = team.version > baseVersion;
  const save = useMutation({
    mutationFn: (sent:CommandContext&{targetTeamId:string;form:typeof form;acceptReceipt:typeof accept;endSave:()=>void}) =>
      api<Team>(`/teams/${sent.targetTeamId}`, {
        method: "PATCH",
        body: { name:sent.form.name, description:sent.form.description, join_policy:sent.form.join_policy, expected_version:sent.form.version },
      }),
    onSuccess: async (updated,sent) => {
      if(!isSameActor(sent))return;
      sent.acceptReceipt({name:updated.name,description:updated.description,join_policy:updated.join_policy,version:updated.version},sent.form);
      client.setQueryData(["my-team",sent.targetTeamId],updated);
      await client.invalidateQueries({ queryKey: ["my-team"] });
      await client.invalidateQueries({ queryKey: ["teams"] });
      if(isCurrent(sent))notice("团队资料已保存。");
    },
    onSettled: (_out,_error,sent)=>sent.endSave(),
  });
  const loadLatest = () => {
    reset();
    save.reset();
  };
  return (
    <div className="settings-section">
      <h2>当前团队</h2>
      {!editable && <p className="muted settings-permission-note">只有具备团队管理权限的成员可以修改团队资料。</p>}
      <form
        className="settings-form"
        onSubmit={(e) => {
          e.preventDefault();
          if(editable&&dirty&&!stale&&!save.isPending&&name.trim()&&e.currentTarget.reportValidity())save.mutate({...context,targetTeamId:team.id,form:{...form},acceptReceipt:accept,endSave:beginSave()});
        }}
      >
        <Field label="团队名称">
          <CharacterInput
            value={name}
            onChange={(e) => setForm({...form,name:e.target.value})}
            required
            maxCharacters={200}
            characterLabel="团队名称"
            disabled={!editable||save.isPending}
          />
        </Field>
        <Field label="团队说明（选填）">
          <CharacterTextarea
            value={description}
            onChange={(e) => setForm({...form,description:e.target.value})}
            maxCharacters={10000}
            characterLabel="团队说明"
            rows={3}
            disabled={!editable||save.isPending}
          />
        </Field>
        <div className="join-policy">
          <h3>加入方式</h3>
          <div className="join-policy-row" role="radiogroup" aria-label="加入方式">
            {([
              ["closed", "仅限邀请", "由管理员邀请成员"],
              ["approval", "需要审批", "提交申请，管理员批准后以读者身份加入"],
              ["open", "直接加入", "无需审批，加入后为读者"],
            ] as const).map(([policy, title, description]) => <label key={policy} className="join-policy-option" data-selected={join_policy===policy} data-disabled={!editable||save.isPending}>
              <input type="radio" name={`join-policy-${team.id}`} checked={join_policy===policy} disabled={!editable||save.isPending}
                onChange={() => setForm({...form,join_policy:policy})} />
              <span><strong>{title}</strong><small>{description}</small></span>
            </label>)}
          </div>
        </div>
        {stale && (
          <div className="conflict-notice" role="alert">
            <strong>团队资料已被其他人修改</strong>
            <p>你正在编辑的内容仍然保留；载入最新资料会放弃当前修改。</p>
            <Button
              size="sm"
              variant="outline"
              disabled={save.isPending}
              onClick={loadLatest}
            >
              载入最新设置
            </Button>
          </div>
        )}
        <ErrorNotice error={save.error} />
        <div className="settings-actions">
          <Button
            type="submit"
            size="md"
            variant={dirty ? "primary" : "outline"}
            busy={save.isPending}
            disabled={!editable || !dirty || !name.trim() || stale}
          >
            保存团队资料
          </Button>
          {dirty && <Button type="button" variant="ghost" size="md" disabled={save.isPending} onClick={loadLatest}>撤销修改</Button>}
        </div>
      </form>
      <TeamAccessSummary access={access} />
      {access.membership?.active && (
        <div className="settings-danger">
          <h3>退出团队</h3>
          <p className="muted small">
            退出后你在这个团队及其各话中的成员权限会被停用；已填写的原文、译文和修改记录都会保留。
          </p>
          <Button variant="outline" onClick={() => setLeaving(true)}>
            退出「{team.name}」
          </Button>
        </div>
      )}
      {leaving && access.membership && (
        <LeaveGroupDialog
          kind="teams"
          id={team.id}
          membershipVersion={access.membership.version}
          onClose={() => setLeaving(false)}
          onLeft={() => {
            setLeaving(false);
            void client.invalidateQueries({ queryKey: ["teams"] });
            void client.invalidateQueries({ queryKey: ["me", "team"] });
            void client.invalidateQueries({ queryKey: ["my-team"] });
          }}
        />
      )}
    </div>
  );
}

export function LeaveGroupDialog({
  kind,
  id,
  membershipVersion,
  onClose,
  onLeft,
}: {
  kind: "teams" | "projects";
  id: string;
  membershipVersion: number;
  onClose: () => void;
  onLeft: () => void;
}) {
  const notice = useNotice(),client = useQueryClient(),{context,isCurrent,isSameActor}=useCommandContext([kind,id]);
  const leave = useMutation({
    mutationFn: (_sent:CommandContext) =>
      api(`/${kind}/${id}/leave`, {
        method: "POST",
        body: { expected_version: membershipVersion },
      }),
    onSuccess: (_out,sent) => {
      // Leaving changes which projects this account can see.
      if(!isSameActor(sent))return;
      void client.invalidateQueries({ queryKey: ["recent-projects"] });
      if(!isCurrent(sent))return;
      onLeft();
      notice(kind === "teams" ? "已退出该团队。" : "已退出该项目。");
    },
  });
  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o&&!leave.isPending) onClose();
      }}
      title={kind === "teams" ? "退出团队" : "退出项目"}
    >
      <p>
        {kind === "teams"
          ? "退出后你在这个团队及其各话中的成员权限会被停用。"
          : "退出后你在这个项目中的成员权限会被停用。"}
        已填写的原文、译文与修改记录都会保留，之后可以请管理员重新加入。
      </p>
      <ErrorNotice error={leave.error} />
      <div className="dialog-footer">
        <Button variant="ghost" onClick={onClose} disabled={leave.isPending}>
          取消
        </Button>
        <Button
          variant="danger"
          busy={leave.isPending}
          onClick={() => leave.mutate(context)}
        >
          确认退出
        </Button>
      </div>
    </Dialog>
  );
}

export function DeleteRoleDialog({
  roleId,
  name,
  version,
  onClose,
  onDeleted,
}: {
  roleId: string;
  name: string;
  version: number;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const notice = useNotice(),{context,isCurrent}=useCommandContext([roleId]);
  const remove = useMutation({
    mutationFn: (_sent:CommandContext) =>
      api(`/roles/${roleId}`, {
        method: "DELETE",
        body: { expected_version: version },
      }),
    onSuccess: (_out,sent) => {
      if(!isCurrent(sent))return;
      onDeleted();
      notice(`角色「${name}」已删除。`);
    },
  });
  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o&&!remove.isPending) onClose();
      }}
      title={`删除角色 ${name}`}
    >
      <p>删除后无法恢复。仍在使用的角色需要先把成员改派到其他角色。</p>
      <ErrorNotice error={remove.error} />
      <div className="dialog-footer">
        <Button variant="ghost" onClick={onClose} disabled={remove.isPending}>
          取消
        </Button>
        <Button
          variant="danger"
          busy={remove.isPending}
          onClick={() => remove.mutate(context)}
        >
          确认删除
        </Button>
      </div>
    </Dialog>
  );
}
