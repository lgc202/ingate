package service

import (
	"errors"
	"net/http"
	"testing"

	"github.com/lgc202/ingate/internal/pkg/errorsx"
)

func TestAdminErrorCodes(t *testing.T) {
	if ErrAuthInvalidCredentials.HTTPStatus() != http.StatusUnauthorized ||
		ErrAuthInvalidCredentials.Reason != "AUTH_INVALID_CREDENTIALS" {
		t.Errorf("ErrAuthInvalidCredentials = %v, want 401 AUTH_INVALID_CREDENTIALS", ErrAuthInvalidCredentials)
	}

	cause := errors.New("backend missing")
	wrapped := ErrMCPBackendDiscoveryCredentialUnavailable.WithCause(cause)
	if !errors.Is(wrapped, ErrMCPBackendDiscoveryCredentialUnavailable) || !errors.Is(wrapped, cause) {
		t.Errorf("wrapped error lost identity or cause: %v", wrapped)
	}

	if got := errorsx.FromError(wrapped); got.HTTPStatus() != http.StatusBadRequest ||
		got.Reason != "MCP_BACKEND_DISCOVERY_CREDENTIAL_UNAVAILABLE" {
		t.Errorf("FromError(wrapped) = %v, want 400 MCP_BACKEND_DISCOVERY_CREDENTIAL_UNAVAILABLE", got)
	}
}
