import { APIError, request } from './client';

import type {
  ChangePasswordReplyJson,
  ChangePasswordRequestJson,
  GetCurrentAccountReplyJson,
  LoginReplyJson,
  LoginRequestJson,
  LogoutReplyJson,
  LogoutRequestJson,
} from './generated/admin/v1/account_pb';

export async function currentUsername(signal: AbortSignal): Promise<string> {
  try {
    const reply = await request<GetCurrentAccountReplyJson>('/accounts/me', {
      signal,
      notifyUnauthorized: false,
    });
    return reply.account!.username!;
  } catch (cause) {
    if (cause instanceof APIError && cause.status === 401) return '';
    throw cause;
  }
}

export async function login(username: string, password: string): Promise<string> {
  const reply = await request<LoginReplyJson>('/auth/login', {
    method: 'POST',
    body: JSON.stringify({ username, password } satisfies Required<LoginRequestJson>),
    notifyUnauthorized: false,
  });
  return reply.account!.username!;
}

export async function logout(): Promise<void> {
  try {
    await request<LogoutReplyJson>('/auth/logout', {
      method: 'POST',
      body: JSON.stringify({} satisfies LogoutRequestJson),
      notifyUnauthorized: false,
    });
  } catch (cause) {
    if (!(cause instanceof APIError && cause.status === 401)) throw cause;
  }
}

export async function changePassword(currentPassword: string, newPassword: string): Promise<void> {
  await request<ChangePasswordReplyJson>('/accounts/me:changePassword', {
    method: 'POST',
    body: JSON.stringify({
      currentPassword,
      newPassword,
    } satisfies Required<ChangePasswordRequestJson>),
  });
}
