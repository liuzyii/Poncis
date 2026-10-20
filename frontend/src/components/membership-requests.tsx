import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { Check, Link2, Send, Undo2, X } from "lucide-react";
import { ApiError, api, listAll } from "../lib/api";
import { useWorkspace } from "../lib/store";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import type { JoinInfo, JoinResult, JoinSettings, Role } from "../lib/types";
import type { MembershipRequest } from "../lib/types";
import { Button, Dialog, ErrorNotice, Field, Loading, useNotice } from "./ui";
import { Select } from "./select";
import { assignableRoles } from "../lib/roles";
import "./membership-requests.css";

export function RequestError({ error }: { error: unknown }) {
  // A known business code explains itself; anything else keeps the shared notice.
  const known =
    error instanceof ApiError ? requestErrorMessages[error.code] : undefined;
  if (known) return <p className="muted small">{known}</p>;
  return <ErrorNotice error={error} />;
}

const requestStatusLabels: Record<MembershipRequest["status"], string> = {
  pending: "待处理",
  accepted: "已加入",
  rejected: "已拒绝",
  withdrawn: "已撤回",
};

// Business conflicts carry their own code so the user reads the real reason, not a generic one.
const requestErrorMessages: Record<string, string> = {
  join_closed: "该团队当前不开放加入。",
  already_member: "该账号已经是这里的成员。",
  join_team_first: "需要先加入所属团队，才能加入这一话。",
  account_ineligible: "该账号已停用、为占位或需要重置密码，暂时不能加入。",
  request_expired: "这条请求已过期，请先处理这条记录，再重新发起。",
  request_version_changed: "请求已更新，请查看最新状态。",
  inviter_revoked: "原邀请者已不再具备授予该角色的权限，请联系当前管理员。",
  request_decided: "这条请求已经被处理过了。",
  pending_request_exists: "已经有一条待处理的请求了，请先处理或撤回它。",
  self_request: "不能邀请或审批自己。",
};

function refreshMembershipLists(client: QueryClient) {
  // Shell adopts the first readable team through its existing effects after these lists reload.
  for (const key of ["teams", "my-team", "project-sets", "project-set", "projects", "project", "members", "member-profiles", "access"]) {
    void client.invalidateQueries({ queryKey: [key] });
  }
}
function refreshAcceptedMembership(client: QueryClient, updated?: MembershipRequest) {
  if (updated?.status !== "accepted") return;
  refreshMembershipLists(client);
}

export function MembershipInbox() {
  const user = useWorkspace((s) => s.user),
    client = useQueryClient();
  const inbox = useQuery({
    queryKey: ["my-membership-requests", user?.id],
    queryFn: () => listAll<MembershipRequest>("/me/membership-requests"),
    enabled: !!user?.id,
  });
  const refresh = (updated?: MembershipRequest) => {
    void client.invalidateQueries({ queryKey: ["my-membership-requests", user?.id], exact: true });
    refreshAcceptedMembership(client, updated);
  };
  const requests = inbox.isSuccess && !inbox.error ? inbox.data.filter(request => request.user_id === user?.id) : [];
  return (
    <div className="settings-section membership-inbox">
      <h2>加入与邀请</h2>
      <JoinGroupForm />
      <ErrorNotice error={inbox.error} />
      {inbox.isPending ? (
        <Loading label="正在读取…" />
      ) : inbox.error ? null : <MembershipRequestGroups view="personal" requests={requests} onChanged={refresh} />}
    </div>
  );
}

