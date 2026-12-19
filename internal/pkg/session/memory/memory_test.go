package memory_test

import (
	"testing"

	"github.com/lgc202/ingate/internal/pkg/session"
	"github.com/lgc202/ingate/internal/pkg/session/memory"
	"github.com/lgc202/ingate/internal/pkg/session/sessiontest"
)

func TestMemoryStoreContract(t *testing.T) {
	t.Parallel()

	sessiontest.RunContractTests(t, func(*testing.T) session.Store {
		return memory.New(1024)
	})
}
