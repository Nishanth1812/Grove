package object_test

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/Nishanth1812/grove/internal/object"
)

func TestEachStopsAfterAnError(t *testing.T) {
	bad := errors.New("bad")
	var calls atomic.Int32
	err := object.Each(10_000, func(i int) error {
		calls.Add(1)
		return bad
	})
	if !errors.Is(err, bad) {
		t.Fatalf("err = %v", err)
	}
	// Only the calls already started may still run.
	if n := calls.Load(); n > 32 {
		t.Fatalf("%d calls after the first error", n)
	}
}
