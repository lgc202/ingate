import { useState, type FormEvent } from 'react';
import { ArrowRight } from 'lucide-react';
import { errorMessage } from '../../api/client';
import { login } from '../../api/auth';

export function Login({
  notice,
  onLogin,
}: {
  notice?: string;
  onLogin: (username: string) => void;
}) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError('');
    try {
      const account = await login(username, password);
      setPassword('');
      onLogin(account);
    } catch (cause) {
      setPassword('');
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  };

  return (
    <main className="login-page">
      <form className="login-card" onSubmit={submit}>
        <div className="brand">
          <span className="brand-mark" aria-hidden="true">
            <ArrowRight />
          </span>
          <strong>Ingate</strong>
        </div>
        <h1>登录控制台</h1>
        <p className="login-subtitle">API 与 AI 网关管理平台</p>
        <label htmlFor="login-username">用户名</label>
        <input
          id="login-username"
          autoComplete="username"
          required
          maxLength={64}
          placeholder="请输入管理员用户名"
          value={username}
          onChange={(event) => setUsername(event.target.value)}
          disabled={busy}
        />
        <label htmlFor="login-password">密码</label>
        <input
          id="login-password"
          type="password"
          autoComplete="current-password"
          required
          placeholder="请输入密码"
          value={password}
          onChange={(event) => setPassword(event.target.value)}
          disabled={busy}
        />
        {notice && !error && (
          <div className="notice success" role="status">
            {notice}
          </div>
        )}
        {error && (
          <div className="notice error" role="alert">
            {error}
          </div>
        )}
        <button className="button primary" disabled={busy}>
          {busy ? '正在登录…' : '登录'}
        </button>
      </form>
    </main>
  );
}
