package aiconfig

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"

	"buf.build/go/protovalidate"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayvalidation "github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

// validateResource 校验 protobuf 约束及 HTTP 路径语义；跨资源引用在整批合并后检查。
func validateResource(resource *aidataplanev1.Resource) error {
	if err := protovalidate.Validate(resource); err != nil {
		if resource.GetAuthentication() != nil {
			return errors.New("invalid authentication resource")
		}

		return err
	}

	switch payload := resource.Payload.(type) {
	case *aidataplanev1.Resource_Entry:
		if payload.Entry.Hostname != "" && len(validation.IsDNS1123Subdomain(payload.Entry.Hostname)) != 0 {
			return errors.New("entry hostname must be a DNS hostname")
		}
	case *aidataplanev1.Resource_ModelRule:
		if err := payload.ModelRule.Origin.CreationTime.CheckValid(); err != nil {
			return fmt.Errorf("model rule creation time: %w", err)
		}

		if target := payload.ModelRule.GetTarget(); target != nil {
			if err := validateResourcePath(target.Schema.Prefix); err != nil {
				return fmt.Errorf("model prefix: %w", err)
			}

			if strings.ContainsAny(target.TargetName, " \t\r\n") {
				return errors.New("model target name must be a single header token")
			}

			if err := validateTargetAuthentication(target.AuthenticationRef, target.AuthenticationHeader, target.AuthenticationPrefix); err != nil {
				return err
			}
		}
	case *aidataplanev1.Resource_McpRoute:
		if err := payload.McpRoute.Origin.CreationTime.CheckValid(); err != nil {
			return fmt.Errorf("MCP route creation time: %w", err)
		}

		if err := validateResourcePath(payload.McpRoute.Path); err != nil {
			return fmt.Errorf("MCP route path: %w", err)
		}

		seen := make(map[string]bool, len(payload.McpRoute.Grants))
		for _, grant := range payload.McpRoute.Grants {
			if seen[grant.ConsumerName] {
				return fmt.Errorf("duplicate MCP route grant for consumer %q", grant.ConsumerName)
			}

			seen[grant.ConsumerName] = true
		}

		if err := validateMCPTargets(payload.McpRoute.Targets); err != nil {
			return err
		}
	case *aidataplanev1.Resource_ConsumerKey:
		key := payload.ConsumerKey
		if key.ExpiresAt != nil {
			if err := key.ExpiresAt.CheckValid(); err != nil {
				return fmt.Errorf("consumer key expires_at: %w", err)
			}
		}

	case *aidataplanev1.Resource_ModelRouteAuthorization:
		seen := make(map[string]bool, len(payload.ModelRouteAuthorization.Grants))
		for _, grant := range payload.ModelRouteAuthorization.Grants {
			if seen[grant.ConsumerName] {
				return errors.New("model route authorization contains duplicate consumers")
			}

			seen[grant.ConsumerName] = true
			for _, model := range grant.Models {
				if strings.TrimSpace(model) == "" {
					return errors.New("model route authorization contains blank models")
				}
			}
		}
	}

	seen := make(map[hostKey]bool)
	for _, key := range resourceEntries(resource) {
		if seen[key] || strings.ContainsAny(key.name, " ,\t\r\n") {
			return errors.New("entry references must be unique with single-token host names")
		}

		seen[key] = true
	}

	return nil
}

func validateMCPTargets(targets []*aidataplanev1.MCPTarget) error {
	prefixes := make(map[string]bool, len(targets))
	for _, target := range targets {
		prefix := target.ToolPrefix
		if prefix == "" || prefixes[prefix] {
			return errors.New("MCP targets require unique, nonempty tool prefixes")
		}

		prefixes[prefix] = true
		for _, tool := range target.AllowedTools {
			if len(prefix)+2+len(tool) > 128 {
				return errors.New("prefixed MCP tool name exceeds 128 characters")
			}
		}

		endpoint := target.GetEndpoint()
		if endpoint == nil {
			continue
		}

		if err := validateResourcePath(endpoint.BackendPath); err != nil {
			return fmt.Errorf("MCP backend path: %w", err)
		}

		if strings.ContainsAny(endpoint.TargetName, " \t\r\n") {
			return errors.New("MCP target name must be a single header token")
		}

		if err := validateTargetAuthentication(endpoint.AuthenticationRef, endpoint.AuthenticationHeader, endpoint.AuthenticationPrefix); err != nil {
			return err
		}
	}

	return nil
}

// validateTargetAuthentication 复用 API Server 的请求头和前缀边界，错误不回显字段内容。
func validateTargetAuthentication(ref, header, prefix string) error {
	if ref == "" {
		return nil
	}

	policy := gateway.UpstreamSecurityPolicy{
		Type: gateway.UpstreamSecurityPolicyTypeAPIKey,
		APIKey: &gateway.UpstreamAPIKeyAuth{
			SecretRef: gateway.LocalSecretReference{Name: path.Base(ref)},
			Header:    header,
			Prefix:    &prefix,
		},
	}
	if len(gatewayvalidation.ValidateUpstreamSecurityPolicy(&policy, field.NewPath("authentication"))) != 0 {
		return errors.New("invalid upstream authentication header or prefix")
	}

	return nil
}

func validateResourcePath(value string) error {
	parsed, err := url.Parse(value)
	if err != nil {
		return fmt.Errorf("parse path: %w", err)
	}

	if !strings.HasPrefix(value, "/") || parsed.Host != "" || parsed.User != nil || strings.ContainsAny(value, "?#") {
		return errors.New("path must be absolute without authority, query or fragment")
	}

	return nil
}
