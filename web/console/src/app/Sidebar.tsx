import { NavLink } from 'react-router-dom';
import {
  Activity,
  ArrowRight,
  Coins,
  GitBranch,
  KeyRound,
  Layers3,
  Lock,
  LogOut,
  Moon,
  Server,
  Shield,
  Sun,
} from 'lucide-react';
import { NamespaceSwitcher } from './NamespaceSwitcher';

const navigation = [
  { path: '/gateways', label: '网关', icon: Layers3 },
  { path: '/routes', label: '路由', icon: GitBranch },
  { path: '/services', label: '服务', icon: Server },
  { path: '/credentials', label: '凭据', icon: KeyRound },
  { path: '/security', label: '安全与资产', icon: Shield },
  { path: '/finops', label: 'FinOps 预算', icon: Coins },
  { path: '/observability', label: '可观测性', icon: Activity },
];

export function Sidebar({
  account,
  namespace,
  search,
  theme,
  onChangePassword,
  onToggleTheme,
  onLogout,
}: {
  account: string;
  namespace: string;
  search: string;
  theme: 'light' | 'dark';
  onChangePassword: () => void;
  onToggleTheme: () => void;
  onLogout: () => void;
}) {
  return (
    <aside className="sidebar">
      <div className="sidebar-top">
        <div className="brand">
          <span className="brand-mark" aria-hidden="true">
            <ArrowRight />
          </span>
          <strong>Ingate</strong>
        </div>

        <NamespaceSwitcher namespace={namespace} />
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
            onClick={onToggleTheme}
          >
            {theme === 'light' ? <Moon /> : <Sun />}
          </button>
          <button
            type="button"
            className="icon-button"
            aria-label="修改密码"
            title="修改密码"
            onClick={onChangePassword}
          >
            <Lock />
          </button>
          <button
            type="button"
            className="icon-button"
            aria-label="退出登录"
            title="退出登录"
            onClick={onLogout}
          >
            <LogOut />
          </button>
        </div>
      </footer>
    </aside>
  );
}
