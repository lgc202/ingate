import { useLayoutEffect, type RefObject } from 'react';

export function useAnchoredPopover(
  open: boolean,
  control: RefObject<HTMLInputElement | null>,
  panel: RefObject<HTMLDivElement | null>,
  setOpen: (open: boolean) => void,
  {
    minWidth = 0,
    maxHeight,
    spaceBelow,
  }: { minWidth?: number; maxHeight: number; spaceBelow: number },
) {
  useLayoutEffect(() => {
    const anchor = control.current;
    const element = panel.current;
    if (!open || !anchor || !element) return;
    element.showPopover();

    const dismiss = () => setOpen(false);
    const outside = (event: PointerEvent) => {
      if (
        event.target instanceof Node &&
        !anchor.contains(event.target) &&
        !element.contains(event.target)
      ) {
        dismiss();
      }
    };
    const scroll = (event: Event) => {
      if (!(event.target instanceof Node) || !element.contains(event.target)) dismiss();
    };
    const keyboard = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      event.stopImmediatePropagation();
      anchor.focus();
      dismiss();
    };

    document.addEventListener('pointerdown', outside);
    document.addEventListener('keydown', keyboard, true);
    window.addEventListener('scroll', scroll, true);
    window.addEventListener('resize', dismiss);
    return () => {
      element.hidePopover();
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('keydown', keyboard, true);
      window.removeEventListener('scroll', scroll, true);
      window.removeEventListener('resize', dismiss);
    };
  }, [open, control, panel, setOpen]);

  useLayoutEffect(() => {
    const anchorEl = control.current;
    const element = panel.current;
    if (!open || !anchorEl || !element) return;

    const position = () => {
      const anchor = anchorEl.getBoundingClientRect();
      const below = window.innerHeight - anchor.bottom - 12;
      const above = anchor.top - 12;
      const placeBelow = below >= spaceBelow || below >= above;
      const width = Math.min(Math.max(anchor.width, minWidth), window.innerWidth - 24);

      element.style.width = width + 'px';
      element.style.maxHeight =
        Math.min(maxHeight, Math.max(100, placeBelow ? below : above)) + 'px';
      element.style.left =
        Math.max(12, Math.min(anchor.left, window.innerWidth - width - 12)) + 'px';
      element.style.top =
        (placeBelow ? anchor.bottom + 6 : Math.max(12, anchor.top - element.offsetHeight - 6)) +
        'px';
    };

    position();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(position);
    observer.observe(element);
    return () => observer.disconnect();
  }, [open, control, panel, minWidth, maxHeight, spaceBelow]);
}
