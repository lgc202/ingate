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
    if (!element.open) {
      element.showModal();
    }
    return () => {
      closingProgrammatically.current = true;
      try {
        element.close();
      } finally {
        closingProgrammatically.current = false;
      }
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
      onClose={(event) => {
        // 浏览器 close 事件异步派发：StrictMode 重挂载或快速切换 active 时会先重新 showModal()，
        // 卸载后节点也会脱离文档；仅当当前仍处于活跃态且对话框确实关闭时才同步关闭 React 状态。
        if (
          closingProgrammatically.current ||
          !active ||
          event.currentTarget.open ||
          !event.currentTarget.isConnected
        ) {
          return;
        }
        onClose();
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
