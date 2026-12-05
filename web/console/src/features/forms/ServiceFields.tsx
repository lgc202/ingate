import { useState } from 'react';
import { Plus, Trash2 } from 'lucide-react';
import { Field, Section } from '../../components/ui';
import { Tooltip } from '../../components/Tooltip';
import { ResourcePicker, type CreateResource } from '../../components/ResourcePicker';
import type { AIBackend, Backend, Endpoint, Spec } from '../../domain/resources';
import {
  applyBaseURLToBackend,
  formatBaseURL,
  needsAdvancedBackend,
  parseBaseURL,
} from '../../domain/url';

export function BackendAdvancedFields({
  value,
  onChange,
}: {
  value: Spec<Backend>;
  onChange: (value: Spec<Backend>) => void;
}) {
  const endpoints = value.endpoints ?? [];
  const update = (index: number, changes: Partial<Endpoint>) =>
    onChange({
      ...value,
      endpoints: endpoints.map((item, current) =>
        current === index ? { ...item, ...changes } : item,
      ),
    });

  return (
    <div className="advanced-backend-fields">
      <div className="grid-two">
        <Field label="连接方式">
          <select
            aria-label="连接方式"
            value={value.tls ? 'tls' : 'http'}
            onChange={(event) =>
              onChange({
                ...value,
                tls:
                  event.target.value === 'tls'
                    ? {
                        sni: value.endpoints?.[0]?.address ?? '',
                        wellKnownCaCertificates: 'System',
                      }
                    : null,
              })
            }
          >
            <option value="http">HTTP</option>
            <option value="tls">HTTPS · 系统 CA</option>
          </select>
        </Field>
        {value.tls && (
          <Field
            label="服务器名称（SNI）"
            help="上游 TLS 使用的 DNS 身份，必须与证书匹配，不一定等于服务端点的 IP。固定使用系统 CA，不跳过证书校验。"
          >
            <input
              aria-label="服务器名称（SNI）"
              required
              value={value.tls.sni}
              placeholder="models.example.com"
              onChange={(event) =>
                onChange({
                  ...value,
                  tls: {
                    sni: event.target.value,
                    wellKnownCaCertificates: 'System',
                  },
                })
              }
            />
          </Field>
        )}
      </div>
      <div className="section-title">
        <h3>
          服务地址{' '}
          <Tooltip label="服务地址">填写主机名或 IP，协议在连接方式中选择，端口单独填写。</Tooltip>
        </h3>
        <button
          type="button"
          className="button"
          onClick={() =>
            onChange({
              ...value,
              endpoints: [...endpoints, { address: '', port: 8080, weight: 1 }],
            })
          }
        >
          <Plus />
          添加节点
        </button>
      </div>
      <div className="endpoint-labels">
        <span>主机名 / IP</span>
        <span>端口</span>
        <span>
          权重{' '}
          <Tooltip label="端点权重">相对流量权重。例如 3 与 2 表示 3:2，不要求总和为 100。</Tooltip>
        </span>
        <span />
      </div>
      {endpoints.map((endpoint, index) => (
        <div className="endpoint" key={index}>
          <input
            aria-label={`服务地址 ${index + 1}`}
            required
            placeholder="10.0.12.8"
            value={endpoint.address}
            onChange={(event) => update(index, { address: event.target.value })}
          />
          <input
            aria-label={`服务端口 ${index + 1}`}
            required
            type="number"
            min={1}
            max={65535}
            value={endpoint.port || ''}
            onChange={(event) => update(index, { port: Number(event.target.value) })}
          />
          <input
            aria-label={`端点权重 ${index + 1}`}
            required
            type="number"
            min={1}
            value={endpoint.weight || ''}
            onChange={(event) => update(index, { weight: Number(event.target.value) })}
          />
          <button
            className="icon-button"
            type="button"
            aria-label={`删除地址 ${index + 1}`}
            disabled={endpoints.length <= 1}
            onClick={() =>
              onChange({
                ...value,
                endpoints: endpoints.filter((_, current) => current !== index),
              })
            }
          >
            <Trash2 />
          </button>
        </div>
      ))}
    </div>
  );
}

