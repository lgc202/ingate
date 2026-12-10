// Package resource translates repository failures into resource-specific service errors.
package resource

import (
	"errors"
	"fmt"

	"github.com/lgc202/ingate/internal/adminapi/repository"
)

// Errors provides the service's error for each applicable repository failure.
type Errors struct {
	Invalid, AlreadyExists, NotFound, Conflict error
}

// Translate preserves the repository cause and adds the service's classification.
func (e Errors) Translate(err error) error {
	switch {
	case e.Invalid != nil && errors.Is(err, repository.ErrInvalid):
		return fmt.Errorf("%w: %w", e.Invalid, err)
	case e.AlreadyExists != nil && errors.Is(err, repository.ErrAlreadyExists):
		return fmt.Errorf("%w: %w", e.AlreadyExists, err)
	case e.NotFound != nil && errors.Is(err, repository.ErrNotFound):
		return fmt.Errorf("%w: %w", e.NotFound, err)
	case e.Conflict != nil && errors.Is(err, repository.ErrConflict):
		return fmt.Errorf("%w: %w", e.Conflict, err)
	default:
		return err
	}
}
