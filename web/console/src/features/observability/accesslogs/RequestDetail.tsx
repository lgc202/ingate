import type { ReactNode } from 'react';
import { Copy } from 'lucide-react';
import type { AccessLog } from '../../../api/observability';
import { Drawer } from '../../../components/ui';
import { useCopyToClipboard } from '../../../components/useCopyToClipboard';
import { safeFormatDate } from '../../../domain/datetime';
import { formatCount } from '../../../domain/numbers';
import { logConsumerName, ResponseStatus } from './RequestTable';

const logDetailTime = new Intl.DateTimeFormat('zh-CN', {
  dateStyle: 'short',
  timeStyle: 'medium',
  hourCycle: 'h23',
});
const number = new Intl.NumberFormat('zh-CN');

export function RequestDetail({
  log,
  namespace,
  consumerLabel,
  onClose,
}: {
  log: AccessLog;
  namespace: string;
  consumerLabel?: string;
  onClose: () => void;
}) {
  const model = log.model;
  const mcp = log.mcp;
  const consumerId = logConsumerName(log);
  const { status: copyState, copy } = useCopyToClipboard();
  const copyStatus = copyState === 'copied' ? '已复制' : copyState === 'failed' ? '复制失败' : '';

  const copyRequestId = () => copy(log.requestId ?? '');

  return (
    <Drawer title="请求详情" namespace={namespace} onClose={onClose}>
      <div className="drawer-detail">
        <div className="request-detail-path">
          <code>
            <strong>{log.method}</strong> {log.path}
          </code>
          <ResponseStatus log={log} />
        </div>
        <section className="drawer-section">
          <h3>HTTP 请求</h3>
          <dl className="request-detail-fields">
            <DetailField label="请求 ID">
              <code>{log.requestId}</code>
              <button
                type="button"
                className="icon-button"
                onClick={() => void copyRequestId()}
                aria-label="复制请求 ID"
                title="复制请求 ID"
              >
                <Copy aria-hidden="true" />
              </button>
              {copyStatus && (
                <span className="muted" role="status">
                  {copyStatus}
                </span>
              )}
            </DetailField>
            <DetailField label="开始时间">
              {safeFormatDate(logDetailTime, log.startTime)}
            </DetailField>
            <DetailField label="耗时">
              {number.format(Number(log.durationMs ?? '0'))} ms
            </DetailField>
          </dl>
        </section>
        {model && (
          <section className="drawer-section">
            <h3>模型调用</h3>
            <dl className="request-detail-fields">
              {consumerLabel && <DetailField label="调用方">{consumerLabel}</DetailField>}
              <DetailField label="对外模型">{model.requestedModel || '—'}</DetailField>
              <DetailField label="实际模型">{model.upstreamModel || '—'}</DetailField>
              {(model.fallback || (model.attemptCount ?? 0) > 1) && (
                <DetailField label="故障降级">
                  {(model.attemptCount ?? 0) > 1
                    ? `已触发降级（共尝试 ${model.attemptCount} 次）`
                    : '冷却期直接降级至备用上游'}
                </DetailField>
              )}
              <DetailField label="输入 Token">
                {formatCount(number, model.inputTokens, '未上报')}
              </DetailField>
              <DetailField label="输出 Token">
                {formatCount(number, model.outputTokens, '未上报')}
              </DetailField>
              {model.reason && <DetailField label="模型响应原因">{model.reason}</DetailField>}
            </dl>
          </section>
        )}
        {mcp && (
          <section className="drawer-section">
            <h3>MCP 调用</h3>
            <dl className="request-detail-fields">
              {consumerLabel && <DetailField label="调用方">{consumerLabel}</DetailField>}
              <DetailField label="MCP 方法">{mcp.mcpMethod || '—'}</DetailField>
              <DetailField label="目标名称">{mcp.mcpName || '—'}</DetailField>
              {mcp.reason && <DetailField label="MCP 响应原因">{mcp.reason}</DetailField>}
            </dl>
          </section>
        )}
        {(log.routeName ||
          log.upstreamCluster ||
          log.responseDetail ||
          log.rateLimitRule ||
          model?.routeName ||
          model?.backendName ||
          mcp?.routeName ||
          mcp?.backendName ||
          consumerId) && (
          <details className="technical">
            <summary>诊断信息</summary>
            <dl className="request-detail-fields">
              {log.routeName && <DetailField label="入口路由">{log.routeName}</DetailField>}
              {log.upstreamCluster && (
                <DetailField label="上游集群">{log.upstreamCluster}</DetailField>
              )}
              {log.responseDetail && (
                <DetailField label="HTTP 响应原因">{log.responseDetail}</DetailField>
              )}
              {log.rateLimitRule && <DetailField label="限流规则">{log.rateLimitRule}</DetailField>}
              {model?.routeName && <DetailField label="模型路由">{model.routeName}</DetailField>}
              {model?.backendName && (
                <DetailField label="模型后端标识">{model.backendName}</DetailField>
              )}
              {mcp?.routeName && <DetailField label="MCP 路由">{mcp.routeName}</DetailField>}
              {mcp?.backendName && (
                <DetailField label="MCP 后端标识">{mcp.backendName}</DetailField>
              )}
              {consumerId && <DetailField label="调用方标识">{consumerId}</DetailField>}
            </dl>
          </details>
        )}
      </div>
    </Drawer>
  );
}

function DetailField({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}
