import { useEffect, useId, useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Plus,
  UserPlus,
  Pencil,
  Trash2,
  LogOut,
} from "lucide-react";
import { api, ApiError, listAll } from "../lib/api";
import { SearchField } from "../components/search-field";
import { CharacterInput } from "../components/character-input";
import { Select } from "../components/select";
import { useCollaboration, useProject, useProjects, useTeams } from "../lib/queries";
import { useWorkspace } from "../lib/store";
import type { MemberProfile, Membership, ProjectContributor, Role, ScopeAccess } from "../lib/types";
import {
  Badge,
  Button,
  Dialog,
  Empty,
  ErrorNotice,
  Field,
  Loading,
  SectionTitle,
  Tooltip,
} from "../components/ui";
import { InvitationForm, ScopeRequestsPanel } from "../components/membership-requests";
import { DeleteRoleDialog, LeaveGroupDialog } from "./settings";
import { assignableRoles } from "../lib/roles";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import "./members.css";

const permissionLabels: Record<string, string> = {
  "project.read": "查看项目",
  "project.manage": "管理项目",
  "members.manage": "管理成员",
  "file.read": "查看原稿",
  "file.edit": "管理文件",
  "source.edit": "编辑原文",
  "translation.edit": "编辑译文",
  "comment.edit_own": "编辑自己的备注",
  "comment.edit_others": "编辑他人的备注",
  "translation.select": "校对译文",
  "translation.prefill": "预填译文",
  "file.export": "导出文件",
  "project.create": "创建项目",
};
export function MembersPage() {
  const tabsId = useId();
  const projects = useProjects(),
    teams = useTeams(),
    [choice, setChoice] = useState(""),
    [kind, setKind] = useState<"projects" | "teams">("teams"),
    [tab, setTab] = useState("members"),
    [search, setSearch] = useState(""),
    [adding, setAdding] = useState(false),
    [newRole, setNewRole] = useState(false),
    [removing, setRemoving] = useState<Membership | null>(null),
    [roleChange, setRoleChange] = useState<{ member: Membership; role: Role } | null>(null),
    [editingRole, setEditingRole] = useState<Role | null>(null),
    [deletingRole, setDeletingRole] = useState<Role | null>(null),
    [leaving, setLeaving] = useState(false),
    user = useWorkspace((s) => s.user),
    client = useQueryClient();
  const activeTeam=useWorkspace(s=>s.activeTeamId);
  useEffect(()=>setChoice(""),[activeTeam]);
  const options = kind === "projects" ? projects.data : teams.data?.filter(t=>t.id===activeTeam),
    id = (options?.some(o=>o.id===choice)?choice:options?.[0]?.id) || "",
    project = useProject(kind === "projects" ? id : "");
  useCollaboration(kind === "projects" ? id : "");
  const contributors = useQuery({
    queryKey: ["contributors", id],
    queryFn: ({ signal }) => api<ProjectContributor[]>(`/projects/${id}/contributors`, { signal }),
    enabled: kind === "projects" && !!id,
  });
  const members = useQuery({
      queryKey: ["members", kind, id],
      queryFn: () => listAll<Membership>(`/${kind}/${id}/members`),
      enabled: !!id,
    }),
    roles = useQuery({
      queryKey: ["roles", kind, id],
      queryFn: () => api<Role[]>(`/${kind}/${id}/roles`),
      enabled: !!id,
    }),
    // Scoped names and the real effective permissions; neither exposes another team's accounts.
    profiles = useQuery({
      queryKey: ["member-profiles", kind, id],
      queryFn: () => api<MemberProfile[]>(`/${kind}/${id}/member-profiles`),
      enabled: !!id,
    }),
    access = useQuery({
      queryKey: ["access", kind, id],
      queryFn: () => api<ScopeAccess>(`/${kind}/${id}/access`),
      enabled: !!id,
    });
  const nameOf = (userId: string, fallback: string) =>
    profiles.data?.find((p) => p.id === userId)?.name ||
    (userId === user?.id ? user?.name : "") ||
    fallback;
  const ownRole = roles.data?.find(
      (r) =>
        r.id ===
        members.data?.find((m) => m.user_id === user?.id && m.active)?.role_id,
    ),
    allowed =
      access.data?.permissions ||
      (user?.admin
        ? kind === "projects"
          ? Object.keys(permissionLabels).filter(
              (p) =>
                ![
                  "project.create",
                ].includes(p),
            )
          : Object.keys(permissionLabels)
        : kind === "projects"
          ? project.data?.permissions || []
          : ownRole?.permissions || []),
    can = !!user?.admin || allowed.includes("members.manage"),
    // The effective level includes team-to-project inheritance; never guess it from a local role.
    level = user?.admin ? 1000 : (access.data?.management_level ?? ownRole?.management_level ?? 0),
    myMembership = access.data?.membership;
  const { context, isCurrent, isSameActor } = useCommandContext([kind, id]);
  const update = useMutation({
    mutationFn: (sent: CommandContext & { member: Membership; roleId: string; active: boolean; kind: "teams" | "projects"; id: string }) =>
      api(`/${sent.kind}/${sent.id}/members`, {
        method: "PUT",
        body: {
          user_id: sent.member.user_id,
          role_id: sent.roleId,
          active: sent.active,
          expected_version: sent.member.version,
        },
      }),
    onSuccess: (_value, sent) => {
      // The member list belongs to the original scope even after switching teams.
      if (!isSameActor(sent)) return;
      // Role changes and removals change which projects this account can see.
      void client.invalidateQueries({ queryKey: ["recent-projects"] });
      if (isCurrent(sent)) {
        setRemoving(null);
        setRoleChange(null);
      }
      void client.invalidateQueries({ queryKey: ["members", sent.kind, sent.id] });
      void client.invalidateQueries({ queryKey: ["access", sent.kind, sent.id] });
      void client.invalidateQueries({ queryKey: ["member-profiles", sent.kind, sent.id] });
    },
  });
  const scopeKey=[context.scope,context.identity].join(":");
  useEffect(() => {
    setAdding(false);
    setRemoving(null);
    setRoleChange(null);
    setEditingRole(null);
    setDeletingRole(null);
    setNewRole(false);
    setLeaving(false);
    update.reset();
  }, [scopeKey,update.reset]);
  const mutationScope={...context,kind,id};
  const needle = search.trim().toLowerCase();
  const visible = (members.data || []).filter(member => member.active &&
    `${nameOf(member.user_id, "")} ${profiles.data?.find(profile => profile.id === member.user_id)?.email || ""}`.toLowerCase().includes(needle));
  const grantable = assignableRoles(roles.data || [], level);
  const visibleContributors = (contributors.data || []).filter(member =>
    `${member.name} ${member.email}`.toLowerCase().includes(needle));
  const tabs = [["members", "成员"], ["roles", "角色与权限"], ...(kind === "teams" ? [["requests", "邀请与申请"]] : [])];
  const denied = [access.error, members.error, roles.error, profiles.error, kind === "projects" ? project.error : teams.error]
    .find(error => error instanceof ApiError && [401, 403, 404].includes(error.status));
  if (denied) return <div className="page members-page"><SectionTitle title="成员与权限"/><ErrorNotice error={denied}/></div>;
  return (
    <div className="page members-page">
      <SectionTitle title="成员与权限" />
      <div className="members-controls">
        <div className="members-context-controls">
          <div className="members-context-tools">
            <div className="scope-selector">
              <Select
                aria-label="成员作用域"
                value={kind}
                onValueChange={(value) => {
                  setKind(value as "projects" | "teams");
                  setChoice("");
                  setTab("members");
                }}
                options={[{value: "projects", label: "项目参与者"}, {value: "teams", label: "团队成员"}]}
              />
              <Select
                aria-label="当前项目或团队"
                value={id}
                onValueChange={setChoice}
                options={options?.map(option => ({value: option.id, label: option.name})) || []}
                placeholder={kind === "projects" ? "暂无项目" : "暂无团队"}
              />
            </div>
            <div className="members-context-actions">
              {tab === "members" && kind === "teams" && <Tooltip text={!id ? "请先加入团队" : !can ? "需要成员管理权限" : "邀请成员"}><span tabIndex={!can || !id ? 0 : undefined}><Button variant="outline" size="md" disabled={!can || !id} onClick={() => setAdding(true)}>
                <UserPlus size={16} />邀请
              </Button></span></Tooltip>}
              {tab === "roles" && <Tooltip text={!id ? "请先选择项目或团队" : !can ? "需要成员管理权限" : "创建自定义角色"}><span tabIndex={!can || !id ? 0 : undefined}><Button variant="outline" size="md" disabled={!can || !id} onClick={() => setNewRole(true)}>
                <Plus size={16} />自定义角色
              </Button></span></Tooltip>}
            </div>
          </div>
          {tab === "members" && <SearchField label="搜索成员" value={search} onValueChange={setSearch}/>}
        </div>
        <div className="list-toolbar">
          <div className="tabs" role="tablist" aria-label="成员与角色" onKeyDown={event => {
            const index = tabs.findIndex(([key]) => key === tab);
            const next = event.key === "Home" ? 0 : event.key === "End" ? tabs.length - 1 : event.key === "ArrowRight" ? (index + 1) % tabs.length : event.key === "ArrowLeft" ? (index - 1 + tabs.length) % tabs.length : -1;
            if (next < 0) return;
            event.preventDefault();
            setTab(tabs[next][0]);
            event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="tab"]')[next]?.focus();
          }}>
            {tabs.map(([key, label]) => (
              <button
                key={key}
                role="tab"
                id={`${tabsId}-${key}`}
                aria-controls={`${tabsId}-content`}
                tabIndex={tab === key ? 0 : -1}
                aria-selected={tab === key}
                className={tab === key ? "active" : ""}
                onClick={() => setTab(key)}
              >
                {label}
              </button>
            ))}
          </div>
        </div>
      </div>
      <ErrorNotice
        error={
          (kind === "projects" && contributors.error) ||
          members.error ||
          roles.error ||
          update.error ||
          projects.error ||
          teams.error ||
          profiles.error ||
          access.error
        }
      />
      <div role="tabpanel" id={`${tabsId}-content`} aria-labelledby={`${tabsId}-${tab}`}>
      {!id ? (
        <Empty
          title={activeTeam ? "暂无项目" : "尚未加入团队"}
          description={activeTeam ? "创建项目后，会在这里展示参与编辑的成员。" : "加入团队后，便可以查看团队成员与权限。"}
        >
          {!activeTeam && <Link to="/settings" search={{ panel: "requests" }} className="button button-ghost button-md"><UserPlus size={16} aria-hidden="true" />加入与邀请</Link>}
        </Empty>
      ) : members.isPending || roles.isPending ? (
        <Loading />
      ) : tab === "requests" && kind === "teams" ? (
        <ScopeRequestsPanel
          kind={kind}
          id={id}
          roles={grantable}
          canManage={can}
        />
      ) : tab === "members" && kind === "projects" ? (
        contributors.isPending ? <Loading/> : contributors.error ? null :
          <ContributorList contributors={visibleContributors} currentUserId={user?.id} searching={!!search.trim()}/>
      ) : tab === "members" ? !visible.length ? <Empty title={search.trim() ? "没有找到成员" : "暂无成员"}/> : (
        <div className="members-table team-members-table people-table" role="table" aria-label="团队成员">
          <div className="members-head" role="row">
            <span role="columnheader">成员</span>
            <span role="columnheader">角色</span>
            <span role="columnheader">状态</span>
            <span role="columnheader">成员管理</span>
          </div>
          {visible.map((m, i) => {
            const isMe = m.user_id === user?.id,
              r = roles.data?.find((r) => r.id === m.role_id),
              name = nameOf(m.user_id, `成员 ${i + 1}`),
              creator = r?.template_code === "creator";
            return (
              <div className="member-row" role="row" key={m.id}>
                <div className="member-person" role="cell">
                  <span className={`avatar avatar-tone-${i % 3}`}>
                    {name.slice(0, 1)}
                  </span>
                  <div>
                    <strong>
                      {name}
                      {isMe && <small>你</small>}
                    </strong>
                    <span>{profiles.data?.find(profile => profile.id === m.user_id)?.email || "邮箱未提供"}</span>
                  </div>
                </div>
                <div className="member-role" role="cell">
                  <span className="member-cell-label" aria-hidden="true">角色</span>
                  {can && !isMe && r && !creator && r.management_level < level ? (
                    <Select
                      aria-label={`修改 ${name} 的角色`}
                      value={m.role_id}
                      disabled={update.isPending}
                      onValueChange={(roleId) => {
                        if (roleId === m.role_id) return;
                        const role = grantable.find(role => role.id === roleId);
                        if (role) {
                          update.reset();
                          setRoleChange({ member: m, role });
                        }
                      }}
                      options={grantable.map(role => ({value: role.id, label: role.name}))}
                    />
                  ) : (
                    <span>{r?.name || "未分配角色"}</span>
                  )}
                </div>
                <div className="member-status" role="cell">
                  <Badge tone={m.active ? "green" : "neutral"}>
                    {m.active ? "活跃" : "已停用"}
                  </Badge>
                </div>
                <div className="member-actions" role="cell">
                  {can && !isMe && r && !creator && r.management_level < level ? (
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={update.isPending}
                      onClick={() => setRemoving(m)}
                    >
                      <LogOut size={13} />移出团队
                    </Button>
                  ) : isMe && myMembership?.active && !creator ? (
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => setLeaving(true)}
                    >
                      <LogOut size={13} />
                      退出{kind === "teams" ? "团队" : "项目"}
                    </Button>
                  ) : (
                    <span className="muted small">
                      {isMe ? "自己的权限由上级管理" : "—"}
                    </span>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      ) : (
        <div className="roles-list">
          {roles.data?.map((r) => {
            const capabilities = r.permissions.filter(permission => permissionLabels[permission])
              .map(permission => permissionLabels[permission]);
            return <article className="role-row" key={r.id}>
              <header className="role-row-heading">
                <h3>{r.name}</h3>
              </header>
              <div className="role-row-tools">
                <Badge>{r.template_code === "creator" ? "特殊角色 · 不可分配" : r.template_code ? "预设" : "自定义"}</Badge>
                {can &&
                  !r.template_code &&
                  r.management_level < level &&
                  ownRole?.id !== r.id && (
                    <>
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        aria-label={`编辑角色 ${r.name}`}
                        onClick={() => setEditingRole(r)}
                      >
                        <Pencil size={14} />
                      </Button>
                      <Tooltip text={members.data?.some((m) => m.role_id === r.id) ? "仍有成员在使用这个角色" : `删除角色 ${r.name}`}><span tabIndex={members.data?.some((m) => m.role_id === r.id) ? 0 : undefined}>
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        aria-label={`删除角色 ${r.name}`}
                        disabled={members.data?.some((m) => m.role_id === r.id)}
                        onClick={() => setDeletingRole(r)}
                      >
                        <Trash2 size={14} />
                      </Button>
                      </span></Tooltip>
                    </>
                  )}
              </div>
              <dl className="role-comparison">
                {[["原文", "source.edit"], ["译文", "translation.edit"], ["校对", "translation.select"], ["成员管理", "members.manage"]].map(([label, permission]) => <div key={permission}><dt>{label}</dt><dd data-allowed={r.permissions.includes(permission)}>{r.permissions.includes(permission) ? "允许" : "—"}</dd></div>)}
              </dl>
              {capabilities.length > 0 && <details className="role-capabilities">
                <summary>完整权限<span>{capabilities.length} 项</span></summary>
                <ul>{capabilities.map(capability => <li key={capability}>{capability}</li>)}</ul>
              </details>}
            </article>;
          })}
        </div>
      )}
      </div>
      {id && kind === "teams" && adding && <Dialog open onOpenChange={setAdding} title="邀请成员">
        <InvitationForm id={id} roles={grantable} onSent={() => setAdding(false)} onCancel={() => setAdding(false)}/>
      </Dialog>}
      {id && (newRole || editingRole) && (
        <RoleDialog
          key={`${kind}:${id}:${editingRole?.id || "new"}`}
          kind={kind}
          id={id}
          role={editingRole}
          allowed={allowed}
          maxLevel={level}
          onClose={() => {
            setNewRole(false);
            setEditingRole(null);
          }}
        />
      )}
      {roleChange && <Dialog open onOpenChange={open => { if (!open && !update.isPending) setRoleChange(null); }} title="修改成员角色">
        <p>将 <strong>{nameOf(roleChange.member.user_id, `ID ${roleChange.member.user_id}`)}</strong> 的角色从 <strong>{roles.data?.find(role => role.id === roleChange.member.role_id)?.name || "未分配角色"}</strong> 改为 <strong>{roleChange.role.name}</strong>？</p>
        <ErrorNotice error={update.error}/>
        <div className="dialog-footer">
          <Button variant="ghost" disabled={update.isPending} onClick={() => setRoleChange(null)}>取消</Button>
          <Button variant="primary" busy={update.isPending} disabled={!can} onClick={() => {
            if (!update.isPending) update.mutate({ ...mutationScope, member: roleChange.member, roleId: roleChange.role.id, active: roleChange.member.active });
          }}>确认修改</Button>
        </div>
      </Dialog>}
      {removing && <Dialog open onOpenChange={open => { if (!open && !update.isPending) setRemoving(null); }} title="移出团队">
        <p>将 <strong>{nameOf(removing.user_id, `ID ${removing.user_id}`)}</strong> 移出当前团队？该成员将无法继续访问团队项目，已有内容会保留。</p>
        <ErrorNotice error={update.error}/>
        <div className="dialog-footer">
          <Button variant="ghost" disabled={update.isPending} onClick={() => setRemoving(null)}>取消</Button>
          <Button variant="danger" busy={update.isPending} onClick={() => update.mutate({ ...mutationScope, member: removing, roleId: removing.role_id, active: false })}>确认移出</Button>
        </div>
      </Dialog>}
      {leaving && myMembership && (
        <LeaveGroupDialog
          kind={kind}
          id={id}
          membershipVersion={myMembership.version}
          onClose={() => setLeaving(false)}
          onLeft={() => {
            setLeaving(false);
            void client.invalidateQueries({ queryKey: ["members", kind, id] });
            void client.invalidateQueries({ queryKey: ["access", kind, id] });
            void client.invalidateQueries({ queryKey: ["teams"] });
          }}
        />
      )}
      {deletingRole && (
        <DeleteRoleDialog
          roleId={deletingRole.id}
          name={deletingRole.name}
          version={deletingRole.version}
          onClose={() => setDeletingRole(null)}
          onDeleted={() => {
            setDeletingRole(null);
            void client.invalidateQueries({ queryKey: ["roles", kind, id] });
          }}
        />
      )}
    </div>
  );
}
function ContributorList({ contributors, currentUserId, searching }: { contributors: ProjectContributor[]; currentUserId?: string; searching: boolean }) {
  if (!contributors.length) return searching ? <Empty title="没有找到参与者"/> : <Empty title="暂无编辑成员" description="成员编辑过这个项目后，会自动显示在这里。"/>;
  return <div className="members-table contributors-table people-table" role="table" aria-label="项目编辑成员">
    <div className="members-head" role="row"><span role="columnheader">成员</span><span role="columnheader">角色</span><span role="columnheader">最近编辑</span><span role="columnheader">状态</span></div>
    {contributors.map((member, index) => {
      const active = member.team_active && !member.disabled && !member.is_placeholder && member.membership?.active !== false;
      const date = new Date(member.last_edited_at);
      return <div className="member-row" role="row" key={member.user_id}>
        <div className="member-person" role="cell"><span className={`avatar avatar-tone-${index % 3}`}>{member.name.slice(0, 1)}</span>
          <div><strong>{member.name}{member.user_id === currentUserId && <small>你</small>}</strong><span>{member.email || "邮箱未提供"}</span></div>
        </div>
        <div className="member-role" role="cell"><span className="member-cell-label" aria-hidden="true">角色</span><span>{member.role_name || "—"}</span></div>
        <div className="member-edited" role="cell"><span className="member-cell-label" aria-hidden="true">最近编辑</span><time className="contributor-edited" dateTime={member.last_edited_at}>{date.toLocaleString("zh-CN", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" })}</time></div>
        <div className="member-status" role="cell"><Badge tone={active ? "green" : "neutral"}>{active ? "活跃" : member.disabled || member.membership?.active === false ? "已停用" : "已离团"}</Badge></div>
      </div>;
    })}
  </div>;
}

function RoleDialog({
  kind,
  id,
  role,
  allowed,
  maxLevel,
  onClose,
}: {
  kind: string;
  id: string;
  role: Role | null;
  allowed: string[];
  maxLevel: number;
  onClose: () => void;
}) {
  const [name, setName] = useState(role?.name || ""),
    [permissions, setPermissions] = useState(
      role?.permissions || ["project.read"],
    ),
    [level, setLevel] = useState(role?.management_level || Math.min(100,Math.max(1,maxLevel-1))),
    client = useQueryClient();
  const { context, isCurrent, isSameActor } = useCommandContext([kind, id, role?.id]);
  const save = useMutation({
    mutationFn: (_sent: CommandContext) =>
      api(role ? `/roles/${role.id}` : `/${kind}/${id}/roles`, {
        method: role ? "PATCH" : "POST",
        body: {
          name,
          permissions,
          management_level: level,
          ...(role ? { expected_version: role.version } : {}),
        },
      }),
    onSuccess: (_out,sent) => {
      if(!isSameActor(sent))return;
      // A role change can change which projects its members can see.
      void client.invalidateQueries({ queryKey: ["recent-projects"] });
      void client.invalidateQueries({ queryKey: ["roles", kind, id] });
      if(isCurrent(sent))onClose();
    },
  });
  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o&&!save.isPending) onClose();
      }}
      title={role ? "调整自定义角色" : "创建自定义角色"}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if(!save.isPending&&name.trim()&&Number.isInteger(level)&&level>=1&&level<maxLevel&&e.currentTarget.reportValidity())save.mutate(context);
        }}
      >
        <div className="form-row">
          <Field label="角色名称">
            <CharacterInput
              required
              maxCharacters={100}
              characterLabel="角色名称"
              disabled={save.isPending}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="管理级别" hint={`可填写 1–${Math.max(1, maxLevel - 1)}。级别越高，可管理的下级角色越多。`}>
            <input
              type="number"
              disabled={save.isPending}
              required
              min={1}
              max={Math.max(1, maxLevel - 1)}
              value={level}
              onChange={(e) => setLevel(Number(e.target.value))}
            />
          </Field>
        </div>
        <fieldset className="role-permissions-field">
          <legend>授予的权限</legend>
          <div className="permission-grid">
            {allowed.map((p) => (
              <label key={p}>
                <input
                  type="checkbox"
                  disabled={save.isPending}
                  checked={permissions.includes(p)}
                  onChange={(e) =>
                    setPermissions((old) =>
                      e.target.checked
                        ? [...old, p]
                        : old.filter((v) => v !== p),
                    )
                  }
                />
                {permissionLabels[p] || p}
              </label>
            ))}
          </div>
        </fieldset>
        <ErrorNotice error={save.error} />
        <div className="dialog-footer">
          <Button type="button" variant="ghost" disabled={save.isPending} onClick={onClose}>取消</Button>
          <Button type="submit" variant="primary" busy={save.isPending}>
            保存角色
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
