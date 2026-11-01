// Navigator for the tom call graph.
//
// The server sends the whole graph once, as JSON. Every move redraws
// locally from that data, so navigation stays well under 100ms even for
// graphs with tens of thousands of edges. The view shows three rows:
// the current node's parents, the current node, and its children.
// Leaves are not clickable. Arrow keys move between siblings (left and
// right) and generations (up and down). The minimap shows the whole
// graph with the current node highlighted.

const nodeH = 26;
const gapX = 10;
const rowGap = 60;
const pad = 16;
const charW = 7.1;
const labelMax = 34;
const minimapH = 150;

// state is the current graph and the path from the entry to the node
// on screen. The path's last entry is the current node, and the one
// before it is the parent left and right move among.
let state = null;

// minimap caches the static overview for one graph and canvas size.
// Navigation only repaints the highlight on top of it.
let minimap = null;

// mounted is the JSON last rendered, so a mutation caused by our own
// redraw does not restart navigation.
let mounted = "";

// shortName drops package paths to their last element, so a chip reads
// "mapgen.Generate" instead of "github.com/nnutter/tom/internal/mapgen.Generate".
// The full name stays in the tooltip and in the facts, where uniqueness
// matters. A name that is still long keeps both ends.
function shortName(name) {
  const local = name.replace(/(?:[A-Za-z0-9_.\-~]+\/)+([A-Za-z0-9_.\-~]+)(?=\.)/g, "$1");
  if (local.length <= labelMax) {
    return local;
  }
  return local.slice(0, 15) + "…" + local.slice(-15);
}

// nodeWidth estimates the chip width from the shortened label.
function nodeWidth(name) {
  return Math.min(300, Math.max(64, shortName(name).length * charW + 24));
}

// buildModel indexes the facts for navigation. A node is a leaf when no
// fact leaves it. Self-edges carry no navigation, so they are skipped.
function buildModel(raw) {
  const children = new Map();
  const parents = new Map();
  const nodes = new Set([raw.entry]);
  const ensure = (name) => {
    nodes.add(name);
    if (!children.has(name)) {
      children.set(name, []);
    }
    if (!parents.has(name)) {
      parents.set(name, []);
    }
  };
  ensure(raw.entry);
  for (const edge of raw.edges) {
    if (edge.from === edge.to) {
      continue;
    }
    ensure(edge.from);
    ensure(edge.to);
    children.get(edge.from).push({ name: edge.to, via: edge.via || "", line: edge.line || 0 });
    parents.get(edge.to).push(edge.from);
  }
  for (const [name, list] of children) {
    const byName = new Map();
    for (const child of list) {
      const prev = byName.get(child.name);
      if (!prev) {
        byName.set(child.name, { name: child.name, vias: child.via ? [child.via] : [], line: child.line });
        continue;
      }
      if (!prev.line && child.line) {
        prev.line = child.line;
      }
      if (child.via && !prev.vias.includes(child.via)) {
        prev.vias.push(child.via);
      }
    }
    children.set(name, [...byName.values()].sort((a, b) => (a.name < b.name ? -1 : 1)));
  }
  for (const [name, list] of parents) {
    parents.set(name, [...new Set(list)].sort());
  }
  const leaf = new Set([...nodes].filter((name) => children.get(name).length === 0));
  const meta = new Map();
  for (const node of raw.nodes || []) {
    meta.set(node.name, node);
    ensure(node.name);
  }
  return { entry: raw.entry, children, parents, leaf, nodes, meta, showLeaves: !!raw.leaves };
}

// bfsPath returns the shortest path from the entry to target, which
// keeps the highlighted parent coherent after a jump.
function bfsPath(model, target) {
  if (target === model.entry) {
    return [model.entry];
  }
  const prev = new Map([[model.entry, ""]]);
  const queue = [model.entry];
  while (queue.length) {
    const cur = queue.shift();
    for (const child of model.children.get(cur)) {
      if (prev.has(child.name)) {
        continue;
      }
      prev.set(child.name, cur);
      if (child.name === target) {
        const path = [];
        for (let at = target; at; at = prev.get(at)) {
          path.push(at);
        }
        return path.reverse();
      }
      queue.push(child.name);
    }
  }
  return [target];
}

// current is the node on screen.
function current() {
  return state.path[state.path.length - 1];
}

// activeParent is the parent left and right navigate among. It is the
// node we arrived from, or nothing at the entry.
function activeParent() {
  if (state.path.length < 2) {
    return "";
  }
  return state.path[state.path.length - 2];
}