export function BackendFields({
  value,
  onChange,
}: {
  value: Spec<Backend>;
  onChange: (value: Spec<Backend>) => void;
}) {
  const [urlText, setUrlText] = useState(() => formatBaseURL(value));
  const [showAdvanced, setShowAdvanced] = useState(() => needsAdvancedBackend(value));
  const canReturnSimple = !needsAdvancedBackend(value);
  const parsed = parseBaseURL(urlText);

  return (
    <Section title="连接设置">
      {!showAdvanced ? (
        <div className="field">
          <div className="field-label mode-switch-row">
            <span>服务地址（URL）</span>
            <button
              type="button"
              className="text-button muted"
              onClick={() => setShowAdvanced(true)}
            >
              高级连接（多节点 / SNI）
            </button>
          </div>
          <div className="field-control">
            <input
              aria-label="服务地址 URL"
              className="mono"
              required
              value={urlText}
              placeholder="http://10.0.2.10:8080 或 https://api.example.com"
              onChange={(event) => {
                const next = event.target.value;
                setUrlText(next);
                const result = parseBaseURL(next);
                if (result.ok) {
                  onChange(applyBaseURLToBackend(result, value));
                }
              }}
            />
            {urlText.trim() && (
              <div className={'url-preview' + (parsed.ok ? '' : ' invalid')}>
                {parsed.ok ? (
                  <>
                    <span>{parsed.tls ? 'HTTPS · 系统 CA' : 'HTTP'}</span>
                    <span className="mono">
                      {parsed.address}:{parsed.port}
                    </span>
                  </>
                ) : (
                  <span>{parsed.error}</span>
                )}
              </div>
            )}
          </div>
        </div>
      ) : (
        <div className="advanced-panel">
          <div className="advanced-panel-head">
            <strong>高级连接设置</strong>
            {canReturnSimple && (
              <button
                type="button"
                className="text-button"
                onClick={() => {
                  if (value.endpoints?.[0]?.address) setUrlText(formatBaseURL(value));
                  setShowAdvanced(false);
                }}
              >
                切回单地址（URL）
              </button>
            )}
          </div>
          <BackendAdvancedFields
            value={value}
            onChange={(next) => {
              onChange(next);
              if ((next.endpoints?.length ?? 0) === 1 && next.endpoints?.[0]?.address) {
                setUrlText(formatBaseURL(next));
              }
            }}
          />
        </div>
      )}
    </Section>
  );
}

export function AIBackendFields({
  namespace,
  value,
  onChange,
  onCreate,
}: {
  namespace: string;
  value: Spec<AIBackend>;
  onChange: (value: Spec<AIBackend>) => void;
  onCreate?: CreateResource;
}) {
  return (
    <>
      <Section title="模型接入">
        <div className="grid-two">
          <Field label="接口协议">
            <div className="readonly-control">OpenAI 兼容</div>
          </Field>
          <Field
            label="API 路径前缀"
            help="上游接口的路径前缀，例如 /v1 或 /。留空使用 /v1，具体按厂商地址填写。"
          >
            <input
              aria-label="API 路径前缀"
              value={value.schema?.prefix ?? ''}
              placeholder="/v1"
              onChange={(event) =>
                onChange({
                  ...value,
                  schema: { name: 'OpenAI', prefix: event.target.value },
                })
              }
            />
          </Field>
        </div>
      </Section>
      <Section title="后端连接">
        <Field label="后端服务" help="选择可复用的后端服务，或在此新建。每个资源独立保存。">
          <ResourcePicker
            onCreate={onCreate}
            namespace={namespace}
            kind="backends"
            label="后端服务"
            value={value.backendRef?.name ?? ''}
            onChange={(name) => onChange({ ...value, backendRef: { name } })}
          />
        </Field>
      </Section>
    </>
  );
}
