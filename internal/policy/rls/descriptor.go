package rls

import (
	"errors"
	"fmt"
	"strconv"

	descriptorpb "github.com/envoyproxy/go-control-plane/envoy/extensions/common/ratelimit/v3"
	envoyrls "github.com/envoyproxy/go-control-plane/envoy/service/ratelimit/v3"

	"github.com/lgc202/ingate/internal/pkg/ratelimit"
	"github.com/lgc202/ingate/internal/policy/limiter"
)

type subjectRules struct {
	subject limiter.Subject
	rules   []limiter.Rule
	indexes []int
}

func parseRequest(req *envoyrls.RateLimitRequest) ([]subjectRules, error) {
	if req.GetDomain() != ratelimit.Domain {
		return nil, errors.New("invalid rate limit domain")
	}

	descriptors := req.GetDescriptors()
	if len(descriptors) == 0 || len(descriptors) > limiter.MaxRules {
		return nil, fmt.Errorf("rate limit request must contain 1 to %d descriptors", limiter.MaxRules)
	}

	hits := max(1, int64(req.GetHitsAddend()))
	groupIndexes := make(map[limiter.Subject]int)
	var groups []subjectRules

	for i, entry := range descriptors {
		subject, rule, err := parseDescriptor(entry, hits)
		if err != nil {
			return nil, fmt.Errorf("descriptor %d: %w", i+1, err)
		}

		index, ok := groupIndexes[subject]
		if !ok {
			if err := subject.Validate(); err != nil {
				return nil, fmt.Errorf("descriptor %d: %w", i+1, err)
			}

			index = len(groups)
			groupIndexes[subject] = index
			groups = append(groups, subjectRules{subject: subject})
		}

		group := &groups[index]
		group.rules = append(group.rules, rule)
		group.indexes = append(group.indexes, i)
	}

	for _, group := range groups {
		if err := limiter.ValidateRules(group.rules); err != nil {
			return nil, err
		}
	}

	return groups, nil
}

func parseDescriptor(desc *descriptorpb.RateLimitDescriptor, hits int64) (limiter.Subject, limiter.Rule, error) {
	entries := desc.GetEntries()
	if len(entries) != ratelimit.EntryCount || desc.GetLimit() != nil || desc.GetHitsAddend() != nil {
		return limiter.Subject{}, limiter.Rule{}, errors.New("invalid rate limit descriptor structure")
	}

	var version, scope, namespace, route, ruleName, unit, limitText string
	for _, entry := range entries {
		var field *string
		switch entry.GetKey() {
		case ratelimit.KeyVersion:
			field = &version
		case ratelimit.KeyScope:
			field = &scope
		case ratelimit.KeyNamespace:
			field = &namespace
		case ratelimit.KeyRoute:
			field = &route
		case ratelimit.KeyRule:
			field = &ruleName
		case ratelimit.KeyUnit:
			field = &unit
		case ratelimit.KeyLimit:
			field = &limitText
		default:
			return limiter.Subject{}, limiter.Rule{}, errors.New("unknown rate limit descriptor key")
		}

		value := entry.GetValue()
		if *field != "" || value == "" {
			return limiter.Subject{}, limiter.Rule{}, errors.New("duplicate key or empty rate limit descriptor value")
		}

		*field = value
	}

	if version != ratelimit.Version || scope != ratelimit.ScopeHTTPRoute {
		return limiter.Subject{}, limiter.Rule{}, errors.New("invalid rate limit descriptor version or scope")
	}

	subject := limiter.Subject{Scope: limiter.ScopeHTTPRoute, Namespace: namespace, ID: route}
	limit, err := strconv.ParseUint(limitText, 10, 63)
	if err != nil || len(limitText) > 13 {
		return limiter.Subject{}, limiter.Rule{}, errors.New("invalid rate limit descriptor limit")
	}

	rule := limiter.Rule{Name: ruleName, Window: limiter.Window(unit), Limit: int64(limit), Hits: hits}

	return subject, rule, nil
}
