package validation

import (
	"net/netip"
	"strings"

	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

// ValidateBackend 校验新建 Backend 的资源身份和期望状态。
func ValidateBackend(backend *gateway.Backend) field.ErrorList {
	errs := apivalidation.ValidateObjectMeta(
		&backend.ObjectMeta,
		true,
		apivalidation.NameIsDNSSubdomain,
		field.NewPath("metadata"),
	)

	errs = append(errs, validateDisplayName(backend.Spec.DisplayName, field.NewPath("spec", "displayName"))...)

	return append(errs, validateBackendSpec(&backend.Spec, field.NewPath("spec"))...)
}

// ValidateBackendUpdate 校验更新后的 Backend 资源。
func ValidateBackendUpdate(next, previous *gateway.Backend) field.ErrorList {
	errs := ValidateBackend(next)

	return append(errs, apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)...)
}

// ValidateBackendStatusUpdate 校验 Backend Status 子资源更新。
func ValidateBackendStatusUpdate(next, previous *gateway.Backend) field.ErrorList {
	errs := apivalidation.ValidateObjectMetaUpdate(
		&next.ObjectMeta,
		&previous.ObjectMeta,
		field.NewPath("metadata"),
	)

	return append(errs, validateConditions(next.Status.Conditions, next.Generation, field.NewPath("status", "conditions"))...)
}

func validateBackendSpec(spec *gateway.BackendSpec, path *field.Path) field.ErrorList {
	endpointsPath := path.Child("endpoints")
	if len(spec.Endpoints) == 0 {
		return field.ErrorList{field.Required(endpointsPath, "must contain at least one endpoint")}
	}

	type endpointKey struct {
		address string
		port    int32
	}
	seen := make(map[endpointKey]bool, len(spec.Endpoints))

	var errs field.ErrorList
	for i, endpoint := range spec.Endpoints {
		endpointPath := endpointsPath.Index(i)
		address := endpoint.Address
		addr, err := netip.ParseAddr(address)
		switch {
		case err == nil && addr.Zone() != "":
			errs = append(errs, field.Invalid(endpointPath.Child("address"), address, "must not contain an IPv6 zone"))
			address = ""
		case err == nil:
			address = addr.String()
		default:
			if messages := validation.IsDNS1123Subdomain(address); len(messages) > 0 {
				errs = append(errs, field.Invalid(
					endpointPath.Child("address"), address, strings.Join(messages, "; "),
				))
				address = ""
			}
		}

		if address != "" {
			key := endpointKey{address: address, port: endpoint.Port}
			if seen[key] {
				errs = append(errs, field.Duplicate(endpointPath, key))
			}

			seen[key] = true
		}

		if endpoint.Port < minPort || endpoint.Port > maxPort {
			errs = append(errs, field.Invalid(
				endpointPath.Child("port"), endpoint.Port, "must be between 1 and 65535",
			))
		}

		if endpoint.Weight <= 0 {
			errs = append(errs, field.Invalid(
				endpointPath.Child("weight"), endpoint.Weight, "must be greater than zero",
			))
		}
	}

	if tls := spec.TLS; tls != nil {
		tlsPath := path.Child("tls")
		if _, err := netip.ParseAddr(tls.SNI); err == nil || len(validation.IsDNS1123Subdomain(tls.SNI)) != 0 {
			errs = append(errs, field.Invalid(
				tlsPath.Child("sni"), tls.SNI, "must be a DNS hostname without wildcard, port or IP address",
			))
		}

		if tls.WellKnownCACertificates != "System" {
			errs = append(errs, field.NotSupported(
				tlsPath.Child("wellKnownCACertificates"), tls.WellKnownCACertificates, []string{"System"},
			))
		}
	}

	return errs
}
