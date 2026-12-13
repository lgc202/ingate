import { Plus } from 'lucide-react';
import { NoticeBanner, Tabs } from '../../components/ui';
import type { Notice } from '../../components/useNotice';
import { labels, shortTabLabels, type Kind } from '../../domain/resources';

export function ResourceHeader({
  kind,
  kinds,
  label,
  busy,
  notice,
  onCreate,
  onDismissNotice,
  changeKind,
}: {
  kind: Kind;
  kinds: Kind[];
  label: string;
  busy: boolean;
  notice?: Notice;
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

      <NoticeBanner notice={notice} onClose={onDismissNotice} />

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
