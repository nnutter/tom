package web

import (
	"encoding/json"
	"html"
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
	assert.Contains(t, body, "/assets/graph.js")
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
	assert.Contains(t, body, "data-graph", "the graph is sent for client navigation")
	assert.Contains(t, body, "data-navigator")
	assert.Contains(t, body, "data-code", "the pseudo-code view has its own pane")
	assert.Contains(t, body, `data-view="code"`, "the code view is a tab")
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

func TestGraphShowsThroughByDefault(t *testing.T) {
	w := postGraph(t, `{"entry": "internal/callgraph/testdata.Sorted", "leaves": true}`, "http://example.com", "example.com")
	require.Equal(t, http.StatusOK, w.Result().StatusCode)
	body := w.Body.String()
	assert.Contains(t, body, "through(&#34;", "compacted facts render by default")
	assert.Contains(t, body, "&#34;via&#34;:&#34;sort.Slice&#34;", "the navigator receives compacted paths")
}

func TestGraphNoCompactToggle(t *testing.T) {
	w := postGraph(t, `{"entry": "internal/callgraph/testdata.Sorted", "compact": false, "leaves": true}`, "http://example.com", "example.com")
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

func TestGraphPayloadCarriesSourceLayout(t *testing.T) {
	// The code view rebuilds the file layout, so every node needs the file
	// it is defined in and every fact the line of its call site.
	w := postGraph(t, `{"entry": "internal/callgraph/testdata.Root"}`, "http://example.com", "example.com")
	require.Equal(t, http.StatusOK, w.Result().StatusCode)
	body := w.Body.String()
	const marker = "<pre data-graph hidden>"
	start := strings.Index(body, marker)
	require.GreaterOrEqual(t, start, 0)
	start += len(marker)
	end := strings.Index(body[start:], "</pre>")
	require.Positive(t, end)
	raw := html.UnescapeString(body[start : start+end])

	var payload struct {
		Nodes []struct {
			Name string `json:"name"`
			File string `json:"file"`
			Line int    `json:"line"`
		} `json:"nodes"`
		Edges []struct {
			From string `json:"from"`
			To   string `json:"to"`
			Line int    `json:"line"`
		} `json:"edges"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &payload))
	require.NotEmpty(t, payload.Nodes)
	require.NotEmpty(t, payload.Edges)

	for _, n := range payload.Nodes {
		if strings.Contains(n.Name, "@") {
			assert.Equal(t, "calltest.go", n.File, "%s should name its file", n.Name)
			assert.Positive(t, n.Line, "%s should name its line", n.Name)
			continue
		}
		assert.NotEmpty(t, n.File, "%s should name its file", n.Name)
		assert.Positive(t, n.Line, "%s should name its line", n.Name)
		if strings.Contains(n.Name, "callgraph/testdata") {
			assert.Equal(t, "calltest.go", n.File, "%s should name its file", n.Name)
		}
	}
	for _, e := range payload.Edges {
		assert.Positive(t, e.Line, "call site %s -> %s needs a line", e.From, e.To)
	}
}
