package memory_test

import (
	"testing"

	"github.com/lgc202/ingate/internal/pkg/notifier/memory"
	"github.com/lgc202/ingate/internal/pkg/notifier/notifiertest"
)

func TestMemoryNotifierContract(t *testing.T) {
	notifiertest.Run(t, memory.New())
}
