import { useCallback, useEffect, useState } from 'react';

export function useCopyToClipboard(resetMs = 2000) {
  const [status, setStatus] = useState<'idle' | 'copied' | 'failed'>('idle');

  useEffect(() => {
    if (status === 'idle') return;
    const timer = setTimeout(() => setStatus('idle'), resetMs);
    return () => clearTimeout(timer);
  }, [status, resetMs]);

  const copy = useCallback(async (text: string): Promise<boolean> => {
    try {
      await navigator.clipboard.writeText(text);
      setStatus('copied');
      return true;
    } catch {
      setStatus('failed');
      return false;
    }
  }, []);

  const reset = useCallback(() => setStatus('idle'), []);

  return {
    status,
    copied: status === 'copied',
    failed: status === 'failed',
    copy,
    reset,
  };
}
