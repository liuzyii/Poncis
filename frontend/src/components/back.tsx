import { Link, type LinkComponentProps, type RegisteredRouter } from "@tanstack/react-router";
import { ArrowLeft } from "lucide-react";
import type { ButtonHTMLAttributes, ReactNode } from "react";
import "./back.css";

type BackSize = "xs" | "sm" | "md" | "lg" | "xl";
type BackAppearance = { size?: BackSize; children: ReactNode };
type BackLinkProps<TTo extends string> = Omit<LinkComponentProps<"a", RegisteredRouter, string, TTo>, "children"> & BackAppearance;

/** Explicit destinations keep work, chapter and page links intact, even after a direct visit. */
export function BackLink<const TTo extends string>({ size = "md", className = "", children, ...props }: BackLinkProps<TTo>) {
  // Rest destructuring obscures TanStack's conditional route type; no routing field is changed.
  const linkProps = { ...props, className: `back-control back-${size} ${className}`, children:
    <><ArrowLeft aria-hidden="true" strokeWidth={1.6} /><span>{children}</span></>,
  } as LinkComponentProps<"a", RegisteredRouter, string, TTo>;
  return <Link<RegisteredRouter, string, TTo, string, "."> {...linkProps} />;
}

export function BackButton({ size = "md", className = "", children, type = "button", ...props }:
  ButtonHTMLAttributes<HTMLButtonElement> & BackAppearance) {
  return <button {...props} type={type} className={`back-control back-${size} ${className}`}>
    <ArrowLeft aria-hidden="true" strokeWidth={1.6} /><span>{children}</span>
  </button>;
}
