import type { CreatedConsumerKey } from '../../api/security';
import { Confirm } from '../../components/ui';
import {
  consumerKeyTitle,
  credentialTitle,
  type Consumer,
  type ConsumerKey,
  type Credential,
  type CredentialType,
  type SecurityKind,
  type SecurityResource,
} from '../../domain/security';
import { title } from '../../domain/resources';
import { ConsumerEditor } from './ConsumerEditor';
import { ConsumerKeyEditor, ConsumerKeySecretModal } from './ConsumerKeyEditor';
import { CredentialEditor } from './CredentialEditor';
import { SecurityDetail } from './SecurityDetail';

export function CredentialOverlays({
  namespace,
  kind,
  credentialType,
  label,
  editor,
  consumer,
  createdSecret,
  detail,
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
  credentialType: CredentialType;
  label: string;
  editor?: { resource?: SecurityResource };
  consumer?: Consumer;
  createdSecret?: CreatedConsumerKey;
  detail?: SecurityResource;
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
            credentialType={credentialType}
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
              ? '若该凭据正被网关或上游服务引用，服务端将拒绝删除并提示引用方。'
              : kind === 'consumer-keys'
                ? '删除后该密钥将失效。'
                : '删除后，该调用方的所有密钥将失效。'}
          </p>
        </Confirm>
      )}
    </>
  );
}
