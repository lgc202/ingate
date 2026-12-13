// Package validation 校验代理网关资源的内部类型。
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

const (
	// MaxPathLength 限制路由和上游代理路径的字符数。
	MaxPathLength = 1024

	minPort int32 = 1
	maxPort int32 = 65_535
)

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

func validateClientAuthMode(mode gateway.ClientAuthMode, hasGrants bool, path *field.Path) field.ErrorList {
	modePath := path.Child("mode")
	switch mode {
	case "":
		if hasGrants {
			return field.ErrorList{field.Required(modePath, "authentication mode is required when grants are set")}
		}
	case gateway.ClientAuthModeNone:
		if hasGrants {
			return field.ErrorList{field.Forbidden(path.Child("grants"), "requires authentication mode Required")}
		}
	case gateway.ClientAuthModeRequired:
	default:
		return field.ErrorList{field.NotSupported(modePath, mode, []gateway.ClientAuthMode{
			gateway.ClientAuthModeNone,
			gateway.ClientAuthModeRequired,
		})}
	}

	return nil
}
