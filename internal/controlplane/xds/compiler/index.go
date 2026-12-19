package compiler

import (
	"cmp"
	"crypto/tls"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

func indexCredentials(items []resource.Credential) map[refKey]resource.Credential {
	out := make(map[refKey]resource.Credential, len(items))
	for _, c := range items {
		out[refKey{namespace: c.Meta.Namespace, name: c.Meta.Name}] = c
	}

	return out
}

func indexBackends(items []resource.Backend) map[refKey]resource.Backend {
	out := make(map[refKey]resource.Backend, len(items))
	for _, b := range items {
		resource.SetDefaultsBackend(&b)
		out[refKey{namespace: b.Meta.Namespace, name: b.Meta.Name}] = b
	}

	return out
}

func indexAIBackends(items []resource.AIBackend) map[refKey]resource.AIBackend {
	out := make(map[refKey]resource.AIBackend, len(items))
	for _, b := range items {
		resource.SetDefaultsAIBackend(&b)
		out[refKey{namespace: b.Meta.Namespace, name: b.Meta.Name}] = b
	}

	return out
}

func indexMCPBackends(items []resource.MCPBackend) map[refKey]resource.MCPBackend {
	out := make(map[refKey]resource.MCPBackend, len(items))
	for _, b := range items {
		resource.SetDefaultsMCPBackend(&b)
		out[refKey{namespace: b.Meta.Namespace, name: b.Meta.Name}] = b
	}

	return out
}

func indexConsumers(items []resource.Consumer) map[refKey]resource.Consumer {
	out := make(map[refKey]resource.Consumer, len(items))
	for _, c := range items {
		out[refKey{namespace: c.Meta.Namespace, name: c.Meta.Name}] = c
	}

	return out
}

func listenerRefKey(namespace, gatewayName, listenerName string) string {
	return namespace + "/" + gatewayName + "/" + listenerName
}

func resolveGatewayEntries(namespace string, refs []resource.GatewayRef, lookup map[string]*listenerEntry) []*listenerEntry {
	var entries []*listenerEntry
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		if ref.Listener != "" {
			if e, ok := lookup[listenerRefKey(namespace, ref.Gateway, ref.Listener)]; ok {
				if _, dup := seen[e.hostName]; !dup {
					seen[e.hostName] = struct{}{}
					entries = append(entries, e)
				}
			}

			continue
		}

		prefix := namespace + "/" + ref.Gateway + "/"
		for key, entry := range lookup {
			if strings.HasPrefix(key, prefix) {
				if _, dup := seen[entry.hostName]; !dup {
					seen[entry.hostName] = struct{}{}
					entries = append(entries, entry)
				}
			}
		}
	}

	slices.SortFunc(entries, func(a, b *listenerEntry) int {
		if a.port != b.port {
			return cmp.Compare(a.port, b.port)
		}

		return cmp.Compare(a.hostName, b.hostName)
	})

	return entries
}

func collectGatewayWasmPlugins(plugins []resource.PluginBinding) []resource.PluginBinding {
	var out []resource.PluginBinding
	for _, p := range plugins {
		if p.Enabled && p.Runtime == resource.PluginRuntimeWasm {
			out = appendWasmPluginUnique(out, p)
		}
	}

	return out
}

func resolveListenerTLS(namespace string, listener resource.Listener, credentials map[refKey]resource.Credential) (*tlsv3.Secret, error) {
	if listener.TLS == nil || listener.TLS.Credential == "" {
		return nil, errors.New("HTTPS listener requires tls.credential")
	}

	cred, ok := credentials[refKey{namespace: namespace, name: listener.TLS.Credential}]
	if !ok {
		return nil, fmt.Errorf("TLS credential %q not found", listener.TLS.Credential)
	}

	if cred.Type != resource.CredentialTypeTLS || cred.Payload == nil {
		return nil, fmt.Errorf("credential %q is not a tls credential", listener.TLS.Credential)
	}

	if cred.Payload.CertificatePEM == "" || cred.Payload.PrivateKeyPEM == "" {
		return nil, fmt.Errorf("TLS credential %q missing certificatePem or privateKeyPem", listener.TLS.Credential)
	}

	if _, err := tls.X509KeyPair([]byte(cred.Payload.CertificatePEM), []byte(cred.Payload.PrivateKeyPEM)); err != nil {
		return nil, fmt.Errorf("TLS credential %q contains invalid key pair: %w", listener.TLS.Credential, err)
	}

	return newTLSSecret(fmt.Sprintf("tls/%s/%s", namespace, cred.Meta.Name), cred.Payload.CertificatePEM, cred.Payload.PrivateKeyPEM), nil
}

func resolveUpstreamCA(namespace string, tlsCfg *resource.UpstreamTLS, credentials map[refKey]resource.Credential) (string, error) {
	if tlsCfg == nil || tlsCfg.CACredential == "" {
		return "", nil
	}

	cred, ok := credentials[refKey{namespace: namespace, name: tlsCfg.CACredential}]
	if !ok {
		return "", fmt.Errorf("CA bundle credential %q not found", tlsCfg.CACredential)
	}

	if cred.Type != resource.CredentialTypeCABundle || cred.Payload == nil || cred.Payload.CABundlePEM == "" {
		return "", fmt.Errorf("credential %q is not a valid ca_bundle credential", tlsCfg.CACredential)
	}

	return cred.Payload.CABundlePEM, nil
}

func activeStatus(version int64, msg string) ObservedStatus {
	return ObservedStatus{
		State:           ResourceStateActive,
		ObservedVersion: version,
		Reason:          "Accepted",
		Message:         msg,
		UpdatedAt:       time.Now().UTC(),
	}
}

func degradedStatus(version int64, reason, msg string) ObservedStatus {
	return ObservedStatus{
		State:           ResourceStateDegraded,
		ObservedVersion: version,
		Reason:          reason,
		Message:         msg,
		UpdatedAt:       time.Now().UTC(),
	}
}

func invalidStatus(version int64, reason, msg string) ObservedStatus {
	return ObservedStatus{
		State:           ResourceStateInvalid,
		ObservedVersion: version,
		Reason:          reason,
		Message:         msg,
		UpdatedAt:       time.Now().UTC(),
	}
}

func makeStatus(cluster string, kind resource.Kind, meta resource.ResourceMeta, status ObservedStatus) ResourceStatus {
	return ResourceStatus{
		Cluster:      gateway.NormalizeCluster(cluster),
		ResourceKind: kind,
		Namespace:    meta.Namespace,
		Name:         meta.Name,
		Status:       status,
	}
}

func aiBackendTargetName(namespace, name string) (string, error) {
	if namespace == "" || name == "" {
		return "", errors.New("namespace and ai backend name are required")
	}

	return "aibackend/" + namespace + "/" + name, nil
}

func mcpBackendTargetName(namespace, name string) (string, error) {
	if namespace == "" || name == "" {
		return "", errors.New("namespace and mcp backend name are required")
	}

	return "mcpbackend/" + namespace + "/" + name, nil
}

func httpBackendClusterName(namespace, name string) string {
	return "backend/" + namespace + "/" + name
}