// visibleChildren are the children the graph view draws. Leaves are hidden
// unless the payload keeps them, while the code view always shows every call.
function visibleChildren(name) {
  const kids = state.model.children.get(name);
  if (state.model.showLeaves) {
    return kids;
  }
  return kids.filter((child) => !state.model.leaf.has(child.name));
}

// siblings are the children of the active parent, in display order.
function siblings() {
  const parent = activeParent();
  if (!parent) {
    return [current()];
  }
  return visibleChildren(parent).map((child) => child.name);
}

// moveSibling moves to the previous or next sibling, wrapping around.
function moveSibling(dir) {
  const names = siblings();
  const idx = names.indexOf(current());
  if (idx < 0 || names.length < 2) {
    return;
  }
  const next = names[(idx + dir + names.length) % names.length];
  state.path = state.path.slice(0, -1).concat(next);
  draw();
}

// moveUp moves to the parent we arrived from.
function moveUp() {
  if (state.path.length < 2) {
    return;
  }
  state.path = state.path.slice(0, -1);
  draw();
}

// moveDown moves to the current node's first child.
function moveDown() {
  const kids = visibleChildren(current());
  if (!kids.length) {
    return;
  }
  state.path = state.path.concat(kids[0].name);
  draw();
}

// jumpTo repositions the view on name. Leaves are not clickable, and a
// jump takes the shortest path from the entry so the parent row stays
// meaningful.
function jumpTo(name) {
  if (name === current() || state.model.leaf.has(name)) {
    return;
  }
  state.path = bfsPath(state.model, name);
  draw();
}

// onKey handles arrow navigation while the graph is shown, leaving text
// entry alone.
function onKey(ev) {
  if (!state || state.view !== "graph") {
    return;
  }
  const tag = ev.target.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") {
    return;
  }
  const moves = {
    ArrowLeft: () => moveSibling(-1),
    ArrowRight: () => moveSibling(1),
    ArrowUp: moveUp,
    ArrowDown: moveDown,
  };
  const move = moves[ev.key];
  if (!move) {
    return;
  }
  ev.preventDefault();
  move();
}

// escapeText escapes text for HTML content and attributes.
function escapeText(text) {
  return text
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}

// viasBetween returns the via labels of the fact from parent to child.
function viasBetween(parent, child) {
  const list = state.model.children.get(parent) || [];
  const found = list.find((entry) => entry.name === child);
  if (!found) {
    return [];
  }
  return found.vias;
}

// chip renders one node. Leaves and the current node carry no click.
function chip(name, x, y, opts) {
  const w = nodeWidth(name);
  const style = chipStyle(name, opts);
  const clickable = !state.model.leaf.has(name) && !opts.current;
  const title = [name, ...opts.vias.map((via) => "via " + via)].join("\n");
  return (
    `<g data-name="${escapeText(name)}" data-leaf="${clickable ? "0" : "1"}"` +
    ` style="cursor: ${clickable ? "pointer" : "default"}">` +
    `<rect x="${x}" y="${y}" width="${w}" height="${nodeH}" rx="6" fill="${style.fill}"` +
    ` stroke="${style.stroke}" stroke-width="${style.width}"/>` +
    `<text x="${x + 12}" y="${y + 17}" fill="${style.text}" font-weight="500">` +
    `${escapeText(shortName(name))}</text>` +
    `<title>${escapeText(title)}</title></g>`
  );
}

// chipStyle keeps every chip on a near-white surface and spends color only
// on the outline, so the names stay readable and the rows stay calm.
function chipStyle(name, opts) {
  const style = { fill: "#ffffff", stroke: "#cbd5e1", width: 1, text: "#0f172a" };
  if (name.includes("@")) {
    style.fill = "#fffbeb";
    style.stroke = "#d97706";
  }
  if (name === state.model.entry && !opts.current) {
    style.stroke = "#94a3b8";
  }
  if (opts.activeParent) {
    style.stroke = "#64748b";
    style.width = 2;
  }
  if (opts.current) {
    style.fill = "#eff6ff";
    style.stroke = "#1d4ed8";
    style.width = 2.5;
  }
  return style;
}

// rowPlaces lays names out centered in a row of the given width.
function rowPlaces(names, svgW) {
  const widths = names.map(nodeWidth);
  const total = widths.reduce((sum, w) => sum + w, 0) + gapX * Math.max(0, names.length - 1);
  let x = pad + Math.max(0, (svgW - 2 * pad - total) / 2);
  return names.map((name, i) => {
    const place = { name, x, w: widths[i] };
    x += widths[i] + gapX;
    return place;
  });
}

