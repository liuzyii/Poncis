import { ArrowRight } from "lucide-react";
import { language } from "../lib/language";
import "./language-pair.css";

/** Read-only translation direction, shared by headers, directories and forms. */
export function LanguagePair({ source, target, className = "" }: {
  source: string; target: string; className?: string;
}) {
  const from = language(source) || "—", to = language(target) || "—";
  return <span className={`language-pair ${className}`} role="group" aria-label={`翻译语言：${from} → ${to}`}>
    <span>{from}</span><ArrowRight size={14} strokeWidth={1.6} aria-hidden="true"/><span>{to}</span>
  </span>;
}
