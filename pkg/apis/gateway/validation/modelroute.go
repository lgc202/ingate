package validation

import (
	"strings"

	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

// ValidateModelRoute 校验资源身份、父引用和模型规则，不解析 AIBackend 引用。
func ValidateModelRoute(route *gateway.ModelRoute) field.ErrorList {
	errs := apivalidation.ValidateObjectMeta(
		&route.ObjectMeta,
		true,
		apivalidation.NameIsDNSSubdomain,
		field.NewPath("metadata"),
	)

	return append(errs, validateModelRouteSpec(&route.Spec, field.NewPath("spec"))...)
}

// ValidateModelRouteUpdate 校验更新后的 ModelRoute 及元数据并发前提。
func ValidateModelRouteUpdate(next, previous *gateway.ModelRoute) field.ErrorList {
	errs := ValidateModelRoute(next)

	return append(errs, apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)...)
}

// ValidateModelRouteStatusUpdate 校验父状态和观测版本，不接受重复的控制器父记录。
func ValidateModelRouteStatusUpdate(next, previous *gateway.ModelRoute) field.ErrorList {
	errs := apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)

	return append(errs, validateRouteParentStatuses(next.Status.Parents, next.Generation)...)
}

func validateModelRouteSpec(spec *gateway.ModelRouteSpec, path *field.Path) field.ErrorList {
	parentsPath := path.Child("parentRefs")
	errs := validateParentRefs(spec.ParentRefs, parentsPath)
	errs = append(errs, validateDisplayName(spec.DisplayName, path.Child("displayName"))...)

	if spec.Authentication != nil {
		authPath := path.Child("authentication")
		errs = append(errs, validateClientAuthMode(spec.Authentication.Mode, len(spec.Authentication.Grants) > 0, authPath)...)
		errs = append(errs, validateModelRouteGrants(spec.Authentication.Grants, authPath.Child("grants"))...)
	}

	rulesPath := path.Child("rules")
	if len(spec.Rules) == 0 {
		errs = append(errs, field.Required(rulesPath, "at least one rule is required"))
	}

	if len(spec.Rules) > 15 {
		errs = append(errs, field.TooMany(rulesPath, len(spec.Rules), 15))
	}

	names := make(map[string]bool)
	for i, rule := range spec.Rules {
		rulePath := rulesPath.Index(i)
		if rule.Name != "" {
			errs = append(errs, validateListenerName(rule.Name, rulePath.Child("name"))...)
			if names[rule.Name] {
				errs = append(errs, field.Duplicate(rulePath.Child("name"), rule.Name))
			}

			names[rule.Name] = true
		}

		errs = append(errs, validateModelRouteRule(&rule, rulePath)...)
	}

	if rateLimit := spec.RateLimit; rateLimit != nil {
		errs = append(errs, validateRateLimit(rateLimit.FailureMode, rateLimit.Rules, aiRateLimitWindows, path.Child("rateLimit"))...)
	}

	return errs
}

func validateModelRouteGrants(grants []gateway.ModelRouteGrant, path *field.Path) field.ErrorList {
	const maxGrants = 128
	const maxModels = 128

	var errs field.ErrorList
	if len(grants) > maxGrants {
		errs = append(errs, field.TooMany(path, len(grants), maxGrants))
	}

	consumers := make(map[string]bool, len(grants))
	for i, grant := range grants {
		grantPath := path.Index(i)
		consumerPath := grantPath.Child("consumerName")
		errs = append(errs, validateReferenceName(grant.ConsumerName, consumerPath)...)
		if grant.ConsumerName != "" {
			if consumers[grant.ConsumerName] {
				errs = append(errs, field.Duplicate(consumerPath, grant.ConsumerName))
			}

			consumers[grant.ConsumerName] = true
		}

		modelsPath := grantPath.Child("models")
		if len(grant.Models) > maxModels {
			errs = append(errs, field.TooMany(modelsPath, len(grant.Models), maxModels))
		}

		models := make(map[string]bool, len(grant.Models))
		for j, model := range grant.Models {
			modelPath := modelsPath.Index(j)
			if strings.TrimSpace(model) == "" {
				errs = append(errs, field.Required(modelPath, "a model name must not be empty"))
				continue
			}

			if models[model] {
				errs = append(errs, field.Duplicate(modelPath, model))
			}

			models[model] = true
		}
	}

	return errs
}

func validateModelRouteRule(rule *gateway.ModelRouteRule, path *field.Path) field.ErrorList {
	const (
		maxBackendRefs = 8
		minWeight      = 1
		maxWeight      = 1000
		maxPriority    = 10
	)

	var errs field.ErrorList
	refsPath := path.Child("backendRefs")
	if len(rule.BackendRefs) == 0 {
		errs = append(errs, field.Required(refsPath, "at least one AIBackend reference is required"))
	} else if len(rule.BackendRefs) > maxBackendRefs {
		errs = append(errs, field.TooMany(refsPath, len(rule.BackendRefs), maxBackendRefs))
	}

	type refKey struct {
		name     string
		override string
	}

	seenRefs := make(map[refKey]bool, len(rule.BackendRefs))
	for i, ref := range rule.BackendRefs {
		refPath := refsPath.Index(i)
		errs = append(errs, validateReferenceName(ref.Name, refPath.Child("name"))...)
		if ref.Weight != nil && (*ref.Weight < minWeight || *ref.Weight > maxWeight) {
			errs = append(errs, field.Invalid(refPath.Child("weight"), *ref.Weight, "must be between 1 and 1000"))
		}

		if ref.Priority < 0 || ref.Priority > maxPriority {
			errs = append(errs, field.Invalid(refPath.Child("priority"), ref.Priority, "must be between 0 and 10"))
		}

		if ref.Name != "" {
			key := refKey{name: ref.Name, override: ref.ModelNameOverride}
			if seenRefs[key] {
				errs = append(errs, field.Duplicate(refPath, ref.Name))
			}

			seenRefs[key] = true
		}
	}

	matchesPath := path.Child("matches")
	if len(rule.Matches) > 128 {
		errs = append(errs, field.TooMany(matchesPath, len(rule.Matches), 128))
	}

	for i, match := range rule.Matches {
		headersPath := matchesPath.Index(i).Child("headers")
		if len(match.Headers) > 1 {
			errs = append(errs, field.TooMany(headersPath, len(match.Headers), 1))
		}

		for j, header := range match.Headers {
			errs = append(errs, validateModelHeaderMatch(header, headersPath.Index(j))...)
		}
	}

	return errs
}

func validateModelHeaderMatch(header gateway.HTTPHeaderMatch, path *field.Path) field.ErrorList {
	var errs field.ErrorList
	if header.Name == "" {
		errs = append(errs, field.Required(path.Child("name"), "a model header name is required"))
	} else if !strings.EqualFold(header.Name, "x-ai-eg-model") {
		errs = append(errs, field.NotSupported(path.Child("name"), header.Name, []string{"x-ai-eg-model"}))
	}

	if header.Type != "" && header.Type != gateway.HeaderMatchExact {
		errs = append(errs, field.NotSupported(path.Child("type"), header.Type, []gateway.HeaderMatchType{gateway.HeaderMatchExact}))
	}

	if header.Value == "" {
		errs = append(errs, field.Required(path.Child("value"), "a model name is required"))
	}

	return errs
}
