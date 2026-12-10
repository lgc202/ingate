package aiconfig

import (
	"encoding/hex"
	"slices"
	"time"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
)

type consumerKeyTable struct {
	byNamespace map[string]map[[32]byte]consumerKey
}

type consumerKey struct {
	consumerName string
	expiresAt    time.Time
	hasExpiry    bool
}

type modelAuthorizationTable struct {
	byRoute map[modelRouteID]map[string]map[string]bool
}

type modelRouteID struct {
	namespace string
	name      string
}

func (s *resourceState) buildConsumerKeys() (*consumerKeyTable, error) {
	var byNamespace map[string]map[[32]byte]consumerKey
	for _, resource := range s.resources {
		key := resource.message.GetConsumerKey()
		if key == nil {
			continue
		}

		var digest [32]byte
		if len(key.KeyHash) != hex.EncodedLen(len(digest)) {
			return nil, &resourceRejection{name: resource.message.Name, kind: "invalid_key_hash_length"}
		}

		if _, err := hex.Decode(digest[:], []byte(key.KeyHash)); err != nil {
			return nil, &resourceRejection{name: resource.message.Name, kind: "invalid_key_hash"}
		}

		if byNamespace == nil {
			byNamespace = make(map[string]map[[32]byte]consumerKey)
		}

		nsKeys := byNamespace[key.Namespace]
		if nsKeys == nil {
			nsKeys = make(map[[32]byte]consumerKey)
			byNamespace[key.Namespace] = nsKeys
		}

		if _, exists := nsKeys[digest]; exists {
			return nil, &resourceRejection{name: resource.message.Name, kind: "duplicate_key_hash"}
		}

		entry := consumerKey{
			consumerName: key.ConsumerName,
		}

		if key.ExpiresAt != nil {
			entry.expiresAt = key.ExpiresAt.AsTime()
			entry.hasExpiry = true
		}

		nsKeys[digest] = entry
	}

	if len(byNamespace) == 0 {
		return nil, nil
	}

	return &consumerKeyTable{byNamespace: byNamespace}, nil
}

func (s *resourceState) buildModelAuthorizations() (*modelAuthorizationTable, error) {
	byRoute := make(map[modelRouteID]map[string]map[string]bool)
	for _, resource := range s.resources {
		authorization := resource.message.GetModelRouteAuthorization()
		if authorization == nil {
			continue
		}

		route := modelRouteID{namespace: authorization.Namespace, name: authorization.RouteName}
		if _, exists := byRoute[route]; exists {
			return nil, &resourceRejection{name: resource.message.Name, kind: "duplicate_model_authorization"}
		}

		byConsumer := make(map[string]map[string]bool, len(authorization.Grants))
		for _, grant := range authorization.Grants {
			models := make(map[string]bool, len(grant.Models))
			for _, model := range grant.Models {
				models[model] = true
			}

			byConsumer[grant.ConsumerName] = models
		}

		byRoute[route] = byConsumer
	}

	if len(byRoute) == 0 {
		return nil, nil
	}

	return &modelAuthorizationTable{byRoute: byRoute}, nil
}

func resourceAuthenticationRefs(resource *aidataplanev1.Resource) []string {
	switch payload := resource.GetPayload().(type) {
	case *aidataplanev1.Resource_ModelRule:
		if ref := payload.ModelRule.GetTarget().GetAuthenticationRef(); ref != "" {
			return []string{ref}
		}
	case *aidataplanev1.Resource_McpRoute:
		var refs []string
		for _, target := range payload.McpRoute.Targets {
			ref := target.GetEndpoint().GetAuthenticationRef()
			if ref != "" && !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}

		return refs
	}

	return nil
}

func toolSet(names []string) map[string]struct{} {
	if len(names) == 0 {
		return nil
	}

	tools := make(map[string]struct{}, len(names))
	for _, name := range names {
		tools[name] = struct{}{}
	}

	return tools
}
