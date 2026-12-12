import type { LogFilters } from './logFilters';

export function AdvancedRequestFilters({
  draft,
  setDraft,
  requestType,
  open,
}: {
  draft: LogFilters;
  setDraft: (draft: LogFilters) => void;
  requestType: '' | 'model' | 'mcp';
  open: boolean;
}) {
  return (
    <div id="request-log-model-filters" className="request-log-model-filters" hidden={!open}>
      <label>
        请求类型
        <select
          value={requestType}
          onChange={(event) => {
            const value = event.target.value;
            if (value === 'model') {
              setDraft({
                ...draft,
                modelOnly: 'true',
                mcpOnly: '',
                mcpMethod: '',
                mcpName: '',
              });
            } else if (value === 'mcp') {
              setDraft({
                ...draft,
                modelOnly: '',
                requestedModel: '',
                upstreamModel: '',
                mcpOnly: 'true',
              });
            } else {
              setDraft({
                ...draft,
                modelOnly: '',
                requestedModel: '',
                upstreamModel: '',
                mcpOnly: '',
                mcpMethod: '',
                mcpName: '',
              });
            }
          }}
        >
          <option value="">全部请求</option>
          <option value="model">模型请求</option>
          <option value="mcp">MCP 请求</option>
        </select>
      </label>
      {requestType === 'mcp' ? (
        <>
          <label>
            MCP 方法
            <input
              placeholder="如 tools/call"
              maxLength={128}
              value={draft.mcpMethod}
              onChange={(event) => setDraft({ ...draft, mcpMethod: event.target.value })}
            />
          </label>
          <label>
            MCP 目标名
            <input
              placeholder="输入工具、资源或提示名"
              maxLength={255}
              value={draft.mcpName}
              onChange={(event) => setDraft({ ...draft, mcpName: event.target.value })}
            />
          </label>
        </>
      ) : (
        <>
          <label>
            对外模型
            <input
              placeholder="输入完整模型名"
              value={draft.requestedModel}
              onChange={(event) =>
                setDraft({
                  ...draft,
                  requestedModel: event.target.value,
                  mcpOnly: '',
                  mcpMethod: '',
                  mcpName: '',
                })
              }
            />
          </label>
          <label>
            实际模型
            <input
              placeholder="输入完整模型名"
              value={draft.upstreamModel}
              onChange={(event) =>
                setDraft({
                  ...draft,
                  upstreamModel: event.target.value,
                  mcpOnly: '',
                  mcpMethod: '',
                  mcpName: '',
                })
              }
            />
          </label>
        </>
      )}
    </div>
  );
}
