import type { ReactNode } from 'react';

export function PaginationBar({
  summary,
  pageSize,
  pageSizes = [20, 50, 100],
  pageLabel,
  selectDisabled = false,
  prevDisabled,
  nextDisabled,
  onPageSizeChange,
  onPrevious,
  onNext,
}: {
  summary: ReactNode;
  pageSize: number;
  pageSizes?: readonly number[];
  pageLabel?: ReactNode;
  selectDisabled?: boolean;
  prevDisabled: boolean;
  nextDisabled: boolean;
  onPageSizeChange: (size: number) => void;
  onPrevious: () => void;
  onNext: () => void;
}) {
  return (
    <footer className="pagination">
      <span>{summary}</span>
      <div>
        <label>
          每页{' '}
          <select
            aria-label="每页数量"
            disabled={selectDisabled}
            value={pageSize}
            onChange={(event) => onPageSizeChange(Number(event.target.value))}
          >
            {pageSizes.map((size) => (
              <option key={size}>{size}</option>
            ))}
          </select>{' '}
          条
        </label>
        <button type="button" className="button" disabled={prevDisabled} onClick={onPrevious}>
          上一页
        </button>
        {pageLabel && <span>{pageLabel}</span>}
        <button type="button" className="button" disabled={nextDisabled} onClick={onNext}>
          下一页
        </button>
      </div>
    </footer>
  );
}
