import { Plus, RefreshCw } from 'lucide-react';
import { Breadcrumb, Tabs } from '../../components/ui';
import type { SecurityKind } from '../../domain/security';

export function CredentialsHeader({
  kind,
  label,
  certificateView,
  consumerLabel,
  fetching,
  busy,
  canCreate,
  onKindChange,
  onRefresh,
  onCreate,
}: {
  kind: SecurityKind;
  label: string;
  certificateView: boolean;
  consumerLabel: string;
  fetching: boolean;
  busy: boolean;
  canCreate: boolean;
  onKindChange: (kind: SecurityKind | 'certificates') => void;
  onRefresh: () => void;
  onCreate: () => void;
}) {
  return (
    <div className="head-stack">
      {kind === 'consumer-keys' && (
        <Breadcrumb
          items={[
            { label: '调用方', onClick: () => onKindChange('consumers') },
            { label: consumerLabel },
          ]}
        />
      )}
      <header className="page-heading">
        <h1>{kind === 'consumer-keys' ? label : '凭据与密钥'}</h1>
        <div className="page-actions">
          <button
            type="button"
            className="icon-button"
            aria-label="刷新列表"
            title="刷新列表"
            disabled={fetching || busy}
            onClick={onRefresh}
          >
            <RefreshCw className={fetching ? 'spinning' : ''} />
          </button>
          <button
            type="button"
            className="button primary"
            disabled={busy || !canCreate}
            onClick={onCreate}
          >
            <Plus />
            {kind === 'consumer-keys' ? '生成密钥' : '新建' + label}
          </button>
        </div>
      </header>
      {(kind === 'credentials' || kind === 'consumers') && (
        <Tabs
          label="凭据分类"
          panelId="security-content"
          value={certificateView ? 'certificates' : kind}
          onChange={onKindChange}
          items={[
            { value: 'credentials', label: '服务凭据' },
            { value: 'certificates', label: 'TLS 证书' },
            { value: 'consumers', label: '调用方' },
          ]}
        />
      )}
    </div>
  );
}
