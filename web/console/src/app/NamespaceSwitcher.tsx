import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useMatch, useSearchParams } from 'react-router-dom';
import { Check, ChevronDown, RefreshCw } from 'lucide-react';
import { errorMessage } from '../api/client';
import { createNamespace, listNamespaces, type NamespaceItem } from '../api/namespaces';

const RECENT_NS_KEY = 'ingate:recent-namespaces';
const namespaceKey = ['namespaces'] as const;
const emptyNamespaces: NamespaceItem[] = [];

export function NamespaceSwitcher({ namespace }: { namespace: string }) {
  const [params, setParams] = useSearchParams();
  const onRequestLogs = useMatch('/observability/requests');
  const [draftNamespace, setDraftNamespace] = useState(namespace);
  const [recentNamespaces, setRecentNamespaces] = useState<string[]>(loadRecentNamespaces);
  const [newNamespaceName, setNewNamespaceName] = useState('');
  const namespaceMenu = useRef<HTMLDetailsElement>(null);
  const queryClient = useQueryClient();
  const result = useQuery({
    queryKey: namespaceKey,
    queryFn: async ({ signal }) =>
      (await listNamespaces(200, '', signal)).items.sort(compareNamespaces),
  });
  const namespaces = result.data ?? emptyNamespaces;
  const namespacesLoading = result.isFetching;
  const namespacesError = result.isError ? errorMessage(result.error) : '';
  const creation = useMutation({ mutationFn: createNamespace });
  const creatingNamespace = creation.isPending;
  const createNamespaceError = creation.isError ? errorMessage(creation.error) : '';

  useEffect(() => {
    setDraftNamespace(namespace);
    if (namespace) setRecentNamespaces(saveRecentNamespace(namespace));
  }, [namespace]);

  useEffect(() => {
    const outside = (event: PointerEvent) => {
      const menu = namespaceMenu.current;
      if (menu && !menu.contains(event.target as Node)) menu.open = false;
    };
    const keyboard = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && namespaceMenu.current) namespaceMenu.current.open = false;
    };
    document.addEventListener('pointerdown', outside);
    document.addEventListener('keydown', keyboard);
    return () => {
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('keydown', keyboard);
    };
  }, []);

  useEffect(() => {
    if (namespace || namespaces.length === 0) return;
    const active = namespaces.filter((item) => item.phase !== 'Terminating');
    const candidates = active.length > 0 ? active : namespaces;
    const recentMatch = recentNamespaces.find((name) =>
      candidates.some((item) => item.name === name),
    );
    const preferred =
      recentMatch ??
      candidates.find((item) => !item.name.startsWith('kube-'))?.name ??
      candidates[0].name;
    if (!preferred) return;
    const next = new URLSearchParams(params);
    next.set('namespace', preferred);
    setParams(next, { replace: true });
  }, [namespace, namespaces, recentNamespaces, params, setParams]);

  const switchNamespace = (nextNamespace: string) => {
    const trimmed = nextNamespace.trim();
    if (!trimmed) return;
    const next = new URLSearchParams(params);
    next.set('namespace', trimmed);
    next.delete('gatewayName');
    next.delete('backendName');
    if (trimmed !== namespace && onRequestLogs) {
      next.delete('consumerName');
      next.delete('requestId');
      next.delete('requestedModel');
      next.delete('upstreamModel');
    }
    if (trimmed !== namespace && next.get('view') === 'consumer-keys') {
      next.set('view', 'consumers');
      next.delete('consumerName');
    }
    setParams(next);
    namespaceMenu.current?.removeAttribute('open');
  };

  const selectNamespace = (event: FormEvent) => {
    event.preventDefault();
    switchNamespace(draftNamespace);
  };

  const handleCreateNamespace = (event: FormEvent) => {
    event.preventDefault();
    const trimmed = newNamespaceName.trim();
    if (!trimmed || creatingNamespace) return;
    creation.mutate(trimmed, {
      onSuccess: (created) => {
        setNewNamespaceName('');
        queryClient.setQueryData<NamespaceItem[]>(namespaceKey, (current = []) =>
          current.some((item) => item.name === created.name)
            ? current
            : [...current, created].sort(compareNamespaces),
        );
        void queryClient.invalidateQueries({ queryKey: namespaceKey });
        switchNamespace(created.name);
      },
    });
  };

  return (
    <details className="namespace-menu" ref={namespaceMenu}>
      <summary>
        <span className="ns-summary-text">
          <span className="ns-prefix">空间</span>
          <strong>{namespace || '请选择'}</strong>
        </span>
        <ChevronDown />
      </summary>
      <div className="namespace-popover">
        <div className="ns-list-section">
          <div className="ns-section-head">
            <span className="ns-recent-label">命名空间</span>
            <button
              type="button"
              className="ns-refresh-button"
              aria-label="刷新命名空间列表"
              title="刷新命名空间列表"
              disabled={namespacesLoading}
              onClick={() => void result.refetch()}
            >
              <RefreshCw className={namespacesLoading ? 'spinning' : ''} />
            </button>
          </div>

          {namespacesError ? (
            <div className="ns-inline-error" role="alert">
              {namespacesError}
            </div>
          ) : namespacesLoading && namespaces.length === 0 ? (
            <p className="ns-empty muted">正在读取命名空间…</p>
          ) : namespaces.length > 0 ? (
            <div className="ns-list" role="listbox" aria-label="命名空间列表">
              {namespaces.map((item) => (
                <button
                  key={item.name}
                  type="button"
                  role="option"
                  aria-selected={item.name === namespace}
                  className={item.name === namespace ? 'ns-option active' : 'ns-option'}
                  onClick={() => switchNamespace(item.name)}
                >
                  <span className="ns-option-name">{item.name}</span>
                  {item.phase === 'Terminating' ? (
                    <span className="ns-option-phase">删除中</span>
                  ) : item.name === namespace ? (
                    <Check aria-hidden="true" />
                  ) : null}
                </button>
              ))}
            </div>
          ) : (
            <p className="ns-empty muted">暂无命名空间，可在下方创建。</p>
          )}
        </div>

        <form className="namespace-form" onSubmit={(event) => void handleCreateNamespace(event)}>
          <label htmlFor="new-namespace">新建命名空间</label>
          <input
            id="new-namespace"
            value={newNamespaceName}
            required
            maxLength={63}
            pattern="[a-z0-9](([a-z0-9]|-)*[a-z0-9])?"
            placeholder="小写字母、数字或连字符"
            autoComplete="off"
            disabled={creatingNamespace}
            onChange={(event) => {
              setNewNamespaceName(event.target.value);
              if (creation.isError) creation.reset();
            }}
          />
          <button className="button primary" type="submit" disabled={creatingNamespace}>
            {creatingNamespace ? '创建中' : '新建'}
          </button>
          {createNamespaceError && (
            <div className="ns-inline-error" role="alert">
              {createNamespaceError}
            </div>
          )}
        </form>

        {namespacesError && (
          <form className="namespace-form" onSubmit={selectNamespace}>
            <label htmlFor="namespace">手动切换命名空间</label>
            <input
              id="namespace"
              value={draftNamespace}
              required
              maxLength={63}
              pattern="[a-z0-9](([a-z0-9]|-)*[a-z0-9])?"
              placeholder="输入命名空间名称"
              autoComplete="off"
              onChange={(event) => setDraftNamespace(event.target.value)}
            />
            <button className="button" type="submit">
              切换
            </button>
          </form>
        )}
      </div>
    </details>
  );
}

function loadRecentNamespaces(): string[] {
  try {
    const raw = localStorage.getItem(RECENT_NS_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed)
      ? parsed.filter((item): item is string => typeof item === 'string' && item.length > 0)
      : [];
  } catch {
    return [];
  }
}

function saveRecentNamespace(namespace: string): string[] {
  const next = [namespace, ...loadRecentNamespaces().filter((item) => item !== namespace)].slice(
    0,
    6,
  );
  try {
    localStorage.setItem(RECENT_NS_KEY, JSON.stringify(next));
  } catch {
    /* ignore storage errors */
  }
  return next;
}

function compareNamespaces(a: NamespaceItem, b: NamespaceItem) {
  return a.name.localeCompare(b.name);
}
