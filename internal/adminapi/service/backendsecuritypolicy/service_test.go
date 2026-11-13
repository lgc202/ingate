package backendsecuritypolicy

import (
	"errors"
	"fmt"
	"testing"

	"github.com/lgc202/ingate/internal/adminapi/repository"
)

func TestTranslateRepositoryErrorRetainsSemanticsAndCause(t *testing.T) {
	cause := errors.New("storage failure")
	for _, test := range []struct{ storage, service error }{
		{storage: repository.ErrInvalid, service: ErrInvalidArgument},
		{storage: repository.ErrAlreadyExists, service: ErrAlreadyExists},
		{storage: repository.ErrNotFound, service: ErrNotFound},
		{storage: repository.ErrConflict, service: ErrConflict},
	} {
		err := translateRepositoryError(fmt.Errorf("%w: %w", test.storage, cause))
		if !errors.Is(err, test.service) || !errors.Is(err, test.storage) || !errors.Is(err, cause) {
			t.Errorf("translateRepositoryError(%v) = %v, want Service result, Repository result and storage cause", test.storage, err)
		}
	}

	if err := translateRepositoryError(cause); !errors.Is(err, cause) {
		t.Errorf("translateRepositoryError(unknown) = %v, want retained cause", err)
	}

	if err := translateRepositoryError(nil); err != nil {
		t.Errorf("translateRepositoryError(nil) = %v, want nil", err)
	}
}
