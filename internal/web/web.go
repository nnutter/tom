// Package web serves the tom call graph browser UI.
//
// Pages are server-rendered with Pico CSS for styling and Datastar for
// reactivity and fragment patching. The browser never runs analysis:
// handlers compute call graphs through internal/callgraph and patch the
// result fragment over SSE.
package web

import (
	"embed"
	"encoding/json"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"strings"

	ds "github.com/starfederation/datastar-go/datastar"

	"github.com/nnutter/tom/internal/callgraph"
)

// DatastarScript is the vendored Datastar v1.0.0 client bundle, served
// locally so pages work without CDN access. Datastar supplies reactivity
// and SSE patching only; all styling comes from Pico CSS.
const DatastarScript = "/assets/datastar.js"

// PicoCSS is the vendored Pico CSS v2.0.6 stylesheet, served locally from
// the embedded assets.
const PicoCSS = "/assets/pico.min.css"

// Server is the web UI adapter. It is stateless: every render computes its
// call graph on demand.
type Server struct {
	tpl *template.Template
}

// NewServer builds a UI server.
func NewServer() *Server {
	return &Server{tpl: template.Must(template.New("web").Parse(pageTemplates))}
}

//go:embed assets
var assetsFS embed.FS

// Handler returns the web routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	if assets, err := fs.Sub(assetsFS, "assets"); err == nil {
		mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServerFS(assets)))
	}
	mux.HandleFunc("GET /{$}", s.index)
	mux.Handle("POST /graph", sameOrigin(http.HandlerFunc(s.graph)))
	return mux
}

// graphSignals carries the Datastar signals of the entry form.
type graphSignals struct {
	Entry    string `json:"entry"`
	Boundary string `json:"boundary"`
	Deep     *bool  `json:"deep"`
	Compact  *bool  `json:"compact"`
	Leaves   *bool  `json:"leaves"`
}

// graph computes the call graph for the posted entry and patches #result.
func (s *Server) graph(w http.ResponseWriter, r *http.Request) {
	var signals graphSignals
	if err := ds.ReadSignals(r, &signals); err != nil {
		patchError(w, r, "Read the entry signal: "+err.Error())
		return
	}
	entry := strings.TrimSpace(signals.Entry)
	if entry == "" {
		patchError(w, r, "Enter an entry point, such as cmd.NewMapCmd.")
		return
	}
	canonical, err := callgraph.Resolve("", entry)
	if err != nil {
		patchError(w, r, err.Error())
		return
	}
	boundary, err := boundaryOr(signals.Boundary)
	if err != nil {
		patchError(w, r, err.Error())
		return
	}
	result, err := callgraph.Analyze(r.Context(), callgraph.Options{
		Entry:     entry,
		Boundary:  boundary,
		NoDeep:    !boolOr(signals.Deep, true),
		NoCompact: !boolOr(signals.Compact, true),
		// The code view needs every call point, including calls that lead
		// nowhere, so the graph view hides leaves itself when asked to.
		Leaves: true,
	})
	if err != nil {
		patchError(w, r, err.Error())
		return
	}
	edges := result.Edges
	var facts strings.Builder
	if err := callgraph.FormatEdges(&facts, edges); err != nil {
		patchError(w, r, err.Error())
		return
	}
	graph, err := graphData(canonical, result, boolOr(signals.Leaves, false))
	if err != nil {
		patchError(w, r, err.Error())
		return
	}
	sse := ds.NewSSE(w, r)
	data := resultData{
		Entry:    canonical,
		Boundary: string(boundary),
		Count:    len(edges),
		Graph:    graph,
		Facts:    facts.String(),
	}
	var out strings.Builder
	if err := s.tpl.ExecuteTemplate(&out, "result", data); err != nil {
		patchError(w, r, "render: "+err.Error())
		return
	}
	_ = sse.PatchElements(out.String(), ds.WithSelectorID("result"))
}

// index renders the entry form and an empty result.
func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	var out strings.Builder
	data := map[string]string{"Title": "Call graph"}
	if err := s.tpl.ExecuteTemplate(&out, "index", data); err != nil {
		http.Error(w, "render: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(out.String()))
}

// patchError patches #result with a plain error message.
func patchError(w http.ResponseWriter, r *http.Request, msg string) {
	sse := ds.NewSSE(w, r)
	var out strings.Builder
	out.WriteString(`<div id="result"><p><strong>Error:</strong> `)
	template.HTMLEscape(&out, []byte(msg))
	out.WriteString("</p></div>")
	_ = sse.PatchElements(out.String(), ds.WithSelectorID("result"))
}

// boolOr returns the value of p, or def when the signal is absent. An
// absent signal means a client that predates the toggle, so it keeps the
// default behavior.
func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// boundaryOr parses a boundary signal, defaulting an empty signal to the
// module boundary.
func boundaryOr(s string) (callgraph.Boundary, error) {
	if s == "" {
		return callgraph.BoundaryModule, nil
	}
	return callgraph.ParseBoundary(s)
}

// resultData renders the #result fragment.
type resultData struct {
	Entry    string
	Boundary string
	Count    int
	Graph    string
	Facts    string
}

// graphPayload is the graph the browser renders. The server sends it once;
// every move and every view redraws locally.
type graphPayload struct {
	Entry  string      `json:"entry"`
	Nodes  []graphNode `json:"nodes"`
	Edges  []graphEdge `json:"edges"`
	Leaves bool        `json:"leaves"`
}

// graphNode is where a node is defined, so the code view can rebuild the
// source layout.
type graphNode struct {
	Name      string `json:"name"`
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	Synthetic bool   `json:"synthetic,omitempty"`
}

// graphEdge is one fact: a direct call leaves Via empty, a compacted path
// names the node where it left the boundary.
type graphEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Via  string `json:"via,omitempty"`
	Line int    `json:"line,omitempty"`
}

// graphData returns the graph as JSON. The template renders it as text
// content, so the browser hands the client the unescaped JSON.
func graphData(entry string, result *callgraph.Result, leaves bool) (string, error) {
	payload := graphPayload{
		Entry:  entry,
		Leaves: leaves,
		Nodes:  make([]graphNode, len(result.Nodes)),
		Edges:  make([]graphEdge, len(result.Edges)),
	}
	for i, n := range result.Nodes {
		payload.Nodes[i] = graphNode{Name: n.Name, File: n.File, Line: n.Line, Synthetic: n.Synthetic}
	}
	for i, e := range result.Edges {
		payload.Edges[i] = graphEdge{From: e.Caller, To: e.Callee, Via: e.Via, Line: e.Line}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// sameOrigin rejects state-changing requests from other origins.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isSameOrigin(r) {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "invalid request origin", http.StatusForbidden)
	})
}

// isSameOrigin reports whether the request carries this server's origin.
func isSameOrigin(r *http.Request) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil {
		return false
	}
	if origin.User != nil {
		return false
	}
	if hasPath(origin) {
		return false
	}
	if hasQueryOrFragment(origin) {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if origin.Scheme != scheme {
		return false
	}
	return strings.EqualFold(origin.Host, r.Host)
}

// hasPath reports whether the origin URL sneaks in a path.
func hasPath(origin *url.URL) bool {
	return origin.Path != ""
}

// hasQueryOrFragment reports whether the origin URL sneaks in extras.
func hasQueryOrFragment(origin *url.URL) bool {
	return origin.RawQuery != "" || hasFragment(origin)
}

// hasFragment reports whether the origin URL sneaks in a fragment.
func hasFragment(origin *url.URL) bool {
	return origin.Fragment != ""
}
