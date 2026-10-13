import { useEffect, useId, useRef, type InputHTMLAttributes, type TextareaHTMLAttributes } from "react";
import { characterLimitError } from "../lib/validation";
import "./character-input.css";

type CharacterLimit = { value: string; maxCharacters: number; characterLabel: string };

function useCharacterLimit<T extends HTMLInputElement | HTMLTextAreaElement>(value: string, maximum: number, label: string) {
  const input = useRef<T>(null), errorId = useId();
  const error = characterLimitError(value, maximum, label);
  useEffect(() => { input.current?.setCustomValidity(error || ""); }, [error]);
  return { input, errorId, error };
}

// Native maxLength counts UTF-16 units and truncates emoji. Keep the complete draft and validate
// Unicode characters, matching the server's metadata limits.
export function CharacterInput({ value, maxCharacters, characterLabel, "aria-describedby": describedBy, ...props }:
  Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "maxLength"> & CharacterLimit) {
  const { input, errorId, error } = useCharacterLimit<HTMLInputElement>(value, maxCharacters, characterLabel);
  return <>
    <input {...props} ref={input} value={value} aria-invalid={error ? true : undefined}
      aria-describedby={[describedBy, error ? errorId : undefined].filter(Boolean).join(" ") || undefined}/>
    {error && <small id={errorId} className="character-limit-error" role="alert">{error}</small>}
  </>;
}

export function CharacterTextarea({ value, maxCharacters, characterLabel, "aria-describedby": describedBy, ...props }:
  Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, "value" | "maxLength"> & CharacterLimit) {
  const { input, errorId, error } = useCharacterLimit<HTMLTextAreaElement>(value, maxCharacters, characterLabel);
  return <>
    <textarea {...props} ref={input} value={value} aria-invalid={error ? true : undefined}
      aria-describedby={[describedBy, error ? errorId : undefined].filter(Boolean).join(" ") || undefined}/>
    {error && <small id={errorId} className="character-limit-error" role="alert">{error}</small>}
  </>;
}
