import { useState } from 'react';
import { Play } from 'lucide-react';
import type { MCPTool } from '../../api/mcp-test';

const toolsPerPage = 10;

export function MCPToolList({
  tools,
  hidden,
  onSelect,
}: {
  tools: MCPTool[];
  hidden: boolean;
  onSelect: (tool: MCPTool) => void;
}) {
  const [page, setPage] = useState(1);
  if (hidden) return null;

  const pageCount = Math.ceil(tools.length / toolsPerPage);
  const visibleTools = tools.slice((page - 1) * toolsPerPage, page * toolsPerPage);

  return (
    <section className="drawer-section">
      <h3>
        工具 <span className="muted">{tools.length}</span>
      </h3>
      {tools.length === 0 ? (
        <p className="muted">该入口当前没有提供工具。</p>
      ) : (
        <ul
          key={page}
          className="mcp-tool-list mcp-tool-scroll"
          role="list"
          aria-label="当前页工具"
          tabIndex={0}
        >
          {visibleTools.map((tool) => (
            <li key={tool.name}>
              <div>
                <strong>{tool.title || tool.name}</strong>
                {tool.title && tool.title !== tool.name && <code>{tool.name}</code>}
                {tool.description && <small>{tool.description}</small>}
              </div>
              <button
                type="button"
                className="text-button"
                aria-label={'试运行 ' + tool.name}
                onClick={() => onSelect(tool)}
              >
                <Play size={13} aria-hidden="true" /> 试运行
              </button>
            </li>
          ))}
        </ul>
      )}
      {pageCount > 1 && (
        <nav className="drawer-section-head" aria-label="工具分页">
          <span className="muted">
            第 {page} / {pageCount} 页
          </span>
          <div className="drawer-section-head">
            <button
              type="button"
              className="button small"
              disabled={page === 1}
              onClick={() => setPage(page - 1)}
            >
              上一页
            </button>
            <button
              type="button"
              className="button small"
              disabled={page === pageCount}
              onClick={() => setPage(page + 1)}
            >
              下一页
            </button>
          </div>
        </nav>
      )}
    </section>
  );
}
