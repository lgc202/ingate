import { Plus } from 'lucide-react';
import { Tabs } from '../../components/ui';
import { labels, shortTabLabels, type Kind } from '../../domain/resources';

export function ResourceHeader({
  kind,
  kinds,
  label,
  busy,
  notice,
  noticeTone,
  onCreate,
  onDismissNotice,
  changeKind,
}: {
  kind: Kind;
  kinds: Kind[];
  label: string;
  busy: boolean;
  notice: string;
  noticeTone: 'success' | 'warning' | 'error';
  onCreate: () => void;
  onDismissNotice: () => void;
  changeKind: (kind: Kind) => void;
}) {
  const createButtonLabel = '新建' + labels[kind];
  return (
    <>
      <header className="page-heading">
        <h1>{label}</h1>
        <button type="button" className="button primary" disabled={busy} onClick={onCreate}>
          <Plus />
          {createButtonLabel}
        </button>
      </header>

      {notice && (
        <div className={'notice ' + noticeTone} role={noticeTone === 'error' ? 'alert' : 'status'}>
          {notice}
          <button type="button" aria-label="关闭提示" onClick={onDismissNotice}>
            ×
          </button>
        </div>
      )}

      {kinds.length > 1 && (
        <Tabs
          label={label + '类型'}
          panelId="resource-panel"
          items={kinds.map((value) => ({ value, label: shortTabLabels[value] }))}
          value={kind}
          onChange={changeKind}
        />
      )}
    </>
  );
}
