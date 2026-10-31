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
