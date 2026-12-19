import { useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { errorMessage } from '../../api/client';
import {
  createBudgetPolicy,
  createModelPricing,
  deleteBudgetPolicy,
  deleteModelPricing,
  formatMicrosUSD,
  listBudgetPolicies,
  listBudgetSpend,
  listModelPricings,
  updateBudgetPolicy,
  updateModelPricing,
  type BudgetPolicy,
  type ModelPricing,
} from '../../api/governance';
import { consumersListQuery } from '../../api/securityQueries';
import { ResourceSelect } from '../../components/ResourceSelect';
import { Drawer, Field, NoticeBanner, StatePanel } from '../../components/ui';
import { useNotice } from '../../components/useNotice';
import { title } from '../../domain/resources';

type FinOpsTab = 'spend' | 'budgets' | 'pricing';

export function FinOpsPage({ namespace }: { namespace: string }) {
  const [params, setParams] = useSearchParams();
  const rawTab = params.get('tab');
  const tab: FinOpsTab =
    rawTab === 'budgets' || rawTab === 'pricing' || rawTab === 'spend' ? rawTab : 'spend';
  const queryClient = useQueryClient();
  const { notice, showSuccess, showError, clear: clearNotice } = useNotice(5000);

  const [pricingOpen, setPricingOpen] = useState(false);
  const [editingPricing, setEditingPricing] = useState<ModelPricing>();
  const [provider, setProvider] = useState('openai');
  const [model, setModel] = useState('gpt-4o');
  const [inputUSD, setInputUSD] = useState('2.5');
  const [cachedInputUSD, setCachedInputUSD] = useState('1.25');
  const [outputUSD, setOutputUSD] = useState('10');

  const [budgetOpen, setBudgetOpen] = useState(false);
  const [editingBudget, setEditingBudget] = useState<BudgetPolicy>();
  const [consumer, setConsumer] = useState('');
  const [monthlyUSD, setMonthlyUSD] = useState('100');
  const [alertPct, setAlertPct] = useState('80');
  const [hardLimit, setHardLimit] = useState(true);
  const [saving, setSaving] = useState(false);

  const spendQuery = useQuery({
    queryKey: ['finops', namespace, 'spend'],
    queryFn: ({ signal }) => listBudgetSpend(namespace, undefined, signal),
    enabled: tab === 'spend',
  });

  const budgetsQuery = useQuery({
    queryKey: ['finops', namespace, 'budgets'],
    queryFn: ({ signal }) => listBudgetPolicies(namespace, signal),
    enabled: tab === 'budgets',
  });

  const pricingQuery = useQuery({
    queryKey: ['finops', namespace, 'pricing'],
    queryFn: ({ signal }) => listModelPricings(namespace, signal),
    enabled: tab === 'pricing',
  });

  const consumersQuery = useQuery(consumersListQuery(namespace, budgetOpen));
  const consumerOptions = (consumersQuery.data ?? []).map((item) => ({
    value: item.name,
    label: title(item),
    detail: item.name,
  }));

  const switchTab = (next: FinOpsTab) => {
    setParams({ namespace, tab: next });
  };

  const openNewPricing = () => {
    setEditingPricing(undefined);
    setProvider('openai');
    setModel('gpt-4o');
    setInputUSD('2.5');
    setCachedInputUSD('1.25');
    setOutputUSD('10');
    setPricingOpen(true);
  };

  const openEditPricing = (item: ModelPricing) => {
    setEditingPricing(item);
    setProvider(item.provider);
    setModel(item.model);
    setInputUSD(String(item.inputPerMillionMicros / 1_000_000));
    setCachedInputUSD(String((item.cachedInputPerMillionMicros ?? 0) / 1_000_000));
    setOutputUSD(String(item.outputPerMillionMicros / 1_000_000));
    setPricingOpen(true);
  };

  const openNewBudget = () => {
    setEditingBudget(undefined);
    setConsumer('');
    setMonthlyUSD('100');
    setAlertPct('80');
    setHardLimit(true);
    setBudgetOpen(true);
  };

  const openEditBudget = (item: BudgetPolicy) => {
    setEditingBudget(item);
    setConsumer(item.consumer);
    setMonthlyUSD(String(item.monthlyLimitMicros / 1_000_000));
    setAlertPct(String(item.alertThresholdPct ?? 80));
    setHardLimit(item.hardLimit);
    setBudgetOpen(true);
  };

  const handleSavePricing = async () => {
    setSaving(true);
    try {
      const spec = {
        displayName: editingPricing?.displayName ?? `${provider.trim()}/${model.trim()}`,
        provider: provider.trim(),
        model: model.trim(),
        inputPerMillionMicros: Math.round(Number(inputUSD) * 1_000_000),
        cachedInputPerMillionMicros: Math.round(Number(cachedInputUSD || 0) * 1_000_000),
        outputPerMillionMicros: Math.round(Number(outputUSD) * 1_000_000),
        currency: 'USD',
      };
      if (editingPricing) {
        await updateModelPricing(namespace, editingPricing, spec);
        showSuccess('已更新模型定价条目。');
      } else {
        await createModelPricing(namespace, spec);
        showSuccess('已保存模型定价条目。');
      }
      setPricingOpen(false);
      setEditingPricing(undefined);
      await queryClient.invalidateQueries({ queryKey: ['finops', namespace, 'pricing'] });
      switchTab('pricing');
    } catch (err) {
      showError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const handleSaveBudget = async () => {
    setSaving(true);
    try {
      const spec = {
        displayName: editingBudget?.displayName ?? `${consumer.trim()} 月度预算`,
        consumer: consumer.trim(),
        monthlyLimitMicros: Math.round(Number(monthlyUSD) * 1_000_000),
        alertThresholdPct: Number(alertPct),
        hardLimit,
        enabled: true,
      };
      if (editingBudget) {
        await updateBudgetPolicy(namespace, editingBudget, spec);
        showSuccess('已更新月度预算策略。');
      } else {
        await createBudgetPolicy(namespace, spec);
        showSuccess('已创建月度预算策略。');
      }
      setBudgetOpen(false);
      setEditingBudget(undefined);
      await queryClient.invalidateQueries({ queryKey: ['finops', namespace, 'budgets'] });
      switchTab('budgets');
    } catch (err) {
      showError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="list-page">
      <header className="page-heading">
        <div>
          <h1>FinOps 预算</h1>
          <p className="page-subtitle">
            配置多租户模型单价表、调用方月度预算硬阻断上限并追踪自然月费用账本。
          </p>
        </div>
        <div className="toolbar-actions">
          <button type="button" className="ghost" onClick={openNewPricing}>
            新建模型定价
          </button>
          <button type="button" className="primary" onClick={openNewBudget}>
            新建预算策略
          </button>
        </div>
      </header>

      <nav className="resource-tabs" aria-label="FinOps 预算">
        <button
          type="button"
          className={tab === 'spend' ? 'active' : ''}
          aria-current={tab === 'spend' ? 'page' : undefined}
          onClick={() => switchTab('spend')}
        >
          月度费用账本
        </button>
        <button
          type="button"
          className={tab === 'budgets' ? 'active' : ''}
          aria-current={tab === 'budgets' ? 'page' : undefined}
          onClick={() => switchTab('budgets')}
        >
          预算策略
        </button>
        <button
          type="button"
          className={tab === 'pricing' ? 'active' : ''}
          aria-current={tab === 'pricing' ? 'page' : undefined}
          onClick={() => switchTab('pricing')}
        >
          模型定价表
        </button>
      </nav>

      {notice && <NoticeBanner notice={notice} onClose={clearNotice} />}

      {tab === 'spend' && (
        <>
          {spendQuery.isPending ? (
            <StatePanel title="正在加载月度费用账本…" />
          ) : spendQuery.isError ? (
            <StatePanel title="加载失败" message={errorMessage(spendQuery.error)} />
          ) : spendQuery.data.items.length === 0 ? (
            <StatePanel
              title={`账期 ${spendQuery.data.periodYm || '当月'} 暂无支出记录`}
              message="配置模型定价与预算策略后，推理消耗将按定点微美元实时入账。"
            />
          ) : (
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>调用方</th>
                    <th>账期</th>
                    <th>累计费用</th>
                    <th>告警状态</th>
                  </tr>
                </thead>
                <tbody>
                  {spendQuery.data.items.map((item) => (
                    <tr key={`${item.consumer}-${item.periodYm}`}>
                      <td>
                        <strong>{item.consumer}</strong>
                      </td>
                      <td>{item.periodYm}</td>
                      <td>{formatMicrosUSD(item.spentMicros)}</td>
                      <td>{item.alerted ? <span className="pill">已达告警阈值</span> : '正常'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}

      {tab === 'budgets' && (
        <>
          {budgetsQuery.isPending ? (
            <StatePanel title="正在加载预算策略…" />
          ) : budgetsQuery.isError ? (
            <StatePanel title="加载失败" message={errorMessage(budgetsQuery.error)} />
          ) : budgetsQuery.data.length === 0 ? (
            <StatePanel title="暂无预算策略" message="点击右上角新建调用方月度预算策略。" />
          ) : (
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>策略名称</th>
                    <th>调用方</th>
                    <th>月度上限</th>
                    <th>告警阈值</th>
                    <th>超额动作</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {budgetsQuery.data.map((b) => (
                    <tr key={b.name}>
                      <td>{b.displayName || b.name}</td>
                      <td>{b.consumer}</td>
                      <td>{formatMicrosUSD(b.monthlyLimitMicros)}</td>
                      <td>{b.alertThresholdPct ?? 80}%</td>
                      <td>{b.hardLimit ? '硬阻断 (429)' : '仅告警'}</td>
                      <td>
                        <div className="inline-actions">
                          <button type="button" className="ghost" onClick={() => openEditBudget(b)}>
                            编辑
                          </button>
                          <button
                            type="button"
                            className="ghost"
                            onClick={async () => {
                              try {
                                await deleteBudgetPolicy(namespace, b.name);
                                showSuccess('已删除预算策略。');
                                await queryClient.invalidateQueries({
                                  queryKey: ['finops', namespace, 'budgets'],
                                });
                              } catch (err) {
                                showError(errorMessage(err));
                              }
                            }}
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

      {tab === 'pricing' && (
        <>
          {pricingQuery.isPending ? (
            <StatePanel title="正在加载模型定价表…" />
          ) : pricingQuery.isError ? (
            <StatePanel title="加载失败" message={errorMessage(pricingQuery.error)} />
          ) : pricingQuery.data.length === 0 ? (
            <StatePanel title="暂无模型定价" message="点击右上角新建模型百万 Token 单价条目。" />
          ) : (
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>提供商</th>
                    <th>模型</th>
                    <th>输入单价 / 1M</th>
                    <th>缓存输入 / 1M</th>
                    <th>输出单价 / 1M</th>
                    <th>币种</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {pricingQuery.data.map((p) => (
                    <tr key={p.name}>
                      <td>{p.provider}</td>
                      <td>
                        <code>{p.model}</code>
                      </td>
                      <td>{formatMicrosUSD(p.inputPerMillionMicros)}</td>
                      <td>{formatMicrosUSD(p.cachedInputPerMillionMicros ?? 0)}</td>
                      <td>{formatMicrosUSD(p.outputPerMillionMicros)}</td>
                      <td>{p.currency ?? 'USD'}</td>
                      <td>
                        <div className="inline-actions">
                          <button
                            type="button"
                            className="ghost"
                            onClick={() => openEditPricing(p)}
                          >
                            编辑
                          </button>
                          <button
                            type="button"
                            className="ghost"
                            onClick={async () => {
                              try {
                                await deleteModelPricing(namespace, p.name);
                                showSuccess('已删除模型定价。');
                                await queryClient.invalidateQueries({
                                  queryKey: ['finops', namespace, 'pricing'],
                                });
                              } catch (err) {
                                showError(errorMessage(err));
                              }
                            }}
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

      {pricingOpen && (
        <Drawer
          title={editingPricing ? '编辑模型定价' : '新建模型定价'}
          namespace={namespace}
          onClose={() => {
            setPricingOpen(false);
            setEditingPricing(undefined);
          }}
          footer={
            <>
              <button
                type="button"
                className="ghost"
                onClick={() => {
                  setPricingOpen(false);
                  setEditingPricing(undefined);
                }}
              >
                取消
              </button>
              <button
                type="button"
                className="primary"
                disabled={saving || !provider || !model}
                onClick={() => void handleSavePricing()}
              >
                {saving ? '保存中…' : '保存'}
              </button>
            </>
          }
        >
          <Field label="提供商">
            <input
              aria-label="提供商"
              value={provider}
              onChange={(e) => setProvider(e.target.value)}
            />
          </Field>
          <Field label="模型名称">
            <input aria-label="模型名称" value={model} onChange={(e) => setModel(e.target.value)} />
          </Field>
          <Field label="输入单价（USD / 百万 Token）">
            <input
              aria-label="输入单价"
              type="number"
              step="0.01"
              value={inputUSD}
              onChange={(e) => setInputUSD(e.target.value)}
            />
          </Field>
          <Field label="缓存输入单价（USD / 百万 Token）">
            <input
              aria-label="缓存输入单价"
              type="number"
              step="0.01"
              value={cachedInputUSD}
              onChange={(e) => setCachedInputUSD(e.target.value)}
            />
          </Field>
          <Field label="输出单价（USD / 百万 Token）">
            <input
              aria-label="输出单价"
              type="number"
              step="0.01"
              value={outputUSD}
              onChange={(e) => setOutputUSD(e.target.value)}
            />
          </Field>
        </Drawer>
      )}

      {budgetOpen && (
        <Drawer
          title={editingBudget ? '编辑预算策略' : '新建预算策略'}
          namespace={namespace}
          onClose={() => {
            setBudgetOpen(false);
            setEditingBudget(undefined);
          }}
          footer={
            <>
              <button
                type="button"
                className="ghost"
                onClick={() => {
                  setBudgetOpen(false);
                  setEditingBudget(undefined);
                }}
              >
                取消
              </button>
              <button
                type="button"
                className="primary"
                disabled={saving || !consumer}
                onClick={() => void handleSaveBudget()}
              >
                {saving ? '保存中…' : '保存'}
              </button>
            </>
          }
        >
          <Field label="调用方">
            {consumerOptions.length > 0 ? (
              <ResourceSelect
                label="调用方"
                value={consumer}
                options={consumerOptions}
                loading={consumersQuery.isPending}
                onChange={setConsumer}
                searchPlaceholder="搜索调用方"
              />
            ) : (
              <input
                aria-label="调用方名称"
                placeholder="输入调用方稳定标识"
                value={consumer}
                onChange={(e) => setConsumer(e.target.value)}
              />
            )}
          </Field>
          <Field label="月度预算上限（USD）">
            <input
              aria-label="月度预算上限"
              type="number"
              step="1"
              value={monthlyUSD}
              onChange={(e) => setMonthlyUSD(e.target.value)}
            />
          </Field>
          <Field label="告警阈值（%）">
            <input
              aria-label="告警阈值"
              type="number"
              min="1"
              max="100"
              value={alertPct}
              onChange={(e) => setAlertPct(e.target.value)}
            />
          </Field>
          <Field label="超额硬阻断">
            <label>
              <input
                type="checkbox"
                checked={hardLimit}
                onChange={(e) => setHardLimit(e.target.checked)}
              />{' '}
              达到上限后拒绝请求
            </label>
          </Field>
        </Drawer>
      )}
    </div>
  );
}
