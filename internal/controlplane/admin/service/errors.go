package service

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	"github.com/lgc202/ingate/internal/controlplane/store/opsstore"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
)

const (
	metadataKeyResource   = "resource"
	metadataKeyReferences = "references"
)

var (
	errInvalidSpec = errors.New("invalid resource specification")
	errReadOnly    = errors.New("control plane is running in read-only declarative config mode")
)

// Resource 标识控制面管理的资源类型，同时用于生成资源 ID 前缀与错误元数据。
type Resource string

const (
	ResourceNamespace      Resource = "namespace"
	ResourceGateway        Resource = "gateway"
	ResourceHTTPRoute      Resource = "httproute"
	ResourceBackend        Resource = "backend"
	ResourceAIBackend      Resource = "aibackend"
	ResourceModelRoute     Resource = "modelroute"
	ResourceMCPBackend     Resource = "mcpbackend"
	ResourceMCPRoute       Resource = "mcproute"
	ResourceCredential     Resource = "credential"
	ResourceConsumer       Resource = "consumer"
	ResourceConsumerKey    Resource = "consumerkey"
	ResourceAccountRule    Resource = "accountrule"
	ResourceModelPricing   Resource = "modelpricing"
	ResourceBudgetPolicy   Resource = "budgetpolicy"
	ResourceAPIAsset       Resource = "apiasset"
	ResourceAccountProfile Resource = "accountprofile"
	ResourceBudgetLedger   Resource = "budgetledger"
)

func resolveResourceName(explicit string, res Resource) (string, error) {
	name := strings.TrimSpace(explicit)
	if name == "" {
		return string(res) + "-" + strings.ToLower(rand.Text()), nil
	}

	if err := resource.ValidateDNS1123Label(name); err != nil {
		return "", fmt.Errorf("%w: invalid name %q: %w", errInvalidSpec, name, err)
	}

	return name, nil
}

func mapStoreError(err error, res Resource) error {
	if err == nil {
		return nil
	}

	name := string(res)
	var inUse *configstore.InUseError
	if errors.As(err, &inUse) {
		refs := make([]string, len(inUse.References))
		for i, ref := range inUse.References {
			refs[i] = string(ref.Kind) + "/" + ref.Name
		}

		return errorsx.ErrConflict.
			WithMessage("%s is referenced by %s", name, strings.Join(refs, ", ")).
			WithMetadata(metadataKeyResource, name).
			WithMetadata(metadataKeyReferences, strings.Join(refs, ",")).
			WithCause(err)
	}

	switch {
	case errors.Is(err, errReadOnly):
		return errorsx.ErrForbidden.WithMessage("control plane is read-only").WithMetadata(metadataKeyResource, name).WithCause(err)
	case errors.Is(err, errInvalidSpec):
		return errorsx.ErrInvalidArgument.WithMessage("invalid %s: %v", name, err).WithMetadata(metadataKeyResource, name).WithCause(err)
	case errors.Is(err, configstore.ErrAlreadyExists) || errors.Is(err, opsstore.ErrAlreadyExists):
		return errorsx.ErrAlreadyExists.WithMessage("%s already exists", name).WithMetadata(metadataKeyResource, name).WithCause(err)
	case errors.Is(err, configstore.ErrNotFound) || errors.Is(err, opsstore.ErrNotFound):
		return errorsx.ErrNotFound.WithMessage("%s not found", name).WithMetadata(metadataKeyResource, name).WithCause(err)
	case errors.Is(err, configstore.ErrConflict):
		return errorsx.ErrConflict.WithMessage("%s version conflict", name).WithMetadata(metadataKeyResource, name).WithCause(err)
	default:
		return errorsx.FromError(err)
	}
}
