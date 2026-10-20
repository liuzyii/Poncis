import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { literalTermRanges, matchPageTerms, usePageTerms } from "./term-matches";
import { useWorkspace } from "./store";
import type { Term, TermContext } from "./types";

const member = { id: "member", name: "成员", email: "member@example.test", admin: false, disabled: false, is_placeholder: false };
const term = (source: string): Term => ({ id: source, term_base_id: "bank", source, target: source, tip: "", type: 999, source_project_name: "作品", created_by: "member", creator_name: "成员", created_at: "2026-10-19" });
const context: TermContext = { base: { id: "bank", project_set_id: "work", source_language: "ja", target_language: "zh-CN", version: 1 }, terms: [term("東京"), term("大阪")] };

beforeEach(() => localStorage.removeItem("poncis.team.member"));
afterEach(() => vi.restoreAllMocks());

it("uses literal text, preserves offsets, and chooses the longest non-overlapping occurrences", () => {
  const text = " 前\n東京都 / 東京 [a+b] 🙂東京 ";
  const ranges = literalTermRanges(text, ["東京", "東京都", "東京都", "[a+b]", "a.b", "🙂東京", " ", ""].map(source => ({ source })));
  expect(ranges.map(range => text.slice(range.start, range.end))).toEqual(["東京都", "東京", "[a+b]", "🙂東京"]);
  expect(ranges.map(range => range.source)).toEqual(["東京都", "東京", "[a+b]", "🙂東京"]);
  expect(literalTermRanges("aaaa", [{ source: "aa" }, { source: "aaa" }])).toEqual([{ start: 0, end: 3, source: "aaa" }]);
});

it("matches the same visible ranges per entry without joining entries or duplicating glossary rows", () => {
  const terms = [term("東京"), term("東京都"), term("大阪"), term("東京都")];
  expect(matchPageTerms(["東京都へ", "大阪"], terms).map(value => value.source)).toEqual(["東京都", "大阪"]);
  expect(matchPageTerms(["東京", "都"], [term("東京都")])).toEqual([]);
  expect(matchPageTerms(["Tokyo ＡＢＣ"], [term("tokyo"), term("ABC")])).toEqual([]);
});

function mount(initial = { raw: "東京", enabled: true, projectId: "chapter" }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  return { client, ...renderHook(({ raw, enabled, projectId }) => usePageTerms(projectId, [{ raw }], enabled), { wrapper, initialProps: initial }) };
}

it("uses current visible originals immediately while sharing one glossary query", async () => {
  useWorkspace.getState().setUser(member);
  useWorkspace.getState().setActiveTeam("team");
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify(context)));
  const view = mount();
  await waitFor(() => expect(view.result.current.matches.map(value => value.source)).toEqual(["東京"]));
  view.rerender({ raw: "大阪\n", enabled: true, projectId: "chapter" });
  expect(view.result.current.matches.map(value => value.source)).toEqual(["大阪"]);
  view.rerender({ raw: "空の原文", enabled: true, projectId: "chapter" });
  expect(view.result.current.matches).toEqual([]);
  expect(fetch).toHaveBeenCalledOnce();
  expect(fetch).toHaveBeenCalledWith("/api/projects/chapter/terms", expect.objectContaining({ method: "GET", signal: expect.any(AbortSignal) }));
});

it("requires a valid enabled scope and does not expose a disabled query's cached glossary", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify(context)));
  const view = mount();
  expect(view.result.current.context).toBeUndefined();
  act(() => useWorkspace.getState().setUser(member));
  expect(fetch).not.toHaveBeenCalled();
  act(() => useWorkspace.getState().setActiveTeam("team"));
  await waitFor(() => expect(view.result.current.context).toEqual(context));
  view.rerender({ raw: "東京", enabled: false, projectId: "chapter" });
  expect(view.result.current.context).toBeUndefined();
  expect(view.result.current.matches).toEqual([]);
  view.rerender({ raw: "東京", enabled: true, projectId: "" });
  expect(view.result.current.context).toBeUndefined();
  expect(fetch).toHaveBeenCalledOnce();
});

it("hides previously cached terms after access is denied and across a team change", async () => {
  useWorkspace.getState().setUser(member);
  useWorkspace.getState().setActiveTeam("team");
  const fetch = vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(new Response(JSON.stringify(context)))
    .mockResolvedValueOnce(new Response(JSON.stringify({ error: { code: "forbidden" } }), { status: 403 }))
    .mockImplementation(() => new Promise<Response>(() => {}));
  const view = mount();
  await waitFor(() => expect(view.result.current.matches).toHaveLength(1));
  await act(async () => { await view.result.current.query.refetch(); });
  await waitFor(() => expect(view.result.current.query.isError).toBe(true));
  expect(view.result.current.context).toBeUndefined();
  expect(view.result.current.matches).toEqual([]);
  act(() => useWorkspace.getState().setActiveTeam("other-team"));
  expect(view.result.current.context).toBeUndefined();
  expect(view.result.current.matches).toEqual([]);
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(3));
});
