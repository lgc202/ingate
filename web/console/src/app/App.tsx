import { Component, useEffect, useRef, useState, type ReactNode, type FormEvent } from 'react';
import { NavLink, Navigate, Route, Routes, useMatch, useSearchParams } from 'react-router-dom';
import {
  Layers3,
  Activity,
  GitBranch,
  Server,
  KeyRound,
  ChevronDown,
  LogOut,
  Lock,
  Moon,
  Sun,
  ArrowRight,
  Check,
  RefreshCw,
} from 'lucide-react';
import { ResourcePage } from '../features/ResourcePage';
import { CredentialsPage } from '../features/CredentialsPage';
import { AccessLogsPage } from '../features/AccessLogsPage';
import { ObservabilityMetrics } from '../features/ObservabilityMetrics';
import { ObservabilityPage } from '../features/ObservabilityPage';
import { APIError, errorMessage, request } from '../api/client';
import { createNamespace, listNamespaces, type NamespaceItem } from '../api/namespaces';
import { Login } from '../features/Login';
import { StatePanel } from '../components/ui';
import { ChangePasswordModal } from '../components/ChangePasswordModal';

const RECENT_NS_KEY = 'ingate:recent-namespaces';
const THEME_KEY = 'ingate:theme';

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

class ErrorBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  render() {
    if (this.state.failed)
      return (
        <StatePanel
          title="页面无法显示"
          message="请重新载入页面；尚未提交的内容不会自动保存。"
          onRetry={() => window.location.reload()}
        />
      );

    return this.props.children;
  }
}

