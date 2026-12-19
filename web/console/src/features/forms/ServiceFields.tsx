import { useRowKeys } from './rowKeys';
import { useEffect, useRef, useState } from 'react';
import { Plus, Trash2 } from 'lucide-react';
import { CredentialPicker } from '../../components/CredentialPicker';
import { Field, Section } from '../../components/ui';
import { Tooltip } from '../../components/Tooltip';
import type { Backend, Endpoint, Spec } from '../../domain/resources';
import {
  applyBaseURLToNetwork,
  describeUpstreamTLS,
  formatBaseURL,
  needsAdvancedNetwork,
  parseBaseURL,
  type NetworkConfig,
} from '../../domain/url';

export function BackendAdvancedFields<T extends NetworkConfig>({
  namespace,
  value,
  onChange,
}: {
  namespace?: string;
  value: T;
  onChange: (value: T) => void;
}) {
  const { keyFor, replace } = useRowKeys();
  const endpoints = value.endpoints ?? [];
  const update = (index: number, changes: Partial<Endpoint>) =>
    onChange({
      ...value,
      endpoints: endpoints.map((item, current) =>
        current === index ? replace(item, { ...item, ...changes }) : item,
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
                    ? { sni: value.endpoints?.[0]?.address ?? '' }
                    : null,
              })
            }
          >
            <option value="http">HTTP</option>
            <option value="tls">HTTPS (TLS)</option>
          </select>
        </Field>
        {value.tls && (
          <Field
            label="服务器名称（SNI）"
            help="单域名上游可留空自动推导；多节点或 IP 端点请填写与证书匹配的 SNI。"
          >
            <input
              aria-label="服务器名称（SNI）"
              value={value.tls.sni ?? ''}
              placeholder="models.example.com"
              onChange={(event) =>
                onChange({
                  ...value,
                  tls: {
                    ...value.tls,
                    sni: event.target.value,
                  },
                })
              }
            />
          </Field>
        )}
      </div>
      {value.tls && (
        <div className="grid-two">
          {namespace && (
            <Field
              label="自定义 CA 证书束（可选）"
              help="留空使用系统根证书；私网自签上游可选择 CA 证书束。"
            >
              <CredentialPicker
                namespace={namespace}
                credentialType="ca_bundle"
                required={false}
                value={value.tls.caCredential ?? ''}
                onChange={(caCredential) =>
                  onChange({
                    ...value,
                    tls: {
                      ...value.tls,
                      caCredential: caCredential || undefined,
                    },
                  })
                }
              />
            </Field>
          )}
          <Field label="证书校验">
            <label className="inline-actions">
              <input
                type="checkbox"
                checked={Boolean(value.tls.insecureSkipVerify)}
                onChange={(event) =>
                  onChange({
                    ...value,
                    tls: {
                      ...value.tls,
                      insecureSkipVerify: event.target.checked || undefined,
                    },
                  })
                }
              />
              跳过上游证书校验（仅限内网调试）
            </label>
          </Field>
        </div>
      )}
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
        <div className="endpoint" key={keyFor(endpoint)}>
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
  namespace,
  value,
  onChange,
}: {
  namespace?: string;
  value: Spec<Backend>;
  onChange: (value: Spec<Backend>) => void;
}) {
  const [urlText, setUrlText] = useState(() => formatBaseURL(value));
  const [showAdvanced, setShowAdvanced] = useState(() => needsAdvancedNetwork(value));
  const urlInputRef = useRef<HTMLInputElement>(null);
  const canReturnSimple = !needsAdvancedNetwork(value);
  const parsed = parseBaseURL(urlText);
  const urlError = !showAdvanced && urlText.trim() && !parsed.ok ? parsed.error : '';

  useEffect(() => {
    urlInputRef.current?.setCustomValidity(urlError);
  }, [urlError]);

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
              高级连接（多节点 / SNI / 自定义 CA）
            </button>
          </div>
          <div className="field-control">
            <input
              ref={urlInputRef}
              aria-label="服务地址 URL"
              className="mono"
              required
              value={urlText}
              placeholder="http://10.0.2.10:8080 或 https://api.example.com"
              onChange={(event) => {
                const next = event.target.value;
                setUrlText(next);
                const result = parseBaseURL(next);
                event.currentTarget.setCustomValidity(
                  next.trim() && !result.ok ? result.error : '',
                );
                if (result.ok) {
                  onChange(applyBaseURLToNetwork(result, value));
                }
              }}
            />
            {urlText.trim() && (
              <div className={'url-preview' + (parsed.ok ? '' : ' invalid')}>
                {parsed.ok ? (
                  <>
                    <span>{describeUpstreamTLS(parsed.tls ? { sni: parsed.sni } : null)}</span>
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
                  setUrlText(value.endpoints?.[0]?.address ? formatBaseURL(value) : '');
                  setShowAdvanced(false);
                }}
              >
                切回单地址（URL）
              </button>
            )}
          </div>
          <BackendAdvancedFields
            namespace={namespace}
            value={value}
            onChange={(next) => {
              onChange(next);
              if ((next.endpoints?.length ?? 0) === 1) {
                setUrlText(next.endpoints?.[0]?.address ? formatBaseURL(next) : '');
              }
            }}
          />
        </div>
      )}
    </Section>
  );
}
