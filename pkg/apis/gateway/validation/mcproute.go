package validation

import (
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

var (
	mcpToolNamePattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	mcpToolPrefixPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
)

// ValidateMCPRoute 校验资源身份、父引用、路径和授权，不解析跨资源引用。
func ValidateMCPRoute(route *gateway.MCPRoute) field.ErrorList {
	errs := apivalidation.ValidateObjectMeta(
		&route.ObjectMeta,
		true,
		apivalidation.NameIsDNSSubdomain,
		field.NewPath("metadata"),
	)

	return append(errs, validateMCPRouteSpec(&route.Spec, field.NewPath("spec"))...)
}

// ValidateMCPRouteUpdate 校验更新后的 MCPRoute 及元数据并发前提。
func ValidateMCPRouteUpdate(next, previous *gateway.MCPRoute) field.ErrorList {
	errs := ValidateMCPRoute(next)

	return append(errs, apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)...)
}

// ValidateMCPRouteStatusUpdate 校验父状态和观测版本，不接受重复的控制器父记录。
func ValidateMCPRouteStatusUpdate(next, previous *gateway.MCPRoute) field.ErrorList {
	errs := apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)

	return append(errs, validateRouteParentStatuses(next.Status.Parents, next.Generation)...)
}

// ValidMCPToolName 报告工具名是否符合 MCP 路由白名单和授权的格式。
func ValidMCPToolName(name string) bool {
	return mcpToolNamePattern.MatchString(name)
}

// ValidateMCPPath 校验可选的 MCP 绝对路径，供路由和目录探测复用。
func ValidateMCPPath(value *string, path *field.Path) field.ErrorList {
	if value == nil {
		return nil
	}

	if *value == "" {
		return field.ErrorList{field.Required(path, "an absolute path is required")}
	}

	var errs field.ErrorList
	if utf8.RuneCountInString(*value) > 1024 {
		errs = append(errs, field.TooLongCharacters(path, *value, 1024))
	}

	parsed, err := url.Parse(*value)
	if err != nil {
		return append(errs, field.Invalid(path, *value, "must be a valid absolute path"))
	}

	if !strings.HasPrefix(*value, "/") || parsed.IsAbs() || parsed.Host != "" || parsed.User != nil || strings.ContainsAny(*value, "?#") {
		errs = append(errs, field.Invalid(path, *value, "must be an absolute path without authority, query or fragment"))
	}

	return errs
}

func validateMCPRouteSpec(spec *gateway.MCPRouteSpec, path *field.Path) field.ErrorList {
	parentsPath := path.Child("parentRefs")
	errs := validateParentRefs(spec.ParentRefs, parentsPath)
	if len(spec.ParentRefs) > 16 {
		errs = append(errs, field.TooMany(parentsPath, len(spec.ParentRefs), 16))
	}

	errs = append(errs, ValidateMCPPath(spec.Path, path.Child("path"))...)
	errs = append(errs, validateMCPBackendRefs(spec.BackendRefs, path.Child("backendRefs"))...)

	if spec.Authentication != nil {
		errs = append(errs, validateMCPRouteAuthentication(spec.Authentication, path.Child("authentication"))...)
	}

	return errs
}

func validateMCPBackendRefs(refs []gateway.MCPBackendReference, path *field.Path) field.ErrorList {
	const maxBackendRefs = 16
	if len(refs) == 0 {
		return field.ErrorList{field.Required(path, "at least one MCPBackend reference is required")}
	}

	if len(refs) > maxBackendRefs {
		return field.ErrorList{field.TooMany(path, len(refs), maxBackendRefs)}
	}

	var errs field.ErrorList
	names := make(map[string]bool, len(refs))
	prefixes := make(map[string]bool, len(refs))
	for i, ref := range refs {
		refPath := path.Index(i)
		namePath := refPath.Child("name")
		errs = append(errs, validateReferenceName(ref.Name, namePath)...)
		if names[ref.Name] {
			errs = append(errs, field.Duplicate(namePath, ref.Name))
		}

		names[ref.Name] = true

		prefixPath := refPath.Child("toolPrefix")
		prefix := ref.ToolPrefix
		switch {
		case prefix == "":
			errs = append(errs, field.Required(prefixPath, "a tool prefix is required"))
		case len(prefix) > 32 || !mcpToolPrefixPattern.MatchString(prefix):
			errs = append(errs, field.Invalid(prefixPath, prefix, "use 1 to 32 lowercase letters, digits or hyphens, starting and ending with a letter or digit"))
		case prefixes[prefix]:
			errs = append(errs, field.Duplicate(prefixPath, prefix))
		default:
			prefixes[prefix] = true
		}

		errs = append(errs, validateMCPBackendTools(ref.Tools, prefix, refPath.Child("tools"))...)
	}

	return errs
}

func validateMCPBackendTools(tools []string, prefix string, path *field.Path) field.ErrorList {
	errs := validateMCPToolNames(tools, path)
	if len(errs) > 0 {
		return errs
	}

	for i, tool := range tools {
		if len(prefix)+len("__")+len(tool) > 128 {
			errs = append(errs, field.Invalid(path.Index(i), tool, "exposed tool name including the prefix and separator must be at most 128 characters"))
		}
	}

	return errs
}

func validateMCPRouteAuthentication(auth *gateway.MCPRouteAuthentication, path *field.Path) field.ErrorList {
	var errs field.ErrorList
	grantsPath := path.Child("grants")
	switch auth.Mode {
	case gateway.ClientAuthModeNone:
		if len(auth.Grants) > 0 {
			errs = append(errs, field.Forbidden(grantsPath, "grants require authentication mode Required"))
		}
	case gateway.ClientAuthModeRequired:
	default:
		errs = append(errs, field.NotSupported(path.Child("mode"), auth.Mode, []gateway.ClientAuthMode{
			gateway.ClientAuthModeNone,
			gateway.ClientAuthModeRequired,
		}))
	}

	const maxGrants = 128
	if len(auth.Grants) > maxGrants {
		errs = append(errs, field.TooMany(grantsPath, len(auth.Grants), maxGrants))
	}

	seen := make(map[string]bool, len(auth.Grants))
	for i, grant := range auth.Grants {
		grantPath := grantsPath.Index(i)
		consumerPath := grantPath.Child("consumerName")
		errs = append(errs, validateReferenceName(grant.ConsumerName, consumerPath)...)
		if seen[grant.ConsumerName] {
			errs = append(errs, field.Duplicate(consumerPath, grant.ConsumerName))
		}

		seen[grant.ConsumerName] = true
		errs = append(errs, validateMCPToolNames(grant.Tools, grantPath.Child("tools"))...)
	}

	return errs
}

func validateMCPToolNames(names []string, path *field.Path) field.ErrorList {
	const maxTools = 128
	if len(names) > maxTools {
		return field.ErrorList{field.TooMany(path, len(names), maxTools)}
	}

	var errs field.ErrorList
	seen := make(map[string]bool, len(names))
	for i, name := range names {
		namePath := path.Index(i)
		if !ValidMCPToolName(name) {
			errs = append(errs, field.Invalid(namePath, name, "use 1 to 128 letters, digits, underscores, hyphens or dots"))
		}

		if seen[name] {
			errs = append(errs, field.Duplicate(namePath, name))
		}

		seen[name] = true
	}

	return errs
}