export function JoinGroupForm() {
  const client = useQueryClient(),
    notice = useNotice(),
    [target, setTarget] = useState(""),
    [lookup, setLookup] = useState("");
  const kind = "teams";
  const { context, isCurrent, isSameActor } = useCommandContext([lookup]);
  const { scope, actorId, teamId } = context;
  const info = useQuery({
    queryKey: ["join-info", actorId, kind, lookup],
    queryFn: ({ signal }) => api<JoinInfo>(`/${kind}/${lookup}/join-info`, { signal }),
    enabled: !!lookup,
    retry: false,
  });
  const apply = useMutation({
    mutationFn: (sent: CommandContext & { lookup: string }) => {
      if (!isCurrent(sent)) throw new Error("申请对象已改变，请重新查看。");
      return api<JoinResult>(`/${kind}/${sent.lookup}/applications`, {
        method: "POST",
      });
    },
    onSuccess: (out, sent) => {
      if (!isSameActor(sent)) return;
      if (out.joined) {
        refreshMembershipLists(client);
        // Joining changes which projects this account can see.
        void client.invalidateQueries({ queryKey: ["recent-projects"] });
      }
      void client.invalidateQueries({ queryKey: ["my-membership-requests", sent.actorId], exact: true });
      if (!isCurrent(sent)) return;
      setTarget("");
      setLookup("");
      notice(out.joined ? "已加入团队，当前角色为读者。" : "申请已提交，等待管理员处理。");
    },
  });
  // Changing the target or the kind invalidates the previous lookup and its receipt.
  useEffect(() => {
    setLookup("");
    apply.reset();
  }, [kind, target]);
  useEffect(() => { setTarget(""); setLookup(""); apply.reset(); }, [actorId, teamId, context.identity, apply.reset]);
  return (
    <form className="join-form" onSubmit={e=>{e.preventDefault();if(target && !apply.isPending) setLookup(target);}}>
      <div className="join-form-heading"><h3>申请加入团队</h3></div>
      <div className="join-target">
        <Field label="团队 ID">
          <input
            value={target}
            disabled={apply.isPending}
            onChange={(e) => setTarget(e.target.value.trim())}
            placeholder="输入团队 ID"
          />
        </Field>
        <Button
          type="submit"
          variant="outline"
          disabled={!target || apply.isPending || info.isFetching}
        >
          <Link2 size={14} />
          查看
        </Button>
      </div>
      {(info.isFetching || (info.isSuccess && !info.error)) && <div className="join-result">
        <div className="join-result-main" aria-live="polite">
          {info.isFetching ? <span className="muted small">正在查看…</span> : info.isSuccess && info.data ? <>
            <strong>{info.data.name}</strong>
            <span className="muted small">{String(info.data.policy) === "open"
              ? "无需审批，加入后为读者。"
              : String(info.data.policy) === "approval"
                ? "提交申请，管理员批准后以读者身份加入。"
                : "仅限管理员邀请，请联系管理员。"}</span>
          </> : null}
        </div>
        <Button
          type="button"
          variant="primary"
          busy={apply.isPending}
          disabled={!info.isSuccess || !!info.error || info.isFetching || !info.data || String(info.data.policy) === "closed"}
          onClick={() => { if (info.isSuccess && !info.error && !info.isFetching && String(info.data.policy) !== "closed" && !apply.isPending) apply.mutate({ ...context, lookup }); }}
        >
          <Send size={14} />
          {String(info.data?.policy) === "open" ? "立即加入" : "申请加入"}
        </Button>
      </div>}
      <RequestError error={info.error || (apply.variables && isSameActor(apply.variables) && apply.variables.scope === scope ? apply.error : null)} />
    </form>
  );
}

function MembershipRequestRow({request,name,history,view,canManage,onChanged}: {
  request: MembershipRequest; name: string; history?: boolean; view: "personal" | "team"; canManage?: boolean; onChanged: (updated?: MembershipRequest)=>void;
}) {
  const state = request.status !== "pending" ? requestStatusLabels[request.status] : new Date(request.expires_at).getTime() <= Date.now() ? "已过期" : "待处理";
  const dateValue = history ? request.decided_at || request.expires_at : request.created_at;
  const date = new Date(dateValue);
  return <div className="request-row" data-history={!!history}>
    <div className="request-main"><strong>{name}</strong>
      <span className="request-meta">
        {(request.role_name || request.kind === "application") && <span className="request-role">{request.role_name || "读者"}</span>}
        {view === "team" && request.kind === "invitation" && <span className="request-creator">邀请人：{request.creator_name}</span>}
      </span>
    </div>
    <span className="request-status" data-state={state}>{state}</span>
    {!Number.isNaN(date.getTime()) && <time className="request-date" dateTime={dateValue} title={date.toLocaleString('zh-CN')}>{date.toLocaleDateString('zh-CN',{year:'numeric',month:'numeric',day:'numeric'})}</time>}
    {!history && <RequestDecisionActions view={view} request={request} canManage={canManage} onChanged={onChanged} />}
  </div>;
}

