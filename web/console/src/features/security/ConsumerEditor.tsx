import { useState, type FormEvent } from 'react';
import { errorMessage } from '../../api/client';
import { saveConsumer } from '../../api/security';
import { FormDrawer } from '../../components/FormDrawer';
import { Field } from '../../components/ui';
import type { Consumer } from '../../domain/security';

export function ConsumerEditor({
  namespace,
  observed,
  onClose,
  onSaved,
}: {
  namespace: string;
  observed?: Consumer;
  onClose: () => void;
  onSaved: (consumer: Consumer) => void;
}) {
  const [displayName, setDisplayName] = useState(observed?.displayName ?? '');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || !displayName.trim()) return;

    setBusy(true);
    setError('');
    try {
      onSaved(await saveConsumer(namespace, displayName.trim(), observed));
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  };

  return (
    <FormDrawer
      size="compact"
      namespace={namespace}
      title={observed ? '编辑调用方' : '新建调用方'}
      busy={busy}
      error={error}
      submitLabel={busy ? '保存中…' : '保存'}
      submitDisabled={!displayName.trim()}
      onClose={onClose}
      onSubmit={(event) => void submit(event)}
    >
      <Field label="调用方名称">
        <input
          aria-label="调用方名称"
          value={displayName}
          placeholder="例如：研发测试客户端"
          required
          maxLength={128}
          onChange={(event) => setDisplayName(event.target.value)}
        />
      </Field>
    </FormDrawer>
  );
}
