package validation

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metav1validation "k8s.io/apimachinery/pkg/apis/meta/v1/validation"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

func validateConditions(conditions []metav1.Condition, generation int64, path *field.Path) field.ErrorList {
	errs := metav1validation.ValidateConditions(conditions, path)

	for i, condition := range conditions {
		if condition.ObservedGeneration > generation {
			errs = append(errs, field.Invalid(
				path.Index(i).Child("observedGeneration"),
				condition.ObservedGeneration,
				"must not exceed metadata.generation",
			))
		}
	}

	return errs
}

func validateRouteParentStatuses(parents []gateway.RouteParentStatus, generation int64) field.ErrorList {
	var errs field.ErrorList
	type parentKey struct {
		controller string
		parent     gateway.ParentReference
	}
	seen := make(map[parentKey]bool)
	for i, parent := range parents {
		path := field.NewPath("status", "parents").Index(i)
		errs = append(errs, validateReferenceName(parent.ParentRef.Name, path.Child("parentRef", "name"))...)
		if parent.ParentRef.SectionName != "" {
			errs = append(errs, validateListenerName(parent.ParentRef.SectionName, path.Child("parentRef", "sectionName"))...)
		}

		if parent.ControllerName == "" {
			errs = append(errs, field.Required(path.Child("controllerName"), "is required"))
		} else {
			errs = append(errs, validation.IsDomainPrefixedPath(path.Child("controllerName"), parent.ControllerName)...)
		}

		key := parentKey{controller: parent.ControllerName, parent: parent.ParentRef}
		if key.controller != "" && key.parent.Name != "" && seen[key] {
			errs = append(errs, field.Duplicate(path, key))
		}

		seen[key] = true
		errs = append(errs, validateConditions(parent.Conditions, generation, path.Child("conditions"))...)
	}

	return errs
}
