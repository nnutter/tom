package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/tom/internal/callgraph"
)

func TestIndexServesForm(t *testing.T) {
	srv := NewServer()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	resp := w.Result()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := w.Body.String()
	assert.Contains(t, body, `data-on:submit="@post('/graph')"`)
	assert.Contains(t, body, `data-bind="entry"`)
	assert.Contains(t, body, "/assets/datastar.js")
	assert.Contains(t, body, "/assets/pico.min.css")
	assert.Contains(t, body, `id="result"`)
}

func TestAssetsServeLocally(t *testing.T) {
	srv := NewServer()
	for _, asset := range []string{"/assets/datastar.js", "/assets/pico.min.css"} {
		r := httptest.NewRequest(http.MethodGet, asset, nil)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		assert.Equal(t, http.StatusOK, w.Result().StatusCode, asset)
		assert.NotEmpty(t, w.Body.String(), asset)
	}
}

func postGraph(t *testing.T, body, origin, host string) *httptest.ResponseRecorder {
	t.Helper()
	srv := NewServer()
	r := httptest.NewRequest(http.MethodPost, "/graph", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	r.Host = host
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	return w
}

func TestGraphRendersFactsAndSVG(t *testing.T) {
	w := postGraph(t,
		`{"entry": "github.com/nnutter/tom/internal/callgraph/testdata.Root"}`,
		"http://example.com", "example.com")
	resp := w.Result()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/event-stream")
	body := w.Body.String()
	assert.Contains(t, body, "testdata.Root", "facts list the entry")
	assert.Contains(t, body, "if@calltest.go", "facts list the conditional node")
	assert.Contains(t, body, "<svg")
	assert.Contains(t, body, "<pre>")
}

func TestGraphHonorsBoundary(t *testing.T) {
	server := NewServer()
	render := func(boundary string) string {
		r := httptest.NewRequest(http.MethodPost, "/graph", strings.NewReader(
			`{"entry": "github.com/nnutter/tom/internal/callgraph/testdata.Root", "boundary": "`+boundary+`"}`))
		r.Header.Set("Origin", "http://example.com")
		r.Host = "example.com"
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		require.Equal(t, http.StatusOK, w.Result().StatusCode)
		return w.Body.String()
	}
	pkg := render(string(callgraph.BoundaryPackage))
	all := render(string(callgraph.BoundaryAll))
	assert.Contains(t, pkg, "within the <strong>package</strong> boundary")
	assert.Contains(t, all, "within the <strong>all</strong> boundary")
	assert.Less(t, len(pkg), len(all), "the package boundary lists fewer edges")
}

func TestGraphRejectsBadBoundary(t *testing.T) {
	w := postGraph(t, `{"entry": "fmt.Println", "boundary": "bogus"}`, "http://example.com", "example.com")
	require.Equal(t, http.StatusOK, w.Result().StatusCode)
	assert.Contains(t, w.Body.String(), "invalid boundary")
}

func TestGraphRejectsEmptyEntry(t *testing.T) {
	w := postGraph(t, `{"entry": ""}`, "http://example.com", "example.com")
	require.Equal(t, http.StatusOK, w.Result().StatusCode)
	assert.Contains(t, w.Body.String(), "Enter an entry point")
}

func TestGraphRejectsUnknownEntry(t *testing.T) {
	w := postGraph(t, `{"entry": "example.com/nosuchpkg.Func"}`, "http://example.com", "example.com")
	require.Equal(t, http.StatusOK, w.Result().StatusCode)
	assert.Contains(t, w.Body.String(), "Error:")
}

func TestGraphRejectsForeignOrigin(t *testing.T) {
	w := postGraph(t, `{"entry": "fmt.Println"}`, "http://evil.example", "example.com")
	assert.Equal(t, http.StatusForbidden, w.Result().StatusCode)
}

func TestSVGLayersByDepth(t *testing.T) {
	edges := []callgraph.Edge{
		{Caller: "a.Main", Callee: "if@a.go:1"},
		{Caller: "if@a.go:1", Callee: "fmt.Println"},
		{Caller: "a.Main", Callee: "a.Helper"},
		{Caller: "a.Main", Callee: "a.Main"},
	}
	out := svgGraph("a.Main", edges, 100)
	assert.Contains(t, out, "<svg")
	assert.Contains(t, out, "#dbeafe", "entry node is highlighted")
	assert.Contains(t, out, "#fef3c7", "synthetic node is highlighted")
	assert.Equal(t, 3, strings.Count(out, "<line"), "self edge is not drawn")
	assert.Less(t, strings.Index(out, "a.Main"), strings.Index(out, "fmt.Println"),
		"entry layers before its transitive callee")
}

func TestSVGTruncates(t *testing.T) {
	edges := []callgraph.Edge{
		{Caller: "a.Main", Callee: "if@a.go:1"},
		{Caller: "if@a.go:1", Callee: "fmt.Println"},
	}
	assert.False(t, truncated(edges, 100))
	assert.True(t, truncated(edges, 2))
	out := svgGraph("a.Main", edges, 2)
	assert.NotContains(t, out, "fmt.Println")
}

func TestGraphShowsThroughByDefault(t *testing.T) {
	w := postGraph(t, `{"entry": "internal/callgraph/testdata.Sorted"}`, "http://example.com", "example.com")
	require.Equal(t, http.StatusOK, w.Result().StatusCode)
	body := w.Body.String()
	assert.Contains(t, body, "through(&#34;", "compacted facts render by default")
	assert.Contains(t, body, "via sort.Slice")
}

func TestGraphNoCompactToggle(t *testing.T) {
	w := postGraph(t, `{"entry": "internal/callgraph/testdata.Sorted", "compact": false}`, "http://example.com", "example.com")
	require.Equal(t, http.StatusOK, w.Result().StatusCode)
	body := w.Body.String()
	assert.NotContains(t, body, "through(&#34;")
	assert.Contains(t, body, "Sorted$1")
}

func TestGraphNoDeepToggle(t *testing.T) {
	w := postGraph(t, `{"entry": "internal/callgraph/testdata.Sorted", "deep": false}`, "http://example.com", "example.com")
	require.Equal(t, http.StatusOK, w.Result().StatusCode)
	body := w.Body.String()
	assert.NotContains(t, body, "Sorted$1", "shallow stops at the boundary")
}
