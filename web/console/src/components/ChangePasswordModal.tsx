import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { errorMessage, request } from '../api/client';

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
  const dialog = useRef<HTMLDialogElement>(null);
  const titleID = useId();

  useEffect(() => {
    const element = dialog.current!;
    element.showModal();
    return () => element.close();
  }, []);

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
      await request('/accounts/me:changePassword', {
        method: 'POST',
        body: JSON.stringify({
          currentPassword,
          newPassword,
        }),
      });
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
    <dialog
      ref={dialog}
      className="confirm-dialog password-dialog"
      aria-labelledby={titleID}
      onCancel={(event) => {
        event.preventDefault();
        if (!busy) onClose();
      }}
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
    </dialog>
  );
}
