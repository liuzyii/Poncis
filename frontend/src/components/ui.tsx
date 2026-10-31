import * as DialogPrimitive from "@radix-ui/react-dialog";
import {
  AlertCircle,
  LoaderCircle,
  X,
  BookOpen,
} from "lucide-react";
import {
  createContext,
  cloneElement,
  useContext,
  useState,
  type ButtonHTMLAttributes,
  type ReactNode,
  type ReactElement,
} from "react";
import { errorMessage } from "../lib/api";
import { HoverTooltip } from "./hover-tooltip";

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: "primary" | "outline" | "ghost" | "danger";
  size?: "dense" | "sm" | "default" | "md" | "icon-sm" | "icon" | "icon-lg";
  busy?: boolean;
};

export function Button({
  variant = "outline",
  size = "default",
  busy,
  className = "",
  children,
  ...props
}: ButtonProps) {
  return (
    <button
      {...props}
      className={`button button-${variant} ${size === "default" ? "" : `button-${size}`} ${className}`}
      disabled={busy || props.disabled}
      aria-busy={busy || props["aria-busy"]}
    >
      {busy && <LoaderCircle size={16} className="spin" />}
      {children}
    </button>
  );
}
export function Tooltip({ text, children, className = "" }: {
  text: string; children: ReactElement<{ "aria-describedby"?: string }>; className?: string;
}) {
  return <HoverTooltip content={text} className={`tooltip-wrap ${className}`} tooltipClassName="control-tooltip">
    {id => cloneElement(children, { "aria-describedby": [children.props["aria-describedby"], id].filter(Boolean).join(" ") })}
  </HoverTooltip>;
}
export function IconButton({ tooltip, active = false, size = "icon", className = "", busy, children, ...props }:
  Omit<ButtonProps, "variant" | "size" | "title"> & { tooltip: string; active?: boolean; size?: "icon-sm" | "icon" | "icon-lg" }) {
  return <Tooltip text={tooltip} className="icon-button-wrap">
    <Button type="button" {...props} variant="ghost" size={size} busy={busy}
      aria-label={props["aria-label"] || tooltip}
      className={`icon-button ${active ? "icon-button-active" : ""} ${className}`}>
      {!busy && children}
    </Button>
  </Tooltip>;
}
export function Dialog({
  open,
  onOpenChange,
  title,
  description,
  children,
  trigger,
  wide = false,
  showCloseButton = true,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  children: ReactNode;
  trigger?: ReactNode;
  wide?: boolean;
  showCloseButton?: boolean;
}) {
  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      {trigger && <DialogPrimitive.Trigger asChild>{trigger}</DialogPrimitive.Trigger>}
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="dialog-overlay" />
        <DialogPrimitive.Content
          className={`dialog-content ${wide ? "dialog-wide" : ""}`}
        >
          <div className="dialog-header">
            <div>
              <DialogPrimitive.Title className="dialog-title">
                {title}
              </DialogPrimitive.Title>
              <DialogPrimitive.Description
                className={description ? "muted" : "sr-only"}
              >
                {description || title}
              </DialogPrimitive.Description>
            </div>
            {showCloseButton && <DialogPrimitive.Close asChild>
              <Button variant="ghost" size="icon" aria-label="关闭弹窗">
                <X size={20} />
              </Button>
            </DialogPrimitive.Close>}
          </div>
          {children}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
export function Field({
  label,
  children,
  hint,
}: {
  label: string;
  children: ReactNode;
  hint?: string;
}) {
  return (
    <label className="field">
      <span>{label}</span>
      {children}
      {hint && <small className="muted">{hint}</small>}
    </label>
  );
}
export function Badge({
  children,
  tone = "neutral",
}: {
  children: ReactNode;
  tone?: "neutral" | "green";
}) {
  return <span className={`badge badge-${tone}`}>{children}</span>;
}
export function ErrorNotice({
  error,
  retry,
}: {
  error: unknown;
  retry?: () => void;
}) {
  return error ? (
    <div className="error-notice" role="alert">
      <AlertCircle size={18} />
      <span>{errorMessage(error)}</span>
      {retry && (
        <Button size="sm" variant="ghost" onClick={retry}>
          重新加载
        </Button>
      )}
    </div>
  ) : null;
}
export function Loading({ label = "正在加载…" }: { label?: string }) {
  return (
    <div className="loading" role="status">
      <LoaderCircle size={22} className="spin" aria-hidden="true" />
      <span>{label}</span>
    </div>
  );
}
export function Empty({
  title,
  description,
  children,
}: {
  title: string;
  description?: string;
  children?: ReactNode;
}) {
  return (
    <div className="empty">
      <div className="empty-icon">
        <BookOpen size={30} strokeWidth={1.2} />
      </div>
      <h3>{title}</h3>
      {description && <p>{description}</p>}
      {children}
    </div>
  );
}
export function Logo({ compact = false }: { compact?: boolean }) {
  return (
    <div className="brand">
      <img src="/favicon.svg" width={32} height={32} alt="" />
      <span>粉本{!compact && <small>PONCIS</small>}</span>
    </div>
  );
}
export function ProgressBar({
  value,
  total,
}: {
  value: number;
  total: number;
}) {
  const percent = total ? Math.round((value / total) * 100) : 0;
  return (
    <div
      className="progress-track"
      role="progressbar"
      aria-label="已填写进度"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={percent}
    >
      <span style={{ width: `${percent}%` }} />
    </div>
  );
}
export function SectionTitle({
  title,
  description,
}: {
  title: string;
  description?: ReactNode;
}) {
  return (
    <header className="section-title">
      <div>
        <h1>{title}</h1>
      </div>
      {description && <div className="section-description">{description}</div>}
    </header>
  );
}
const NoticeContext = createContext<(message: string) => void>(() => {});
export function NoticeProvider({ children }: { children: ReactNode }) {
  const [notices, setNotices] = useState<{ id: number; text: string }[]>([]);
  const notify = (text: string) => {
    const id = Date.now() + Math.random();
    setNotices((s) => [...s, { id, text }]);
    setTimeout(() => setNotices((s) => s.filter((n) => n.id !== id)), 4500);
  };
  return (
    <NoticeContext.Provider value={notify}>
      {children}
      <div className="notices" aria-live="polite">
        {notices.map((n) => (
          <div className="notice" key={n.id}>
            <span>{n.text}</span>
            <button
              aria-label="关闭提示"
              onClick={() => setNotices((s) => s.filter((x) => x.id !== n.id))}
            >
              <X size={15} />
            </button>
          </div>
        ))}
      </div>
    </NoticeContext.Provider>
  );
}
export const useNotice = () => useContext(NoticeContext);
