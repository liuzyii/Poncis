import * as SelectPrimitive from "@radix-ui/react-select";
import { Check, ChevronDown, ChevronUp } from "lucide-react";
import type { ButtonHTMLAttributes } from "react";
import "./select.css";

export interface SelectOption {
  value: string;
  label: string;
  disabled?: boolean;
}

export type SelectProps = Omit<ButtonHTMLAttributes<HTMLButtonElement>, "value" | "onChange" | "defaultValue" | "children" | "name"> & {
  value: string;
  onValueChange: (value: string) => void;
  options: readonly SelectOption[];
  placeholder?: string;
  name?: string;
  required?: boolean;
  size?: "sm" | "default";
};

export function Select({ value, onValueChange, options, placeholder = "请选择", name, required, form,
  disabled = false, size = "default", className = "", ...props }: SelectProps) {
  return <SelectPrimitive.Root value={value} onValueChange={onValueChange}
    name={name} required={required} form={form} disabled={disabled || options.length === 0}>
    <SelectPrimitive.Trigger {...props} className={`select-trigger select-${size} ${className}`}>
      <span className="select-value"><SelectPrimitive.Value placeholder={placeholder} /></span>
      <SelectPrimitive.Icon className="select-chevron"><ChevronDown size={16} /></SelectPrimitive.Icon>
    </SelectPrimitive.Trigger>
    <SelectPrimitive.Portal>
      <SelectPrimitive.Content className="select-content" position="popper" sideOffset={6} collisionPadding={12}
        onKeyDown={event => {
          // Selecting an option must not also click the button focused by its callback.
          if (event.key === "Enter") event.preventDefault();
        }}>
        <SelectPrimitive.ScrollUpButton className="select-scroll"><ChevronUp size={16} /></SelectPrimitive.ScrollUpButton>
        <SelectPrimitive.Viewport className="select-viewport">
          {options.map(option => <SelectPrimitive.Item className="select-option" key={option.value}
            value={option.value} disabled={option.disabled} textValue={option.label}>
            <SelectPrimitive.ItemText>{option.label}</SelectPrimitive.ItemText>
            <SelectPrimitive.ItemIndicator className="select-indicator"><Check size={14} /></SelectPrimitive.ItemIndicator>
          </SelectPrimitive.Item>)}
        </SelectPrimitive.Viewport>
        <SelectPrimitive.ScrollDownButton className="select-scroll"><ChevronDown size={16} /></SelectPrimitive.ScrollDownButton>
      </SelectPrimitive.Content>
    </SelectPrimitive.Portal>
  </SelectPrimitive.Root>;
}
