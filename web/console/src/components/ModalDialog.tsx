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
  const closingProgrammatically = useRef(false);

  useLayoutEffect(() => {
    const element = dialog.current;
    if (!active || !element) return;
    closingProgrammatically.current = false;
    element.showModal();
    return () => {
      closingProgrammatically.current = true;
      element.close();
    };
  }, [active]);

  return (
    <dialog
      ref={dialog}
      className={className}
      aria-labelledby={labelledBy}
      closedby={!dismissible ? 'none' : dismissOnBackdrop ? 'any' : 'closerequest'}
      onCancel={(event) => {
        event.preventDefault();
        if (dismissible) onClose();
      }}
      onClose={() => {
        // 浏览器强制关闭（如连按 Escape）时同步关闭 React 状态，避免不可见遮罩残留。
        if (!closingProgrammatically.current && active) onClose();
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
