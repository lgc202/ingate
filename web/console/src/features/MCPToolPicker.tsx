import { useState } from 'react';

const maxTools = 128;
const toolNamePattern = /^[A-Za-z0-9_.-]{1,128}$/;

export function MCPToolPicker({
  names,
  selected,
  loading,
  error,
  canLoad,
  onRefresh,
  onChange,
}: {
  names: string[];
  selected: string[];
  loading: boolean;
  error?: string;
  canLoad: boolean;
  onRefresh: () => void;
  onChange: (names: string[]) => void;
}) {
  const [search, setSearch] = useState('');
  const [showManual, setShowManual] = useState(false);
  const [manualName, setManualName] = useState('');
  const nameToAdd = manualName.trim();
  const atLimit = selected.length >= maxTools;
  const canAdd = toolNamePattern.test(nameToAdd) && !selected.includes(nameToAdd) && !atLimit;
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
        <button
          type="button"
          className="button small"
          disabled={!canLoad || loading}
          onClick={onRefresh}
        >
          {error ? '重试' : '刷新'}
        </button>
      </div>
      {loading && <p role="status">正在加载工具目录…</p>}
      {error && <p role="alert">{error}</p>}
      {!canLoad && <p>选择目标服务并填写上游 MCP 路径后可加载目录。</p>}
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
                {canLoad && !loading && !error && !available.has(name) && (
                  <small className="muted">未在目录中</small>
                )}
              </label>
            );
          })}
        </div>
      ) : (
        canLoad && !loading && !error && <p>{query ? '没有匹配的工具。' : '工具目录为空。'}</p>
      )}
      {showManual ? (
        <>
          <div className="mcp-tool-picker-search">
            <input
              aria-label="手填工具名"
              placeholder="填写工具的准确名称"
              maxLength={128}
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
          {nameToAdd && !toolNamePattern.test(nameToAdd) && (
            <p role="alert">工具名只能包含字母、数字、下划线、连字符和点。</p>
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
