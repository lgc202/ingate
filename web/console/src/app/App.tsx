import { Component, useEffect, useState, type ErrorInfo, type ReactNode } from 'react';
import { useLocation, useSearchParams } from 'react-router-dom';
import { Login } from '../features/auth/Login';
import { StatePanel } from '../components/ui';
import { ChangePasswordModal } from '../components/ChangePasswordModal';
import { Sidebar } from './Sidebar';
import { WorkspaceRoutes } from './WorkspaceRoutes';
import { useSession } from './useSession';
import { useTheme } from './useTheme';

export function App() {
  const location = useLocation();
  const [params] = useSearchParams();
  const namespace = params.get('namespace') ?? '';
  const search = namespace ? '?' + new URLSearchParams({ namespace }) : '';
  const { account, accountError, checkingAccount, setAccount, endSession, clearSession } =
    useSession();
  const { theme, toggleTheme } = useTheme();
  const [changingPassword, setChangingPassword] = useState(false);
  const [loginNotice, setLoginNotice] = useState('');

  useEffect(() => {
    if (!account) setChangingPassword(false);
  }, [account]);

  if (checkingAccount) return <StatePanel title="正在验证会话" />;
  if (accountError)
    return (
      <StatePanel
        title="无法连接管理服务"
        message={accountError}
        onRetry={() => window.location.reload()}
      />
    );
  if (!account)
    return (
      <Login
        notice={loginNotice}
        onLogin={(username) => {
          setLoginNotice('');
          setAccount(username);
        }}
      />
    );

  return (
    <ErrorBoundary resetKey={location.pathname + location.search}>
      <div className="shell">
        <Sidebar
          account={account}
          namespace={namespace}
          search={search}
          theme={theme}
          onToggleTheme={toggleTheme}
          onChangePassword={() => setChangingPassword(true)}
          onLogout={() => {
            setLoginNotice('');
            void endSession();
          }}
        />
        <div className="workspace">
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
            setLoginNotice('密码已修改，请使用新密码重新登录。');
            clearSession();
          }}
        />
      )}
    </ErrorBoundary>
  );
}

class ErrorBoundary extends Component<
  { children: ReactNode; resetKey: string },
  { failed: boolean }
> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error('Console render error:', error, info);
  }

  componentDidUpdate(prevProps: { resetKey: string }) {
    if (this.state.failed && prevProps.resetKey !== this.props.resetKey) {
      this.setState({ failed: false });
    }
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
