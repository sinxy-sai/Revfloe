package vcs

import (
	"runtime"
	"strconv"
	"sync"
)

func workerCount(n int) int {
	if n <= 0 {
		n = min(8, runtime.GOMAXPROCS(0))
	}
	return min(n, 32)
}
func (r *repo) workers(section, key string) int {
	n, _ := strconv.Atoi(r.setting(section, key))
	return workerCount(n)
}

// A barrier separates independent work from ordered publication. Returning
// before all workers exit would let rollback race with a late writer.
func parallel(count, n int, job func(int) error) error {
	if n <= 1 || count < 2 {
		for i := range count {
			if e := job(i); e != nil {
				return e
			}
		}
		return nil
	}
	errs := make([]error, count)
	var wg sync.WaitGroup
	jobs := make(chan int)
	for range min(n, count) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				errs[i] = job(i)
			}
		}()
	}
	for i := range count {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}
