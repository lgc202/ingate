// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ModalDialog } from './ModalDialog';
import { ModelCombobox } from './ModelCombobox';

afterEach(cleanup);

it('dismisses an open model list with Escape and hides its native popover', () => {
  const show = vi.fn();
  const hide = vi.fn();
  Object.defineProperties(HTMLElement.prototype, {
    showPopover: { configurable: true, value: show },
    hidePopover: { configurable: true, value: hide },
  });
  try {
    render(
      <ModelCombobox
        label="模型"
        value=""
        placeholder="输入模型"
        models={[{ id: 'example-model' }]}
        onChange={vi.fn()}
      />,
    );
    const input = screen.getByRole('combobox', { name: '模型' });

    fireEvent.click(input);
    expect(screen.getByRole('listbox', { hidden: true })).toBeTruthy();
    expect(show).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(input, { key: 'Escape' });
    expect(screen.queryByRole('listbox', { hidden: true })).toBeNull();
    expect(hide).toHaveBeenCalledTimes(1);
  } finally {
    cleanup();
    Reflect.deleteProperty(HTMLElement.prototype, 'showPopover');
    Reflect.deleteProperty(HTMLElement.prototype, 'hidePopover');
  }
});

it('closes a drawer via the backdrop fallback and cleans up its modal lifecycle', () => {
  const show = vi.fn();
  const close = vi.fn();
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value: show },
    close: { configurable: true, value: close },
  });
  try {
    const onClose = vi.fn();
    const { container, unmount } = render(
      <ModalDialog className="drawer" labelledBy="title" dismissOnBackdrop onClose={onClose}>
        <h2 id="title">Drawer</h2>
      </ModalDialog>,
    );
    const dialog = container.querySelector('dialog')!;
    vi.spyOn(dialog, 'getBoundingClientRect').mockReturnValue(new DOMRect(10, 10, 100, 100));
    expect(show).toHaveBeenCalledTimes(1);
    expect(dialog.getAttribute('closedby')).toBe('any');

    fireEvent.click(dialog, { clientX: 20, clientY: 20 });
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.click(dialog, { clientX: 1, clientY: 20 });
    expect(onClose).toHaveBeenCalledTimes(1);
    unmount();
    expect(close).toHaveBeenCalledTimes(1);
  } finally {
    cleanup();
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'close');
  }
});
