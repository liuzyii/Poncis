import type { ReactNode } from "react";
import { HoverTooltip } from "./hover-tooltip";
import "./automation-help.css";

/** Disabled commands keep a keyboard stop for their explanation, without becoming executable. */
export function AutomationHelp({ label, description, disabled = false, children }: {
  label: string;
  description: string;
  disabled?: boolean;
  children: (descriptionId: string) => ReactNode;
}) {
  return <HoverTooltip className="automation-help" tooltipClassName="automation-help-tooltip"
    focusableLabel={disabled ? `${label}说明` : undefined}
    content={<><strong>{label}</strong><p>{description}</p></>}>
    {children}
  </HoverTooltip>;
}
