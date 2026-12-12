package rls

import (
	"errors"
	"fmt"
	"strconv"

	descriptorpb "github.com/envoyproxy/go-control-plane/envoy/extensions/common/ratelimit/v3"
	envoyrls "github.com/envoyproxy/go-control-plane/envoy/service/ratelimit/v3"

	"github.com/lgc202/ingate/internal/pkg/ratelimit"
	"github.com/lgc202/ingate/internal/pkg/ratelimit/descriptor"
)

type subjectRules struct {
	subject ratelimit.Subject
	rules   []ratelimit.Rule
	indexes []int
}

func parseRequest(req *envoyrls.RateLimitRequest) ([]subjectRules, error) {
	if req.GetDomain() != descriptor.Domain {
		return nil, errors.New("invalid rate limit domain")
	}

	descriptors := req.GetDescriptors()
	if len(descriptors) == 0 || len(descriptors) > ratelimit.MaxRules {
		return nil, fmt.Errorf("rate limit request must contain 1 to %d descriptors", ratelimit.MaxRules)
	}

	hits := max(1, int64(req.GetHitsAddend()))
	groupIndexes := make(map[ratelimit.Subject]int)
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
		if err := ratelimit.ValidateRules(group.rules); err != nil {
			return nil, err
		}
	}

	return groups, nil
}

func parseDescriptor(desc *descriptorpb.RateLimitDescriptor, hits int64) (ratelimit.Subject, ratelimit.Rule, error) {
	entries := desc.GetEntries()
	if len(entries) != descriptor.EntryCount || desc.GetLimit() != nil || desc.GetHitsAddend() != nil {
		return ratelimit.Subject{}, ratelimit.Rule{}, errors.New("invalid rate limit descriptor structure")
	}

	var version, scope, namespace, route, ruleName, unit, limitText string
	for _, entry := range entries {
		var field *string
		switch entry.GetKey() {
		case descriptor.KeyVersion:
			field = &version
		case descriptor.KeyScope:
			field = &scope
		case descriptor.KeyNamespace:
			field = &namespace
		case descriptor.KeyRoute:
			field = &route
		case descriptor.KeyRule:
			field = &ruleName
		case descriptor.KeyUnit:
			field = &unit
		case descriptor.KeyLimit:
			field = &limitText
		default:
			return ratelimit.Subject{}, ratelimit.Rule{}, errors.New("unknown rate limit descriptor key")
		}

		value := entry.GetValue()
		if *field != "" || value == "" {
			return ratelimit.Subject{}, ratelimit.Rule{}, errors.New("duplicate key or empty rate limit descriptor value")
		}

		*field = value
	}

	if version != descriptor.Version || scope != descriptor.ScopeHTTPRoute {
		return ratelimit.Subject{}, ratelimit.Rule{}, errors.New("invalid rate limit descriptor version or scope")
	}

	subject := ratelimit.Subject{Scope: ratelimit.ScopeHTTPRoute, Namespace: namespace, ID: route}
	limit, err := strconv.ParseUint(limitText, 10, 63)
	if err != nil || len(limitText) > 13 {
		return ratelimit.Subject{}, ratelimit.Rule{}, errors.New("invalid rate limit descriptor limit")
	}

	rule := ratelimit.Rule{Name: ruleName, Window: ratelimit.Window(unit), Limit: int64(limit), Hits: hits}

	return subject, rule, nil
}
