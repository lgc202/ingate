package aibackend

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/internal/adminapi/service/resource"
)

func TestTranslateRepositoryErrorPreservesCause(t *testing.T) {
	for _, tt := range []struct {
		name  string
		cause error
		want  error
	}{
		{name: "invalid", cause: repository.ErrInvalid, want: resource.ErrInvalidArgument},
		{name: "identity conflict", cause: repository.ErrAlreadyExists, want: resource.ErrAlreadyExists},
		{name: "not found", cause: repository.ErrNotFound, want: resource.ErrNotFound},
		{name: "version conflict", cause: repository.ErrConflict, want: resource.ErrConflict},
		{name: "canceled", cause: context.Canceled, want: context.Canceled},
		{name: "deadline", cause: context.DeadlineExceeded, want: context.DeadlineExceeded},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := fmt.Errorf("storage context: %w", tt.cause)
			got := resource.Translate(input)
			if !errors.Is(got, tt.want) || !errors.Is(got, input) || !errors.Is(got, tt.cause) {
				t.Errorf("resource.Translate(%s) = %v, want %v with full cause chain", tt.name, got, tt.want)
			}
		})
	}

	if got := resource.Translate(nil); got != nil {
		t.Errorf("resource.Translate(nil) = %v, want nil", got)
	}
}
