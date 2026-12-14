package validation

import (
	"strings"

	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

// ValidateConsumer 校验调用方的资源标识和展示名称。
func ValidateConsumer(consumer *gateway.Consumer) field.ErrorList {
	errs := apivalidation.ValidateObjectMeta(
		&consumer.ObjectMeta, true, apivalidation.NameIsDNSSubdomain, field.NewPath("metadata"),
	)
	name := consumer.Spec.DisplayName
	path := field.NewPath("spec", "displayName")
	if strings.TrimSpace(name) == "" {
		errs = append(errs, field.Required(path, "a display name is required"))
	} else {
		errs = append(errs, validateDisplayName(name, path)...)
	}

	if rateLimit := consumer.Spec.RateLimit; rateLimit != nil {
		errs = append(errs, validateRateLimit(rateLimit.FailureMode, rateLimit.Rules, aiRateLimitWindows, field.NewPath("spec", "rateLimit"))...)
	}

	return errs
}

// ValidateConsumerUpdate 校验调用方的更新和元数据并发约束。
func ValidateConsumerUpdate(next, previous *gateway.Consumer) field.ErrorList {
	errs := ValidateConsumer(next)

	return append(errs, apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta, &previous.ObjectMeta, field.NewPath("metadata"),
	)...)
}
