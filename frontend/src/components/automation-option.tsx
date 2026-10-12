import { useId } from "react";
import { Check } from "lucide-react";
import "./automation-option.css";

export function AutomationOption({ label, description, checked, disabled = false, onCheckedChange }: {
  label: string;
  description: string;
  checked: boolean;
  disabled?: boolean;
  onCheckedChange: (checked: boolean) => void;
}) {
  const id = useId();
  return <label className={`automation-option${disabled ? " automation-option-disabled" : ""}`}>
    <span className="automation-option-control">
      <input type="checkbox" checked={checked} disabled={disabled}
        aria-labelledby={`${id}-label`} aria-describedby={`${id}-description`}
        onChange={event => onCheckedChange(event.target.checked)} />
      <Check className="automation-option-check" size={14} strokeWidth={2.5} aria-hidden="true" />
    </span>
    <span className="automation-option-caption">
      <span className="automation-option-title" id={`${id}-label`}>{label}</span>
      <span className="automation-option-description" id={`${id}-description`}>{description}</span>
    </span>
  </label>;
}
