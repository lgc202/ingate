import { useAnchoredPopover } from './useAnchoredPopover';
import { useId, useRef, useState } from 'react';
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
  const [active, setActive] = useState(-1);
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
  const activeIndex = active >= 0 ? Math.min(active, options.length - 1) : -1;

  useAnchoredPopover(open, control, panel, setOpen, {
    minWidth: 220,
    maxHeight: 300,
    spaceBelow: 180,
  });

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
            setActive(-1);
            setOpen(true);
          }}
          onClick={() => {
            setFiltering(false);
            setOpen(true);
          }}
          onChange={(event) => {
            onChange(event.target.value);
            setFiltering(true);
            setActive(-1);
            setOpen(true);
          }}
          onBlur={(event) => {
            if (event.relatedTarget instanceof Node && panel.current?.contains(event.relatedTarget))
              return;
            setOpen(false);
          }}
          onKeyDown={(event) => {
            if (event.key === 'ArrowDown') {
              event.preventDefault();
              setOpen(true);
              setActive((prev) =>
                options.length === 0 ? -1 : prev < 0 ? 0 : Math.min(options.length - 1, prev + 1),
              );
              return;
            }
            if (event.key === 'ArrowUp') {
              event.preventDefault();
              setActive((prev) =>
                options.length === 0 ? -1 : prev <= 0 ? options.length - 1 : prev - 1,
              );
              return;
            }
            if (event.key === 'Enter' && open && activeIndex >= 0 && options[activeIndex]) {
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
                ? '正在获取模型列表…'
                : error
                  ? `获取模型列表失败（可手动输入）`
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
              {loading ? '正在获取模型列表…' : '刷新模型列表'}
            </button>
          )}
        </div>
      )}
    </div>
  );
}