export function App() {
  const [params, setParams] = useSearchParams();
  const namespace = params.get('namespace') ?? '';
  const onRequestLogs = useMatch('/observability/requests');
  const [draftNamespace, setDraftNamespace] = useState(namespace);
  const [recentNamespaces, setRecentNamespaces] = useState<string[]>(loadRecentNamespaces);
  const [namespaces, setNamespaces] = useState<NamespaceItem[]>([]);
  const [namespacesLoading, setNamespacesLoading] = useState(false);
  const [namespacesError, setNamespacesError] = useState('');
  const [namespaceRevision, setNamespaceRevision] = useState(0);
  const [newNamespaceName, setNewNamespaceName] = useState('');
  const [creatingNamespace, setCreatingNamespace] = useState(false);
  const [createNamespaceError, setCreateNamespaceError] = useState('');
  const namespaceMenu = useRef<HTMLDetailsElement>(null);
  const [account, setAccount] = useState('');
  const [checkingAccount, setCheckingAccount] = useState(true);
  const [accountError, setAccountError] = useState('');
  const [changingPassword, setChangingPassword] = useState(false);
  const [passwordNotice, setPasswordNotice] = useState('');
  const [theme, setTheme] = useState<'light' | 'dark'>(() => {
    try {
      const saved = localStorage.getItem(THEME_KEY);
      if (saved === 'dark' || saved === 'light') return saved;
    } catch {
      /* ignore */
    }
    return 'light';
  });

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    try {
      localStorage.setItem(THEME_KEY, theme);
    } catch {
      /* ignore */
    }
  }, [theme]);

  useEffect(() => {
    setDraftNamespace(namespace);
    if (namespace) setRecentNamespaces(saveRecentNamespace(namespace));
  }, [namespace]);

  useEffect(() => {
    if (!passwordNotice) return;
    const timer = setTimeout(() => setPasswordNotice(''), 4000);
    return () => clearTimeout(timer);
  }, [passwordNotice]);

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
    const controller = new AbortController();
    request<{ account: { username: string } }>('/accounts/me', {
      signal: controller.signal,
    })
      .then(
        (reply) => {
          if (!controller.signal.aborted) setAccount(reply.account.username);
        },
        (cause) => {
          if (!controller.signal.aborted && !(cause instanceof APIError && cause.status === 401)) {
            setAccountError(errorMessage(cause));
          }
        },
      )
      .finally(() => {
        if (!controller.signal.aborted) setCheckingAccount(false);
      });

    const expired = () => setAccount('');
    window.addEventListener('ingate:unauthorized', expired);

    return () => {
      controller.abort();
      window.removeEventListener('ingate:unauthorized', expired);
    };
  }, []);

  useEffect(() => {
    if (!account) {
      setNamespaces([]);
      setNamespacesError('');
      return;
    }

    const controller = new AbortController();
    setNamespacesLoading(true);
    setNamespacesError('');
    listNamespaces(200, '', controller.signal)
      .then(
        (page) => {
          if (controller.signal.aborted) return;
          const sorted = [...page.items].sort((a, b) => a.name.localeCompare(b.name));
          setNamespaces(sorted);
        },
        (cause) => {
          if (!controller.signal.aborted) setNamespacesError(errorMessage(cause));
        },
      )
      .finally(() => {
        if (!controller.signal.aborted) setNamespacesLoading(false);
      });

    return () => controller.abort();
  }, [account, namespaceRevision]);

  useEffect(() => {
    if (!account || namespace || namespaces.length === 0) return;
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
  }, [account, namespace, namespaces, recentNamespaces, params, setParams]);

  if (checkingAccount) return <StatePanel title="正在验证会话" />;
  if (accountError)
    return (
      <StatePanel
        title="无法连接管理服务"
        message={accountError}
        onRetry={() => window.location.reload()}
      />
    );
  if (!account) return <Login onLogin={setAccount} />;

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

  const handleCreateNamespace = async (event: FormEvent) => {
    event.preventDefault();
    const trimmed = newNamespaceName.trim();
    if (!trimmed || creatingNamespace) return;
    setCreatingNamespace(true);
    setCreateNamespaceError('');
    try {
      const created = await createNamespace(trimmed);
      setNewNamespaceName('');
      setNamespaces((current) =>
        current.some((item) => item.name === created.name)
          ? current
          : [...current, created].sort((a, b) => a.name.localeCompare(b.name)),
      );
      switchNamespace(created.name);
    } catch (cause) {
      setCreateNamespaceError(errorMessage(cause));
    } finally {
      setCreatingNamespace(false);
    }
  };

  const navigation = [
    { path: '/gateways', label: '网关', icon: Layers3 },
    { path: '/routes', label: '路由', icon: GitBranch },
    { path: '/services', label: '服务', icon: Server },
    { path: '/credentials', label: '凭据', icon: KeyRound },
    { path: '/observability', label: '可观测性', icon: Activity },
  ];
  const search = namespace ? '?' + new URLSearchParams({ namespace }) : '';

  const requireNamespace = (element: ReactNode) =>
    namespace ? (
      element
    ) : (
      <StatePanel title="选择命名空间" message="在左侧顶部选择或输入要管理的命名空间。" />
    );

  return (
    <ErrorBoundary>
      <div className="shell">
        <aside className="sidebar">
          <div className="sidebar-top">
            <div className="brand">
              <span className="brand-mark" aria-hidden="true">
                <ArrowRight />
              </span>
              <strong>Ingate</strong>
            </div>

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
                      onClick={() => setNamespaceRevision((value) => value + 1)}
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

                <form
                  className="namespace-form"
                  onSubmit={(event) => void handleCreateNamespace(event)}
                >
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
                      if (createNamespaceError) setCreateNamespaceError('');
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
          </div>

          <nav aria-label="主导航">
            {navigation.map((item) => (
              <NavLink
                key={item.path}
                to={item.path + search}
                className="nav-item"
                aria-label={item.label}
                title={item.label}
              >
                <item.icon aria-hidden="true" />
                <span>{item.label}</span>
              </NavLink>
            ))}
          </nav>

          <footer className="sidebar-footer">
            <div className="account-info">
              <span className="account-avatar" aria-hidden="true">
                {(account[0] || 'A').toUpperCase()}
              </span>
              <span className="account-name" title={account}>
                {account}
              </span>
            </div>
            <div className="sidebar-footer-actions">
              <button
                type="button"
                className="icon-button"
                aria-label={theme === 'light' ? '切换到深色模式' : '切换到浅色模式'}
                title={theme === 'light' ? '深色模式' : '浅色模式'}
                onClick={() => setTheme((current) => (current === 'light' ? 'dark' : 'light'))}
              >
                {theme === 'light' ? <Moon /> : <Sun />}
              </button>
              <button
                type="button"
                className="icon-button"
                aria-label="修改密码"
                title="修改密码"
                onClick={() => setChangingPassword(true)}
              >
                <Lock />
              </button>
              <button
                type="button"
                className="icon-button"
                aria-label="退出登录"
                title="退出登录"
                onClick={async () => {
                  try {
                    await request('/auth/logout', { method: 'POST', body: '{}' });
                    setAccount('');
                  } catch (cause) {
                    setAccountError(errorMessage(cause));
                  }
                }}
              >
                <LogOut />
              </button>
            </div>
          </footer>
        </aside>

        <div className="workspace">
          {passwordNotice && (
            <div className="notice success" role="status">
              {passwordNotice}
              <button type="button" aria-label="关闭提示" onClick={() => setPasswordNotice('')}>
                ×
              </button>
            </div>
          )}
          <main className="content">
            <Routes>
              <Route
                path="/gateways"
                element={requireNamespace(
                  <ResourcePage
                    key={namespace + '/gateways'}
                    namespace={namespace}
                    page="gateways"
                  />,
                )}
              />
              <Route
                path="/routes"
                element={requireNamespace(
                  <ResourcePage key={namespace + '/routes'} namespace={namespace} page="routes" />,
                )}
              />
              <Route
                path="/services"
                element={requireNamespace(
                  <ResourcePage
                    key={namespace + '/services'}
                    namespace={namespace}
                    page="services"
                  />,
                )}
              />
              <Route
                path="/credentials"
                element={requireNamespace(
                  <CredentialsPage namespace={namespace} key={namespace} />,
                )}
              />
              <Route
                path="/observability"
                element={requireNamespace(<ObservabilityPage namespace={namespace} />)}
              >
                <Route
                  index
                  element={
                    <ObservabilityMetrics
                      namespace={namespace}
                      view="traffic"
                      key={namespace + '/traffic'}
                    />
                  }
                />
                <Route
                  path="models"
                  element={
                    <ObservabilityMetrics
                      namespace={namespace}
                      view="models"
                      key={namespace + '/models'}
                    />
                  }
                />
                <Route
                  path="mcp"
                  element={
                    <ObservabilityMetrics
                      namespace={namespace}
                      view="mcp"
                      key={namespace + '/mcp'}
                    />
                  }
                />
                <Route
                  path="requests"
                  element={<AccessLogsPage namespace={namespace} key={namespace} />}
                />
              </Route>
              <Route
                path="/access-logs"
                element={
                  <Navigate
                    replace
                    to={{ pathname: '/observability/requests', search: params.toString() }}
                  />
                }
              />
              <Route path="*" element={<Navigate replace to={'/gateways' + search} />} />
            </Routes>
          </main>
        </div>
      </div>

      {changingPassword && (
        <ChangePasswordModal
          onClose={() => setChangingPassword(false)}
          onChanged={() => {
            setChangingPassword(false);
            setPasswordNotice('密码已修改。');
          }}
        />
      )}
    </ErrorBoundary>
  );
}