// renderSVG renders the three rows and the lines between them.
function renderSVG() {
  const model = state.model;
  const cur = current();
  const parent = activeParent();
  const parents = model.parents.get(cur);
  const sibs = siblings();
  const kids = visibleChildren(cur);
  const rows = [parents, sibs, kids.map((child) => child.name)];
  const rowWidths = rows.map((names) => {
    if (!names.length) {
      return 0;
    }
    return names.reduce((sum, name) => sum + nodeWidth(name), 0) + gapX * (names.length - 1);
  });
  const svgW = Math.max(pad * 2, ...rowWidths.map((w) => w + 2 * pad));
  const ys = [pad, pad + nodeH + rowGap, pad + 2 * (nodeH + rowGap)];
  const placed = [
    rowPlaces(parents, svgW),
    rowPlaces(sibs, svgW),
    rowPlaces(kids.map((child) => child.name), svgW),
  ];
  const centerOf = (place) => place.x + place.w / 2;
  const currentPlace = placed[1].find((place) => place.name === cur) || placed[1][0];
  const parts = [
    `<svg xmlns="http://www.w3.org/2000/svg" width="${svgW}" height="${ys[2] + nodeH + pad}" font-family="monospace" font-size="12">`,
    `<defs><marker id="arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M 0 1 L 9 5 L 0 9 z" fill="#b6c2d2"/></marker></defs>`,
  ];
  const labelParents = parents.length <= 4;
  const labelChildren = kids.length <= 4;
  const busUp = ys[0] + nodeH + rowGap / 2;
  const busDown = ys[1] + nodeH + rowGap / 2;
  for (const place of placed[0]) {
    parts.push(connector(centerOf(place), ys[0] + nodeH, centerOf(currentPlace), ys[1], busUp, viasBetween(place.name, cur), labelParents));
    parts.push(chip(place.name, place.x, ys[0], { activeParent: place.name === parent, vias: viasBetween(place.name, cur) }));
  }
  for (const place of placed[2]) {
    const vias = (kids.find((child) => child.name === place.name) || { vias: [] }).vias;
    parts.push(connector(centerOf(currentPlace), ys[1] + nodeH, centerOf(place), ys[2], busDown, vias, labelChildren));
    parts.push(chip(place.name, place.x, ys[2], { vias }));
  }
  for (const place of placed[1]) {
    if (place.name === cur) {
      continue;
    }
    parts.push(chip(place.name, place.x, ys[1], { vias: [] }));
  }
  parts.push(chip(cur, currentPlace.x, ys[1], { current: true, vias: [] }));
  parts.push("</svg>");
  return parts.join("");
}

// connector draws one orthogonal link: down to a shared bus, across, then
// down into the target. Rows stay readable however their chips line up,
// which a straight diagonal between offset chips does not. Compacted paths
// are dashed, and a sparse row labels the via; the chip tooltip always has
// it.
function connector(x1, y1, x2, y2, busY, vias, showLabel) {
  const dashed = vias.length ? ' stroke-dasharray="4 3"' : "";
  const d = `M ${x1} ${y1} V ${busY} H ${x2} V ${y2}`;
  let out = `<path d="${d}" fill="none" stroke="#b6c2d2" marker-end="url(#arrow)"${dashed}/>`;
  if (showLabel && vias.length === 1) {
    out += `<text x="${(x1 + x2) / 2}" y="${busY - 4}" text-anchor="middle" font-size="10" fill="#475569">${escapeText(shortName(vias[0]))}</text>`;
  }
  return out;
}


// --- pseudo-Go view -------------------------------------------------------
//
// The view keeps the file layout of the code: one section per file, one
// block per function in source order, and inside a block only the call
// points, nested under the conditional bodies that hold them. Each call is a
// link to the block that defines the callee.

// anchor is the element id for a node. The browser percent-decodes a
// fragment before matching ids, so the raw name must be the id; an encoded
// one never matches.
function anchor(name) {
  return "n-" + name;
}

// rendered are the nodes that get a block, so a call to anything else is
// drawn as plain text rather than a dead link.
let rendered = new Set();

// condKind reads the construct name out of a synthetic node such as
// "if@main.go:12".
function condKind(name) {
  const at = name.indexOf("@");
  return at < 0 ? name : name.slice(0, at);
}

// nodeLine returns the source line of a child: the conditional's own line,
// or the line of the call site that produced the fact.
function nodeLine(name, edgeLine) {
  const meta = state.model.meta.get(name);
  if (meta && meta.synthetic) {
    return meta.line || 0;
  }
  return edgeLine || (meta && meta.line) || 0;
}

