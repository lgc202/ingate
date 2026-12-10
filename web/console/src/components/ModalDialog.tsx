import { useLayoutEffect, useRef, type ReactNode } from 'react';

export function ModalDialog({
  active = true,
  dismissible = true,
  dismissOnBackdrop = false,
  className,
  labelledBy,
  onClose,
  children,
}: {
  active?: boolean;
  dismissible?: boolean;
  dismissOnBackdrop?: boolean;
  className: string;
  labelledBy: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const dialog = useRef<HTMLDialogElement>(null);

  useLayoutEffect(() => {
    const element = dialog.current;
    if (!active || !element) return;
    element.showModal();
    return () => element.close();
  }, [active]);

  return (
    <dialog
      ref={dialog}
      className={className}
      aria-labelledby={labelledBy}
      closedby={dismissOnBackdrop && dismissible ? 'any' : 'closerequest'}
      onCancel={(event) => {
        event.preventDefault();
        if (dismissible) onClose();
      }}
      onClick={(event) => {
        const element = event.currentTarget;
        if (
          !dismissOnBackdrop ||
          !dismissible ||
          event.target !== element ||
          Reflect.has(element, 'closedBy')
        )
          return;
        const { left, right, top, bottom } = element.getBoundingClientRect();
        if (
          event.clientX < left ||
          event.clientX > right ||
          event.clientY < top ||
          event.clientY > bottom
        )
          onClose();
      }}
    >
      {children}
    </dialog>
  );
}
