import type { ReactNode } from 'react';

export function RowActions({
  onDetail,
  onEdit,
  onDelete,
  extra,
  disabled = false,
}: {
  onDetail: () => void;
  onEdit: () => void;
  onDelete: () => void;
  extra?: ReactNode;
  disabled?: boolean;
}) {
  return (
    <div className="row-actions">
      {extra}
      <button type="button" className="text-button" disabled={disabled} onClick={onDetail}>
        详情
      </button>
      <button type="button" className="text-button" disabled={disabled} onClick={onEdit}>
        编辑
      </button>
      <button type="button" className="text-button danger" disabled={disabled} onClick={onDelete}>
        删除
      </button>
    </div>
  );
}
