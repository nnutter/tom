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
<script type="module" src="/assets/graph.js"></script>
<style>
  :root { --pico-font-size: 87.5%; }
  .container { max-width: 72rem; }
  form button[type="submit"] { width: auto; }
  pre { overflow: auto; max-height: 24rem; }
  .navigator { overflow-x: auto; background: #f8fafc; border: 1px solid #e2e8f0; border-radius: .25rem; margin-bottom: .5rem; }
  .tabs { display: flex; gap: .25rem; margin-bottom: .5rem; }
  .tabs button { margin: 0; padding: .3rem .8rem; font-size: .8rem; background: #f1f5f9; color: #334155; border: 1px solid #e2e8f0; border-radius: .25rem; }
  .tabs button[aria-selected="true"] { background: #1d4ed8; border-color: #1d4ed8; color: #fff; }
  .code { font-family: var(--pico-font-family-monospace); font-size: .8rem; line-height: 1.5; max-height: 34rem; overflow: auto; border: 1px solid #e2e8f0; border-radius: .25rem; padding: .75rem; background: #fcfdff; }
  .code-file { margin-bottom: 1.1rem; }
  .code-file h4 { font-size: .72rem; color: #475569; margin: 0 0 .3rem; font-weight: 600; letter-spacing: .02em; }
  .code-func { margin: .2rem 0 .6rem; }
  .code-def { color: #0f172a; font-weight: 600; }
  .code-where { color: #94a3b8; font-weight: 400; font-size: .7rem; margin-left: .4rem; }
  .code-body { border-left: 1px solid #e2e8f0; margin-left: .3rem; padding-left: .8rem; }
  .code-call a { color: #1d4ed8; text-decoration: none; }
  .code-call a:hover { text-decoration: underline; }
  .code-call .dead { color: #94a3b8; }
  .code-call .via { color: #94a3b8; font-size: .7rem; }
  .code-cond { color: #b45309; }
  .code :target { background: #fef9c3; }
  .minimap { width: 100%; height: 150px; border: 1px solid var(--pico-muted-border-color); border-radius: .25rem; cursor: crosshair; }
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
<section data-signals="{entry: '', boundary: 'module', deep: true, compact: true, leaves: false}">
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
      <label><input type="checkbox" data-bind="leaves" role="switch"> Leaves: include calls that lead nowhere</label>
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
  <p class="meta">{{.Count}} edges from <code>{{.Entry}}</code> within the <strong>{{.Boundary}}</strong> boundary.</p>
  <div class="tabs" role="tablist">
    <button type="button" role="tab" data-view="code" aria-selected="true">Code</button>
    <button type="button" role="tab" data-view="graph" aria-selected="false">Graph</button>
  </div>
  <div data-pane="code"><div class="code" data-code></div></div>
  <div data-pane="graph" hidden>
    <div class="navigator" data-navigator></div>
    <canvas class="minimap" data-minimap></canvas>
    <p class="meta">↑ parent · ↓ child · ← → siblings. Leaves are not clickable.</p>
  </div>
  <pre data-graph hidden>{{.Graph}}</pre>
  <details><summary>Facts</summary><pre>{{.Facts}}</pre></details>
</div>{{end}}
`
