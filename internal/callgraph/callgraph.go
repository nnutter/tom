// Package callgraph builds a static call graph from a Go entry point and
// renders it as sorted calls facts for LLM consumption.
//
// Every call edge is a named predicate: calls("caller", "callee"). Calls
// made inside a conditional body (if, for, range, switch, select) route
// through a synthetic node named for the construct, e.g.
// calls("example.com/mod/main.main", "if@main.go:12"). Any conditional
// construct gets a node; the analysis is not limited to if statements.
package callgraph

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/callgraph"
	"golang.org/x/tools/go/callgraph/rta"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// Edge is one fact about the graph. A direct call leaves Via empty. A
// compacted path through outside code sets Via to the node where the path
// left the boundary, so the fact keeps the framework it passed through.
type Edge struct {
	Caller string
	Callee string
	Via    string
	// Line is the call site line in the caller's file, or zero.
	Line int
}

// Node describes one vertex for display: where it is defined, so a view can
// rebuild the source layout.
type Node struct {
	Name      string
	Pkg       string
	File      string
	Line      int
	Synthetic bool
}

// Result is the analyzed graph: its facts and the nodes they mention.
type Result struct {
	Edges []Edge
	Nodes []Node
}

// Options controls what Roots includes in the graph.
type Options struct {
	// Entry names the graph root: a package path plus a function, such
	// as "example.com/mod/pkg.Func" or "example.com/mod/pkg.Type.Method".
	// The package part may be module-relative (as in go list) or a full
	// import path.
	Entry string
	// Dir is the directory to resolve packages from; empty means the
	// current working directory.
	Dir string
	// Boundary stops descent at calls leaving the entry point's package
	// or module. The empty value selects BoundaryModule.
	Boundary Boundary
	// NoDeep stops descent at the boundary instead of mapping the whole
	// graph and trimming outside branches that never return into it.
	// Deep is the default because callbacks handed to outside frameworks
	// otherwise hide code that is inside the boundary.
	NoDeep bool
	// NoCompact keeps every outside path as ordinary calls instead of
	// collapsing each one to a single through fact.
	NoCompact bool
	// Leaves keeps facts whose callee calls nothing further. They are
	// dropped by default because a call that leads nowhere adds noise
	// without adding structure.
	Leaves bool
}

// Boundary names how far the graph descends from its entry point. Calls
// that cross the boundary still appear as edges; their callees are leaves.
type Boundary string

const (
	// BoundaryPackage stops at calls leaving the entry point's package.
	BoundaryPackage Boundary = "package"
	// BoundaryModule stops at calls leaving the entry point's module.
	BoundaryModule Boundary = "module"
	// BoundaryStdlib stops at calls entering the standard library, so
	// the module's code and its dependencies are mapped.
	BoundaryStdlib Boundary = "stdlib"
	// BoundaryAll descends through every reachable call.
	BoundaryAll Boundary = "all"
)

// boundaries lists the accepted boundary values in widening order.
var boundaries = []Boundary{BoundaryPackage, BoundaryModule, BoundaryStdlib, BoundaryAll}

// Boundaries returns the accepted boundary values in widening order.
func Boundaries() []Boundary {
	return append([]Boundary(nil), boundaries...)
}

// ParseBoundary parses a boundary name, matching case-insensitively.
func ParseBoundary(s string) (Boundary, error) {
	for _, b := range boundaries {
		if strings.EqualFold(s, string(b)) {
			return b, nil
		}
	}
	return "", fmt.Errorf("invalid boundary %q: must be %s", s, boundaryChoices())
}

// boundaryChoices lists the accepted boundary values for usage text.
func boundaryChoices() string {
	names := make([]string, len(boundaries))
	for i, b := range boundaries {
		names[i] = string(b)
	}
	return strings.Join(names, ", ")
}

// withDefault returns b, substituting the default boundary when empty.
func (b Boundary) withDefault() Boundary {
	if b == "" {
		return BoundaryModule
	}
	return b
}

