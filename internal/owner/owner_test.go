package owner

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestMacRefusesWithoutAnAnswer goes all the way to macOS and back, but does
// not let it show its dialog. What happens when someone answers can only be
// tried by hand.
func TestMacRefusesWithoutAnAnswer(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("not a Mac")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	err := askMac(ctx, `test "quotes" and $(things)`, "quiet")
	if !errors.Is(err, ErrNotConfirmed) || !strings.Contains(err.Error(), "nteraction") {
		t.Errorf("got %v", err)
	}
}

func TestReplaced(t *testing.T) {
	refused := errors.New("no")
	ctx := With(t.Context(), func(_ context.Context, reason string) error {
		if reason != "x" {
			t.Errorf("reason %q", reason)
		}
		return refused
	})
	if err := Confirm(ctx, "x"); !errors.Is(err, refused) {
		t.Errorf("got %v", err)
	}
}
