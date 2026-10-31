// Package calltest exercises callgraph conditional attribution with one
// of each supported conditional construct.
package calltest

import (
	"fmt"
	"sort"

	"github.com/spf13/pflag"
)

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

// Dep reaches a third-party package so boundary tests can tell the module
// and stdlib boundaries apart.
func Dep() *pflag.FlagSet {
	fs := pflag.NewFlagSet("calltest", pflag.ContinueOnError)
	fs.BoolP("verbose", "v", false, "enable verbose output")
	fs.PrintDefaults()
	return fs
}

// Sorted hands a callback to an outside framework, the shape deep mode is
// meant to reveal: the framework invokes code that lives here.
func Sorted(xs []int) {
	sort.Slice(xs, func(i, j int) bool {
		return xs[i] < xs[j]
	})
}
