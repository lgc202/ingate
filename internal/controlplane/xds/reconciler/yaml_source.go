package reconciler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

const (
	secretRefEnvPrefix  = "env://"
	secretRefFilePrefix = "file://"
)

// YAMLSource 实现 DB-less 模式下的声明式 YAML 快照源。
// 严禁在 YAML 中存放明文凭据，所有敏感载荷必须通过 env:// 或 file:// 外部引用解析。
type YAMLSource struct {
	path     string
	revision atomic.Int64
}

type yamlSnapshotDocument struct {
	Cluster         string                    `json:"cluster,omitempty"`
	InstanceGroup   string                    `json:"instanceGroup,omitempty"`
	Namespaces      []resource.Namespace      `json:"namespaces,omitempty"`
	Credentials     []yamlCredential          `json:"credentials,omitempty"`
	Gateways        []resource.Gateway        `json:"gateways,omitempty"`
	Backends        []resource.Backend        `json:"backends,omitempty"`
	AIBackends      []resource.AIBackend      `json:"aiBackends,omitempty"`
	MCPBackends     []resource.MCPBackend     `json:"mcpBackends,omitempty"`
	HTTPRoutes      []resource.HTTPRoute      `json:"httpRoutes,omitempty"`
	ModelRoutes     []resource.ModelRoute     `json:"modelRoutes,omitempty"`
	MCPRoutes       []resource.MCPRoute       `json:"mcpRoutes,omitempty"`
	Consumers       []resource.Consumer       `json:"consumers,omitempty"`
	ConsumerKeys    []resource.ConsumerKey    `json:"consumerKeys,omitempty"`
	AccountRules    []resource.AccountRule    `json:"accountRules,omitempty"`
	BlockedAccounts []resource.BlockedAccount `json:"blockedAccounts,omitempty"`
	ModelPricings   []resource.ModelPricing   `json:"modelPricings,omitempty"`
	BudgetPolicies  []resource.BudgetPolicy   `json:"budgetPolicies,omitempty"`
}

type yamlCredential struct {
	Meta           resource.ResourceMeta   `json:"meta"`
	DisplayName    string                  `json:"displayName,omitempty"`
	Type           resource.CredentialType `json:"type"`
	APIKeyRef      string                  `json:"apiKeyRef,omitempty"`
	CertificateRef string                  `json:"certificateRef,omitempty"`
	PrivateKeyRef  string                  `json:"privateKeyRef,omitempty"`
	CABundleRef    string                  `json:"caBundleRef,omitempty"`
}

// NewYAMLSource 创建基于本地 YAML 文件的只读配置快照源。
func NewYAMLSource(path string) (*YAMLSource, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("yaml config file path is required")
	}

	return &YAMLSource{path: path}, nil
}

// LoadIfChanged 读取并严格校验 YAML 快照，对解析后的完整快照（含外部凭据字节）计算摘要以判断是否发生变化。
func (s *YAMLSource) LoadIfChanged(ctx context.Context, cluster string, lastTag string) (resource.Snapshot, string, bool, error) {
	if err := ctx.Err(); err != nil {
		return resource.Snapshot{}, "", false, err
	}

	var doc yamlSnapshotDocument
	if err := pkgconf.LoadYAMLFile(s.path, &doc); err != nil {
		return resource.Snapshot{}, "", false, err
	}

	snap, err := buildValidatedSnapshot(gateway.NormalizeCluster(cluster), doc)
	if err != nil {
		return resource.Snapshot{}, "", false, err
	}

	tag, err := snapshotDigest(snap)
	if err != nil {
		return resource.Snapshot{}, "", false, err
	}

	if lastTag != "" && tag == lastTag {
		return resource.Snapshot{}, tag, false, nil
	}

	snap.Revision = s.revision.Add(1)

	return snap, tag, true, nil
}

