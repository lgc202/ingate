import { useRowKeys } from './rowKeys';
import { Plus, Trash2 } from 'lucide-react';
import { Field, Section } from '../../components/ui';
import { CredentialPicker } from '../../components/CredentialPicker';
import type { Gateway, Listener, Spec } from '../../domain/resources';

export function GatewayFields({
  namespace,
  value,
  onChange,
}: {
  namespace: string;
  value: Spec<Gateway>;
  onChange: (value: Spec<Gateway>) => void;
}) {
  const { keyFor, replace } = useRowKeys();
  const listeners = value.listeners ?? [];
  const update = (index: number, changes: Partial<Listener>) =>
    onChange({
      ...value,
      listeners: listeners.map((item, current) =>
        current === index ? replace(item, { ...item, ...changes }) : item,
      ),
    });

  return (
    <Section
      title="监听入口"
      action={
        <button
          className="button"
          type="button"
          onClick={() =>
            onChange({
              ...value,
              listeners: [
                ...listeners,
                {
                  name: '',
                  protocol: 'http',
                  port: 8080,
                  hostname: '',
                },
              ],
            })
          }
        >
          <Plus />
          添加入口
        </button>
      }
    >
      {listeners.map((listener, index) => (
        <section className="listener" key={keyFor(listener)}>
          <header>
            <span>入口 {index + 1}</span>
            <button
              className="icon-button"
              type="button"
              aria-label={`删除入口 ${index + 1}`}
              disabled={listeners.length <= 1}
              onClick={() =>
                onChange({
                  ...value,
                  listeners: listeners.filter((_, current) => current !== index),
                })
              }
            >
              <Trash2 />
            </button>
          </header>
          <div className="listener-grid">
            <Field
              label="入口名称"
              help="同一网关内必须唯一。路由通过这个名称选择入口；修改名称不会自动修改已有路由引用。"
            >
              <input
                aria-label={`入口名称 ${index + 1}`}
                required
                maxLength={63}
                value={listener.name}
                onChange={(event) => update(index, { name: event.target.value })}
              />
            </Field>
            <Field label="协议">
              <select
                aria-label={`入口协议 ${index + 1}`}
                value={listener.protocol}
                onChange={(event) => {
                  const protocol = event.target.value as Listener['protocol'];
                  update(index, {
                    protocol,
                    tls: protocol === 'http' ? undefined : listener.tls,
                  });
                }}
              >
                <option value="http">HTTP</option>
                <option value="https">HTTPS</option>
              </select>
            </Field>
            <Field
              label="端口"
              help="客户端连接的数据面监听端口。同一端口不能混用 HTTP 与 HTTPS，且主机名不能重复。"
            >
              <input
                aria-label={`监听端口 ${index + 1}`}
                required
                type="number"
                min={1}
                max={65535}
                value={listener.port || ''}
                onChange={(event) => update(index, { port: Number(event.target.value) })}
              />
            </Field>
          </div>
          <Field
            label="主机名"
            help="支持精确域名（如 api.example.com）或单层通配符（如 *.example.com）；留空匹配全部域名。多域名请添加多个入口，不支持逗号分隔。"
          >
            <input
              aria-label={`主机名 ${index + 1}`}
              maxLength={253}
              placeholder="api.example.com 或 *.example.com（可留空）"
              value={listener.hostname ?? ''}
              onChange={(event) => update(index, { hostname: event.target.value })}
            />
          </Field>
          {listener.protocol === 'https' && (
            <Field
              label="TLS 证书"
              help="使用当前命名空间的 TLS 证书。可在「凭据 → TLS 证书」中导入或轮换。"
            >
              <CredentialPicker
                namespace={namespace}
                credentialType="tls"
                value={listener.tls?.credential ?? ''}
                onChange={(credential) => update(index, { tls: { credential } })}
              />
            </Field>
          )}
        </section>
      ))}
    </Section>
  );
}
