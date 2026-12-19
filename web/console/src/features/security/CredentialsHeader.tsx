import { Plus, RefreshCw } from 'lucide-react';
import { Breadcrumb, Tabs } from '../../components/ui';
import type { CredentialType, SecurityKind } from '../../domain/security';

export type SecurityTab = 'api_key' | 'tls' | 'ca_bundle' | 'consumers';

export function CredentialsHeader({
  kind,
  label,
  credentialType,
  consumerLabel,
  fetching,
  busy,
  canCreate,
  onTabChange,
  onRefresh,
  onCreate,
}: {
  kind: SecurityKind;
  label: string;
  credentialType: CredentialType;
  consumerLabel: string;
  fetching: boolean;
  busy: boolean;
  canCreate: boolean;
  onTabChange: (tab: SecurityTab) => void;
  onRefresh: () => void;
  onCreate: () => void;
}) {
  return (
    <div className="head-stack">
      {kind === 'consumer-keys' && (
        <Breadcrumb
          items={[
            { label: '调用方', onClick: () => onTabChange('consumers') },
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
          value={kind === 'consumers' ? 'consumers' : credentialType}
          onChange={onTabChange}
          items={[
            { value: 'api_key', label: '服务凭据' },
            { value: 'tls', label: 'TLS 证书' },
            { value: 'ca_bundle', label: '自定义 CA' },
            { value: 'consumers', label: '调用方' },
          ]}
        />
      )}
    </div>
  );
}
