import { Component, useEffect, useState, type ReactNode } from 'react';
import { useSearchParams } from 'react-router-dom';
import { Login } from '../features/auth/Login';
import { StatePanel } from '../components/ui';
import { ChangePasswordModal } from '../components/ChangePasswordModal';
import { Sidebar } from './Sidebar';
import { WorkspaceRoutes } from './WorkspaceRoutes';
import { useSession } from './useSession';
import { useTheme } from './useTheme';

export function App() {
  const [params] = useSearchParams();
  const namespace = params.get('namespace') ?? '';
  const search = namespace ? '?' + new URLSearchParams({ namespace }) : '';
  const { account, accountError, checkingAccount, setAccount, endSession } = useSession();
  const { theme, toggleTheme } = useTheme();
  const [changingPassword, setChangingPassword] = useState(false);
  const [passwordNotice, setPasswordNotice] = useState('');
  useEffect(() => {
    if (!passwordNotice) return;
    const timer = setTimeout(() => setPasswordNotice(''), 4000);
    return () => clearTimeout(timer);
  }, [passwordNotice]);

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

  return (
    <ErrorBoundary>
      <div className="shell">
        <Sidebar
          account={account}
          namespace={namespace}
          search={search}
          theme={theme}
          onToggleTheme={toggleTheme}
          onChangePassword={() => setChangingPassword(true)}
          onLogout={() => void endSession()}
        />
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
            <WorkspaceRoutes namespace={namespace} search={search} params={params} />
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
