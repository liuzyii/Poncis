import { useCallback, useReducer, useRef, type SetStateAction } from "react";
import { useWorkspace, type FormDraft } from "./store";

// Request lifetime only. Editable values remain in the workspace, not here.
const submitting = new Map<string, number>();
const submissionKey = (actor: string, identity: number, key: string) => JSON.stringify([actor, identity, key]);

function equal(left: unknown, right: unknown): boolean {
  if (Object.is(left, right)) return true;
  if (Array.isArray(left) && Array.isArray(right)) return left.length === right.length && left.every((item, index) => equal(item, right[index]));
  if (left && right && typeof left === "object" && typeof right === "object") {
    const a = left as Record<string, unknown>, b = right as Record<string, unknown>, keys = Object.keys(a);
    return keys.length === Object.keys(b).length && keys.every(key => Object.hasOwn(b, key) && equal(a[key], b[key]));
  }
  return false;
}

/** A receipt owns its sent resource even after navigation, but never another login identity. */
export function acceptFormDraft<T extends object>(key: string, actor: string, identity: number, saved: T, sent: T): boolean {
  const state = useWorkspace.getState();
  if ((state.user?.id || "") !== actor || state.identityVersion !== identity) return false;
  const draft = state.formDrafts[key], value = (draft?.value || sent) as Record<string, unknown>;
  const sentFields = sent as Record<string, unknown>, savedFields = saved as Record<string, unknown>;
  const accepted: Record<string, unknown> = {};
  for (const field of new Set([...Object.keys(value), ...Object.keys(savedFields), ...Object.keys(sentFields)])) {
    if (equal(value[field], sentFields[field])) {
      if (Object.hasOwn(savedFields, field)) accepted[field] = savedFields[field];
    } else if (Object.hasOwn(value, field)) accepted[field] = value[field];
  }
  if (equal(accepted, saved)) state.setFormDraft(key, null);
  else state.setFormDraft(key, { value: structuredClone(accepted), baseline: structuredClone(saved) as Record<string, unknown>, revision: (draft?.revision || 0) + 1 } satisfies FormDraft);
  return true;
}

/** Safe editable metadata only. Passwords, upload File objects and access URLs stay outside this hook. */
export function useFormDraft<T extends object>(key: string, baseline: T): {
  value: T; setValue: (next: SetStateAction<T>) => void; dirty: boolean;
  accept: (saved: T, sent: T) => void; reset: (latest?: T) => void;
  beginSave: () => () => void;
} {
  const actor = useWorkspace(state => state.user?.id || ""), identity = useWorkspace(state => state.identityVersion);
  const record = useWorkspace(state => state.formDrafts[key]);
  const [, refresh] = useReducer((value: number) => value + 1, 0);
  const clean = useRef({ actor, identity, key, observed: baseline, value: baseline });
  if (clean.current.actor !== actor || clean.current.identity !== identity || clean.current.key !== key)
    clean.current = { actor, identity, key, observed: baseline, value: baseline };
  else if (!equal(clean.current.observed, baseline)) {
    clean.current.observed = baseline;
    clean.current.value = baseline;
  }
  const current = useRef({ actor, identity, key });
  current.current = { actor, identity, key };
  const owned = useCallback(() => {
    const state = useWorkspace.getState();
    return (state.user?.id || "") === actor && state.identityVersion === identity && current.current.key === key ? state : null;
  }, [actor, identity, key]);
  const setValue = useCallback((next: SetStateAction<T>) => {
    const state = owned(); if (!state) return;
    const previous = state.formDrafts[key], base = previous?.baseline || clean.current.value;
    const value = typeof next === "function" ? (next as (value: T) => T)((previous?.value || clean.current.value) as T) : next;
    if (equal(value, base) && !submitting.has(submissionKey(actor, identity, key))) state.setFormDraft(key, null);
    else state.setFormDraft(key, { value: structuredClone(value) as Record<string, unknown>, baseline: structuredClone(base) as Record<string, unknown>, revision: (previous?.revision || 0) + 1 });
  }, [key, actor, identity, owned]);
  const accept = useCallback((saved: T, sent: T) => {
    if (!acceptFormDraft(key, actor, identity, saved, sent)) return;
    if (current.current.key !== key || current.current.actor !== actor || current.current.identity !== identity) return;
    // Update the local clean baseline immediately; fetched server data can catch up afterward.
    clean.current.value = saved;
    refresh();
  }, [key, actor, identity]);
  const reset = useCallback((latest?: T) => {
    const state = owned(); if (!state) return;
    clean.current.value = latest === undefined ? clean.current.observed : latest;
    state.setFormDraft(key, null);
    refresh();
  }, [key, owned]);
  const beginSave = useCallback(() => {
    if (!owned()) return () => {};
    const requestKey = submissionKey(actor, identity, key);
    submitting.set(requestKey, (submitting.get(requestKey) || 0) + 1);
    let finished = false;
    return () => {
      if (finished) return;
      finished = true;
      const count = (submitting.get(requestKey) || 1) - 1;
      if (count) { submitting.set(requestKey, count); return; }
      submitting.delete(requestKey);
      const state = useWorkspace.getState();
      if ((state.user?.id || "") !== actor || state.identityVersion !== identity) return;
      const draft = state.formDrafts[key];
      if (draft && equal(draft.value, draft.baseline)) state.setFormDraft(key, null);
    };
  }, [key, actor, identity, owned]);
  return { value: (record?.value || clean.current.value) as T, setValue, dirty: !!record && !equal(record.value, record.baseline), accept, reset, beginSave };
}