// orderedChildren returns the children of name sorted by source line, then
// name, which is the order they appear in the file.
function orderedChildren(name) {
  const kids = state.model.children.get(name) || [];
  return [...kids].sort((a, b) => {
    const la = nodeLine(a.name, a.line);
    const lb = nodeLine(b.name, b.line);
    if (la !== lb) {
      return la - lb;
    }
    return a.name < b.name ? -1 : 1;
  });
}

// callLine renders one call point, linked when the callee has a block.
function callLine(child) {
  const target = rendered.has(child.name) ? `<a href="#${anchor(child.name)}">${escapeText(shortName(child.name))}</a>` : `<span class="dead">${escapeText(shortName(child.name))}</span>`;
  const via = child.vias && child.vias.length ? ` <span class="via">through ${escapeText(shortName(child.vias[0]))}</span>` : "";
  return `<div class="code-call">→ ${target}${via}</div>`;
}

// blockLines renders the children of name, nesting conditional bodies.
function blockLines(name) {
  const parts = [];
  for (const child of orderedChildren(name)) {
    const meta = state.model.meta.get(child.name);
    if (meta && meta.synthetic) {
      const line = meta.line ? `:${meta.line}` : "";
      parts.push(`<div class="code-cond">${escapeText(condKind(child.name))} <span class="code-where">${escapeText(line)}</span></div>`);
      parts.push(`<div class="code-body">${blockLines(child.name)}</div>`);
      continue;
    }
    parts.push(callLine(child));
  }
  return parts.join("");
}

// renderCode renders every file that holds a function with calls.
function renderCode() {
  const model = state.model;
  const files = new Map();
  rendered = new Set();
  for (const [name, meta] of model.meta) {
    if (meta.synthetic) {
      continue;
    }
    if (!meta.file) {
      continue;
    }
    if (!(model.children.get(name) || []).length) {
      continue;
    }
    rendered.add(name);
    if (!files.has(meta.file)) {
      files.set(meta.file, []);
    }
    files.get(meta.file).push({ name, line: meta.line || 0 });
  }
  const entryFile = (model.meta.get(model.entry) || {}).file || "";
  const ordered = [...files.entries()].sort((a, b) => {
    if (a[0] === entryFile || b[0] === entryFile) {
      return a[0] === entryFile ? -1 : 1;
    }
    return a[0] < b[0] ? -1 : 1;
  });
  const out = [];
  for (const [file, functions] of ordered) {
    functions.sort((a, b) => a.line - b.line || (a.name < b.name ? -1 : 1));
    out.push(`<div class="code-file"><h4>${escapeText(file)}</h4>`);
    for (const fn of functions) {
      out.push(`<div class="code-func" id="${anchor(fn.name)}">`);
      out.push(`<div class="code-def">func ${escapeText(shortName(fn.name))}<span class="code-where">:${fn.line}</span></div>`);
      out.push(`<div class="code-body">${blockLines(fn.name)}</div>`);
      out.push("</div>");
    }
    out.push("</div>");
  }
  return out.join("") || `<p class="meta">Nothing to show.</p>`;
}

// draw rebuilds the rows and repaints the minimap highlight.
function draw() {
  if (!state) {
    return;
  }
  const codePane = document.querySelector('[data-pane="code"]');
  const graphPane = document.querySelector('[data-pane="graph"]');
  if (!codePane || !graphPane) {
    return;
  }
  codePane.hidden = state.view !== "code";
  graphPane.hidden = state.view !== "graph";
  for (const tab of document.querySelectorAll("[data-view]")) {
    tab.setAttribute("aria-selected", tab.dataset.view === state.view ? "true" : "false");
  }
  if (state.view === "code") {
    document.querySelector("[data-code]").innerHTML = renderCode();
    return;
  }
  const nav = document.querySelector("[data-navigator]");
  const canvas = document.querySelector("[data-minimap]");
  nav.innerHTML = renderSVG();
  const currentChip = nav.querySelector('[data-name="' + CSS.escape(current()) + '"][data-leaf="1"]');
  if (currentChip) {
    currentChip.scrollIntoView({ inline: "center", block: "nearest" });
  }
  paintMinimap(canvas);
}

// showView switches between the pseudo-code and graph views.
function showView(view) {
  if (!state || state.view === view) {
    return;
  }
  state.view = view;
  minimap = null;
  draw();
}

// onClick repositions the view on a clicked node. Leaves carry no click.
function onClick(ev) {
  const chipEl = ev.target.closest("[data-name]");
  if (!chipEl || chipEl.dataset.leaf === "1") {
    return;
  }
  jumpTo(chipEl.dataset.name);
}

