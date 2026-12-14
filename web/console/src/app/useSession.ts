import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { currentUsername, logout } from '../api/auth';
import { errorMessage } from '../api/client';

export function useSession() {
  const queryClient = useQueryClient();
  const [account, setAccount] = useState('');
  const [checkingAccount, setCheckingAccount] = useState(true);
  const [accountError, setAccountError] = useState('');
  useEffect(() => {
    const controller = new AbortController();
    currentUsername(controller.signal)
      .then(
        (username) => {
          if (!controller.signal.aborted) setAccount(username);
        },
        (cause) => {
          if (!controller.signal.aborted) {
            setAccountError(errorMessage(cause));
          }
        },
      )
      .finally(() => {
        if (!controller.signal.aborted) setCheckingAccount(false);
      });

    const expired = () => {
      controller.abort();
      queryClient.clear();
      setCheckingAccount(false);
      setAccountError('');
      setAccount('');
    };
    window.addEventListener('ingate:unauthorized', expired);

    return () => {
      controller.abort();
      window.removeEventListener('ingate:unauthorized', expired);
    };
  }, [queryClient]);

  useEffect(() => {
    if (!checkingAccount && !account) queryClient.clear();
  }, [checkingAccount, account, queryClient]);

  const clearSession = () => {
    queryClient.clear();
    setAccountError('');
    setAccount('');
  };

  const endSession = async () => {
    try {
      await logout();
      clearSession();
    } catch (cause) {
      setAccountError(errorMessage(cause));
    }
  };

  return { account, setAccount, checkingAccount, accountError, endSession, clearSession };
}
