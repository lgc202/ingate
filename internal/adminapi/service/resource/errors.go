package resource

import (
	"errors"
	"fmt"

	"github.com/lgc202/ingate/internal/adminapi/repository"
)

var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrAlreadyExists   = errors.New("already exists")
	ErrNotFound        = errors.New("not found")
	ErrConflict        = errors.New("version conflict")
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

// Translate maps repository resource failures to the shared service contract.
func Translate(err error) error {
	switch {
	case errors.Is(err, repository.ErrInvalid):
		return fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	case errors.Is(err, repository.ErrAlreadyExists):
		return fmt.Errorf("%w: %w", ErrAlreadyExists, err)
	case errors.Is(err, repository.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case errors.Is(err, repository.ErrConflict):
		return fmt.Errorf("%w: %w", ErrConflict, err)
	default:
		return err
	}
}