// depthsOf returns the shortest-path depth of every node from the entry.
function depthsOf(model) {
  const depth = new Map([[model.entry, 0]]);
  const queue = [model.entry];
  while (queue.length) {
    const cur = queue.shift();
    for (const child of model.children.get(cur)) {
      if (depth.has(child.name)) {
        continue;
      }
      depth.set(child.name, depth.get(cur) + 1);
      queue.push(child.name);
    }
  }
  return depth;
}

// buildMinimap lays every node out by depth and draws the static layer
// once. Navigation repaints only the highlight.
function buildMinimap(model, w, h) {
  const depth = depthsOf(model);
  let maxDepth = 0;
  for (const d of depth.values()) {
    maxDepth = Math.max(maxDepth, d);
  }
  const rows = [];
  for (let i = 0; i <= maxDepth; i++) {
    rows.push([]);
  }
  for (const name of model.nodes) {
    rows[depth.get(name) ?? 0].push(name);
  }
  for (const row of rows) {
    row.sort();
  }
  const rowH = h / rows.length;
  const rects = new Map();
  const off = document.createElement("canvas");
  off.width = w;
  off.height = h;
  const ctx = off.getContext("2d");
  ctx.fillStyle = "#dbe3ee";
  for (let i = 0; i < rows.length; i++) {
    const row = rows[i];
    // Narrow cells read as an overview; stretching them to the full width
    // would paint horizontal bands and hide the graph's shape.
    const cellW = Math.min(16, w / row.length);
    const startX = (w - cellW * row.length) / 2;
    const y = i * rowH;
    for (let j = 0; j < row.length; j++) {
      const x = startX + j * cellW;
      ctx.fillRect(x, y + 0.5, Math.max(1, cellW - 1), Math.max(1, rowH - 1.5));
      rects.set(row[j], { x, y, w: cellW, h: rowH });
    }
  }
  return { off, rects, w, h };
}

// paintMinimap draws the overview with the current node, its path, and
// its neighbors highlighted.
function paintMinimap(canvas) {
  const w = canvas.clientWidth || 600;
  if (!minimap || minimap.w !== w) {
    minimap = buildMinimap(state.model, w, minimapH);
  }
  canvas.width = w;
  canvas.height = minimapH;
  const ctx = canvas.getContext("2d");
  ctx.drawImage(minimap.off, 0, 0);
  const cur = current();
  const paint = (name, color) => {
    const rect = minimap.rects.get(name);
    if (!rect) {
      return;
    }
    ctx.fillStyle = color;
    ctx.fillRect(rect.x, rect.y, Math.max(1, rect.w - 0.5), Math.max(1, rect.h - 1));
  };
  for (const name of state.path) {
    paint(name, "#bfdbfe");
  }
  for (const name of state.model.parents.get(cur)) {
    paint(name, "#fcd34d");
  }
  for (const child of state.model.children.get(cur)) {
    paint(child.name, "#86efac");
  }
  paint(cur, "#2563eb");
}

// onMinimapClick repositions the view on the node under the pointer.
function onMinimapClick(ev) {
  if (!minimap) {
    return;
  }
  const bounds = ev.currentTarget.getBoundingClientRect();
  const x = ev.clientX - bounds.left;
  const y = ev.clientY - bounds.top;
  for (const [name, rect] of minimap.rects) {
    if (x < rect.x || x >= rect.x + rect.w || y < rect.y || y >= rect.y + rect.h) {
      continue;
    }
    jumpTo(name);
    return;
  }
}

// mount renders a freshly patched graph, resetting navigation to the entry.
function mount() {
  const data = document.querySelector("pre[data-graph]");
  if (!data || data.textContent === mounted) {
    return;
  }
  mounted = data.textContent;
  const raw = JSON.parse(mounted);
  state = { model: buildModel(raw), path: [raw.entry], view: state ? state.view : "code" };
  minimap = null;
  const nav = document.querySelector("[data-navigator]");
  const canvas = document.querySelector("[data-minimap]");
  if (nav) {
    nav.onclick = onClick;
  }
  if (canvas) {
    canvas.onclick = onMinimapClick;
  }
  for (const tab of document.querySelectorAll("[data-view]")) {
    tab.onclick = () => showView(tab.dataset.view);
  }
  draw();
}

// schedule coalesces the burst of mutations a patch produces into one mount.
let pending = false;
function schedule() {
  if (pending) {
    return;
  }
  pending = true;
  requestAnimationFrame(() => {
    pending = false;
    mount();
  });
}

// The observer watches the body because a patch replaces the result
// element the data arrives in.
new MutationObserver(schedule).observe(document.body, { childList: true, subtree: true });
document.addEventListener("keydown", onKey);
window.addEventListener("resize", () => {
  minimap = null;
  draw();
});
schedule();
