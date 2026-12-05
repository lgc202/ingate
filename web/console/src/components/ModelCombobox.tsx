import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { Check, ChevronDown, LoaderCircle, RefreshCw } from 'lucide-react';
import type { DiscoveredModel } from '../api/resources';

// 可自由输入、也可从上游探测结果点选的模型组合框，复用 ResourceSelect 的顶层 Popover 交互。
export function ModelCombobox({
  label,
  value,
  placeholder,
  models,
  loading = false,
  error,
  required = false,
  emptyOptionLabel,
  onChange,
  onSelect,
  onRefresh,
}: {
  label: string;
  value: string;
  placeholder: string;
  models: DiscoveredModel[];
  loading?: boolean;
  error?: string;
  required?: boolean;
  emptyOptionLabel?: string;
  onChange: (value: string) => void;
  onSelect?: (value: string) => void;
  onRefresh?: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [filtering, setFiltering] = useState(false);
  const [active, setActive] = useState(0);
  const control = useRef<HTMLInputElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const id = useId();

  const keyword = filtering ? value.trim().toLowerCase() : '';
  const matched = models.filter(
    (item) =>
      !keyword ||
      item.id.toLowerCase().includes(keyword) ||
      (item.ownedBy?.toLowerCase().includes(keyword) ?? false),
  );
  const options: { value: string; label: string; detail?: string; isEmpty?: boolean }[] = [
    ...(emptyOptionLabel ? [{ value: '', label: emptyOptionLabel, isEmpty: true }] : []),
    ...matched.map((item) => ({
      value: item.id,
      label: item.id,
      detail: item.ownedBy || undefined,
    })),
  ];
  const activeIndex = Math.min(active, Math.max(0, options.length - 1));

  useLayoutEffect(() => {
    if (!open) return;
    const element = panel.current!;
    if (!element.matches(':popover-open')) element.showPopover();
    const anchor = control.current!.getBoundingClientRect();
    const below = innerHeight - anchor.bottom - 12;
    const above = anchor.top - 12;
    const placeBelow = below >= 180 || below >= above;
    const width = Math.max(anchor.width, 220);
    element.style.width = Math.min(width, innerWidth - 24) + 'px';
    element.style.maxHeight = Math.min(300, Math.max(100, placeBelow ? below : above)) + 'px';
    element.style.left = Math.max(12, Math.min(anchor.left, innerWidth - width - 12)) + 'px';
    element.style.top =
      (placeBelow ? anchor.bottom + 6 : Math.max(12, anchor.top - element.offsetHeight - 6)) + 'px';
  }, [open, options.length, loading, error]);

  useEffect(() => {
    if (!open) return;
    const dismiss = (event: Event) => {
      if (event.target instanceof Node && panel.current?.contains(event.target)) return;
      setOpen(false);
    };
    const outside = (event: PointerEvent) => {
      const target = event.target as Node;
      if (!control.current?.contains(target) && !panel.current?.contains(target)) setOpen(false);
    };
    addEventListener('pointerdown', outside, true);
    addEventListener('scroll', dismiss, true);
    addEventListener('resize', dismiss);
    return () => {
      removeEventListener('pointerdown', outside, true);
      removeEventListener('scroll', dismiss, true);
      removeEventListener('resize', dismiss);
    };
  }, [open]);

  const choose = (nextValue: string) => {
    if (onSelect) onSelect(nextValue);
    else onChange(nextValue);
    setFiltering(false);
    setOpen(false);
    control.current?.focus();
  };

  return (
    <div className="resource-combobox">
      <div className="combobox-control">
        <input
          ref={control}
          className={value ? 'mono' : ''}
          role="combobox"
          aria-label={label}
          aria-expanded={open}
          aria-controls={open ? id : undefined}
          aria-autocomplete="list"
          autoComplete="off"
          spellCheck={false}
          required={required}
          value={value}
          placeholder={placeholder}
          onFocus={() => {
            setFiltering(false);
            setActive(0);
            setOpen(true);
          }}
          onClick={() => {
            setFiltering(false);
            setOpen(true);
          }}
          onChange={(event) => {
            onChange(event.target.value);
            setFiltering(true);
            setActive(0);
            setOpen(true);
          }}
          onBlur={(event) => {
            if (event.relatedTarget instanceof Node && panel.current?.contains(event.relatedTarget))
              return;
            setOpen(false);
          }}
          onKeyDown={(event) => {
            if (event.key === 'Escape' && open) {
              event.preventDefault();
              event.stopPropagation();
              setOpen(false);
              return;
            }
            if (event.key === 'ArrowDown') {
              event.preventDefault();
              setOpen(true);
              setActive((prev) => Math.min(options.length - 1, prev + 1));
              return;
            }
            if (event.key === 'ArrowUp') {
              event.preventDefault();
              setActive((prev) => Math.max(0, prev - 1));
              return;
            }
            if (event.key === 'Enter' && open && options[activeIndex]) {
              event.preventDefault();
              choose(options[activeIndex].value);
            }
          }}
        />
        {loading ? <LoaderCircle className="spinning" /> : <ChevronDown />}
      </div>
      {open && (
        <div
          ref={panel}
          className="select-popover"
          popover="manual"
          onToggle={(event) => {
            if (event.newState === 'closed') setOpen(false);
          }}
          onMouseDown={(event) => event.preventDefault()}
        >
          <div id={id} role="listbox" aria-label={label}>
            {options.map((option, index) => (
              <button
                key={option.isEmpty ? '__empty__' : option.value}
                type="button"
                role="option"
                tabIndex={-1}
                aria-selected={option.value === value}
                className={index === activeIndex ? 'highlighted' : ''}
                onPointerMove={() => setActive(index)}
                onClick={() => choose(option.value)}
              >
                <span>
                  <strong className={option.isEmpty ? '' : 'mono'}>{option.label}</strong>
                  {option.detail && <small>{option.detail}</small>}
                </span>
                {option.value === value && <Check />}
              </button>
            ))}
          </div>
          {models.length === 0 && (
            <div className="select-empty">
              {loading
                ? '正在拉取上游模型…'
                : error
                  ? `未能拉取上游模型（可直接手动输入）`
                  : '可直接手动输入模型名'}
            </div>
          )}
          {onRefresh && (
            <button
              className="select-create"
              type="button"
              disabled={loading}
              onClick={() => onRefresh()}
            >
              <RefreshCw className={loading ? 'spinning' : ''} />
              {loading ? '正在拉取上游模型…' : '刷新上游模型列表'}
            </button>
          )}
        </div>
      )}
    </div>
  );
}
