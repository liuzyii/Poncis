import { useEffect, useId, useRef, useState, type InputHTMLAttributes } from "react";
import { Eye, EyeOff } from "lucide-react";
import { currentPasswordError, emailError, nameError } from "../lib/validation";
import "./auth-fields.css";

type AuthFieldProps = Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "children" | "value"> & {
  label: string;
  value: string;
  hint?: string;
  validation?: (value: string) => string | undefined;
  resetKey?: string | number;
};

function AuthField({ label, value, hint, validation, resetKey, id, onBlur, onInvalid, className = "", required = true,
  disabled, readOnly, password, text, "aria-describedby": describedBy, ...inputProps }: AuthFieldProps & { password?: boolean; text?: boolean }) {
  const generatedId = useId(), inputId = id || generatedId, input = useRef<HTMLInputElement>(null);
  const [touched, setTouched] = useState(false), [visible, setVisible] = useState(false);
  const error = required || value ? validation?.(value) : undefined;
  const showError = touched && !disabled && !readOnly && !!error;
  const hintId = `${inputId}-hint`, errorId = `${inputId}-error`;
  const description = [describedBy, hint && !showError ? hintId : undefined, showError ? errorId : undefined].filter(Boolean).join(" ") || undefined;
  useEffect(() => { input.current?.setCustomValidity(error || ""); }, [error]);
  useEffect(() => { setVisible(false); setTouched(false); }, [resetKey]);
  useEffect(() => { if (!value) setVisible(false); }, [value]);
  return <div className="field auth-field">
    <label htmlFor={inputId}>{label}</label>
    <div className={password ? "password-input" : undefined}>
      <input {...inputProps} ref={input} id={inputId} type={password ? visible ? "text" : "password" : text ? "text" : "email"}
        value={value} required={required} disabled={disabled} readOnly={readOnly} className={className || undefined}
        aria-invalid={showError || undefined} aria-describedby={description}
        onBlur={event => { setTouched(true); onBlur?.(event); }}
        onInvalid={event => { event.preventDefault(); setTouched(true); onInvalid?.(event); }} />
      {password && <button type="button" className="password-visibility" disabled={disabled}
        aria-label={`${visible ? "隐藏" : "显示"}${label}`} title={`${visible ? "隐藏" : "显示"}${label}`} aria-controls={inputId} aria-pressed={visible}
        onClick={() => setVisible(current => !current)}>
        {visible ? <EyeOff size={18} aria-hidden="true" /> : <Eye size={18} aria-hidden="true" />}
      </button>}
    </div>
    {hint && !showError && <small id={hintId} className="muted">{hint}</small>}
    {showError && <small id={errorId} className="field-error" aria-live="polite">{error}</small>}
  </div>;
}

export function EmailField({ validation = emailError, ...props }: AuthFieldProps) {
  return <AuthField autoCapitalize="none" spellCheck={false} {...props} validation={validation} />;
}

export function PasswordField({ validation = currentPasswordError, ...props }: AuthFieldProps) {
  return <AuthField {...props} password validation={validation} />;
}

export function TextField({ validation = nameError, ...props }: AuthFieldProps) {
  return <AuthField {...props} text validation={validation} />;
}
