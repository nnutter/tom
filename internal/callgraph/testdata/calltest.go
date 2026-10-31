// Package calltest exercises callgraph conditional attribution with one
// of each supported conditional construct.
package calltest

import "fmt"

func Root(seed int) string {
	if seed > 0 {
		return Positive(seed)
	} else {
		return Negative(seed)
	}
}

func Positive(n int) string {
	s := ""
	for i := 0; i < n; i++ {
		s += fmt.Sprint(i)
	}
	for _, r := range s {
		s += fmt.Sprint(r)
	}
	switch n {
	case 1:
		return fmt.Sprint("one")
	default:
		return fmt.Sprint(s)
	}
}

func Negative(n int) string {
	ch := make(chan string, 1)
	select {
	case ch <- fmt.Sprint(n):
		return <-ch
	default:
		return fmt.Sprint("neg")
	}
}

func Handler(n int) string {
	run := func() string {
		return Positive(n)
	}
	return dispatch(run)
}

func dispatch(f func() string) string {
	return f()
}
