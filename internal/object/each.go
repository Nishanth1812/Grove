package object

import (
	"sync"
	"sync/atomic"
)

// Each calls f for 0..n-1, several at a time, and returns the first error in
// index order. After an error no further calls are started.
// Most of the time per file is spent waiting on the disk or a virus scanner, so
// this runs more calls at once than there are processors.
// shortcut: callers hold up to 16 whole files in memory; limit by size if large
// files run out of it.
func Each(n int, f func(i int) error) error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	var failed atomic.Bool
	slots := make(chan struct{}, 16)
	for i := range n {
		slots <- struct{}{}
		if failed.Load() {
			break
		}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			if errs[i] = f(i); errs[i] != nil {
				failed.Store(true)
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