function MembershipRequestGroups({ requests, view, canManage, onChanged }: {
  requests: MembershipRequest[]; view: "personal" | "team"; canManage?: boolean; onChanged: (updated?: MembershipRequest) => void;
}) {
  // Expired pending records keep their cleanup action so they cannot block a fresh request.
  const active = (request: MembershipRequest) => request.status === "pending";
  return <div className="membership-request-groups">
    {(["invitation", "application"] as const).map(kind => {
      const current = requests.filter(request => request.kind === kind && active(request));
      const history = requests.filter(request => request.kind === kind && !active(request));
      const title = kind === "invitation" ? view === "team" ? "已发出的邀请" : "收到的邀请" : view === "team" ? "待审批申请" : "我的申请";
      const renderList = (rows: MembershipRequest[], historical = false) => <div className="request-list" data-history={historical}>
        <div className="request-list-labels" aria-hidden="true"><span>{view === "team" ? "成员" : "团队"}</span><span>状态</span><span>{historical ? "处理时间" : "创建时间"}</span>{!historical && <span>操作</span>}</div>
        {rows.map(request => <MembershipRequestRow key={request.id} request={request} name={view === "team" ? request.user_name : request.scope_name}
          history={historical} view={view} canManage={canManage} onChanged={onChanged} />)}
      </div>;
      return <section className="membership-request-group" key={kind} aria-label={title}>
        <h3>{title}{current.length > 0 && <span className="request-group-count">{current.length}</span>}</h3>
        {current.length ? renderList(current) : <p className="request-group-empty">{kind === "invitation" ? view === "team" ? "暂无待回应的邀请。" : "暂无待处理邀请。" : "暂无待处理申请。"}</p>}
        {history.length > 0 && <details className="request-history"><summary>{kind === "invitation" ? "历史邀请" : "历史申请"}<span>{history.length}</span></summary>{renderList(history, true)}</details>}
      </section>;
    })}
  </div>;
}

export function InvitationForm({ id, roles, onSent }: {
  id: string; roles: Role[]; onSent?: () => void;
}) {
  const client = useQueryClient(), notice = useNotice();
  const [account, setAccount] = useState("");
  const [roleId, setRoleId] = useState("");
  const grantable = assignableRoles(roles);
  const { context, isCurrent, isSameActor } = useCommandContext([id]);
  const { scope } = context;
  const invite = useMutation({
    mutationFn: (sent: CommandContext & { id: string; account: string; roleId: string }) => {
      if (!isCurrent(sent)) throw new Error("邀请对象已改变，请重新确认。");
      return api<MembershipRequest>(`/teams/${sent.id}/invitations`, {
        method: "POST", body: { account: sent.account, role_id: sent.roleId },
      });
    },
    onSuccess: (_out, sent) => {
      if (!isSameActor(sent)) return;
      void client.invalidateQueries({ queryKey: ["membership-requests", "teams", sent.id] });
      if (!isCurrent(sent)) return;
      setAccount("");
      notice("邀请已发出。");
      onSent?.();
    },
  });
  useEffect(() => {
    setAccount("");
    setRoleId("");
    invite.reset();
  }, [scope, context.identity, invite.reset]);
  return <form className="invite-form" onSubmit={event => {
    event.preventDefault();
    if (account.trim() && grantable.some(role => role.id === roleId) && !invite.isPending) invite.mutate({ ...context, id, account: account.trim(), roleId });
  }}>
    <Field label="账号 ID 或邮箱"><input required value={account} autoComplete="off" disabled={invite.isPending}
      onChange={event => setAccount(event.target.value)} placeholder="输入对方的 ID 或邮箱"/></Field>
    <Field label="分配角色"><Select required aria-label="分配角色" value={roleId} onValueChange={setRoleId} disabled={invite.isPending}
      placeholder="选择角色" options={grantable.map(role => ({ value: role.id, label: role.name }))}/></Field>
    <Button type="submit" variant="outline" size="md" busy={invite.isPending} aria-busy={invite.isPending}
      disabled={!account.trim() || !grantable.some(role => role.id === roleId)}>
      {!invite.isPending && <Send size={16}/>}{invite.isPending ? "正在发出…" : "发出邀请"}
    </Button>
    <RequestError error={invite.variables && isSameActor(invite.variables) && invite.variables.scope === scope ? invite.error : null}/>
  </form>;
}

