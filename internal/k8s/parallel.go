package k8s

import "sync"

// concurrently runs the independent reads of one page side by side. A
// cluster behind a remote Agent answers each request a round trip later
// (a second or more over a slow link), so reads made one after another
// added up to most of a page's load time.
func concurrently(fns ...func()) {
	var wg sync.WaitGroup
	for _, fn := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	wg.Wait()
}

// forEach calls fn(0) … fn(n-1), at most limit at a time.
func forEach(n, limit int, fn func(int)) {
	slots := make(chan struct{}, max(1, limit))
	var wg sync.WaitGroup
	for index := range n {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			fn(index)
		}()
	}
	wg.Wait()
}
