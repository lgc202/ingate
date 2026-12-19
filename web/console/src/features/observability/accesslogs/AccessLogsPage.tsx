import { useMemo, useState } from 'react';
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { useSearchParams } from 'react-router-dom';
import { errorMessage } from '../../../api/client';
import { listAccessLogs, type AccessLog } from '../../../api/observability';
import { listSecurityResources } from '../../../api/security';
import { securityKey } from '../../../api/securityQueries';
import { useConsumerDisplayNames } from '../../../components/useConsumerDisplayNames';
import { RequestDetail } from './RequestDetail';
import { RequestFilters } from './RequestFilters';
import { filterNames } from './logFilters';
import { RequestTable, logConsumerName } from './RequestTable';

export function AccessLogsPage({ namespace }: { namespace: string }) {
  const [params, setParams] = useSearchParams();
  const [pageSize, setPageSize] = useState(20);
  const [loadConsumerOptions, setLoadConsumerOptions] = useState(false);
  const consumers = useInfiniteQuery({
    queryKey: [...securityKey(namespace, 'consumers'), 'access-log-options'],
    enabled: loadConsumerOptions,
    initialPageParam: 1,
    queryFn: ({ pageParam, signal }) =>
      listSecurityResources(namespace, 'consumers', pageParam, 50, signal),
    getNextPageParam: ({ page, pageSize: size, total }) =>
      page * size < total ? page + 1 : undefined,
  });
  const consumerOptions = (consumers.data?.pages ?? []).flatMap(({ items }) =>
    items.map((item) => ({
      value: item.name,
      label: item.displayName || '未命名调用方',
      detail: item.name,
    })),
  );

  const loadConsumers = () => {
    if (consumers.isFetching) return;
    if (!loadConsumerOptions) setLoadConsumerOptions(true);
    else if (consumers.hasNextPage) void consumers.fetchNextPage();
    else if (consumers.isError) void consumers.refetch();
  };

  return (
    <RequestLogs
      key={params.toString()}
      namespace={namespace}
      params={params}
      onFiltersChange={setParams}
      consumerOptions={consumerOptions}
      consumerError={consumers.isError ? errorMessage(consumers.error) : ''}
      canLoadConsumers={!consumers.data || consumers.hasNextPage}
      loadConsumers={loadConsumers}
      consumerLoading={consumers.isFetching}
      pageSize={pageSize}
      onPageSizeChange={setPageSize}
    />
  );
}

function RequestLogs({
  namespace,
  params,
  onFiltersChange,
  consumerOptions,
  consumerError,
  canLoadConsumers,
  loadConsumers,
  consumerLoading,
  pageSize,
  onPageSizeChange,
}: Omit<Parameters<typeof RequestFilters>[0], 'onRefresh' | 'consumerLabels'> & {
  pageSize: number;
  onPageSizeChange: (size: number) => void;
}) {
  const [cursors, setCursors] = useState(['']);
  const [selected, setSelected] = useState<AccessLog>();
  const queryClient = useQueryClient();
  const query = new URLSearchParams({ pageSize: String(pageSize) });
  for (const name of filterNames) {
    const value = params.get(name);
    if (value) query.set(name, value);
  }
  const queryKey = ['access-logs', namespace, query.toString()] as const;
  const cursor = cursors.at(-1) ?? '';
  if (cursor) query.set('cursor', cursor);
  const {
    data: page,
    error,
    isFetching,
    refetch,
  } = useQuery({
    queryKey: [...queryKey, cursor],
    queryFn: ({ signal }) => listAccessLogs(namespace, query, signal),
  });
  const callers = [params.get('consumer') ?? '', ...(page?.items ?? []).map(logConsumerName)];
  const fetchedLabels = useConsumerDisplayNames(namespace, callers);
  const consumerLabels = useMemo(() => {
    if (consumerOptions.length === 0) return fetchedLabels;
    const merged = new Map(fetchedLabels);
    for (const option of consumerOptions) merged.set(option.value, option.label);
    return merged;
  }, [fetchedLabels, consumerOptions]);

  const refresh = (resetPage = false) => {
    if (resetPage && cursor) {
      void queryClient.invalidateQueries({ queryKey: [...queryKey, ''], exact: true });
      setCursors(['']);
    } else {
      void refetch();
    }
  };

  return (
    <section className="collection-body request-logs" aria-label="请求日志">
      <RequestFilters
        namespace={namespace}
        params={params}
        onFiltersChange={onFiltersChange}
        onRefresh={refresh}
        consumerOptions={consumerOptions}
        consumerLabels={consumerLabels}
        consumerError={consumerError}
        canLoadConsumers={canLoadConsumers}
        loadConsumers={loadConsumers}
        consumerLoading={consumerLoading}
      />
      <RequestTable
        page={page}
        failure={error ? errorMessage(error) : ''}
        fetching={isFetching}
        params={params}
        pageNumber={cursors.length}
        pageSize={pageSize}
        consumerLabels={consumerLabels}
        onRefresh={() => refresh()}
        onSelect={setSelected}
        onPageSizeChange={(size) => {
          setCursors(['']);
          onPageSizeChange(size);
        }}
        onPrevious={() => setCursors((current) => current.slice(0, -1))}
        onNext={() => {
          const token = page?.nextCursor;
          if (token) setCursors((current) => [...current, token]);
        }}
      />
      {selected && (
        <RequestDetail
          log={selected}
          namespace={namespace}
          consumerLabel={consumerLabels.get(logConsumerName(selected))}
          onClose={() => setSelected(undefined)}
        />
      )}
    </section>
  );
}
