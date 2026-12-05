package validation

import (
	"regexp"
	"strings"
	"unicode/utf8"

	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

const (
	maxConsumerKeyDisplayNameLen = 128
	maxConsumerKeyAllowedModels  = 128
)

var (
	consumerKeyPrefixPattern = regexp.MustCompile(`^sk-ig-[A-Za-z0-9_-]{6}$`)
	consumerKeyHashPattern   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// ValidateConsumerKey 校验 ConsumerKey 的元数据、哈希格式及允许模型白名单。
func ValidateConsumerKey(key *gateway.ConsumerKey) field.ErrorList {
	errs := apivalidation.ValidateObjectMeta(
		&key.ObjectMeta,
		true,
		apivalidation.NameIsDNSSubdomain,
		field.NewPath("metadata"),
	)

	return append(errs, validateConsumerKeySpec(&key.Spec, field.NewPath("spec"))...)
}

// ValidateConsumerKeyUpdate 校验更新后的 ConsumerKey，禁止修改 keyPrefix 和 keyHash。
func ValidateConsumerKeyUpdate(next, previous *gateway.ConsumerKey) field.ErrorList {
	errs := ValidateConsumerKey(next)
	errs = append(errs, apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)...)

	specPath := field.NewPath("spec")
	if next.Spec.KeyPrefix != previous.Spec.KeyPrefix {
		errs = append(errs, field.Invalid(specPath.Child("keyPrefix"), next.Spec.KeyPrefix, "field is immutable"))
	}

	if next.Spec.KeyHash != previous.Spec.KeyHash {
		errs = append(errs, field.Invalid(specPath.Child("keyHash"), next.Spec.KeyHash, "field is immutable"))
	}

	return errs
}

func validateConsumerKeySpec(spec *gateway.ConsumerKeySpec, path *field.Path) field.ErrorList {
	var errs field.ErrorList
	if utf8.RuneCountInString(spec.DisplayName) > maxConsumerKeyDisplayNameLen {
		errs = append(errs, field.TooLong(path.Child("displayName"), spec.DisplayName, maxConsumerKeyDisplayNameLen))
	}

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

	modelsPath := path.Child("allowedModels")
	if len(spec.AllowedModels) > maxConsumerKeyAllowedModels {
		errs = append(errs, field.TooMany(modelsPath, len(spec.AllowedModels), maxConsumerKeyAllowedModels))
	}

	seen := make(map[string]struct{}, len(spec.AllowedModels))
	for i, model := range spec.AllowedModels {
		modelPath := modelsPath.Index(i)
		if strings.TrimSpace(model) == "" {
			errs = append(errs, field.Required(modelPath, "a model name must not be empty"))
			continue
		}

		if _, exists := seen[model]; exists {
			errs = append(errs, field.Duplicate(modelPath, model))
			continue
		}

		seen[model] = struct{}{}
	}

	return errs
}
