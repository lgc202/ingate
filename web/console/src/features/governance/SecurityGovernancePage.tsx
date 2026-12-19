import { useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { errorMessage } from '../../api/client';
import {
  createAccountRule,
  deleteAccountRule,
  listAccountProfiles,
  listAccountRules,
  listAPIAssets,
  setAccountBlocked,
  updateAccountRule,
  type AccountRule,
  type AccountRuleSpec,
  type APIAsset,
  type PrincipalSource,
} from '../../api/governance';
import type { FailureMode } from '../../domain/resources';
import { Drawer, Field, NoticeBanner, StatePanel } from '../../components/ui';
import { useNotice } from '../../components/useNotice';

type SecurityTab = 'assets' | 'rules' | 'profiles';

const sourceLabels: Record<PrincipalSource, string> = {
  header: '请求头',
  jwt_claim: 'JWT Claim',
  session_cookie: '不透明 Cookie',
  session_header: '不透明请求头',
};

const failureModeLabels: Record<FailureMode, string> = {
  fail_open: 'fail_open（放行并打降级标）',
  fail_closed: 'fail_closed（返回 503）',
};

const emptyRuleDraft = (): AccountRuleSpec => ({
  displayName: '',
  host: '',
  loginPath: '',
  principalSource: 'session_cookie',
  extractorKey: 'session_id',
  loginAccountField: 'username',
  sessionCookieName: 'session_id',
  sessionTtlSeconds: 1800,
  failureMode: 'fail_open',
  enabled: true,
});

export function SecurityGovernancePage({ namespace }: { namespace: string }) {
  const [params, setParams] = useSearchParams();
  const rawTab = params.get('tab');
  const tab: SecurityTab =
    rawTab === 'rules' || rawTab === 'profiles' || rawTab === 'assets' ? rawTab : 'assets';
  const queryClient = useQueryClient();
  const { notice, showSuccess, showError, clear: clearNotice } = useNotice(5000);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<AccountRule>();
  const [draft, setDraft] = useState<AccountRuleSpec>(emptyRuleDraft);
  const [saving, setSaving] = useState(false);

  const assetsQuery = useQuery({
    queryKey: ['security-governance', namespace, 'assets'],
    queryFn: ({ signal }) => listAPIAssets(namespace, signal),
    enabled: tab === 'assets',
  });

  const rulesQuery = useQuery({
    queryKey: ['security-governance', namespace, 'rules'],
    queryFn: ({ signal }) => listAccountRules(namespace, signal),
    enabled: tab === 'rules',
  });

  const profilesQuery = useQuery({
    queryKey: ['security-governance', namespace, 'profiles'],
    queryFn: ({ signal }) => listAccountProfiles(namespace, signal),
    enabled: tab === 'profiles',
  });

  const switchTab = (next: SecurityTab) => {
    setParams({ namespace, tab: next });
  };

  const openNewRule = () => {
    setEditingRule(undefined);
    setDraft(emptyRuleDraft());
    setDrawerOpen(true);
  };

  const openEditRule = (rule: AccountRule) => {
    setEditingRule(rule);
    setDraft({
      displayName: rule.displayName ?? '',
      host: rule.host,
      loginPath: rule.loginPath ?? '',
      principalSource: rule.principalSource,
      extractorKey: rule.extractorKey,
      loginAccountField: rule.loginAccountField ?? 'username',
      sessionCookieName: rule.sessionCookieName ?? '',
      sessionHeaderName: rule.sessionHeaderName ?? '',
      sessionJsonField: rule.sessionJsonField ?? '',
      sessionTtlSeconds: rule.sessionTtlSeconds ?? 1800,
      failureMode: rule.failureMode ?? 'fail_open',
      rateLimit: rule.rateLimit,
      enabled: rule.enabled,
    });
    setDrawerOpen(true);
  };

  const openFromAsset = (asset: APIAsset) => {
    let parsed: Partial<AccountRuleSpec> = {};
    if (asset.suggestedRule) {
      try {
        parsed = JSON.parse(asset.suggestedRule) as Partial<AccountRuleSpec>;
      } catch {
        parsed = {};
      }
    }
    setEditingRule(undefined);
    setDraft({
      ...emptyRuleDraft(),
      ...parsed,
      host: parsed.host || asset.host,
      loginPath: parsed.loginPath || asset.pathTemplate,
      enabled: true,
    });
    setDrawerOpen(true);
  };

  const handleSaveRule = async () => {
    setSaving(true);
    try {
      if (editingRule) {
        await updateAccountRule(namespace, editingRule, draft);
        showSuccess('已更新账号识别规则。');
      } else {
        await createAccountRule(namespace, draft);
        showSuccess('已创建账号识别规则。');
      }
      setDrawerOpen(false);
      setEditingRule(undefined);
      await queryClient.invalidateQueries({
        queryKey: ['security-governance', namespace, 'rules'],
      });
      switchTab('rules');
    } catch (err) {
      showError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const handleDeleteRule = async (name: string) => {
    try {
      await deleteAccountRule(namespace, name);
      showSuccess('已删除账号识别规则。');
      await queryClient.invalidateQueries({
        queryKey: ['security-governance', namespace, 'rules'],
      });
    } catch (err) {
      showError(errorMessage(err));
    }
  };

  const handleToggleBlock = async (principal: string, blocked: boolean) => {
    try {
      await setAccountBlocked(namespace, principal, blocked);
      showSuccess(blocked ? `已封禁账号 ${principal}。` : `已解封账号 ${principal}。`);
      await queryClient.invalidateQueries({
        queryKey: ['security-governance', namespace, 'profiles'],
      });
    } catch (err) {
      showError(errorMessage(err));
    }
  };

  return (
    <div className="list-page">
      <header className="page-heading">
        <div>
          <h1>安全与资产</h1>
          <p className="page-subtitle">
            自动聚类 API 资产、发现疑似登录接口、下发账号识别规则并管控风险账号。
          </p>
        </div>
        <button type="button" className="primary" onClick={openNewRule}>
          新建账号规则
        </button>
      </header>

      <nav className="resource-tabs" aria-label="安全与资产">
        <button
          type="button"
          className={tab === 'assets' ? 'active' : ''}
          aria-current={tab === 'assets' ? 'page' : undefined}
          onClick={() => switchTab('assets')}
        >
          API 资产
        </button>
        <button
          type="button"
          className={tab === 'rules' ? 'active' : ''}
          aria-current={tab === 'rules' ? 'page' : undefined}
          onClick={() => switchTab('rules')}
        >
          账号识别规则
        </button>
        <button
          type="button"
          className={tab === 'profiles' ? 'active' : ''}
          aria-current={tab === 'profiles' ? 'page' : undefined}
          onClick={() => switchTab('profiles')}
        >
          账号画像与封禁
        </button>
      </nav>

      {notice && <NoticeBanner notice={notice} onClose={clearNotice} />}

      {tab === 'assets' && (
        <>
          {assetsQuery.isPending ? (
            <StatePanel title="正在加载 API 资产…" />
          ) : assetsQuery.isError ? (
            <StatePanel title="加载失败" message={errorMessage(assetsQuery.error)} />
          ) : assetsQuery.data.length === 0 ? (
            <StatePanel
              title="暂无已发现的 API 资产"
              message="启用控制面 analyzer 后将自动聚类访问日志。"
            />
          ) : (
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>主机</th>
                    <th>方法</th>
                    <th>归一化路径</th>
                    <th>样本数</th>
                    <th>错误数</th>
                    <th>安全标记</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {assetsQuery.data.map((asset) => (
                    <tr key={`${asset.host}-${asset.method}-${asset.pathTemplate}`}>
                      <td>{asset.host}</td>
                      <td>
                        <span className="pill">{asset.method}</span>
                      </td>
                      <td>
                        <code>{asset.pathTemplate}</code>
                      </td>
                      <td>{asset.sampleCount}</td>
                      <td>{asset.errorCount}</td>
                      <td>
                        {asset.suspectedLogin ? <span className="pill">疑似登录接口</span> : '—'}
                      </td>
                      <td>
                        {asset.suspectedLogin && (
                          <button
                            type="button"
                            className="ghost"
                            onClick={() => openFromAsset(asset)}
                          >
                            转为账号规则
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}

      {tab === 'rules' && (
        <>
          {rulesQuery.isPending ? (
            <StatePanel title="正在加载账号识别规则…" />
          ) : rulesQuery.isError ? (
            <StatePanel title="加载失败" message={errorMessage(rulesQuery.error)} />
          ) : rulesQuery.data.length === 0 ? (
            <StatePanel
              title="暂无账号识别规则"
              message="点击右上角新建规则，或从疑似登录接口一键转换。"
            />
          ) : (
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>名称</th>
                    <th>主机</th>
                    <th>登录路径</th>
                    <th>识别方式</th>
                    <th>提取键</th>
                    <th>降级策略</th>
                    <th>状态</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {rulesQuery.data.map((rule) => (
                    <tr key={rule.name}>
                      <td>{rule.displayName || rule.name}</td>
                      <td>{rule.host}</td>
                      <td>
                        <code>{rule.loginPath || '—'}</code>
                      </td>
                      <td>{sourceLabels[rule.principalSource] ?? rule.principalSource}</td>
                      <td>
                        <code>{rule.extractorKey}</code>
                      </td>
                      <td>{rule.failureMode ?? 'fail_open'}</td>
                      <td>{rule.enabled ? '已启用' : '已停用'}</td>
                      <td>
                        <div className="inline-actions">
                          <button
                            type="button"
                            className="ghost"
                            onClick={() => openEditRule(rule)}
                          >
                            编辑
                          </button>
                          <button
                            type="button"
                            className="ghost"
                            onClick={() => void handleDeleteRule(rule.name)}
                          >
                            删除
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}

      {tab === 'profiles' && (
        <>
          {profilesQuery.isPending ? (
            <StatePanel title="正在加载账号画像…" />
          ) : profilesQuery.isError ? (
            <StatePanel title="加载失败" message={errorMessage(profilesQuery.error)} />
          ) : profilesQuery.data.length === 0 ? (
            <StatePanel
              title="暂无账号访问画像"
              message="配置账号识别规则后将自动汇总业务账号流量画像。"
            />
          ) : (
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>业务账号</th>
                    <th>总请求</th>
                    <th>错误请求</th>
                    <th>最近路径</th>
                    <th>状态</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {profilesQuery.data.map((profile) => (
                    <tr key={profile.principal}>
                      <td>
                        <strong>{profile.principal}</strong>
                      </td>
                      <td>{profile.totalRequests}</td>
                      <td>{profile.errorRequests}</td>
                      <td>
                        <code>{profile.lastPath || '—'}</code>
                      </td>
                      <td>{profile.blocked ? '已封禁' : '正常'}</td>
                      <td>
                        <button
                          type="button"
                          className="ghost"
                          onClick={() =>
                            void handleToggleBlock(profile.principal, !profile.blocked)
                          }
                        >
                          {profile.blocked ? '解封' : '封禁'}
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}

      {drawerOpen && (
        <Drawer
          title={editingRule ? '编辑账号识别规则' : '新建账号识别规则'}
          namespace={namespace}
          onClose={() => {
            setDrawerOpen(false);
            setEditingRule(undefined);
          }}
          footer={
            <>
              <button
                type="button"
                className="ghost"
                onClick={() => {
                  setDrawerOpen(false);
                  setEditingRule(undefined);
                }}
              >
                取消
              </button>
              <button
                type="button"
                className="primary"
                disabled={saving || !draft.host || !draft.extractorKey}
                onClick={() => void handleSaveRule()}
              >
                {saving ? '保存中…' : '保存'}
              </button>
            </>
          }
        >
          <Field label="显示名称">
            <input
              aria-label="显示名称"
              value={draft.displayName ?? ''}
              onChange={(e) => setDraft({ ...draft, displayName: e.target.value })}
            />
          </Field>
          <Field label="目标主机">
            <input
              aria-label="目标主机"
              placeholder="portal.example.com"
              value={draft.host}
              onChange={(e) => setDraft({ ...draft, host: e.target.value })}
            />
          </Field>
          <Field label="登录采样路径">
            <input
              aria-label="登录采样路径"
              placeholder="/api/login"
              value={draft.loginPath ?? ''}
              onChange={(e) => setDraft({ ...draft, loginPath: e.target.value })}
            />
          </Field>
          <Field label="账号提取方式">
            <select
              aria-label="账号提取方式"
              value={draft.principalSource}
              onChange={(e) =>
                setDraft({ ...draft, principalSource: e.target.value as PrincipalSource })
              }
            >
              <option value="session_cookie">不透明 Cookie</option>
              <option value="session_header">不透明请求头</option>
              <option value="jwt_claim">JWT Claim</option>
              <option value="header">请求头</option>
            </select>
          </Field>
          <Field label="提取键名">
            <input
              aria-label="提取键名"
              placeholder="SID / sub / X-User-ID"
              value={draft.extractorKey}
              onChange={(e) => setDraft({ ...draft, extractorKey: e.target.value })}
            />
          </Field>
          <Field label="降级策略">
            <select
              aria-label="降级策略"
              value={draft.failureMode ?? 'fail_open'}
              onChange={(e) => setDraft({ ...draft, failureMode: e.target.value as FailureMode })}
            >
              {(['fail_open', 'fail_closed'] as const).map((mode) => (
                <option key={mode} value={mode}>
                  {failureModeLabels[mode]}
                </option>
              ))}
            </select>
          </Field>
        </Drawer>
      )}
    </div>
  );
}
