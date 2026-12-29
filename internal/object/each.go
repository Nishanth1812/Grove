package object

import (
	"sync"
)

// Each calls f for 0..n-1, several at a time, and returns the first error in
// index order.
// Most of the time per file is spent waiting on the disk or a virus scanner, so
// this runs more calls at once than there are processors.
// shortcut: callers hold up to 16 whole files in memory; limit by size if large
// files run out of it.
func Each(n int, f func(i int) error) error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	slots := make(chan struct{}, 16)
	for i := range n {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			errs[i] = f(i)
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
