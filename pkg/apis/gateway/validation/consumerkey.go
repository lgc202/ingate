package validation

import (
	"regexp"

	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

var (
	consumerKeyPrefixPattern = regexp.MustCompile(`^sk-ig-[A-Za-z0-9_-]{6}$`)
	consumerKeyHashPattern   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// ValidateConsumerKey 校验 ConsumerKey 的调用方引用、元数据和哈希格式。
func ValidateConsumerKey(key *gateway.ConsumerKey) field.ErrorList {
	errs := apivalidation.ValidateObjectMeta(
		&key.ObjectMeta,
		true,
		apivalidation.NameIsDNSSubdomain,
		field.NewPath("metadata"),
	)
	// 通用元数据校验已要求 owner UID，此处核对引用的资源种类与名称。
	ownersPath := field.NewPath("metadata", "ownerReferences")
	if len(key.OwnerReferences) != 1 {
		errs = append(errs, field.Invalid(ownersPath, key.OwnerReferences, "exactly one consumer owner reference is required"))
	} else {
		owner := key.OwnerReferences[0]
		if owner.Kind != "Consumer" || owner.APIVersion != gatewayv1alpha1.SchemeGroupVersion.String() ||
			owner.Name != key.Spec.ConsumerName {
			errs = append(errs, field.Invalid(ownersPath.Index(0), owner, "must refer to the consumer named by spec.consumerName"))
		}
	}

	return append(errs, validateConsumerKeySpec(&key.Spec, field.NewPath("spec"))...)
}

// ValidateConsumerKeyUpdate 校验更新后的 ConsumerKey，保持调用方、前缀及哈希不变。
func ValidateConsumerKeyUpdate(next, previous *gateway.ConsumerKey) field.ErrorList {
	errs := ValidateConsumerKey(next)
	errs = append(errs, apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)...)
	errs = append(errs, apivalidation.ValidateImmutableField(
		next.OwnerReferences, previous.OwnerReferences, field.NewPath("metadata", "ownerReferences"),
	)...)

	specPath := field.NewPath("spec")
	if next.Spec.ConsumerName != previous.Spec.ConsumerName {
		errs = append(errs, field.Invalid(specPath.Child("consumerName"), next.Spec.ConsumerName, "field is immutable"))
	}

	if next.Spec.KeyPrefix != previous.Spec.KeyPrefix {
		errs = append(errs, field.Invalid(specPath.Child("keyPrefix"), next.Spec.KeyPrefix, "field is immutable"))
	}

	if next.Spec.KeyHash != previous.Spec.KeyHash {
		errs = append(errs, field.Invalid(specPath.Child("keyHash"), next.Spec.KeyHash, "field is immutable"))
	}

	return errs
}

func validateConsumerKeySpec(spec *gateway.ConsumerKeySpec, path *field.Path) field.ErrorList {
	errs := validateDisplayName(spec.DisplayName, path.Child("displayName"))

	if spec.KeyPrefix == "" {
		errs = append(errs, field.Required(path.Child("keyPrefix"), "a key prefix is required"))
	} else if !consumerKeyPrefixPattern.MatchString(spec.KeyPrefix) {
		errs = append(errs, field.Invalid(path.Child("keyPrefix"), spec.KeyPrefix, "must match ^sk-ig-[A-Za-z0-9_-]{6}$"))
	}

	if spec.KeyHash == "" {
		errs = append(errs, field.Required(path.Child("keyHash"), "a SHA-256 key hash is required"))
	} else if !consumerKeyHashPattern.MatchString(spec.KeyHash) {
		errs = append(errs, field.Invalid(path.Child("keyHash"), spec.KeyHash, "must match ^sha256:[0-9a-f]{64}$"))
	}

	return append(errs, validateReferenceName(spec.ConsumerName, path.Child("consumerName"))...)
}
