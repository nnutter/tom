package cmd

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCallsCmdRendersFacts(t *testing.T) {
	var out bytes.Buffer
	c := NewRootCmd("dev")
	c.SetOut(&out)
	c.SetArgs([]string{"calls", "github.com/nnutter/tom/internal/callgraph/testdata.Root"})
	require.NoError(t, c.Execute())
	assert.Contains(t, out.String(), "calls(\"github.com/nnutter/tom/internal/callgraph/testdata.Root\", \"if@")
}

func TestCallsCmdRequiresEntry(t *testing.T) {
	c := NewRootCmd("dev")
	c.SetArgs([]string{"calls"})
	assert.Error(t, c.Execute())
}

func TestCallsCmdRejectsUnknownEntry(t *testing.T) {
	c := NewRootCmd("dev")
	c.SetArgs([]string{"calls", "example.com/nosuchpkg.Func"})
	assert.Error(t, c.Execute())
}

func TestCallsCmdCompactsByDefault(t *testing.T) {
	var out bytes.Buffer
	c := NewRootCmd("dev")
	c.SetOut(&out)
	c.SetArgs([]string{"calls", "--leaves", "internal/callgraph/testdata.Sorted"})
	require.NoError(t, c.Execute())
	assert.Contains(t, out.String(), `through("github.com/nnutter/tom/internal/callgraph/testdata.Sorted", "sort.Slice",`)
}

func TestCallsCmdNoCompact(t *testing.T) {
	var out bytes.Buffer
	c := NewRootCmd("dev")
	c.SetOut(&out)
	c.SetArgs([]string{"calls", "--no-compact", "--leaves", "internal/callgraph/testdata.Sorted"})
	require.NoError(t, c.Execute())
	assert.NotContains(t, out.String(), "through(")
	assert.Contains(t, out.String(), "Sorted$1")
}

func TestCallsCmdNoDeep(t *testing.T) {
	var out bytes.Buffer
	c := NewRootCmd("dev")
	c.SetOut(&out)
	c.SetArgs([]string{"calls", "--no-deep", "--leaves", "internal/callgraph/testdata.Sorted"})
	require.NoError(t, c.Execute())
	assert.NotContains(t, out.String(), "Sorted$1", "shallow stops at the boundary")
}

func TestCallsCmdDropsLeavesByDefault(t *testing.T) {
	var out bytes.Buffer
	c := NewRootCmd("dev")
	c.SetOut(&out)
	c.SetArgs([]string{"calls", "internal/callgraph/testdata.Root"})
	require.NoError(t, c.Execute())
	assert.NotContains(t, out.String(), "fmt.Sprint", "a dead-end call is noise by default")

	var withLeaves bytes.Buffer
	c = NewRootCmd("dev")
	c.SetOut(&withLeaves)
	c.SetArgs([]string{"calls", "--leaves", "internal/callgraph/testdata.Root"})
	require.NoError(t, c.Execute())
	assert.Contains(t, withLeaves.String(), "fmt.Sprint")
}
