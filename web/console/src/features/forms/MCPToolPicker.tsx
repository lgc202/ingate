import { useState } from 'react';
import { isMCPToolName, maxMCPToolNameLength, maxMCPTools } from '../../domain/mcpRoute';

export function MCPToolPicker({
  names,
  selected,
  loading,
  errors = [],
  canLoad,
  emptyMessage = '选择 MCP 服务后可加载工具目录。',
  maxNameLength = maxMCPToolNameLength,
  onRefresh,
  onChange,
}: {
  names: string[];
  selected: string[];
  loading: boolean;
  errors?: string[];
  canLoad: boolean;
  emptyMessage?: string;
  maxNameLength?: number;
  onRefresh?: () => void;
  onChange: (names: string[]) => void;
}) {
  const [search, setSearch] = useState('');
  const [showManual, setShowManual] = useState(false);
  const [manualName, setManualName] = useState('');
  const nameToAdd = manualName.trim();
  const atLimit = selected.length >= maxMCPTools;
  const validName = isMCPToolName(nameToAdd) && nameToAdd.length <= maxNameLength;
  const canAdd = validName && !selected.includes(nameToAdd) && !atLimit;
  const query = search.trim().toLowerCase();
  const chosen = new Set(selected);
  const available = new Set(names);
  const visible = [...new Set([...selected, ...names])].filter((name) =>
    name.toLowerCase().includes(query),
  );

  function addTool() {
    if (!canAdd) return;

    onChange([...selected, nameToAdd]);
    setManualName('');
    setSearch('');
    setShowManual(false);
  }

  return (
    <div className="mcp-tool-picker">
      <div className="drawer-section-head">
        <strong>允许的工具</strong>
        <span className="muted">
          已选 {selected.length}
          {atLimit && '，已达上限'}
        </span>
      </div>
      <div className="mcp-tool-picker-search">
        <input
          type="search"
          aria-label="搜索工具"
          placeholder="搜索工具名"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === 'Enter') event.preventDefault();
          }}
        />
        {onRefresh && (
          <button
            type="button"
            className="button small"
            disabled={!canLoad || loading}
            onClick={onRefresh}
          >
            {errors.length ? '重试' : '刷新'}
          </button>
        )}
      </div>
      {loading && <p role="status">正在加载工具目录…</p>}
      {errors.map((error) => (
        <p className="error" role="alert" key={error}>
          {error}
        </p>
      ))}
      {!canLoad && <p>{emptyMessage}</p>}
      {visible.length ? (
        <div className="model-checklist">
          {visible.map((name) => {
            const checked = chosen.has(name);
            return (
              <label
                className={checked ? 'model-check-item active' : 'model-check-item'}
                key={name}
              >
                <input
                  type="checkbox"
                  checked={checked}
                  disabled={!checked && atLimit}
                  onChange={(event) =>
                    onChange(
                      event.target.checked
                        ? [...selected, name]
                        : selected.filter((item) => item !== name),
                    )
                  }
                />
                <span className="mono">{name}</span>
                {canLoad && !loading && !errors.length && !available.has(name) && (
                  <small className="muted">未在目录中</small>
                )}
              </label>
            );
          })}
        </div>
      ) : (
        canLoad &&
        !loading &&
        !errors.length && <p>{query ? '没有匹配的工具。' : '工具目录为空。'}</p>
      )}
      {showManual ? (
        <>
          <div className="mcp-tool-picker-search">
            <input
              aria-label="手填工具名"
              placeholder="填写工具的准确名称"
              maxLength={maxNameLength}
              spellCheck={false}
              value={manualName}
              onChange={(event) => setManualName(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Enter') {
                  event.preventDefault();
                  addTool();
                }
              }}
            />
            <button type="button" className="button small" disabled={!canAdd} onClick={addTool}>
              添加
            </button>
          </div>
          {nameToAdd && !validName && (
            <p role="alert">请输入 1 到 {maxNameLength} 个字母、数字、下划线、连字符或点。</p>
          )}
          {selected.includes(nameToAdd) && <p>该工具已选。</p>}
        </>
      ) : (
        <button
          type="button"
          className="text-button mcp-tool-picker-manual"
          disabled={atLimit}
          onClick={() => setShowManual(true)}
        >
          手动添加工具名
        </button>
      )}
    </div>
  );
}
