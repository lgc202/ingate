// @vitest-environment jsdom

import { StrictMode } from 'react';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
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

it('preserves typed input on Enter without arrow navigation and sets closedby=none when non-dismissible', () => {
  const show = vi.fn();
  const close = vi.fn();
  Object.defineProperties(HTMLElement.prototype, {
    showPopover: { configurable: true, value: vi.fn() },
    hidePopover: { configurable: true, value: vi.fn() },
  });
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value: show },
    close: { configurable: true, value: close },
  });
  try {
    const onChange = vi.fn();
    render(
      <ModelCombobox
        label="实际模型"
        value="custom-model"
        placeholder="输入模型"
        emptyOptionLabel="与对外模型名相同"
        models={[{ id: 'custom-model-v2' }]}
        onChange={onChange}
      />,
    );
    const input = screen.getByRole('combobox', { name: '实际模型' });

    fireEvent.focus(input);
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onChange).not.toHaveBeenCalled();

    fireEvent.focus(input);
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onChange).toHaveBeenCalledWith('custom-model-v2');

    const { container } = render(
      <ModalDialog className="dialog" labelledBy="busy-title" dismissible={false} onClose={vi.fn()}>
        <h2 id="busy-title">Busy</h2>
      </ModalDialog>,
    );
    expect(container.querySelector('dialog')?.getAttribute('closedby')).toBe('none');
  } finally {
    cleanup();
    Reflect.deleteProperty(HTMLElement.prototype, 'showPopover');
    Reflect.deleteProperty(HTMLElement.prototype, 'hidePopover');
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'close');
  }
});

it('stays open in StrictMode when dialog.close() dispatches close asynchronously', async () => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        if (!this.open) return;
        this.open = false;
        queueMicrotask(() => {
          this.dispatchEvent(new Event('close'));
        });
      },
    },
  });
  try {
    const onClose = vi.fn();
    const { container } = render(
      <StrictMode>
        <ModalDialog
          className="drawer"
          labelledBy="strict-title"
          dismissOnBackdrop
          onClose={onClose}
        >
          <h2 id="strict-title">Strict Drawer</h2>
        </ModalDialog>
      </StrictMode>,
    );
    const dialog = container.querySelector('dialog')!;
    expect(dialog.open).toBe(true);

    await act(async () => {
      await Promise.resolve();
    });
    expect(onClose).not.toHaveBeenCalled();

    // Genuine user-initiated browser close still syncs React state.
    act(() => {
      dialog.open = false;
      dialog.dispatchEvent(new Event('close'));
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  } finally {
    cleanup();
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'close');
  }
});
