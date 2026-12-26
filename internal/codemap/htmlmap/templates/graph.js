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
    let selectedID = null;
    const buttons = new Map();
    const container = document.createElement('div');
    container.className = 'graph-content';
    const svg = document.createElementNS(svgNS, 'svg');
    svg.classList.add('graph-lines');
    svg.setAttribute('aria-hidden', 'true');
    svg.append(buildArrows());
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

    const incident = new Map(nodes.map(node => [node.id, { outgoing: [], incoming: [], omitted: [] }]));
    for (const item of data.omitted_targets || []) incident.get(item.from)?.omitted.push(item);
    const paths = edges.map(edge => {
      const path = document.createElementNS(svgNS, 'path');
      path.classList.add('edge');
      path.setAttribute('marker-end', `url(#${ARROWS.base})`);
      svg.append(path);
      const record = { edge, path };
      incident.get(edge.from).outgoing.push(record);
      incident.get(edge.to).incoming.push(record);
      return record;
    });

    function layoutEdges() {
      const origin = container.getBoundingClientRect();
      const bounds = new Map();
      for (const [id, control] of buttons) bounds.set(id, control.getBoundingClientRect());
      for (const { edge, path } of paths) {
        const a = bounds.get(edge.from), b = bounds.get(edge.to);
        const x1 = a.left + a.width / 2 - origin.left, y1 = a.bottom - origin.top;
        const x2 = b.left + b.width / 2 - origin.left, y2 = b.top - origin.top - 3;
        const midY = (y1 + y2) / 2;
        path.setAttribute('d', `M ${x1} ${y1} C ${x1} ${midY}, ${x2} ${midY}, ${x2} ${y2}`);
      }
    }
    function highlight(id, enabled) {
      const { outgoing, incoming } = incident.get(id);
      function mark(path, direction) {
        path.classList.toggle(direction, enabled);
        path.setAttribute('marker-end', `url(#${enabled ? ARROWS[direction] : ARROWS.base})`);
      }
      for (const { path } of outgoing) mark(path, 'outgoing');
      // Self-imports appear in both lists but use the outgoing marker.
      for (const { edge, path } of incoming) if (edge.from !== id) mark(path, 'incoming');
    }
    function select(id) {
      if (selectedID === id) return;
      buttons.get(selectedID)?.setAttribute('aria-pressed', 'false');
      buttons.get(id).setAttribute('aria-pressed', 'true');
      if (selectedID === null) svg.classList.add('has-selection');
      else highlight(selectedID, false);
      selectedID = id;
      highlight(id, true);
      onSelect(id, byID, incident.get(id));
    }
    function clear() {
      if (selectedID === null) return;
      buttons.get(selectedID)?.setAttribute('aria-pressed', 'false');
      highlight(selectedID, false);
      selectedID = null;
      svg.classList.remove('has-selection');
    }
    if (!nodes.length) {
      host.classList.add('empty');
      host.textContent = 'No selected groups in this map.';
    } else {
      layoutEdges();
      let pending = false;
      window.addEventListener('resize', () => {
        if (pending) return;
        pending = true;
        requestAnimationFrame(() => {
          pending = false;
          layoutEdges();
        });
      }, { passive: true });
    }
    return { select, clear };
  }
  window.PanGraph = { draw };
})();
