import type { CreatedConsumerKey } from '../../api/security';
import { Confirm } from '../../components/ui';
import {
  consumerKeyTitle,
  credentialTitle,
  type Consumer,
  type ConsumerKey,
  type Credential,
  type SecurityKind,
  type SecurityResource,
} from '../../domain/security';
import { title } from '../../domain/resources';
import { ConsumerEditor } from '../ConsumerEditor';
import { ConsumerKeyEditor, ConsumerKeySecretModal } from '../ConsumerKeyEditor';
import { CredentialEditor } from '../CredentialEditor';
import { SecurityDetail, type UpstreamServiceRef } from '../SecurityDetail';

export function CredentialOverlays({
  namespace,
  kind,
  certificateView,
  label,
  editor,
  consumer,
  createdSecret,
  detail,
  services,
  servicesError,
  candidate,
  deleting,
  deleteError,
  saved,
  onCreated,
  onCloseEditor,
  onCloseSecret,
  onCloseDetail,
  onEdit,
  onCloseConfirm,
  onConfirm,
  onOpenKeys,
}: {
  namespace: string;
  kind: SecurityKind;
  certificateView: boolean;
  label: string;
  editor?: { resource?: SecurityResource };
  consumer?: Consumer;
  createdSecret?: CreatedConsumerKey;
  detail?: SecurityResource;
  services?: ReadonlyMap<string, UpstreamServiceRef[]>;
  servicesError: boolean;
  candidate?: SecurityResource;
  deleting: boolean;
  deleteError: string;
  saved: (resource: SecurityResource) => void;
  onCreated: (created: CreatedConsumerKey) => void;
  onCloseEditor: () => void;
  onCloseSecret: () => void;
  onCloseDetail: () => void;
  onEdit: (resource: SecurityResource) => void;
  onCloseConfirm: () => void;
  onConfirm: () => void;
  onOpenKeys: (name: string) => void;
}) {
  return (
    <>
      {editor &&
        (kind === 'credentials' ? (
          <CredentialEditor
            tls={certificateView}
            namespace={namespace}
            observed={editor.resource as Credential | undefined}
            onClose={onCloseEditor}
            onSaved={saved}
          />
        ) : kind === 'consumers' ? (
          <ConsumerEditor
            namespace={namespace}
            observed={editor.resource as Consumer | undefined}
            onClose={onCloseEditor}
            onSaved={saved}
          />
        ) : (
          consumer && (
            <ConsumerKeyEditor
              consumer={consumer}
              observed={editor.resource as ConsumerKey | undefined}
              onClose={onCloseEditor}
              onCreated={onCreated}
              onUpdated={saved}
            />
          )
        ))}

      {createdSecret && <ConsumerKeySecretModal created={createdSecret} onClose={onCloseSecret} />}

      {detail && (
        <SecurityDetail
          namespace={namespace}
          kind={kind}
          resource={detail}
          relatedServices={services ? (services.get(detail.name) ?? []) : undefined}
          servicesError={servicesError}
          consumer={consumer}
          onOpenKeys={onOpenKeys}
          onClose={onCloseDetail}
          onEdit={() => onEdit(detail)}
        />
      )}

      {candidate && (
        <Confirm
          title={'删除' + label}
          busy={deleting}
          error={deleteError}
          onClose={onCloseConfirm}
          onConfirm={onConfirm}
        >
          <p>
            {kind === 'credentials'
              ? '确认删除' + label + '「' + credentialTitle(candidate as Credential) + '」？'
              : kind === 'consumer-keys'
                ? '确认删除调用密钥「' + consumerKeyTitle(candidate as ConsumerKey) + '」？'
                : '确认删除调用方「' + title(candidate) + '」？'}
          </p>
          <p className="mono muted">
            {namespace} · {candidate.name}
          </p>
          <p className="muted">
            {kind === 'credentials'
              ? certificateView
                ? '引用此证书的 HTTPS 入口将停止接收新连接。'
                : '删除此凭据后，引用它的模型服务和 MCP 服务将无法访问上游。'
              : kind === 'consumer-keys'
                ? '删除后该密钥将失效。'
                : '删除后，该调用方的所有密钥将失效。'}
          </p>
        </Confirm>
      )}
    </>
  );
}
