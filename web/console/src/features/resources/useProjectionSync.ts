import { useEffect, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { errorMessage } from '../../api/client';
import { waitForProjection, type SavedChange } from '../../api/projection';
import { resourceKey } from '../../api/resourceQueries';
import { credentialServiceRefsKey } from '../../api/securityQueries';
import { useNotice } from '../../components/useNotice';
import { isUpstreamServiceKind, type Kind } from '../../domain/resources';

export function useProjectionSync(namespace: string, kind: Kind) {
  const queryClient = useQueryClient();
  const mounted = useRef(true);
  const syncController = useRef<AbortController | undefined>(undefined);
  const [syncing, setSyncing] = useState(false);
  const { notice, showSuccess, showWarning, showError, clear: clearNotice } = useNotice(5000);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      syncController.current?.abort();
    };
  }, []);

  const cancelSync = () => {
    syncController.current?.abort();
    setSyncing(false);
  };

  const syncAfterChange = async (change: SavedChange, message: string, onSynced?: () => void) => {
    if (!mounted.current) return;
    syncController.current?.abort();
    const controller = new AbortController();
    syncController.current = controller;
    setSyncing(true);
    showSuccess(message);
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
      if (controller.signal.aborted || !mounted.current) return;

      if (!converged) showWarning(message + '，查询视图同步较慢，请稍后刷新。');
      onSynced?.();
    } catch (cause) {
      if (!controller.signal.aborted && mounted.current) {
        showWarning(message + '，但刷新列表失败：' + errorMessage(cause));
      }
    } finally {
      if (!controller.signal.aborted && mounted.current) {
        if (isUpstreamServiceKind(kind)) {
          void queryClient.invalidateQueries({ queryKey: credentialServiceRefsKey(namespace) });
        }
        await queryClient.invalidateQueries({ queryKey });
        if (!controller.signal.aborted && mounted.current) setSyncing(false);
      }
    }
  };

  return { syncing, notice, clearNotice, showError, cancelSync, syncAfterChange };
}