export function ScopeRequestsPanel({ kind, id, roles, canManage }: {
  kind: "teams"; id: string; roles: Role[]; canManage: boolean;
}) {
  const client = useQueryClient();
  const requests = useQuery({
    queryKey: ["membership-requests", kind, id],
    queryFn: ({ signal }) => listAll<MembershipRequest>(`/${kind}/${id}/membership-requests`, signal),
    enabled: canManage,
  });
  const refresh = (updated?: MembershipRequest) => {
    const teamId = updated?.team_id || id;
    void client.invalidateQueries({ queryKey: ["membership-requests", kind, teamId] });
    void client.invalidateQueries({ queryKey: ["members", kind, teamId] });
    refreshAcceptedMembership(client, updated);
  };
  if (!canManage) return <p className="muted small">只有具备成员管理权限的人可以查看和审批这里的请求。</p>;
  return <div className="scope-requests">
    <h3>邀请成员</h3>
    <InvitationForm key={id} id={id} roles={roles}/>
    <ErrorNotice error={requests.error}/>
    {requests.isPending ? <Loading label="正在读取请求…"/> : requests.error ? null :
      <MembershipRequestGroups view="team" requests={requests.data || []} canManage onChanged={refresh} />}
  </div>;
}

export function JoinPolicyControl({
  kind,
  id,
  editable,
}: {
  kind: "teams";
  id: string;
  editable: boolean;
}) {
  const client = useQueryClient(),
    notice = useNotice(),
    [base, setBase] = useState<number | null>(null),
    [claimed, setClaimed] = useState(false),
    [conflict, setConflict] = useState(false),
    [draftPolicy, setDraftPolicy] = useState<"closed" | "approval" | "open" | null>(null);
  const { context, isCurrent, isSameActor } = useCommandContext([kind, id]);
  const settings = useQuery({
    queryKey: ["join-settings", kind, id],
    queryFn: () => api<JoinSettings>(`/${kind}/${id}/join-settings`),
  });
  // A scope switch starts over: no base, no receipt and no error crosses between scopes.
  useEffect(() => {
    setBase(null);
    setClaimed(false);
    setConflict(false);
    setDraftPolicy(null);
  }, [context.scope, context.identity]);
  const loaded = settings.data;
  useEffect(() => {
    // The base is claimed once from the first successful read and never follows a later refresh.
    if (!claimed && settings.isSuccess && loaded) {
      setBase(loaded.version);
      setClaimed(true);
    }
  }, [claimed, settings.isSuccess, loaded]);
  const save = useMutation({
    mutationFn: (sent: CommandContext & { policy: "closed" | "approval" | "open"; kind: "teams"; id: string; base: number }) =>
      api<JoinSettings>(`/${sent.kind}/${sent.id}/join-settings`, {
        method: "PUT",
        body: { policy: sent.policy, expected_version: sent.base },
      }),
    onSuccess: (updated, sent) => {
      if (!isSameActor(sent)) return;
      // Our own receipt refreshes the original team's cache even if this panel moved on.
      client.setQueryData(["join-settings", sent.kind, sent.id], updated);
      if (!isCurrent(sent)) return;
      // Advance the base only while the same panel still shows this team.
      setBase(updated.version);
      setConflict(false);
      setDraftPolicy(null);
      notice(String(updated.policy) === "open" ? "已开放加入，无需审批。" : String(updated.policy) === "approval" ? "已设为需要审批。" : "已关闭主动加入。");
    },
    onError: (error, sent) => {
      if (!isSameActor(sent)) return;
      if (error instanceof ApiError && error.status === 409) {
        // Refresh the original value; only the panel still showing it asks for a manual reload.
        void client.invalidateQueries({
          queryKey: ["join-settings", sent.kind, sent.id],
        });
        if (!isCurrent(sent)) return;
        setConflict(true);
      }
    },
  });
  useEffect(() => { save.reset(); }, [context.scope, context.identity, save.reset]);
  const loadLatest = () => {
    const requested = context;
    save.reset();
    setConflict(false);
    setDraftPolicy(null);
    // Drop the base first: while the fresh read is in flight nothing may be written,
    // and a failed read must not fall back to the version still sitting in the cache.
    setBase(null);
    void settings.refetch().then((result) => {
      if (!isCurrent(requested)) return;
      if (result.isSuccess) setBase(result.data?.version ?? null);
    });
  };
  // With no base yet (still loading, or the read failed) there is nothing safe to compare against.
  const stale =
    conflict || (base !== null && !!loaded && loaded.version > base);
  const reading = settings.isPending || settings.isRefetching;
  const writable =
    editable &&
    base !== null &&
    !stale &&
    !save.isPending &&
    !settings.isError &&
    !reading;
  const blocked = stale || (!!settings.error && base === null);
  const policy = draftPolicy ?? loaded?.policy ?? "approval";
  const dirty = !!loaded && policy !== loaded.policy;
  const changePolicy = (policy: "closed" | "approval" | "open") => {
    if (writable) save.mutate({ ...context, policy, kind, id, base: base! });
  };
  const saveError = save.variables && isSameActor(save.variables) && isCurrent(save.variables) ? save.error : null;
  return (
    <div className="join-policy">
      <h3>加入方式</h3>
      <div className="join-policy-row" role="radiogroup" aria-label="加入方式">
        <label className="join-policy-option" data-selected={policy==="closed"} data-disabled={!writable}>
          <input
            type="radio"
            aria-label="只有管理员可以邀请"
            name={`join-policy-${kind}-${id}`}
            checked={policy === "closed"}
            disabled={!writable}
            onChange={() => setDraftPolicy("closed")}
          />
          <span><strong>仅限邀请</strong><small>由管理员邀请成员</small></span>
        </label>
        <label className="join-policy-option" data-selected={policy==="approval"} data-disabled={!writable}>
          <input
            type="radio"
            aria-label="接受加入申请，由管理员审批"
            name={`join-policy-${kind}-${id}`}
            checked={policy === "approval"}
            disabled={!writable}
            onChange={() => setDraftPolicy("approval")}
          />
          <span><strong>需要审批</strong><small>提交申请，管理员批准后以读者身份加入</small></span>
        </label>
        <label className="join-policy-option" data-selected={policy==="open"} data-disabled={!writable}>
          <input
            type="radio"
            aria-label="无需审批，加入后为读者"
            name={`join-policy-${kind}-${id}`}
            checked={policy === "open"}
            disabled={!writable}
            onChange={() => setDraftPolicy("open")}
          />
          <span><strong>直接加入</strong><small>无需审批，加入后为读者</small></span>
        </label>
      </div>
      {editable && <div className="join-policy-actions">
        {dirty && <Button type="button" variant="ghost" disabled={!writable} onClick={() => { setDraftPolicy(null); save.reset(); }}>撤销修改</Button>}
        <Button type="button" variant="outline" busy={save.isPending} disabled={!writable || !dirty} onClick={() => changePolicy(policy)}>保存加入方式</Button>
      </div>}
      {settings.isPending && (
        <p className="muted small">正在读取加入设置…</p>
      )}
      {settings.error && <ErrorNotice error={settings.error} />}
      {blocked && (
        <div className="conflict-notice" role="alert">
          <strong>
            {settings.error ? "无法读取加入设置" : "加入设置已被其他人修改"}
          </strong>
          <p>
            {settings.error
              ? "读取成功前不能修改，请重试。"
              : "下面显示的是最新值，载入后才能再次修改。"}
          </p>
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={save.isPending}
            onClick={loadLatest}
          >
            载入最新加入设置
          </Button>
        </div>
      )}
      {saveError && !(saveError instanceof ApiError && saveError.status === 409) && (
        <ErrorNotice error={saveError} />
      )}
    </div>
  );
}

