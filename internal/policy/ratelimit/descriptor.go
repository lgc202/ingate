package ratelimit

import (
	"errors"
	"fmt"
	"strconv"

	descriptorpb "github.com/envoyproxy/go-control-plane/envoy/extensions/common/ratelimit/v3"
	envoyrls "github.com/envoyproxy/go-control-plane/envoy/service/ratelimit/v3"

	pkgrl "github.com/lgc202/ingate/internal/pkg/ratelimit"
)

type subjectRules struct {
	subject subject
	rules   []rule
	indexes []int
}

func parseRequest(req *envoyrls.RateLimitRequest) ([]subjectRules, error) {
	if req.GetDomain() != pkgrl.Domain {
		return nil, errors.New("invalid rate limit domain")
	}

	descriptors := req.GetDescriptors()
	if len(descriptors) == 0 || len(descriptors) > maxRules {
		return nil, fmt.Errorf("rate limit request must contain 1 to %d descriptors", maxRules)
	}

	hits := max(1, int64(req.GetHitsAddend()))
	groupIndexes := make(map[subject]int)
	var groups []subjectRules

	for i, entry := range descriptors {
		target, item, err := parseDescriptor(entry, hits)
		if err != nil {
			return nil, fmt.Errorf("descriptor %d: %w", i+1, err)
		}

		index, ok := groupIndexes[target]
		if !ok {
			if err := target.validate(); err != nil {
				return nil, fmt.Errorf("descriptor %d: %w", i+1, err)
			}

			index = len(groups)
			groupIndexes[target] = index
			groups = append(groups, subjectRules{subject: target})
		}

		group := &groups[index]
		group.rules = append(group.rules, item)
		group.indexes = append(group.indexes, i)
	}

	for _, group := range groups {
		if err := validateRules(group.rules); err != nil {
			return nil, err
		}
	}

	return groups, nil
}

func parseDescriptor(desc *descriptorpb.RateLimitDescriptor, hits int64) (subject, rule, error) {
	entries := desc.GetEntries()
	if len(entries) != pkgrl.EntryCount || desc.GetLimit() != nil || desc.GetHitsAddend() != nil {
		return subject{}, rule{}, errors.New("invalid rate limit descriptor structure")
	}

	var version, scope, namespace, route, ruleName, unit, limitText string
	for _, entry := range entries {
		var field *string
		switch entry.GetKey() {
		case pkgrl.KeyVersion:
			field = &version
		case pkgrl.KeyScope:
			field = &scope
		case pkgrl.KeyNamespace:
			field = &namespace
		case pkgrl.KeyRoute:
			field = &route
		case pkgrl.KeyRule:
			field = &ruleName
		case pkgrl.KeyUnit:
			field = &unit
		case pkgrl.KeyLimit:
			field = &limitText
		default:
			return subject{}, rule{}, errors.New("unknown rate limit descriptor key")
		}

		value := entry.GetValue()
		if *field != "" || value == "" {
			return subject{}, rule{}, errors.New("duplicate key or empty rate limit descriptor value")
		}

		*field = value
	}

	if version != pkgrl.Version || scope != pkgrl.ScopeHTTPRoute {
		return subject{}, rule{}, errors.New("invalid rate limit descriptor version or scope")
	}

	limit, err := strconv.ParseInt(limitText, 10, 64)
	if err != nil {
		return subject{}, rule{}, errors.New("invalid rate limit descriptor limit")
	}

	target := subject{scope: scopeHTTPRoute, namespace: namespace, id: route}
	item := rule{name: ruleName, window: rateWindow(unit), limit: limit, hits: hits}

	return target, item, nil
}
