import { type FormEvent } from 'react';
import { RefreshCw } from 'lucide-react';
import { labels, type Kind } from '../../domain/resources';
import { InsetField } from '../../components/ui';
import { ResourcePicker } from '../../components/ResourcePicker';

export type ResourceFilters = { displayName: string; gatewayName: string; backendName: string };

export function ResourceToolbar({
  namespace,
  kind,
  routeFilters,
  label,
  draft,
  onDraftChange,
  onApply,
  onReset,
  onRefresh,
  busy,
  fetching,
  syncing,
}: {
  namespace: string;
  kind: Kind;
  routeFilters: boolean;
  label: string;
  draft: ResourceFilters;
  onDraftChange: (filters: ResourceFilters) => void;
  onApply: (event: FormEvent) => void;
  onReset: () => void;
  onRefresh: () => void;
  busy: boolean;
  fetching: boolean;
  syncing: boolean;
}) {
  const routeServiceKind =
    kind === 'model-routes' ? 'ai-backends' : kind === 'mcp-routes' ? 'mcp-backends' : 'backends';
  const routeServiceLabel = labels[routeServiceKind];
  return (
    <form className={'filter-bar' + (routeFilters ? ' routes' : ' single')} onSubmit={onApply}>
      <InsetField label={label + '名称'}>
        <input
          aria-label={label + '名称查询'}
          placeholder={'请输入' + label + '名称'}
          value={draft.displayName}
          onChange={(event) => onDraftChange({ ...draft, displayName: event.target.value })}
        />
      </InsetField>
      {routeFilters && (
        <>
          <InsetField label="入口网关" className="inset-picker">
            <ResourcePicker
              namespace={namespace}
              kind="gateways"
              label="入口网关"
              required={false}
              value={draft.gatewayName}
              onChange={(gatewayName) => onDraftChange({ ...draft, gatewayName })}
            />
          </InsetField>
          <InsetField label={routeServiceLabel} className="inset-picker">
            <ResourcePicker
              key={routeServiceKind}
              namespace={namespace}
              kind={routeServiceKind}
              label={routeServiceLabel}
              required={false}
              value={draft.backendName}
              onChange={(backendName) => onDraftChange({ ...draft, backendName })}
            />
          </InsetField>
        </>
      )}
      <div className="filter-actions">
        <button type="button" className="button" onClick={onReset}>
          重置
        </button>
        <button type="submit" className="button primary">
          查询
        </button>
        <button
          type="button"
          className="icon-button"
          aria-label="刷新列表"
          title="刷新列表"
          disabled={fetching || busy}
          onClick={onRefresh}
        >
          <RefreshCw className={fetching || syncing ? 'spinning' : ''} />
        </button>
      </div>
    </form>
  );
}
