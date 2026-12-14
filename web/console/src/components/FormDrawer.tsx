import { useId, type FormEvent, type ReactNode } from 'react';
import { Drawer } from './ui';

export function FormDrawer({
  title,
  namespace,
  size = 'standard',
  active = true,
  busy,
  error,
  cancelLabel = '取消',
  submitLabel,
  submitDisabled = false,
  autoComplete,
  banner,
  onClose,
  onSubmit,
  children,
}: {
  title: string;
  namespace: string;
  size?: 'compact' | 'standard';
  active?: boolean;
  busy: boolean;
  error?: string;
  cancelLabel?: string;
  submitLabel: string;
  submitDisabled?: boolean;
  autoComplete?: string;
  banner?: ReactNode;
  onClose: () => void;
  onSubmit: (event: FormEvent) => void;
  children: ReactNode;
}) {
  const formID = useId();
  const close = () => {
    if (!busy) onClose();
  };

  return (
    <Drawer
      size={size}
      active={active}
      dismissible={!busy}
      namespace={namespace}
      title={title}
      onClose={close}
      footer={
        <>
          <button type="button" className="button" disabled={busy} onClick={close}>
            {cancelLabel}
          </button>
          <button
            className="button primary"
            form={formID}
            type="submit"
            disabled={busy || submitDisabled}
          >
            {submitLabel}
          </button>
        </>
      }
    >
      {banner}
      <form id={formID} autoComplete={autoComplete} onSubmit={onSubmit}>
        <fieldset className="editor-fields" disabled={busy}>
          {error && (
            <div className="notice error" role="alert">
              {error}
            </div>
          )}
          {children}
        </fieldset>
      </form>
    </Drawer>
  );
}
