package validation

import (
	"strings"
	"unicode/utf8"

	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

const maxConsumerDisplayNameLen = 128

// ValidateConsumer 校验调用方的资源标识和展示名称。
func ValidateConsumer(consumer *gateway.Consumer) field.ErrorList {
	errs := apivalidation.ValidateObjectMeta(
		&consumer.ObjectMeta, true, apivalidation.NameIsDNSSubdomain, field.NewPath("metadata"),
	)
	name := consumer.Spec.DisplayName
	path := field.NewPath("spec", "displayName")
	if strings.TrimSpace(name) == "" {
		errs = append(errs, field.Required(path, "a display name is required"))
	} else if utf8.RuneCountInString(name) > maxConsumerDisplayNameLen {
		errs = append(errs, field.TooLong(path, name, maxConsumerDisplayNameLen))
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
