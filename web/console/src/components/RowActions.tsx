export function RowActions({
  onDetail,
  onEdit,
  onDelete,
  disabled = false,
}: {
  onDetail: () => void;
  onEdit: () => void;
  onDelete: () => void;
  disabled?: boolean;
}) {
  return (
    <div className="row-actions">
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