func snapshotDigest(snap resource.Snapshot) (string, error) {
	canonical, err := json.Marshal(snap)
	if err != nil {
		return "", fmt.Errorf("canonicalize declarative snapshot: %w", err)
	}

	h := sha256.New()
	_, _ = h.Write(canonical)
	// Credential.Payload 标记 json:"-" 防止意外序列化，但文件轮换仍须触发摘要变化。
	for _, cred := range snap.Credentials {
		_, _ = h.Write([]byte("\x00" + cred.Meta.Namespace + "/" + cred.Meta.Name + ":" + string(cred.Type) + "\x00"))
		if cred.Payload != nil {
			_, _ = h.Write([]byte(cred.Payload.APIKey))
			_, _ = h.Write([]byte("\x00"))
			_, _ = h.Write([]byte(cred.Payload.CertificatePEM))
			_, _ = h.Write([]byte("\x00"))
			_, _ = h.Write([]byte(cred.Payload.PrivateKeyPEM))
			_, _ = h.Write([]byte("\x00"))
			_, _ = h.Write([]byte(cred.Payload.CABundlePEM))
		}
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

func buildValidatedSnapshot(cluster string, doc yamlSnapshotDocument) (resource.Snapshot, error) {
	if doc.Cluster != "" {
		cluster = gateway.NormalizeCluster(doc.Cluster)
	}

	snap := resource.Snapshot{
		Cluster:         cluster,
		InstanceGroup:   gateway.NormalizeInstanceGroup(doc.InstanceGroup),
		Namespaces:      doc.Namespaces,
		Gateways:        doc.Gateways,
		Backends:        doc.Backends,
		AIBackends:      doc.AIBackends,
		MCPBackends:     doc.MCPBackends,
		HTTPRoutes:      doc.HTTPRoutes,
		ModelRoutes:     doc.ModelRoutes,
		MCPRoutes:       doc.MCPRoutes,
		Consumers:       doc.Consumers,
		ConsumerKeys:    doc.ConsumerKeys,
		AccountRules:    doc.AccountRules,
		BlockedAccounts: doc.BlockedAccounts,
		ModelPricings:   doc.ModelPricings,
		BudgetPolicies:  doc.BudgetPolicies,
	}

	creds, err := resolveYAMLCredentials(cluster, doc.Credentials)
	if err != nil {
		return resource.Snapshot{}, err
	}

	snap.Credentials = creds

	if err := normalizeAndValidateSnapshot(&snap); err != nil {
		return resource.Snapshot{}, err
	}

	return snap, nil
}

func resolveYAMLCredentials(cluster string, items []yamlCredential) ([]resource.Credential, error) {
	creds := make([]resource.Credential, 0, len(items))
	for i := range items {
		item := items[i]
		item.Meta.Cluster = cluster
		payload := &resource.CredentialPayload{}

		switch item.Type {
		case resource.CredentialTypeAPIKey:
			raw, err := resolveSecretRef(item.APIKeyRef)
			if err != nil {
				return nil, fmt.Errorf("credential %s/%s apiKeyRef: %w", item.Meta.Namespace, item.Meta.Name, err)
			}

			payload.APIKey = strings.TrimRight(string(raw), "\r\n")
		case resource.CredentialTypeTLS:
			cert, err := resolveSecretRef(item.CertificateRef)
			if err != nil {
				return nil, fmt.Errorf("credential %s/%s certificateRef: %w", item.Meta.Namespace, item.Meta.Name, err)
			}

			key, err := resolveSecretRef(item.PrivateKeyRef)
			if err != nil {
				return nil, fmt.Errorf("credential %s/%s privateKeyRef: %w", item.Meta.Namespace, item.Meta.Name, err)
			}

			payload.CertificatePEM = string(cert)
			payload.PrivateKeyPEM = string(key)
		case resource.CredentialTypeCABundle:
			ca, err := resolveSecretRef(item.CABundleRef)
			if err != nil {
				return nil, fmt.Errorf("credential %s/%s caBundleRef: %w", item.Meta.Namespace, item.Meta.Name, err)
			}

			payload.CABundlePEM = string(ca)
		default:
			return nil, fmt.Errorf("credential %s/%s: unsupported credential type %q", item.Meta.Namespace, item.Meta.Name, item.Type)
		}

		cred := resource.Credential{
			Meta:        item.Meta,
			DisplayName: item.DisplayName,
			Type:        item.Type,
			Payload:     payload,
		}
		if err := resource.ValidateCredential(&cred); err != nil {
			return nil, fmt.Errorf("credential %s/%s: %w", item.Meta.Namespace, item.Meta.Name, err)
		}

		creds = append(creds, cred)
	}

	return creds, nil
}

func resolveSecretRef(ref string) ([]byte, error) {
	switch {
	case strings.HasPrefix(ref, secretRefEnvPrefix):
		envKey := strings.TrimPrefix(ref, secretRefEnvPrefix)
		if envKey == "" {
			return nil, errors.New("env secret ref name is required")
		}

		val, ok := os.LookupEnv(envKey)
		if !ok {
			return nil, fmt.Errorf("environment variable %q is not set", envKey)
		}

		return []byte(val), nil
	case strings.HasPrefix(ref, secretRefFilePrefix):
		filePath := strings.TrimPrefix(ref, secretRefFilePrefix)
		if filePath == "" {
			return nil, errors.New("file secret ref path is required")
		}

		val, err := os.ReadFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("read secret file %q: %w", filePath, err)
		}

		return val, nil
	default:
		return nil, errors.New("plaintext credentials are forbidden in YAML; use env:// or file:// reference")
	}
}

func normalizeAndValidateSnapshot(snap *resource.Snapshot) error {
	for i := range snap.Namespaces {
		snap.Namespaces[i].Cluster = snap.Cluster
		if err := resource.ValidateNamespace(&snap.Namespaces[i]); err != nil {
			return err
		}
	}

	for i := range snap.Gateways {
		snap.Gateways[i].Meta.Cluster = snap.Cluster
		if err := resource.ValidateGateway(&snap.Gateways[i]); err != nil {
			return fmt.Errorf("gateway %s/%s: %w", snap.Gateways[i].Meta.Namespace, snap.Gateways[i].Meta.Name, err)
		}
	}

	for i := range snap.Backends {
		snap.Backends[i].Meta.Cluster = snap.Cluster
		resource.SetDefaultsBackend(&snap.Backends[i])
		if err := resource.ValidateBackend(&snap.Backends[i]); err != nil {
			return fmt.Errorf("backend %s/%s: %w", snap.Backends[i].Meta.Namespace, snap.Backends[i].Meta.Name, err)
		}
	}

	for i := range snap.AIBackends {
		snap.AIBackends[i].Meta.Cluster = snap.Cluster
		resource.SetDefaultsAIBackend(&snap.AIBackends[i])
		if err := resource.ValidateAIBackend(&snap.AIBackends[i]); err != nil {
			return fmt.Errorf("aiBackend %s/%s: %w", snap.AIBackends[i].Meta.Namespace, snap.AIBackends[i].Meta.Name, err)
		}
	}

	for i := range snap.MCPBackends {
		snap.MCPBackends[i].Meta.Cluster = snap.Cluster
		resource.SetDefaultsMCPBackend(&snap.MCPBackends[i])
		if err := resource.ValidateMCPBackend(&snap.MCPBackends[i]); err != nil {
			return fmt.Errorf("mcpBackend %s/%s: %w", snap.MCPBackends[i].Meta.Namespace, snap.MCPBackends[i].Meta.Name, err)
		}
	}

	for i := range snap.HTTPRoutes {
		snap.HTTPRoutes[i].Meta.Cluster = snap.Cluster
		resource.SetDefaultsHTTPRoute(&snap.HTTPRoutes[i])
		if err := resource.ValidateHTTPRoute(&snap.HTTPRoutes[i]); err != nil {
			return fmt.Errorf("httpRoute %s/%s: %w", snap.HTTPRoutes[i].Meta.Namespace, snap.HTTPRoutes[i].Meta.Name, err)
		}
	}

	for i := range snap.ModelRoutes {
		snap.ModelRoutes[i].Meta.Cluster = snap.Cluster
		resource.SetDefaultsModelRoute(&snap.ModelRoutes[i])
		if err := resource.ValidateModelRoute(&snap.ModelRoutes[i]); err != nil {
			return fmt.Errorf("modelRoute %s/%s: %w", snap.ModelRoutes[i].Meta.Namespace, snap.ModelRoutes[i].Meta.Name, err)
		}
	}

	for i := range snap.MCPRoutes {
		snap.MCPRoutes[i].Meta.Cluster = snap.Cluster
		resource.SetDefaultsMCPRoute(&snap.MCPRoutes[i])
		if err := resource.ValidateMCPRoute(&snap.MCPRoutes[i]); err != nil {
			return fmt.Errorf("mcpRoute %s/%s: %w", snap.MCPRoutes[i].Meta.Namespace, snap.MCPRoutes[i].Meta.Name, err)
		}
	}

	for i := range snap.Consumers {
		snap.Consumers[i].Meta.Cluster = snap.Cluster
		resource.SetDefaultsConsumer(&snap.Consumers[i])
		if err := resource.ValidateConsumer(&snap.Consumers[i]); err != nil {
			return fmt.Errorf("consumer %s/%s: %w", snap.Consumers[i].Meta.Namespace, snap.Consumers[i].Meta.Name, err)
		}
	}

	for i := range snap.ConsumerKeys {
		snap.ConsumerKeys[i].Meta.Cluster = snap.Cluster
		if err := resource.ValidateConsumerKey(&snap.ConsumerKeys[i]); err != nil {
			return fmt.Errorf("consumerKey %s/%s: %w", snap.ConsumerKeys[i].Meta.Namespace, snap.ConsumerKeys[i].Meta.Name, err)
		}
	}

	for i := range snap.AccountRules {
		snap.AccountRules[i].Meta.Cluster = snap.Cluster
		resource.SetDefaultsAccountRule(&snap.AccountRules[i])
		if err := resource.ValidateAccountRule(&snap.AccountRules[i]); err != nil {
			return fmt.Errorf("accountRule %s/%s: %w", snap.AccountRules[i].Meta.Namespace, snap.AccountRules[i].Meta.Name, err)
		}
	}

	for i := range snap.BlockedAccounts {
		snap.BlockedAccounts[i].Cluster = snap.Cluster
		if err := resource.ValidateBlockedAccount(&snap.BlockedAccounts[i]); err != nil {
			return fmt.Errorf("blockedAccount %s/%s: %w", snap.BlockedAccounts[i].Namespace, snap.BlockedAccounts[i].Principal, err)
		}
	}

	for i := range snap.ModelPricings {
		snap.ModelPricings[i].Meta.Cluster = snap.Cluster
		resource.SetDefaultsModelPricing(&snap.ModelPricings[i])
		if err := resource.ValidateModelPricing(&snap.ModelPricings[i]); err != nil {
			return fmt.Errorf("modelPricing %s/%s: %w", snap.ModelPricings[i].Meta.Namespace, snap.ModelPricings[i].Meta.Name, err)
		}
	}

	for i := range snap.BudgetPolicies {
		snap.BudgetPolicies[i].Meta.Cluster = snap.Cluster
		resource.SetDefaultsBudgetPolicy(&snap.BudgetPolicies[i])
		if err := resource.ValidateBudgetPolicy(&snap.BudgetPolicies[i]); err != nil {
			return fmt.Errorf("budgetPolicy %s/%s: %w", snap.BudgetPolicies[i].Meta.Namespace, snap.BudgetPolicies[i].Meta.Name, err)
		}
	}

	return nil
}
