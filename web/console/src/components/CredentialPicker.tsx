import { useEffect, useState } from 'react';
import { getSecurityResource } from '../api/security';
import { useSecurityPage } from '../api/useSecurityPage';
import { APIError, errorMessage } from '../api/client';
import { credentialTitle, type Credential } from '../domain/security';

export function CredentialPicker({
  namespace,
  value,
  onChange,
}: {
  namespace: string;
  value: string;
  onChange: (value: string) => void;
}) {
  const [tokens, setTokens] = useState(['']);
  const [pageIndex, setPageIndex] = useState(0);
  const [revision, setRevision] = useState(0);
  const [selected, setSelected] = useState<Credential>();
  const [selectionError, setSelectionError] = useState('');
  const result = useSecurityPage(namespace, 'credentials', 20, tokens[pageIndex], revision);
  const items = result.page?.items ?? [];

  useEffect(() => {
    setSelected(undefined);
    setSelectionError('');
    if (!value) return;
    const controller = new AbortController();
    getSecurityResource(namespace, 'credentials', value, controller.signal).then(
      (credential) => {
        if (!controller.signal.aborted) setSelected(credential);
      },
      (cause) => {
        // 原生策略也可引用未纳入凭据管理的 Secret，保留其引用标识。
        if (cause instanceof APIError && cause.status === 404) return;
        if (!controller.signal.aborted) setSelectionError(errorMessage(cause));
      },
    );

    return () => controller.abort();
  }, [namespace, value, revision]);

  return (
    <div className="resource-picker">
      <select
        aria-label="上游凭据"
        required
        value={value}
        onChange={(event) => onChange(event.target.value)}
      >
        <option value="">{result.loading ? '正在加载…' : '请选择凭据'}</option>
        {value && !items.some((item) => item.name === value) && (
          <option value={value}>
            {selected?.name === value ? credentialTitle(selected) : '当前凭据引用'} · {value}
          </option>
        )}
        {items.map((credential) => (
          <option key={credential.name} value={credential.name}>
            {credentialTitle(credential)} · {credential.name}
          </option>
        ))}
      </select>
      {(pageIndex > 0 || result.page?.nextPageToken) && (
        <div className="picker-pages">
          <button
            type="button"
            disabled={result.loading || pageIndex === 0}
            onClick={() => setPageIndex((index) => index - 1)}
          >
            上一页
          </button>
          <span>第 {pageIndex + 1} 页</span>
          <button
            type="button"
            disabled={result.loading || !result.page?.nextPageToken}
            onClick={() => {
              setTokens((previous) => [
                ...previous.slice(0, pageIndex + 1),
                result.page!.nextPageToken,
              ]);
              setPageIndex((index) => index + 1);
            }}
          >
            下一页
          </button>
        </div>
      )}
      {result.error !== undefined && (
        <div>
          <p className="error" role="alert">
            {errorMessage(result.error)}
          </p>
          <button
            className="text-button"
            type="button"
            onClick={() => {
              setTokens(['']);
              setPageIndex(0);
              setRevision((value) => value + 1);
            }}
          >
            重新加载凭据
          </button>
        </div>
      )}
      {selectionError && (
        <p className="error" role="alert">
          {selectionError}
        </p>
      )}
    </div>
  );
}

export function CredentialName({ namespace, name }: { namespace: string; name: string }) {
  const key = JSON.stringify([namespace, name]);
  const [resolved, setResolved] = useState<{ key: string; label: string }>();

  useEffect(() => {
    const controller = new AbortController();
    getSecurityResource(namespace, 'credentials', name, controller.signal).then(
      (credential) => {
        if (!controller.signal.aborted) setResolved({ key, label: credentialTitle(credential) });
      },
      () => {
        /* 原生策略可引用外部维护的 Secret，详情保留实际引用名称。 */
      },
    );

    return () => controller.abort();
  }, [namespace, name, key]);

  return <span title={name}>{resolved?.key === key ? resolved.label : name}</span>;
}