// Roots returns the deduped, sorted call edges reachable from opts.Entry
// within opts.Boundary.
func Roots(ctx context.Context, opts Options) ([]Edge, error) {
	result, err := Analyze(ctx, opts)
	if err != nil {
		return nil, err
	}
	return result.Edges, nil
}

// Analyze returns the graph reachable from opts.Entry: its facts and the
// nodes they mention, including where each node is defined.
func Analyze(ctx context.Context, opts Options) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pkgPath, name, err := splitEntry(opts.Dir, opts.Entry)
	if err != nil {
		return nil, err
	}
	loaded, err := load(opts.Dir, pkgPath, name)
	if err != nil {
		return nil, err
	}
	return reachable(loaded, newScope(opts.Boundary, pkgPath, loaded.modPath), opts)
}

// FormatEdges writes each edge as one fact per line: calls for a direct
// call, through for a path compacted across outside code.
func FormatEdges(w io.Writer, edges []Edge) error {
	for _, e := range edges {
		var err error
		if e.Via == "" {
			_, err = fmt.Fprintf(w, "calls(%q, %q).\n", e.Caller, e.Callee)
		} else {
			_, err = fmt.Fprintf(w, "through(%q, %q, %q).\n", e.Caller, e.Via, e.Callee)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// splitEntry splits "pkg.Func" or "pkg.Type.Method" into the canonical
// package path and remainder by probing the longest package prefix first.
// The prefix may be a full import path or module-relative, as in go list.
func splitEntry(dir, entry string) (pkgPath, name string, err error) {
	rest := entry
	for {
		before, _, ok := lastCut(rest)
		if !ok {
			return "", "", fmt.Errorf("invalid entry %q: want pkg.Func or pkg.Type.Method", entry)
		}
		rest = before
		for _, pattern := range packagePatterns(dir, rest) {
			if pkg, loadErr := probePackage(dir, pattern); loadErr == nil {
				return pkg.PkgPath, entry[len(rest)+1:], nil
			}
		}
	}
}

// lastCut cuts s at its last dot.
func lastCut(s string) (before, after string, ok bool) {
	i := strings.LastIndex(s, ".")
	if i < 0 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

// packagePatterns returns load patterns for a package prefix: the prefix
// itself, plus its module-relative directory when the prefix names a
// package inside the current module.
func packagePatterns(dir, prefix string) []string {
	patterns := []string{prefix}
	module, modRoot := moduleRoot(dir)
	if module == "" {
		return patterns
	}
	rel := prefix
	if stripped, ok := strings.CutPrefix(rel, module+"/"); ok {
		rel = stripped
	}
	if stripped, ok := strings.CutPrefix(rel, path.Base(module)+"/"); ok {
		rel = stripped
	}
	if isImportPath(rel) {
		return patterns
	}
	abs, err := filepath.Abs(filepath.Join(modRoot, filepath.FromSlash(rel)))
	if err != nil {
		return patterns
	}
	return append(patterns, abs)
}

// moduleRoot returns the module path and root directory containing dir.
func moduleRoot(dir string) (string, string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", ""
	}
	for d := abs; ; d = filepath.Dir(d) {
		if p := readModulePath(filepath.Join(d, "go.mod")); p != "" {
			return p, d
		}
		if parent := filepath.Dir(d); parent == d {
			return "", ""
		}
	}
}

// readModulePath returns the module directive of a go.mod file.
func readModulePath(file string) string {
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) == 2 && isModuleField(fields) {
			return fields[1]
		}
	}
	return ""
}

// isModuleField reports whether fields is a module directive line.
func isModuleField(fields []string) bool {
	return fields[0] == "module"
}

// isImportPath reports whether p is a full import path rather than a
// module-relative package directory.
func isImportPath(p string) bool {
	first, _, _ := strings.Cut(p, "/")
	return strings.Contains(first, ".")
}

// probePackage resolves pattern to exactly one package.
func probePackage(dir, pattern string) (*packages.Package, error) {
	pkgs, err := packages.Load(&packages.Config{
		Mode: packages.NeedName,
		Dir:  dir,
	}, pattern)
	if err != nil {
		return nil, err
	}
	if len(pkgs) != 1 {
		return nil, fmt.Errorf("no package for %q", pattern)
	}
	if hasLoadErrors(pkgs[0]) {
		return nil, fmt.Errorf("no package for %q", pattern)
	}
	if isUnnamed(pkgs[0]) {
		return nil, fmt.Errorf("no package for %q", pattern)
	}
	return pkgs[0], nil
}

// hasLoadErrors reports whether loading pkg produced errors.
func hasLoadErrors(pkg *packages.Package) bool {
	return len(pkg.Errors) > 0
}

// isUnnamed reports whether pkg has no resolved import path.
func isUnnamed(pkg *packages.Package) bool {
	return pkg.PkgPath == ""
}

// loaded is a built SSA program with the entry function and the import
// path of the module that contains it.
type loaded struct {
	prog    *ssa.Program
	entry   *ssa.Function
	modPath string
}

// load builds SSA for pkgPath and finds the named entry function.
func load(dir, pkgPath, name string) (*loaded, error) {
	initial, err := packages.Load(&packages.Config{
		Mode: packages.LoadAllSyntax | packages.NeedModule,
		Dir:  dir,
	}, pkgPath)
	if err != nil {
		return nil, err
	}
	if packages.PrintErrors(initial) > 0 {
		return nil, fmt.Errorf("packages contain errors")
	}
	prog, _ := ssautil.AllPackages(initial, ssa.InstantiateGenerics)
	prog.Build()
	entry, err := findEntry(prog, pkgPath, name)
	if err != nil {
		return nil, err
	}
	return &loaded{prog: prog, entry: entry, modPath: modulePath(initial)}, nil
}

// modulePath returns the module path of the first loaded package, or the
// empty string outside a module.
func modulePath(initial []*packages.Package) string {
	if len(initial) == 0 {
		return ""
	}
	mod := initial[0].Module
	if mod == nil {
		return ""
	}
	return mod.Path
}

// findEntry locates a package-level function or method by name. A method
// name has the form "Type.Method"; receiver comparison uses the base type
// name so pointer and generic receivers match.
func findEntry(prog *ssa.Program, pkgPath, name string) (*ssa.Function, error) {
	recv, fname := entryNameParts(name)
	var candidates, synthetic []*ssa.Function
	for fn := range ssautil.AllFunctions(prog) {
		if !isEntryCandidate(fn, pkgPath, recv, fname) {
			continue
		}
		if fn.Synthetic == "" {
			candidates = append(candidates, fn)
		} else {
			synthetic = append(synthetic, fn)
		}
	}
	return preferReal(name, pkgPath, candidates, synthetic)
}

// entryNameParts splits "Func" or "Type.Method" into receiver and name.
func entryNameParts(name string) (recv, fname string) {
	if before, after, ok := strings.Cut(name, "."); ok {
		return before, after
	}
	return "", name
}

// isEntryCandidate reports whether fn is the named entry point.
func isEntryCandidate(fn *ssa.Function, pkgPath, recv, fname string) bool {
	if fn.Parent() != nil {
		return false
	}
	if fn.Pkg == nil {
		return false
	}
	if fn.Pkg.Pkg.Path() != pkgPath {
		return false
	}
	if fn.Name() != fname {
		return false
	}
	if recv == "" {
		return fn.Signature.Recv() == nil
	}
	if fn.Signature.Recv() == nil {
		return false
	}
	return recvBase(fn.Signature.Recv().Type()) == recv
}

// preferReal selects the single real entry function, falling back to a
// lone synthetic instantiation.
func preferReal(name, pkgPath string, candidates, synthetic []*ssa.Function) (*ssa.Function, error) {
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	if len(candidates) == 0 {
		if len(synthetic) == 1 {
			return synthetic[0], nil
		}
		return nil, fmt.Errorf("no function %q in package %s", name, pkgPath)
	}
	return nil, fmt.Errorf("ambiguous entry %q in package %s", name, pkgPath)
}

// recvBase reports the base type name of a method receiver.
func recvBase(t types.Type) string {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	if n, ok := t.(*types.Named); ok {
		return n.Obj().Name()
	}
	return types.TypeString(t, nil)
}

// Resolve returns the canonical "pkgPath.Name" form of an entry.
func Resolve(dir, entry string) (string, error) {
	pkgPath, name, err := splitEntry(dir, entry)
	if err != nil {
		return "", err
	}
	return pkgPath + "." + name, nil
}

// scope decides which functions the walk descends into. Calls that leave
// the boundary are still recorded as edges; their callees stay leaves.
type scope struct {
	boundary Boundary
	pkgPath  string
	modPath  string
}

// newScope builds a scope for the entry package and module.
func newScope(boundary Boundary, pkgPath, modPath string) scope {
	return scope{boundary: boundary.withDefault(), pkgPath: pkgPath, modPath: modPath}
}

// aboveStdlib reports whether importPath is outside the standard library.
// The entry point's own module counts as outside even when its path has no
// dot, which is the go command's marker for a standard library path.
func (s scope) aboveStdlib(importPath string) bool {
	if s.inModule(importPath) {
		return true
	}
	return !isStdlibPath(importPath)
}

// contains reports whether fn is inside the boundary.
func (s scope) contains(fn *ssa.Function) bool {
	if s.boundary == BoundaryAll {
		return true
	}
	path := packagePath(fn)
	if path == "" {
		return false
	}
	if s.boundary == BoundaryPackage {
		return path == s.pkgPath
	}
	if s.boundary == BoundaryStdlib {
		return s.aboveStdlib(path)
	}
	return s.inModule(path)
}

// containsPath reports whether a package is inside the boundary.
func (s scope) containsPath(pkg string) bool {
	if s.boundary == BoundaryAll {
		return true
	}
	if pkg == "" {
		return false
	}
	if s.boundary == BoundaryPackage {
		return pkg == s.pkgPath
	}
	if s.boundary == BoundaryStdlib {
		return s.aboveStdlib(pkg)
	}
	return s.inModule(pkg)
}

// inModule reports whether importPath belongs to the entry point's module.
func (s scope) inModule(importPath string) bool {
	if s.modPath == "" {
		return importPath == s.pkgPath
	}
	if importPath == s.modPath {
		return true
	}
	return strings.HasPrefix(importPath, s.modPath+"/")
}

// isStdlibPath reports whether importPath belongs to the standard library,
// using the go command's rule: the first path element has no dot.
func isStdlibPath(importPath string) bool {
	return !isImportPath(importPath)
}

// packagePath returns the import path of fn's package, or the empty string
// for functions outside any package.
func packagePath(fn *ssa.Function) string {
	if fn == nil {
		return ""
	}
	if fn.Pkg == nil {
		return ""
	}
	return fn.Pkg.Pkg.Path()
}

// reachable walks the static call graph from the entry point and returns
// every edge inside the scope, routing calls inside conditional bodies
// through synthetic nodes.
func reachable(l *loaded, within scope, opts Options) (*Result, error) {
	// Rapid type analysis starts from the entry point, so it covers only
	// what that entry can reach, and it follows dynamic calls through
	// function values and interfaces. A static graph cannot see a
	// callback handed to an outside framework.
	cg := rta.Analyze([]*ssa.Function{l.entry}, true).CallGraph
	cg.DeleteSyntheticNodes()
	root, ok := cg.Nodes[l.entry]
	if !ok {
		return nil, fmt.Errorf("no call graph node for %s", l.entry.RelString(nil))
	}
	seen := make(map[*callgraph.Node]bool)
	b := newBuilder()
	files := make(map[string]*ast.File)
	// visit traverses calls and anonymous functions. A locally defined
	// closure belongs to its enclosing function even when nothing calls
	// it statically, as with a cobra RunE closure stored in a struct.
	// The scope check sits here so every path into visit honors it; deep
	// mode maps everything and trims afterwards.
	var visit func(n *callgraph.Node)
	visit = func(n *callgraph.Node) {
		if seen[n] {
			return
		}
		seen[n] = true
		if isShallowOutside(!opts.NoDeep, within, n.Func) {
			return
		}
		for _, e := range n.Out {
			addEdge(l.prog, files, b, e)
			visit(e.Callee)
		}
		for _, anon := range n.Func.AnonFuncs {
			if _, ok := cg.Nodes[anon]; !ok {
				expandStatic(cg, cg.CreateNode(anon), visit)
			}
			visit(cg.Nodes[anon])
		}
	}
	visit(root)
	if !opts.NoDeep {
		b.trim(within.containsPath)
	}
	edges := b.pairs()
	if compacts(opts) {
		edges = b.compact(within.containsPath)
	}
	return &Result{Edges: withoutLeaves(edges, opts.Leaves), Nodes: b.nodeList()}, nil
}

// compacts reports whether outside paths collapse into through facts.
func compacts(opts Options) bool {
	if opts.NoDeep {
		return false
	}
	return !opts.NoCompact
}

// isShallowOutside reports whether the walk stops at fn: shallow mode stops
// at anything outside the boundary, deep mode keeps going.
func isShallowOutside(deep bool, within scope, fn *ssa.Function) bool {
	if deep {
		return false
	}
	return !within.contains(fn)
}

// expandStatic adds static out-edges for n, mirroring static.CallGraph for
// nodes it never created: anonymous functions stored but never called.
// Synthetic callees are skipped, matching DeleteSyntheticNodes.
func expandStatic(cg *callgraph.Graph, n *callgraph.Node, visit func(*callgraph.Node)) {
	for _, b := range n.Func.Blocks {
		for _, instr := range b.Instrs {
			site, ok := instr.(ssa.CallInstruction)
			if !ok {
				continue
			}
			callee := site.Common().StaticCallee()
			if isSyntheticCallee(callee) {
				continue
			}
			target := cg.CreateNode(callee)
			callgraph.AddEdge(n, site, target)
			visit(target)
		}
	}
}

// isSyntheticCallee reports whether callee is nil or synthetic.
func isSyntheticCallee(callee *ssa.Function) bool {
	if callee == nil {
		return true
	}
	return callee.Synthetic != ""
}

// addEdge records a graph edge, expanding conditional bodies into chains
// of synthetic nodes attributed to the calling function's package.
func addEdge(prog *ssa.Program, files map[string]*ast.File, b *builder, e *callgraph.Edge) {
	callerFn := e.Caller.Func
	calleeFn := e.Callee.Func
	line := siteLine(prog, e)
	prev := b.function(prog, callerFn)
	if e.Site != nil {
		if pos := e.Site.Pos(); pos.IsValid() {
			prev = b.conditional(prog, files, pos, packagePath(callerFn), prev)
		}
	}
	b.link(prev, b.function(prog, calleeFn), line)
}

// siteLine returns the line of the call site, or zero when unknown.
func siteLine(prog *ssa.Program, e *callgraph.Edge) int {
	if e.Site == nil {
		return 0
	}
	pos := e.Site.Pos()
	if !pos.IsValid() {
		return 0
	}
	return prog.Fset.Position(pos).Line
}

// condChain returns the synthetic conditional nodes enclosing the call at
// pos, outermost first. files caches the parsed sources for one Roots call;
// positions belong to prog's file set and must not outlive it.
func condChain(prog *ssa.Program, files map[string]*ast.File, pos token.Pos) []string {
	p := prog.Fset.Position(pos)
	if !p.IsValid() {
		return nil
	}
	if p.Filename == "" {
		return nil
	}
	file, err := parseFile(prog.Fset, files, p.Filename)
	if err != nil {
		return nil
	}
	return condScope(prog.Fset, file, p.Offset)
}

// parseFile parses and caches the named Go source file.
func parseFile(fset *token.FileSet, files map[string]*ast.File, filename string) (*ast.File, error) {
	if f, ok := files[filename]; ok {
		return f, nil
	}
	f, err := parser.ParseFile(fset, filename, nil, 0)
	if err != nil {
		return nil, err
	}
	files[filename] = f
	return f, nil
}

// condScope returns the names of conditional constructs enclosing offset,
// outermost first. The walk starts at the innermost function containing
// offset, so calls in a function literal get a fresh scope: they belong to
// their own SSA function, processed separately.
func condScope(fset *token.FileSet, file *ast.File, offset int) []string {
	body := innermostFuncBody(fset, file, offset)
	if body == nil {
		return nil
	}
	scope, _ := scopeOfBody(fset, body, offset)
	return scope
}

// scopeOfBody returns the conditional scope at offset within body.
func scopeOfBody(fset *token.FileSet, body *ast.BlockStmt, offset int) ([]string, bool) {
	if inner, ok := listScope(fset, body.List, offset, nil); ok {
		return inner, true
	}
	return []string{}, true
}

// innermostFuncBody returns the smallest function body containing offset.
func innermostFuncBody(fset *token.FileSet, file *ast.File, offset int) *ast.BlockStmt {
	var best *ast.BlockStmt
	bestSize := 0
	ast.Inspect(file, func(n ast.Node) bool {
		body := funcBodyOf(n)
		if body == nil {
			return true
		}
		if !containsOffset(fset, body, offset) {
			return false
		}
		if best == nil {
			best, bestSize = body, nodeSize(fset, body)
			return true
		}
		if nodeSize(fset, body) < bestSize {
			best, bestSize = body, nodeSize(fset, body)
		}
		return true
	})
	return best
}

// funcBodyOf returns the body of a function declaration or literal.
func funcBodyOf(n ast.Node) *ast.BlockStmt {
	switch n := n.(type) {
	case *ast.FuncDecl:
		return n.Body
	case *ast.FuncLit:
		return n.Body
	}
	return nil
}

// nodeSize reports the source span of n in bytes.
func nodeSize(fset *token.FileSet, n ast.Node) int {
	return fset.Position(n.End()).Offset - fset.Position(n.Pos()).Offset
}

// containsOffset reports whether offset lies within n.
func containsOffset(fset *token.FileSet, n ast.Node, offset int) bool {
	return startsBefore(fset, n, offset) && endsAfter(fset, n, offset)
}

// startsBefore reports whether n starts at or before offset.
func startsBefore(fset *token.FileSet, n ast.Node, offset int) bool {
	return fset.Position(n.Pos()).Offset <= offset
}

// endsAfter reports whether n ends after offset.
func endsAfter(fset *token.FileSet, n ast.Node, offset int) bool {
	return offset < fset.Position(n.End()).Offset
}

// condName names the synthetic node for a conditional construct.
func condName(fset *token.FileSet, kind string, n ast.Node) string {
	p := fset.Position(n.Pos())
	return fmt.Sprintf("%s@%s:%d", kind, filepath.Base(p.Filename), p.Line)
}

// listScope returns the conditional scope at offset within list.
func listScope(fset *token.FileSet, list []ast.Stmt, offset int, scope []string) ([]string, bool) {
	for _, s := range list {
		if inner, ok := stmtScope(fset, s, offset, scope); ok {
			return inner, true
		}
	}
	return nil, false
}

// stmtScope returns the conditional scope at offset under s.
func stmtScope(fset *token.FileSet, s ast.Stmt, offset int, scope []string) ([]string, bool) {
	switch n := s.(type) {
	case *ast.BlockStmt:
		return blockScope(fset, n, offset, scope)
	case *ast.IfStmt:
		return ifScope(fset, n, offset, scope)
	case *ast.CaseClause:
		return clauseScope(fset, n, n.Body, offset, scope)
	case *ast.CommClause:
		return clauseScope(fset, n, n.Body, offset, scope)
	default:
		return loopOrPlainScope(fset, s, offset, scope)
	}
}

// loopOrPlainScope handles loop and switch statements by name, leaving
// other statements (go, defer, expressions) in the current scope unless the
// call sits inside a function literal, which starts a fresh scope.
func loopOrPlainScope(fset *token.FileSet, s ast.Stmt, offset int, scope []string) ([]string, bool) {
	if name, body, ok := loopBody(s); ok {
		return bodyScope(fset, body, offset, scope, condName(fset, name, s))
	}
	if !containsOffset(fset, s, offset) {
		return nil, false
	}
	lit := literalContaining(fset, s, offset)
	if lit == nil {
		return scope, true
	}
	return scopeOfBody(fset, lit.Body, offset)
}

// loopBody returns the construct name and body of a loop or switch.
func loopBody(s ast.Stmt) (string, *ast.BlockStmt, bool) {
	switch n := s.(type) {
	case *ast.ForStmt:
		return "for", n.Body, true
	case *ast.RangeStmt:
		return "range", n.Body, true
	case *ast.SwitchStmt:
		return "switch", n.Body, true
	case *ast.TypeSwitchStmt:
		return "switch", n.Body, true
	case *ast.SelectStmt:
		return "select", n.Body, true
	}
	return "", nil, false
}

// blockScope returns the scope at offset within a block.
func blockScope(fset *token.FileSet, b *ast.BlockStmt, offset int, scope []string) ([]string, bool) {
	if !containsOffset(fset, b, offset) {
		return nil, false
	}
	if inner, ok := listScope(fset, b.List, offset, scope); ok {
		return inner, true
	}
	return scope, true
}

// bodyScope returns the scope at offset within a conditional body, naming
// the construct around it.
func bodyScope(fset *token.FileSet, body *ast.BlockStmt, offset int, scope []string, name string) ([]string, bool) {
	if !containsOffset(fset, body, offset) {
		return nil, false
	}
	if inner, ok := listScope(fset, body.List, offset, append(scope, name)); ok {
		return inner, true
	}
	return append(scope, name), true
}

// clauseScope returns the scope at offset within a case or comm clause,
// which shares its switch or select node.
func clauseScope(fset *token.FileSet, node ast.Node, body []ast.Stmt, offset int, scope []string) ([]string, bool) {
	if !containsOffset(fset, node, offset) {
		return nil, false
	}
	if inner, ok := listScope(fset, body, offset, scope); ok {
		return inner, true
	}
	return scope, true
}

// ifScope returns the scope at offset under an if statement, naming both
// the then and the else branches around it.
func ifScope(fset *token.FileSet, n *ast.IfStmt, offset int, scope []string) ([]string, bool) {
	name := condName(fset, "if", n)
	if inner, ok := bodyScope(fset, n.Body, offset, scope, name); ok {
		return inner, true
	}
	if n.Else == nil {
		return nil, false
	}
	if !containsOffset(fset, n.Else, offset) {
		return nil, false
	}
	return elseScope(fset, n.Else, offset, append(scope, name))
}

// elseScope returns the scope at offset within an else branch.
func elseScope(fset *token.FileSet, e ast.Stmt, offset int, scope []string) ([]string, bool) {
	if alt, ok := e.(*ast.IfStmt); ok {
		return ifScope(fset, alt, offset, scope)
	}
	if block, ok := e.(*ast.BlockStmt); ok {
		if inner, found := listScope(fset, block.List, offset, scope); found {
			return inner, true
		}
		return scope, true
	}
	return nil, false
}

// literalContaining returns the smallest function literal under s that
// contains offset, or nil.
func literalContaining(fset *token.FileSet, s ast.Stmt, offset int) *ast.FuncLit {
	var best *ast.FuncLit
	bestSize := 0
	ast.Inspect(s, func(n ast.Node) bool {
		lit, ok := n.(*ast.FuncLit)
		if !ok {
			return true
		}
		if !containsOffset(fset, lit.Body, offset) {
			return false
		}
		if best == nil {
			best, bestSize = lit, nodeSize(fset, lit.Body)
			return true
		}
		if nodeSize(fset, lit.Body) < bestSize {
			best, bestSize = lit, nodeSize(fset, lit.Body)
		}
		return true
	})
	return best
}
