(() => {
  'use strict';
  const svgNS = 'http://www.w3.org/2000/svg';
  const compare = (a, b) => a < b ? -1 : a > b ? 1 : 0;
  const ARROWS = { base: 'pan-arrow', incoming: 'pan-arrow-in', outgoing: 'pan-arrow-out' };

  // Static marker ids keep the document deterministic; CSS colors each variant.
  function buildArrows() {
    const defs = document.createElementNS(svgNS, 'defs');
    for (const id of [ARROWS.base, ARROWS.incoming, ARROWS.outgoing]) {
      const marker = document.createElementNS(svgNS, 'marker');
      marker.id = id;
      marker.setAttribute('viewBox', '0 0 10 8');
      marker.setAttribute('refX', '9'); marker.setAttribute('refY', '4');
      marker.setAttribute('markerWidth', '6'); marker.setAttribute('markerHeight', '4.8');
      marker.setAttribute('orient', 'auto');
      const head = document.createElementNS(svgNS, 'path');
      head.setAttribute('d', 'M 0 0 L 10 4 L 0 8 Z');
      marker.append(head); defs.append(marker);
    }
    return defs;
  }

  // Tarjan condensation prevents cycles from making layer assignment ambiguous.
  function components(ids, adjacency) {
    let next = 0;
    const index = new Map(), low = new Map(), stack = [], active = new Set(), result = [];
    function visit(id) {
      index.set(id, next); low.set(id, next++);
      stack.push(id); active.add(id);
      for (const target of adjacency.get(id) || []) {
        if (!index.has(target)) { visit(target); low.set(id, Math.min(low.get(id), low.get(target))); }
        else if (active.has(target)) low.set(id, Math.min(low.get(id), index.get(target)));
      }
      if (low.get(id) !== index.get(id)) return;
      const members = [];
      let member;
      do { member = stack.pop(); active.delete(member); members.push(member); } while (member !== id);
      result.push(members.sort(compare));
    }
    for (const id of ids) if (!index.has(id)) visit(id);
    return result.sort((a, b) => compare(a[0], b[0]));
  }

  function draw(data, onSelect) {
    const host = document.getElementById('graph');
    const nodes = [...(data.nodes || [])].sort((a, b) => compare(a.id, b.id));
    const byID = new Map(nodes.map(node => [node.id, node]));
    const edges = (data.edges || []).filter(edge => byID.has(edge.from) && byID.has(edge.to));
    const adjacency = new Map(nodes.map(node => [node.id, []]));
    for (const edge of edges) adjacency.get(edge.from).push(edge.to);
    for (const targets of adjacency.values()) targets.sort(compare);
    const groups = components(nodes.map(node => node.id), adjacency);
    const owner = new Map();
    groups.forEach((members, i) => members.forEach(id => owner.set(id, i)));
    const dependencies = groups.map(() => new Set());
    for (const edge of edges) {
      const from = owner.get(edge.from), to = owner.get(edge.to);
      if (from !== to) dependencies[from].add(to);
    }
    const layers = new Map();
    function layer(i) {
      if (!layers.has(i)) layers.set(i, 1 + Math.max(-1, ...[...dependencies[i]].map(layer)));
      return layers.get(i);
    }
    groups.forEach((_, i) => layer(i));
    const selected = { id: null };
    const buttons = new Map();
    const container = document.createElement('div');
    container.className = 'graph-content';
    const svg = document.createElementNS(svgNS, 'svg');
    svg.classList.add('graph-lines');
    svg.setAttribute('aria-hidden', 'true');
    const defs = buildArrows();
    container.append(svg);
    for (const depth of [...new Set(layers.values())].sort((a, b) => b - a)) {
      const row = document.createElement('div'); row.className = 'graph-layer';
      const label = document.createElement('span'); label.className = 'layer-label';
      label.textContent = `Layer ${depth}`; row.append(label);
      groups.forEach((members, i) => {
        if (layers.get(i) !== depth) return;
        const cluster = document.createElement('div'); cluster.className = 'graph-cluster';
        const cyclic = members.length > 1 || adjacency.get(members[0]).includes(members[0]);
        if (cyclic) {
          cluster.classList.add('cycle');
          const badge = document.createElement('span'); badge.className = 'cycle-badge';
          badge.textContent = 'Dependency cycle'; cluster.append(badge);
        }
        for (const id of members) {
          const node = byID.get(id);
          const files = (node.file_paths || []).length;
          const button = document.createElement('button'); button.type = 'button';
          button.className = 'graph-node'; button.textContent = `${node.directory} · ${node.language}`;
          button.title = `${files} selected file${files === 1 ? '' : 's'}`;
          button.setAttribute('aria-label', `${node.directory}, ${node.language}, ${files} selected files${cyclic ? ', dependency cycle' : ''}`);
          button.setAttribute('aria-pressed', 'false');
          button.addEventListener('click', () => select(id));
          cluster.append(button); buttons.set(id, button);
        }
        row.append(cluster);
      });
      container.append(row);
    }
    host.replaceChildren(container);

    function paint() {
      const rect = container.getBoundingClientRect();
      const width = container.scrollWidth, height = container.scrollHeight;
      svg.setAttribute('viewBox', `0 0 ${width} ${height}`);
      svg.setAttribute('width', width); svg.setAttribute('height', height);
      const paths = [];
      for (const edge of edges) {
        const a = buttons.get(edge.from).getBoundingClientRect();
        const b = buttons.get(edge.to).getBoundingClientRect();
        const x1 = a.left + a.width / 2 - rect.left, y1 = a.bottom - rect.top;
        const x2 = b.left + b.width / 2 - rect.left, y2 = b.top - rect.top - 3;
        const path = document.createElementNS(svgNS, 'path');
        path.setAttribute('d', `M ${x1} ${y1} C ${x1} ${(y1 + y2) / 2}, ${x2} ${(y1 + y2) / 2}, ${x2} ${y2}`);
        path.classList.add('edge');
        if (selected.id === edge.from) {
          path.classList.add('outgoing');
          path.setAttribute('marker-end', `url(#${ARROWS.outgoing})`);
        } else if (selected.id === edge.to) {
          path.classList.add('incoming');
          path.setAttribute('marker-end', `url(#${ARROWS.incoming})`);
        } else {
          if (selected.id !== null) path.classList.add('dim');
          path.setAttribute('marker-end', `url(#${ARROWS.base})`);
        }
        paths.push(path);
      }
      svg.replaceChildren(defs, ...paths);
    }
    function select(id) {
      selected.id = id;
      for (const [key, button] of buttons) button.setAttribute('aria-pressed', String(key === id));
      paint(); onSelect(id, byID, edges);
    }
    if (!nodes.length) { host.classList.add('empty'); host.textContent = 'No selected groups in this map.'; }
    else { paint(); window.addEventListener('resize', paint, { passive: true }); }
    return { select };
  }
  window.PanGraph = { draw };
})();
