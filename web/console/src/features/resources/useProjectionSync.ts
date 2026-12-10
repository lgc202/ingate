import { useCallback, useEffect, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { errorMessage } from '../../api/client';
import { waitForProjection, type SavedChange } from '../../api/projection';
import { resourceKey } from '../../api/resourceQueries';
import { credentialServiceRefsKey } from '../../api/securityQueries';
import { isUpstreamServiceKind, type Kind } from '../../domain/resources';

type Notice = { message: string; tone: 'success' | 'warning' | 'error' };

export function useProjectionSync(namespace: string, kind: Kind) {
  const queryClient = useQueryClient();
  const syncController = useRef<AbortController | undefined>(undefined);
  const [syncing, setSyncing] = useState(false);
  const [notice, setNotice] = useState<Notice>();
  const clearNotice = useCallback(() => setNotice(undefined), []);
  const showError = useCallback((cause: unknown) => {
    setNotice({ message: errorMessage(cause), tone: 'error' });
  }, []);

  useEffect(() => () => syncController.current?.abort(), []);

  useEffect(() => {
    if (notice?.tone !== 'success') return;
    const timer = setTimeout(clearNotice, 5000);
    return () => clearTimeout(timer);
  }, [clearNotice, notice]);

  const cancelSync = () => {
    syncController.current?.abort();
    setSyncing(false);
  };

  const syncAfterChange = async (change: SavedChange, message: string, onSynced?: () => void) => {
    syncController.current?.abort();
    const controller = new AbortController();
    syncController.current = controller;
    setSyncing(true);
    setNotice({ message, tone: 'success' });
    const queryKey = resourceKey(namespace, kind);
    // 离开页面会取消等待，仍需把旧缓存标记为过期。
    void queryClient.invalidateQueries({ queryKey, refetchType: 'none' });
    if (isUpstreamServiceKind(kind)) {
      void queryClient.invalidateQueries({
        queryKey: credentialServiceRefsKey(namespace),
        refetchType: 'none',
      });
    }

    try {
      const converged = await waitForProjection(namespace, kind, change, controller.signal);
      if (controller.signal.aborted) return;

      if (!converged)
        setNotice({ message: message + '，查询视图同步较慢，请稍后刷新。', tone: 'warning' });
      onSynced?.();
    } catch (cause) {
      if (!controller.signal.aborted) {
        setNotice({
          message: message + '，但刷新列表失败：' + errorMessage(cause),
          tone: 'warning',
        });
      }
    } finally {
      if (!controller.signal.aborted) {
        if (isUpstreamServiceKind(kind)) {
          void queryClient.invalidateQueries({ queryKey: credentialServiceRefsKey(namespace) });
        }
        await queryClient.invalidateQueries({ queryKey });
        if (!controller.signal.aborted) setSyncing(false);
      }
    }
  };

  return { syncing, notice, clearNotice, showError, cancelSync, syncAfterChange };
}
