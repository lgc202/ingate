import { useEffect, useId, useRef, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { ChevronRight, Inbox, X } from 'lucide-react';
import { Tooltip } from './Tooltip';

export interface BreadcrumbItem {
  label: string;
  to?: string;
  onClick?: () => void;
}

export function Breadcrumb({ items }: { items: BreadcrumbItem[] }) {
  return (
    <nav className="breadcrumb" aria-label="页面路径">
      {items.map((item, index) => {
        const last = index === items.length - 1;
        return (
          <span key={item.label + index} className="breadcrumb-item">
            {index > 0 && <ChevronRight className="breadcrumb-sep" aria-hidden="true" />}
            {last ? (
              <span className="breadcrumb-current" aria-current="page">
                {item.label}
              </span>
            ) : item.to ? (
              <Link to={item.to}>{item.label}</Link>
            ) : item.onClick ? (
              <button type="button" onClick={item.onClick}>
                {item.label}
              </button>
            ) : (
              <span>{item.label}</span>
            )}
          </span>
        );
      })}
    </nav>
  );
}

export function InsetField({
  label,
  children,
  className = '',
}: {
  label: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div className={'inset-field ' + className}>
      <span className="inset-label">{label}</span>
      <div className="inset-control">{children}</div>
    </div>
  );
}

export function Field({
  label,
  help,
  children,
}: {
  label: string;
  help?: string;
  children: ReactNode;
}) {
  const id = useId();

  return (
    <div className="field">
      <div className="field-label">
        <span id={id}>{label}</span>
        {help && <Tooltip label={label}>{help}</Tooltip>}
      </div>
      <div className="field-control" role="group" aria-labelledby={id}>
        {children}
      </div>
    </div>
  );
}

export function Section({
  title,
  action,
  children,
}: {
  title: string;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="form-section">
      <header className="section-title">
        <h3>{title}</h3>
        {action}
      </header>
      {children}
    </section>
  );
}

export function EditorSurface({
  mode = 'drawer',
  title,
  subtitle,
  namespace,
  breadcrumbs,
  onClose,
  footer,
  children,
  size = 'standard',
  active = true,
}: {
  mode?: 'page' | 'drawer';
  title: string;
  subtitle?: string;
  namespace: string;
  breadcrumbs?: BreadcrumbItem[];
  onClose: () => void;
  footer?: ReactNode;
  children: ReactNode;
  size?: 'compact' | 'standard';
  active?: boolean;
}) {
  if (mode === 'page') {
    if (!active) return null;
    return (
      <div className="editor-page">
        <header className="editor-page-head">
          <div className="head-stack">
            {breadcrumbs && breadcrumbs.length > 0 && <Breadcrumb items={breadcrumbs} />}
            <div className="page-heading">
              <div>
                <h1>{title}</h1>
                {subtitle && <p className="page-subtitle">{subtitle}</p>}
              </div>
              {footer && <div className="page-actions">{footer}</div>}
            </div>
          </div>
        </header>
        <div className="editor-page-body">{children}</div>
        {footer && <footer className="editor-page-footer">{footer}</footer>}
      </div>
    );
  }

  return (
    <Drawer
      title={title}
      namespace={namespace}
      onClose={onClose}
      footer={footer}
      size={size}
      active={active}
    >
      {children}
    </Drawer>
  );
}

export function Drawer({
  title,
  namespace,
  onClose,
  footer,
  children,
  size = 'standard',
  active = true,
}: {
  title: string;
  namespace: string;
  onClose: () => void;
  footer?: ReactNode;
  children: ReactNode;
  size?: 'compact' | 'standard';
  active?: boolean;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const titleID = useId();

  useEffect(() => {
    const element = dialog.current!;
    if (active) element.showModal();
    else element.close();

    return () => element.close();
  }, [active]);

  return (
    <dialog
      ref={dialog}
      className={'drawer ' + size}
      aria-labelledby={titleID}
      closedby="any"
      onCancel={(event) => {
        event.preventDefault();
        onClose();
      }}
    >
      <div className="drawer-layout">
        <header className="drawer-heading">
          <div>
            <h2 id={titleID}>{title}</h2>
            <span className="drawer-namespace">{namespace}</span>
          </div>
          <button className="icon-button" aria-label="关闭抽屉" onClick={onClose}>
            <X />
          </button>
        </header>
        <div className="drawer-body">{children}</div>
        {footer && <footer className="drawer-footer">{footer}</footer>}
      </div>
    </dialog>
  );
}

export function Confirm({
  title,
  children,
  busy,
  error,
  onClose,
  onConfirm,
}: {
  title: string;
  children: ReactNode;
  busy: boolean;
  error?: string;
  onClose: () => void;
  onConfirm: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const id = useId();

  useEffect(() => {
    const element = dialog.current!;
    element.showModal();
    return () => element.close();
  }, []);

  return (
    <dialog
      ref={dialog}
      className="confirm-dialog"
      aria-labelledby={id}
      onCancel={(event) => {
        event.preventDefault();
        if (!busy) onClose();
      }}
    >
      <header>
        <h2 id={id}>{title}</h2>
      </header>
      <div className="confirm-body">
        {children}
        {error && (
          <p className="error" role="alert">
            {error}
          </p>
        )}
      </div>
      <footer>
        <button className="button" disabled={busy} onClick={onClose} autoFocus>
          取消
        </button>
        <button className="button danger" disabled={busy} onClick={onConfirm}>
          {busy ? '删除中…' : '确认删除'}
        </button>
      </footer>
    </dialog>
  );
}

export function StatePanel({
  title,
  message,
  onRetry,
  action,
}: {
  title: string;
  message?: string;
  onRetry?: () => void;
  action?: ReactNode;
}) {
  return (
    <div className="state-panel" role="status">
      <Inbox aria-hidden="true" />
      <h3>{title}</h3>
      {message && <p>{message}</p>}
      {action}
      {onRetry && (
        <button className="button" onClick={onRetry}>
          重新加载
        </button>
      )}
    </div>
  );
}

export function Tabs<T extends string>({
  label,
  items,
  value,
  onChange,
  panelId,
  idPrefix,
}: {
  label: string;
  items: { value: T; label: string; count?: number }[];
  value: T;
  onChange: (value: T) => void;
  panelId: string;
  idPrefix?: string;
}) {
  const generatedID = useId();
  const controls = useRef(new Map<T, HTMLButtonElement>());
  return (
    <div className="resource-tabs" role="tablist" aria-label={label}>
      {items.map((item, index) => (
        <button
          key={item.value}
          id={(idPrefix || generatedID) + '-' + item.value}
          ref={(element) => {
            if (element) controls.current.set(item.value, element);
            else controls.current.delete(item.value);
          }}
          role="tab"
          aria-controls={panelId}
          type="button"
          aria-selected={value === item.value}
          tabIndex={value === item.value ? 0 : -1}
          onClick={() => onChange(item.value)}
          onKeyDown={(event) => {
            let next = index;
            switch (event.key) {
              case 'ArrowRight':
                next = (index + 1) % items.length;
                break;
              case 'ArrowLeft':
                next = (index + items.length - 1) % items.length;
                break;
              case 'Home':
                next = 0;
                break;
              case 'End':
                next = items.length - 1;
                break;
              default:
                return;
            }
            event.preventDefault();
            onChange(items[next].value);
            controls.current.get(items[next].value)?.focus();
          }}
        >
          <span>{item.label}</span>
          {item.count !== undefined && <span className="tab-count">{item.count}</span>}
        </button>
      ))}
    </div>
  );
}
