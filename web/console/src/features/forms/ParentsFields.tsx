import { useRowKeys } from './rowKeys';
import { Plus, Trash2 } from 'lucide-react';
import { useEffect, useEffectEvent, useState } from 'react';
import { getResource, listResources } from '../../api/resources';
import { Field, Section } from '../../components/ui';
import {
  ListenerPicker,
  ResourcePicker,
  type CreateResource,
} from '../../components/ResourcePicker';
import { listenerProtocol, title, type ParentRef, type Gateway } from '../../domain/resources';

export function ParentsFields({
  namespace,
  parents,
  onChange,
  onCreate,
}: {
  namespace: string;
  parents: ParentRef[];
  onChange: (parents: ParentRef[]) => void;
  onCreate?: CreateResource;
}) {
  const { keyFor, replace } = useRowKeys();
  const [createdGateways, setCreatedGateways] = useState(() => new Map<string, Gateway>());
  const [autoGateway, setAutoGateway] = useState<Gateway>();
  const [expanded, setExpanded] = useState(false);

  // 查询返回时只补齐仍为空的网关引用，使用最新表单的回调保留在途编辑。
  const selectOnlyGateway = useEffectEvent((gateway: Gateway) => {
    if (parents.length !== 1 || parents[0].name) return;

    setAutoGateway(gateway);
    onChange([
      replace(parents[0], {
        name: gateway.name,
        sectionName: gateway.listeners?.length === 1 ? gateway.listeners[0].name : '',
      }),
    ]);
  });

  useEffect(() => {
    if (parents.length !== 1) return;
    const controller = new AbortController();
    const targetName = parents[0].name;

    if (!targetName) {
      // 新建且当前命名空间只有一个网关时，自动选中并收起为单行摘要。
      listResources(namespace, 'gateways', { pageNum: 1, pageSize: 2 }, controller.signal)
        .then((page) => {
          if (controller.signal.aborted) return;
          if (page.total === 1 && page.items.length === 1) selectOnlyGateway(page.items[0]);
        })
        .catch(() => {
          /* ignore auto-select errors; manual picker remains available */
        });
      return () => controller.abort();
    }

    // 编辑且仅挂载单个网关时，同样读取展示名并收起为单行摘要，减少表单噪音。
    getResource(namespace, 'gateways', targetName, controller.signal)
      .then((found) => {
        if (!controller.signal.aborted) setAutoGateway(found);
      })
      .catch(() => {
        /* ignore lookup failure; falls back to full selector */
      });
    return () => controller.abort();
  }, [namespace, parents.length, parents[0]?.name]);

  const update = (index: number, parent: ParentRef) =>
    onChange(parents.map((item, current) => (current === index ? replace(item, parent) : item)));

  const showCompact =
    !expanded && autoGateway && parents.length === 1 && parents[0].name === autoGateway.name;

  if (showCompact) {
    const listener = autoGateway.listeners?.find((item) => item.name === parents[0].sectionName);
    const portLabel = listener
      ? `${listenerProtocol(listener)} :${listener.port}`
      : autoGateway.listeners?.length
        ? `${autoGateway.listeners.length} 个入口`
        : '';

    return (
      <div className="auto-gateway-bar">
        <span>
          <span className="muted">入口网关：</span>
          <strong>{title(autoGateway)}</strong>
          {portLabel && <span className="mono muted"> · {portLabel}</span>}
        </span>
        <button type="button" className="text-button" onClick={() => setExpanded(true)}>
          更改
        </button>
      </div>
    );
  }

  return (
    <Section
      title="入口网关"
      action={
        <button
          type="button"
          className="button"
          disabled={parents.length >= 16}
          onClick={() => onChange([...parents, { name: '' }])}
        >
          <Plus />
          添加网关
        </button>
      }
    >
      {parents.map((parent, index) => (
        <div className="parent" key={keyFor(parent)}>
          <Field label="网关">
            <ResourcePicker
              onCreate={
                onCreate
                  ? (kind, select) =>
                      onCreate(kind, (resource) => {
                        setCreatedGateways((current) =>
                          new Map(current).set(resource.name, resource as Gateway),
                        );
                        select(resource);
                      })
                  : undefined
              }
              namespace={namespace}
              kind="gateways"
              label={`入口网关 ${index + 1}`}
              value={parent.name}
              onChange={(name) => update(index, { name, sectionName: '' })}
            />
          </Field>
          <Field label="监听入口" help="选择该网关的一个入口，或使用它的全部入口。">
            <ListenerPicker
              namespace={namespace}
              created={createdGateways.get(parent.name)}
              gatewayName={parent.name}
              value={parent.sectionName ?? ''}
              onChange={(sectionName) => update(index, { ...parent, sectionName })}
            />
          </Field>
          <button
            className="icon-button"
            type="button"
            aria-label={`删除附着入口 ${index + 1}`}
            disabled={parents.length <= 1}
            onClick={() => onChange(parents.filter((_, current) => current !== index))}
          >
            <Trash2 />
          </button>
        </div>
      ))}
    </Section>
  );
}
