import { useId, useState, type FormEvent } from 'react';
import { errorMessage } from '../api/client';
import { changePassword } from '../api/auth';
import { ModalDialog } from './ModalDialog';

export function ChangePasswordModal({
  onClose,
  onChanged,
}: {
  onClose: () => void;
  onChanged: () => void;
}) {
  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const titleID = useId();

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    if (newPassword !== confirmPassword) {
      setError('两次输入的新密码不一致。');
      return;
    }

    setBusy(true);
    setError('');
    try {
      await changePassword(currentPassword, newPassword);
      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
      onChanged();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  };

  return (
    <ModalDialog
      className="confirm-dialog password-dialog"
      labelledBy={titleID}
      dismissible={!busy}
      onClose={onClose}
    >
      <header>
        <h2 id={titleID}>修改密码</h2>
      </header>
      <form onSubmit={(event) => void submit(event)}>
        <div className="confirm-body">
          {error && (
            <div className="notice error" role="alert">
              {error}
            </div>
          )}
          <div className="field">
            <label className="field-label" htmlFor="pwd-current">
              当前密码
            </label>
            <input
              id="pwd-current"
              type="password"
              autoComplete="current-password"
              required
              disabled={busy}
              value={currentPassword}
              onChange={(event) => setCurrentPassword(event.target.value)}
            />
          </div>
          <div className="field">
            <label className="field-label" htmlFor="pwd-new">
              新密码
            </label>
            <input
              id="pwd-new"
              type="password"
              autoComplete="new-password"
              required
              disabled={busy}
              value={newPassword}
              onChange={(event) => setNewPassword(event.target.value)}
            />
          </div>
          <div className="field">
            <label className="field-label" htmlFor="pwd-confirm">
              确认新密码
            </label>
            <input
              id="pwd-confirm"
              type="password"
              autoComplete="new-password"
              required
              disabled={busy}
              value={confirmPassword}
              onChange={(event) => setConfirmPassword(event.target.value)}
            />
          </div>
        </div>
        <footer>
          <button type="button" className="button" disabled={busy} onClick={onClose}>
            取消
          </button>
          <button type="submit" className="button primary" disabled={busy}>
            {busy ? '提交中…' : '确认修改'}
          </button>
        </footer>
      </form>
    </ModalDialog>
  );
}
