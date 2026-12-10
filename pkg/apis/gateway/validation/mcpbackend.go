package validation

import (
	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

// ValidateMCPBackend 校验新建 MCPBackend 的身份及单对象访问契约，不解析 Backend 引用。
func ValidateMCPBackend(backend *gateway.MCPBackend) field.ErrorList {
	errs := apivalidation.ValidateObjectMeta(
		&backend.ObjectMeta,
		true,
		apivalidation.NameIsDNSSubdomain,
		field.NewPath("metadata"),
	)

	errs = append(errs, validateDisplayName(backend.Spec.DisplayName, field.NewPath("spec", "displayName"))...)

	return append(errs, validateMCPBackendSpec(&backend.Spec, field.NewPath("spec"))...)
}

// ValidateMCPBackendUpdate 校验 MCPBackend 的资源更新及元数据并发前提。
func ValidateMCPBackendUpdate(next, previous *gateway.MCPBackend) field.ErrorList {
	errs := ValidateMCPBackend(next)

	return append(errs, apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)...)
}

// ValidateMCPBackendStatusUpdate 校验观测状态，不允许 observedGeneration 超过资源代数。
func ValidateMCPBackendStatusUpdate(next, previous *gateway.MCPBackend) field.ErrorList {
	errs := apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)

	return append(errs, validateConditions(next.Status.Conditions, next.Generation, field.NewPath("status", "conditions"))...)
}

func validateMCPBackendSpec(spec *gateway.MCPBackendSpec, path *field.Path) field.ErrorList {
	errs := validateReferenceName(spec.BackendRef.Name, path.Child("backendRef", "name"))
	errs = append(errs, ValidateMCPPath(spec.Path, path.Child("path"))...)

	return append(errs, ValidateUpstreamSecurityPolicy(spec.SecurityPolicy, path.Child("securityPolicy"))...)
}
