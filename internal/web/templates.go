package web

// pageTemplates holds the server-rendered pages. Entry text renders through
// html/template escaping and is treated as untrusted. Pico CSS provides
// all styling; Datastar only patches #result.
const pageTemplates = `
{{define "head"}}<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · tom</title>
<link rel="stylesheet" href="` + PicoCSS + `">
<script type="module" src="` + DatastarScript + `"></script>
<style>
  :root { --pico-font-size: 87.5%; }
  .container { max-width: 72rem; }
  form button[type="submit"] { width: auto; }
  svg text { font-family: monospace; }
  pre { overflow: auto; max-height: 24rem; }
  .graph-scroll { overflow: auto; border: 1px solid var(--pico-muted-border-color); border-radius: .25rem; }
  .meta { color: var(--pico-muted-color); }
</style>
</head>
<body>
<main class="container">
{{end}}

{{define "foot"}}</main>
</body>
</html>
{{end}}

{{define "index"}}{{template "head" .}}
<header>
  <h1>tom calls</h1>
  <p class="meta">Render the call graph reachable from an entry point.</p>
</header>
<section data-signals="{entry: '', boundary: 'module', deep: true, compact: true}">
  <form data-on:submit="@post('/graph')">
    <label>Entry
      <input type="text" data-bind="entry" placeholder="cmd.NewMapCmd">
    </label>
    <label>Boundary
      <select data-bind="boundary">
        <option value="package">package — stop where calls leave the entry's package</option>
        <option value="module" selected>module — stop where calls leave the entry's module</option>
        <option value="stdlib">stdlib — stop where calls enter the standard library</option>
        <option value="all">all — descend through every reachable call</option>
      </select>
    </label>
    <fieldset>
      <label><input type="checkbox" data-bind="deep" role="switch"> Deep: follow callbacks behind frameworks</label>
      <label><input type="checkbox" data-bind="compact" role="switch"> Compact: one fact per outside path</label>
    </fieldset>
    <button type="submit">Render</button>
  </form>
</section>
<section>
  <div id="result"><p class="meta">Enter an entry point to render its call graph.</p></div>
</section>
{{template "foot" .}}
{{end}}

{{define "result"}}<div id="result">
  <p class="meta">{{.Count}} edges from <code>{{.Entry}}</code> within the <strong>{{.Boundary}}</strong> boundary{{if .Truncated}} (graph shows the first {{.Cap}} nodes; facts list every edge){{end}}.</p>
  <div class="graph-scroll">{{.SVG}}</div>
  <details><summary>Facts</summary><pre>{{.Facts}}</pre></details>
</div>{{end}}
`
