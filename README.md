# tom

tom (short for tomography) is a CLI that generates a text map of Go source code in successively deeper slices, so an AI agent can see the structure of a codebase without loading all of the source into context.

## Usage

```sh
tom map [package] [--depth N|alias] [-u]
tom calls <entry>
tom web [--addr :8080]
```

Depth aliases are `package`, `file`, `function`, and `sub-function` for layers 0-3.

With no argument, tom maps the whole Go module containing the current directory.
Otherwise the argument is a package: `tom map cmd` maps one package, `tom map cmd/...` maps its subtree, and a full import path works too.
Absolute paths and dot-relative paths are plain directories, which always scan recursively.

| Depth | Slice |
| --- | --- |
| 0, package | Packages with all import lines: name, directory, file count |
| 1, file | + top-level declarations with one-line purposes from doc comments (default) |
| 2, function | + signatures, struct/interface bodies with member doc summaries, methods grouped with their receiver type, and struct tags |
| 3, sub-function | + file positions and function metrics as `//` lines |

`-u` (`--hide-unexported`) shows only exported declarations; unexported ones are included by default.

Example (this repo at depth 0):

```text
package main (tom, 1 files)
  import "github.com/nnutter/tom/cmd"
package cmd (tom/cmd, 1 files)
  import "github.com/nnutter/tom/internal/mapgen"
package mapgen (tom/internal/mapgen, 2 files)
```

Doc comments render Go-style as `//` lines above their element, and nesting is two spaces per level — no tree-drawing characters.
A blank line precedes each commented declaration.

## Notes

- Hidden directories, directories starting with `_`, and `vendor` are skipped; everything else with `.go` files (including `_test.go`) is mapped.
- Declarations appear in source order, grouped by file; packages are sorted by directory.
- A method renders under its receiver type only when it directly follows the type in the same file.
- Any other declaration between the type and the method breaks the run, and the method appears at its own position instead.
- Each package shows its imports as Go `import` lines, unioned across its files and sorted stdlib first, then third-party, then same-module.
- At depth 0 all imports are shown; at deeper layers standard-library and third-party imports are pruned, leaving same-module imports.
- Imports appearing only in test files render in a separate block under a `// Test only imports` comment.
  Outside a Go module, no import lines are shown.

## Calls

`tom calls` renders the call graph reachable from an entry point as facts, for LLM consumption:

```sh
tom calls cmd.NewMapCmd
tom calls ./cmd.NewRootCmd
tom calls tom/cmd.NewCallsCmd
tom calls github.com/other/mod/pkg.Type.Method
```

The entry names a package-qualified function or method.
The package part accepts the same forms as `tom map`: module-relative, full import path, or directory.

Calls made inside a conditional body (`if`, `for`, `range`, `switch`, `select`) route through a synthetic node named for the construct, so branch structure shows as graph structure:

```text
calls("example.com/mod/main.main", "if@main.go:12").
calls("if@main.go:12", "fmt.Println").
```

Facts are sorted and deduped: they grep (`calls("a"` lists callees), diff cleanly across commits, and feed Datalog engines such as Soufflé for reachability and dead-code queries.
Closures defined by a reachable function are traversed with it, so e.g. a cobra `RunE` closure's calls appear under `Parent$1`.

### Boundary

The `--boundary` flag stops descent where calls leave a scope.
Calls that cross the boundary still appear as edges; their callees are leaves, so the boundary itself stays visible.

| Boundary | Stops at |
| --- | --- |
| `package` | calls leaving the entry point's package |
| `module` | calls leaving the entry point's module (default) |
| `stdlib` | calls entering the standard library |
| `all` | nothing: every reachable call |

For `tom calls cmd.NewMapCmd` in this repository, `package` yields 12 facts, `module` 360, `stdlib` 453, and `all` 16604.
The `stdlib` boundary maps the module and its dependencies while keeping the standard library as leaves, which tells local code from dependency internals from runtime support.

### Deep and compact

Both are on by default; each can be turned off.

A boundary that stops at the crossing call hides code behind callback-style frameworks: `sort.Slice` receives a closure that lives in the calling package, and a stopped graph never reaches it.
Deep traversal therefore maps the whole reachable graph and keeps only what matters: nodes inside the boundary, the crossing call as a leaf, and outside corridors that return into the boundary within a few calls.
`--no-deep` stops at the boundary instead.

Compaction replaces each returning outside corridor with one fact that names the boundary nodes and the node where the path left the boundary:

```text
through("example.com/mod/pkg.A", "sort.Slice", "example.com/mod/pkg.less").
```

Direct calls remain `calls` facts, including a crossing call that never returns.
`--no-compact` keeps the corridors as ordinary `calls` facts.

### Leaves

A call whose callee calls nothing further adds no structure, so those facts are dropped by default.
`--leaves` keeps them.

The graph follows dynamic dispatch, so interface calls and function values are included.

## Web

`tom web` serves a call graph browser UI (default `:8080`).
It opens in the code view: the file layout of the analyzed code, one block per function, and inside a block only the call points, nested under the conditional bodies that hold them.
Each call links to the block that defines its callee, so moving through the graph feels like moving through Go with everything else stripped out.
Calls whose callee is not part of the graph are plain text.
Enter an entry point, pick a boundary, and choose deep and compact.
The view shows three rows: the current node's parents, the current node among its siblings, and the current node's children.
Click a node to move there; leaves are not clickable.
Arrow keys move between siblings (left and right) and generations (up and down).
A minimap shows the whole graph with the current node highlighted.
Chips show the short package name, such as `mapgen.Generate`, and the tooltip carries the full import path.
They stay near-white so the names read clearly; the current node carries a blue outline and conditional nodes a faint amber tint.
The graph is sent once and every move redraws locally, so navigation stays fast for large graphs.

The UI follows the ni stack: server-rendered pages with Pico CSS and
Datastar for reactivity and fragment patching, both vendored locally under `internal/web/assets` so pages work without CDN access.
