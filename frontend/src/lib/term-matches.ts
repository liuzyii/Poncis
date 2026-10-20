import { useQuery } from "@tanstack/react-query";
import { api } from "./api";
import { useWorkspace } from "./store";
import type { Source, Term, TermContext } from "./types";

export interface TermRange {
  start: number;
  end: number;
  source: string;
}

/** Literal, non-overlapping ranges. A longer term owns an overlap, independent of table order. */
export function literalTermRanges(text: string, terms: readonly Pick<Term, "source">[]): TermRange[] {
  const candidates: TermRange[] = [];
  const seen = new Set<string>();
  for (const { source } of terms) {
    if (!source.trim() || seen.has(source)) continue;
    seen.add(source);
    let start = text.indexOf(source);
    while (start !== -1) {
      candidates.push({ start, end: start + source.length, source });
      start = text.indexOf(source, start + 1);
    }
  }
  candidates.sort((a, b) => (b.end - b.start) - (a.end - a.start) || a.start - b.start);
  const ranges: TermRange[] = [];
  for (const candidate of candidates) {
    if (!ranges.some(range => candidate.start < range.end && candidate.end > range.start))
      ranges.push(candidate);
  }
  return ranges.sort((a, b) => a.start - b.start);
}

/** Each source remains separate: a term cannot match across different entries. */
export function matchPageTerms(originals: readonly string[], terms: readonly Term[]): Term[] {
  const matched = new Set(originals.flatMap(text => literalTermRanges(text, terms).map(range => range.source)));
  const seen = new Set<string>();
  return terms.filter(term => {
    if (!matched.has(term.source) || seen.has(term.source)) return false;
    seen.add(term.source);
    return true;
  });
}

/** The sidebar and original highlights share the authorized glossary and current visible text. */
export function usePageTerms(projectId: string, sources: readonly Pick<Source, "raw">[], enabled = true) {
  const userId = useWorkspace(state => state.user?.id || "");
  const teamId = useWorkspace(state => state.activeTeamId);
  const available = enabled && !!projectId && !!userId && !!teamId;
  const query = useQuery({
    queryKey: ["project-terms", projectId, "shared", userId, teamId],
    queryFn: ({ signal }) => api<TermContext>(`/projects/${projectId}/terms`, { signal }),
    enabled: available,
  });
  // An errored refetch must not keep previously authorized terminology on screen.
  const context = available && query.isSuccess ? query.data : undefined;
  return { query, context, matches: matchPageTerms(sources.map(source => source.raw), context?.terms || []) };
}
