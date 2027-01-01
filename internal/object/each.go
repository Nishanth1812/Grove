package object

import (
	"sync"
	"sync/atomic"
)

// Each calls f for 0..n-1, several at a time, and returns the first error in
// index order. After an error no further calls are started.
// Most of the time per file is spent waiting on the disk or a virus scanner, so
// a bounded worker pool runs up to 16 calls concurrently without spawning a
// goroutine per item.
func Each(n int, f func(i int) error) error {
	if n <= 0 {
		return nil
	}
	if n == 1 {
		return f(0)
	}
	errs := make([]error, n)
	var next atomic.Int64
	var failed atomic.Bool
	workers := min(n, 16)
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				if failed.Load() {
					return
				}
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				if errs[i] = f(i); errs[i] != nil {
					failed.Store(true)
					return
				}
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