type RequestView = "personal" | "team";
type DecisionInput = CommandContext & {
  decision: "accept" | "reject" | "withdraw";
  requestId: string;
  version: number;
  view: RequestView;
};

export function RequestDecisionActions({ request, view, canManage, onChanged }: {
  request: MembershipRequest;
  view: RequestView;
  canManage?: boolean;
  onChanged: (updated?: MembershipRequest) => void;
}) {
  const user = useWorkspace(s => s.user), notice = useNotice(), client = useQueryClient();
  const [confirmation, setConfirmation] = useState<DecisionInput | null>(null);
  const { context, isCurrent, isSameActor } = useCommandContext([request.id, request.kind, String(request.version), view]);
  const current = useRef({ requestId: request.id, version: request.version, view });
  current.current = { requestId: request.id, version: request.version, view };
  const sameRequest = (input: DecisionInput) =>
    current.current.requestId === input.requestId && current.current.version === input.version &&
    current.current.view === input.view;
  const decide = useMutation({
    mutationFn: (input: DecisionInput) => {
      if (!isCurrent(input) || !sameRequest(input)) throw new Error("操作对象已改变，请重新确认。");
      return api<MembershipRequest>(`/membership-requests/${input.requestId}/decision`, {
        method: "POST", body: { decision: input.decision, expected_version: input.version },
      });
    },
    onSuccess: (updated, input) => {
      if (!isSameActor(input)) return;
      if (input.decision === "accept") {
        // Accepting an invitation or application changes team-project visibility.
        void client.invalidateQueries({ queryKey: ["recent-projects"] });
      }
      if (!isCurrent(input)) return;
      setConfirmation(null);
      onChanged(updated);
      notice(input.decision === "accept" ? view === "team" ? "已批准，以读者身份加入。" : "已加入。" : input.decision === "reject" ? "已拒绝。" : "已撤回。");
    },
    onError: (error, input) => {
      if (!isSameActor(input) || !isCurrent(input)) return;
      // A raced decision reloads the receipt; the new version requires a fresh confirmation.
      if (error instanceof ApiError && error.status === 409) onChanged();
    },
  });
  const decideError = decide.variables && isSameActor(decide.variables) && isCurrent(decide.variables) ? decide.error : null;
  useEffect(() => {
    setConfirmation(null);
    decide.reset();
  }, [context.scope, context.identity, decide.reset]);
  if (request.status !== "pending") return null;
  const mine = request.user_id === user?.id;
  const managing = view === "team" && !!canManage;
  const canAccept = view === "personal" ? mine && request.kind === "invitation" : managing && request.kind === "application" && !mine;
  const canReject = view === "personal" ? mine && request.kind === "invitation" : managing && request.kind === "application" && !mine;
  const canWithdraw = view === "personal" ? mine && request.kind === "application" : managing && request.kind === "invitation";
  const expired = new Date(request.expires_at).getTime() <= Date.now();
  const input = (decision: DecisionInput["decision"]): DecisionInput => ({ ...context, decision, requestId: request.id, version: request.version, view });
  const ask = (decision: "reject" | "withdraw") => { decide.reset(); setConfirmation(input(decision)); };
  const noun = request.kind === "invitation" ? "邀请" : "申请";
  const rejecting = confirmation?.decision === "reject";
  const target = view === "personal" ? request.scope_name : request.user_name;
  const impact = view === "personal"
    ? rejecting ? "拒绝后不会加入这个团队。管理员之后仍可再次邀请你。" : "撤回后管理员不能再批准本次申请。需要时可以重新申请。"
    : rejecting ? "拒绝后这位成员不会通过本次申请加入团队，之后仍可重新申请。" : "撤回后这条邀请将失效，对方不能再通过它加入团队。需要时可以重新邀请。";
  return <span className="row-actions">
    {canAccept && !expired && <Button type="button" variant="outline" size="sm" busy={decide.isPending} disabled={!!confirmation}
      onClick={() => decide.mutate(input("accept"))}><Check size={13} />{view === "personal" ? "接受" : "批准"}</Button>}
    {canReject && <Button type="button" variant="ghost" size="sm" disabled={decide.isPending || !!confirmation}
      onClick={() => ask("reject")}><X size={13} />拒绝</Button>}
    {canWithdraw && <Button type="button" variant="ghost" size="sm" disabled={decide.isPending || !!confirmation}
      onClick={() => ask("withdraw")}><Undo2 size={13} />撤回</Button>}
    {!confirmation && <RequestError error={decideError} />}
    {confirmation && <Dialog open onOpenChange={open => { if (!open && !decide.isPending) setConfirmation(null); }}
      title={`${rejecting ? "拒绝" : "撤回"}${noun}？`} description={impact}>
      <p className="request-confirm-target">{target}</p>
      <RequestError error={decideError} />
      <div className="dialog-footer">
        <Button type="button" variant="ghost" disabled={decide.isPending} onClick={() => setConfirmation(null)}>取消</Button>
        <Button type="button" variant="outline" busy={decide.isPending} onClick={() => {
          if (isCurrent(confirmation) && sameRequest(confirmation)) decide.mutate(confirmation);
          else setConfirmation(null);
        }}>确认{rejecting ? "拒绝" : "撤回"}</Button>
      </div>
    </Dialog>}
  </span>;
}
