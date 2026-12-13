import { useCallback, useEffect, useState } from 'react';
import { errorMessage } from '../api/client';

export type NoticeTone = 'success' | 'warning' | 'error';

export interface Notice {
  message: string;
  tone: NoticeTone;
}

export function useNotice(autoDismissMs = 5000) {
  const [notice, setNotice] = useState<Notice>();

  const clear = useCallback(() => setNotice(undefined), []);
  const showSuccess = useCallback((message: string) => setNotice({ message, tone: 'success' }), []);
  const showWarning = useCallback((message: string) => setNotice({ message, tone: 'warning' }), []);
  const showError = useCallback(
    (cause: unknown) => setNotice({ message: errorMessage(cause), tone: 'error' }),
    [],
  );

  useEffect(() => {
    if (notice?.tone !== 'success') return;
    const timer = setTimeout(clear, autoDismissMs);
    return () => clearTimeout(timer);
  }, [autoDismissMs, clear, notice]);

  return { notice, setNotice, showSuccess, showWarning, showError, clear };
}
