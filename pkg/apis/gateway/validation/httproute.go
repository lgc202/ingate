package validation

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

// MaxPathLength 限制路由和上游代理路径的字符数。
const MaxPathLength = 1024

var httpRouteRateLimitWindows = map[gateway.RateLimitMetric][]gateway.RateLimitWindow{
	gateway.RateLimitMetricRequests: {gateway.RateLimitWindowSecond, gateway.RateLimitWindowMinute},
}

// ValidateHTTPRoute 校验资源身份、父引用、HTTP 规则和路由限流配置。
func ValidateHTTPRoute(route *gateway.HTTPRoute) field.ErrorList {
	errs := apivalidation.ValidateObjectMeta(
		&route.ObjectMeta,
		true,
		apivalidation.NameIsDNSSubdomain,
		field.NewPath("metadata"),
	)

	return append(errs, validateHTTPRouteSpec(&route.Spec, field.NewPath("spec"))...)
}

// ValidateHTTPRouteUpdate 校验更新后的 HTTPRoute。
func ValidateHTTPRouteUpdate(next, previous *gateway.HTTPRoute) field.ErrorList {
	errs := ValidateHTTPRoute(next)

	return append(errs, apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)...)
}

// ValidateHTTPRouteStatusUpdate 校验父状态和观测版本，不接受重复的控制器父记录。
func ValidateHTTPRouteStatusUpdate(next, previous *gateway.HTTPRoute) field.ErrorList {
	errs := apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)

	return append(errs, validateRouteParentStatuses(next.Status.Parents, next.Generation)...)
}

func validateHTTPRouteSpec(spec *gateway.HTTPRouteSpec, path *field.Path) field.ErrorList {
	errs := validateParentRefs(spec.ParentRefs, path.Child("parentRefs"))
	errs = append(errs, validateDisplayName(spec.DisplayName, path.Child("displayName"))...)
	rulesPath := path.Child("rules")
	if len(spec.Rules) == 0 {
		errs = append(errs, field.Required(rulesPath, "at least one rule is required"))
	} else if len(spec.Rules) > 64 {
		errs = append(errs, field.TooMany(rulesPath, len(spec.Rules), 64))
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

		if len(rule.BackendRefs) != 1 {
			errs = append(errs, field.Invalid(
				rulePath.Child("backendRefs"),
				len(rule.BackendRefs),
				"exactly one Backend reference is supported",
			))
		}

		for j, ref := range rule.BackendRefs {
			refPath := rulePath.Child("backendRefs").Index(j).Child("name")
			errs = append(errs, validateReferenceName(ref.Name, refPath)...)
		}

		matchesPath := rulePath.Child("matches")
		if len(rule.Matches) > 128 {
			errs = append(errs, field.TooMany(matchesPath, len(rule.Matches), 128))
		}

		for j, match := range rule.Matches {
			if match.Path != nil {
				matchPath := matchesPath.Index(j).Child("path")
				errs = append(errs, validatePathMatch(*match.Path, matchPath)...)
			}
		}
	}

	if rateLimit := spec.RateLimit; rateLimit != nil {
		errs = append(errs, validateRateLimit(rateLimit.FailureMode, rateLimit.Rules, httpRouteRateLimitWindows, path.Child("rateLimit"))...)
	}

	return errs
}

func validateParentRefs(refs []gateway.ParentReference, path *field.Path) field.ErrorList {
	var errs field.ErrorList
	if len(refs) == 0 {
		errs = append(errs, field.Required(path, "at least one parent is required"))
	} else if len(refs) > 16 {
		errs = append(errs, field.TooMany(path, len(refs), 16))
	}

	seen := make(map[gateway.ParentReference]bool)
	whole := make(map[string]bool)
	for i, ref := range refs {
		refPath := path.Index(i)
		errs = append(errs, validateReferenceName(ref.Name, refPath.Child("name"))...)
		if ref.SectionName != "" {
			errs = append(errs, validateListenerName(ref.SectionName, refPath.Child("sectionName"))...)
		}

		if ref.Name == "" {
			continue
		}

		if seen[ref] {
			errs = append(errs, field.Duplicate(refPath, ref))
		}

		seen[ref] = true
		if ref.SectionName == "" {
			whole[ref.Name] = true
		}
	}

	for i, ref := range refs {
		if ref.SectionName != "" && whole[ref.Name] {
			errs = append(errs, field.Invalid(
				path.Index(i),
				ref,
				"references to the same Gateway must select distinct explicit sections",
			))
		}
	}

	return errs
}

func validatePathMatch(match gateway.PathMatch, path *field.Path) field.ErrorList {
	var errs field.ErrorList
	if match.Type != "" && match.Type != gateway.PathMatchExact && match.Type != gateway.PathMatchPrefix {
		errs = append(errs, field.NotSupported(
			path.Child("type"),
			match.Type,
			[]string{string(gateway.PathMatchExact), string(gateway.PathMatchPrefix)},
		))
	}

	if match.Value != "" {
		errs = append(errs, validateAbsolutePath(match.Value, path.Child("value"))...)
	}

	return errs
}

// ValidatePath 校验不含 authority、查询参数和片段的绝对路径。
func ValidatePath(value string) error {
	if !strings.HasPrefix(value, "/") || strings.Contains(value, "//") {
		return errors.New("must be an absolute path without consecutive slashes")
	}

	if utf8.RuneCountInString(value) > MaxPathLength {
		return fmt.Errorf("path must contain at most %d characters", MaxPathLength)
	}

	if strings.ContainsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return errors.New("path must not contain whitespace or control characters")
	}

	parsed, err := url.Parse(value)
	if err != nil {
		return fmt.Errorf("parse path: %w", err)
	}

	if parsed.IsAbs() || parsed.Host != "" || parsed.User != nil || strings.ContainsAny(value, "?#") {
		return errors.New("path must not contain an authority, query or fragment")
	}

	return nil
}

func validateAbsolutePath(value string, path *field.Path) field.ErrorList {
	if value == "" {
		return field.ErrorList{field.Required(path, "an absolute path is required")}
	}

	if utf8.RuneCountInString(value) > MaxPathLength {
		return field.ErrorList{field.TooLongCharacters(path, value, MaxPathLength)}
	}

	if err := ValidatePath(value); err != nil {
		return field.ErrorList{field.Invalid(path, value, err.Error())}
	}

	return nil
}

func validateDisplayName(name string, path *field.Path) field.ErrorList {
	const maxDisplayNameLength = 128
	if utf8.RuneCountInString(name) > maxDisplayNameLength {
		return field.ErrorList{field.TooLongCharacters(path, name, maxDisplayNameLength)}
	}

	return nil
}

func validateReferenceName(name string, path *field.Path) field.ErrorList {
	if name == "" {
		return field.ErrorList{field.Required(path, "is required")}
	}

	if messages := apivalidation.NameIsDNSSubdomain(name, false); len(messages) > 0 {
		return field.ErrorList{field.Invalid(path, name, strings.Join(messages, "; "))}
	}

	return nil
}

func validateListenerName(name string, path *field.Path) field.ErrorList {
	if name == "" {
		return field.ErrorList{field.Required(path, "is required")}
	}

	if messages := apivalidation.NameIsDNSLabel(name, false); len(messages) > 0 {
		return field.ErrorList{field.Invalid(path, name, strings.Join(messages, "; "))}
	}

	return nil
}
