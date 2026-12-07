import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { Check, ChevronDown, LoaderCircle, Plus, Search } from 'lucide-react';

export interface SelectOption {
  value: string;
  label: string;
  detail?: string;
}

export function ResourceSelect({
  label,
  value,
  options,
  selected,
  loading,
  error,
  required = true,
  clearable = !required,
  onChange,
  onSearch,
  onCreate,
  createLabel,
  onRetry,
  searchPlaceholder = '输入名称搜索…',
  children,
}: {
  label: string;
  value: string;
  options: SelectOption[];
  selected?: SelectOption;
  loading: boolean;
  error?: string;
  required?: boolean;
  clearable?: boolean;
  onChange: (value: string) => void;
  onSearch?: (query: string) => void;
  onCreate?: () => void;
  createLabel?: string;
  onRetry?: () => void;
  searchPlaceholder?: string;
  children?: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  // 查询文字与资源标识分开保存；只有选择选项才修改引用，失焦后恢复已选名称。
  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const control = useRef<HTMLInputElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const id = useId();
  const current = options.find((option) => option.value === value) ?? selected;
  const matching = options.filter((option) =>
    (onSearch ? option.label : option.label + ' ' + (option.detail || ''))
      .toLowerCase()
      .includes(query.trim().toLowerCase()),
  );
  const visible = clearable ? [{ value: '', label: '不限' }, ...matching] : matching;
  const activeIndex = Math.min(active, visible.length - 1);

  useEffect(() => {
    if (!open || !onSearch) return;
    const timer = setTimeout(() => onSearch(query.trim()), 250);
    return () => clearTimeout(timer);
  }, [open, query, onSearch]);

  useLayoutEffect(() => {
    if (!open) return;
    const element = panel.current!;
    if (!element.matches(':popover-open')) element.showPopover();
    const anchor = control.current!.getBoundingClientRect();
    const below = innerHeight - anchor.bottom - 12;
    const above = anchor.top - 12;
    const placeBelow = below >= 220 || below >= above;
    element.style.width = Math.min(anchor.width, innerWidth - 24) + 'px';
    element.style.maxHeight = Math.min(360, Math.max(100, placeBelow ? below : above)) + 'px';
    element.style.left = Math.max(12, Math.min(anchor.left, innerWidth - anchor.width - 12)) + 'px';
    element.style.top =
      (placeBelow ? anchor.bottom + 6 : Math.max(12, anchor.top - element.offsetHeight - 6)) + 'px';
  }, [open, options, loading, error]);

  useLayoutEffect(() => {
    if (open) document.getElementById(id + '-' + activeIndex)?.scrollIntoView({ block: 'nearest' });
  }, [open, activeIndex, id]);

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
    const keyboard = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      event.stopImmediatePropagation();
      setOpen(false);
      control.current?.focus();
    };
    document.addEventListener('pointerdown', outside);
    document.addEventListener('keydown', keyboard, true);
    window.addEventListener('resize', dismiss);
    window.addEventListener('scroll', dismiss, true);
    return () => {
      if (panel.current?.matches(':popover-open')) panel.current.hidePopover();
      window.removeEventListener('resize', dismiss);
      window.removeEventListener('scroll', dismiss, true);
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('keydown', keyboard, true);
    };
  }, [open]);

  const choose = (option: SelectOption) => {
    onChange(option.value);
    setOpen(false);
    setQuery('');
    control.current?.focus();
  };
  const expand = () => {
    if (open) return;
    setQuery('');
    setActive(0);
    setOpen(true);
  };

  return (
    <div className="resource-combobox">
      <div className="combobox-control">
        <input
          ref={control}
          role="combobox"
          aria-label={label}
          aria-expanded={open}
          aria-controls={id}
          aria-autocomplete="list"
          aria-activedescendant={open && visible[activeIndex] ? id + '-' + activeIndex : undefined}
          required={required}
          autoComplete="off"
          placeholder={open ? searchPlaceholder : '选择' + label}
          value={open ? query : value ? current?.label || value : ''}
          onFocus={expand}
          onClick={expand}
          onBlur={(event) => {
            if (!panel.current?.contains(event.relatedTarget)) setOpen(false);
          }}
          onChange={(event) => {
            setQuery(event.target.value);
            setActive(0);
            setOpen(true);
          }}
          onKeyDown={(event) => {
            if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
              event.preventDefault();
              expand();
              setActive((position) =>
                Math.max(
                  0,
                  Math.min(visible.length - 1, position + (event.key === 'ArrowDown' ? 1 : -1)),
                ),
              );
            }
            if (event.key === 'Enter' && open) {
              event.preventDefault();
              if (visible[activeIndex]) choose(visible[activeIndex]);
            }
          }}
        />
        {loading ? <LoaderCircle className="spinning" /> : <ChevronDown />}
      </div>
      {error && !open && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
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
            {visible.map((option, index) => (
              <button
                key={option.value}
                id={id + '-' + index}
                type="button"
                role="option"
                tabIndex={-1}
                aria-selected={option.value === value}
                className={index === activeIndex ? 'highlighted' : ''}
                onPointerMove={() => setActive(index)}
                onClick={() => choose(option)}
              >
                <span>
                  <strong>{option.label}</strong>
                  {option.detail && <small>{option.detail}</small>}
                </span>
                {option.value === value && <Check />}
              </button>
            ))}
          </div>
          {!visible.length && (
            <div className="select-empty">
              <Search />
              {loading ? '正在加载…' : error || '没有找到匹配的资源'}
            </div>
          )}
          {visible.length > 0 && error && (
            <p className="error select-error" role="alert">
              {error}
            </p>
          )}
          {children}
          {error && onRetry && (
            <div className="select-footer">
              <button type="button" className="text-button" onClick={onRetry}>
                重新加载
              </button>
            </div>
          )}
          {onCreate && (
            <button
              className="select-create"
              type="button"
              onClick={() => {
                setOpen(false);
                onCreate();
              }}
            >
              <Plus />
              {createLabel}
            </button>
          )}
        </div>
      )}
    </div>
  );
}
