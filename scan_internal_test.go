package tokenhound

import (
	"errors"
	"fmt"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/engine"
)

func TestStartErrorMapping(t *testing.T) {
	if err := startError(fmt.Errorf("%w: boom", engine.ErrRegistry)); !errors.Is(err, ErrRegistry) || errors.Is(err, ErrInvalidSource) {
		t.Errorf("registry: %v", err)
	}
	if err := startError(fmt.Errorf("%w: x", engine.ErrSource)); !errors.Is(err, ErrInvalidSource) || errors.Is(err, ErrRegistry) {
		t.Errorf("source: %v", err)
	}
	other := errors.New("other")
	if err := startError(other); err != other {
		t.Errorf("other: %v", err)
	}
}
