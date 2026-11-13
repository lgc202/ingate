package validation

import (
	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

// ValidateBackendSecurityPolicy 校验策略自身的契约，引用存在性和附着冲突由 Controller 判断。
func ValidateBackendSecurityPolicy(policy *gateway.BackendSecurityPolicy) field.ErrorList {
	errs := apivalidation.ValidateObjectMeta(
		&policy.ObjectMeta,
		true,
		apivalidation.NameIsDNSSubdomain,
		field.NewPath("metadata"),
	)

	return append(errs, validateBackendSecurityPolicySpec(&policy.Spec, field.NewPath("spec"))...)
}

// ValidateBackendSecurityPolicyUpdate 校验策略更新及稳定身份。
func ValidateBackendSecurityPolicyUpdate(next, previous *gateway.BackendSecurityPolicy) field.ErrorList {
	errs := ValidateBackendSecurityPolicy(next)

	return append(errs, apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)...)
}

// ValidateBackendSecurityPolicyStatusUpdate 校验策略 Conditions 与已观测代数。
func ValidateBackendSecurityPolicyStatusUpdate(next, previous *gateway.BackendSecurityPolicy) field.ErrorList {
	errs := apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)

	return append(errs, validateConditions(next.Status.Conditions, next.Generation)...)
}

func validateBackendSecurityPolicySpec(spec *gateway.BackendSecurityPolicySpec, path *field.Path) field.ErrorList {
	var errs field.ErrorList
	if len(spec.TargetRefs) == 0 {
		errs = append(errs, field.Required(path.Child("targetRefs"), "at least one AIBackend target is required"))
	}

	seen := make(map[gateway.LocalPolicyTargetReference]bool)
	for i, target := range spec.TargetRefs {
		targetPath := path.Child("targetRefs").Index(i)
		if target.Group != gateway.GroupName {
			errs = append(errs, field.NotSupported(targetPath.Child("group"), target.Group, []string{gateway.GroupName}))
		}

		if target.Kind != "AIBackend" {
			errs = append(errs, field.NotSupported(targetPath.Child("kind"), target.Kind, []string{"AIBackend"}))
		}

		errs = append(errs, validateReferenceName(target.Name, targetPath.Child("name"))...)
		if seen[target] {
			errs = append(errs, field.Duplicate(targetPath, target))
		}

		seen[target] = true
	}

	switch spec.Type {
	case gateway.BackendSecurityPolicyTypeAPIKey:
		if spec.APIKey == nil {
			errs = append(errs, field.Required(path.Child("apiKey"), "APIKey authentication requires a Secret reference"))
		}
	case "":
		errs = append(errs, field.Required(path.Child("type"), "an authentication type is required"))
	default:
		errs = append(errs, field.NotSupported(path.Child("type"), spec.Type, []gateway.BackendSecurityPolicyType{gateway.BackendSecurityPolicyTypeAPIKey}))
	}

	if spec.APIKey != nil {
		errs = append(errs, validateReferenceName(spec.APIKey.SecretRef.Name, path.Child("apiKey", "secretRef", "name"))...)
	}

	return errs
}
