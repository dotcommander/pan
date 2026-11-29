(() => {
  'use strict';
  const SEARCH_RESULT_LIMIT = 300;
  const compare = (a, b) => a < b ? -1 : a > b ? 1 : 0;
  const envelope = JSON.parse(document.getElementById('pan-map-data').textContent);
  const artifact = envelope.result, map = artifact.map, graph = artifact.graph;
  const nodes = [...(graph.nodes || [])].sort((a, b) => compare(a.id, b.id));
  const files = [...(map.files || [])].sort((a, b) => compare(a.path, b.path));
  const byPath = new Map(files.map(file => [file.path, file]));
  const groupsHost = document.getElementById('groups');
  const filesHost = document.getElementById('files');
  const symbolsHost = document.getElementById('symbols');
  const detailsHost = document.getElementById('details');
  const neighborsHost = document.getElementById('neighbors');
  const search = document.getElementById('search');
  const exported = document.getElementById('exported');
  const status = document.getElementById('search-status');
  const headings = {
    groups: document.getElementById('groups-heading'),
    files: document.getElementById('files-heading'),
    symbols: document.getElementById('symbols-heading'),
  };
  const overviewCount = document.getElementById('overview-count');
  let activeGroup = null, activeFile = null;
  const graphView = window.PanGraph.draw(graph, showNeighbors);
  if (overviewCount) overviewCount.textContent = String(nodes.length);

  function text(tag, value) {
    const element = document.createElement(tag);
    element.textContent = String(value);
    return element;
  }
  function setHeading(host, label, count) {
    if (!host) return;
    host.replaceChildren(text('span', label));
    if (count !== null) {
      const pill = text('span', String(count));
      pill.className = 'count';
      host.append(pill);
    }
  }
  function button(label, action, pressed) {
    const element = text('button', label);
    element.type = 'button'; element.setAttribute('aria-pressed', String(pressed));
    element.addEventListener('click', action);
    return element;
  }
  function evidenceItem(label, secondary, evidence) {
    const li = document.createElement('li');
    li.append(text('strong', label), text('span', ` · ${secondary} `));
    const sources = evidence || [];
    for (const [i, file] of sources.entries()) {
      if (i) li.append(text('span', ', '));
      li.append(text('code', file));
    }
    return li;
  }
  function appendList(host, items, emptyLabel) {
    const ul = document.createElement('ul');
    if (!items.length) ul.append(text('li', emptyLabel));
    for (const item of items) ul.append(item);
    host.append(ul);
  }
  function showNeighbors(id, byID, edges) {
    const node = byID.get(id);
    const outgoing = edges.filter(edge => edge.from === id);
    const incoming = edges.filter(edge => edge.to === id);
    neighborsHost.replaceChildren(text('h3', `${node.directory} · ${node.language}`));
    neighborsHost.append(text('p', `${(node.package_names || []).join(', ') || 'No recorded package name'} · ${(node.file_paths || []).length} selected files`));
    for (const [heading, matches, target] of [
      ['Imports in this map', outgoing, 'to'], ['Imported by in this map', incoming, 'from']
    ]) {
      neighborsHost.append(text('h4', heading));
      const sorted = [...matches].sort((a, b) =>
        compare(byID.get(a[target]).directory, byID.get(b[target]).directory) ||
        compare(byID.get(a[target]).language, byID.get(b[target]).language));
      appendList(neighborsHost, sorted.map(edge => {
        const peer = byID.get(edge[target]);
        return evidenceItem(peer.directory, peer.language, edge.evidence_files);
      }), 'None observed among selected groups');
    }
    const omitted = (graph.omitted_targets || []).filter(item => item.from === id)
      .sort((a, b) => compare(a.target_directory, b.target_directory));
    if (omitted.length) {
      neighborsHost.append(text('h4', 'Resolved targets omitted by selection'));
      appendList(neighborsHost, omitted.map(item =>
        evidenceItem(item.target_directory, item.reason, item.evidence_files)), '');
    }
    chooseGroup(node);
  }
  function chooseGroup(node) {
    activeGroup = node; activeFile = null;
    renderGroups(); renderFiles(); renderSymbols();
  }
  function renderGroups() {
    groupsHost.replaceChildren();
    setHeading(headings.groups, 'Groups', nodes.length);
    if (!nodes.length) groupsHost.append(text('p', 'No selected groups.'));
    for (const node of nodes) {
      groupsHost.append(button(`${node.directory} · ${node.language}`, () => graphView.select(node.id), activeGroup?.id === node.id));
    }
  }
  function renderFiles() {
    filesHost.replaceChildren();
    if (!activeGroup) { setHeading(headings.files, 'Files', null); filesHost.append(text('p', 'Select a group.')); return; }
    const paths = (activeGroup.file_paths || []).filter(path => byPath.has(path)).sort(compare);
    setHeading(headings.files, 'Files', paths.length);
    if (!paths.length) filesHost.append(text('p', 'No selected files in this group.'));
    for (const path of paths) {
      filesHost.append(button(path, () => { activeFile = byPath.get(path); renderFiles(); renderSymbols(); }, activeFile?.path === path));
    }
  }
  function entries() {
    const found = [];
    for (const file of files) for (const symbol of file.symbols || []) found.push({ file, symbol });
    return found.sort((a, b) => compare(a.file.path, b.file.path) ||
      (a.symbol.line || 0) - (b.symbol.line || 0) ||
      compare(a.symbol.kind, b.symbol.kind) || compare(a.symbol.name, b.symbol.name));
  }
  const allSymbols = entries();
  function showDetails(file, symbol) {
    detailsHost.replaceChildren();
    detailsHost.append(text('h4', symbol.name));
    const rows = [];
    const push = (label, value, asCode) => {
      if (value === undefined || value === null || value === '') return;
      rows.push([label, value, Boolean(asCode)]);
    };
    push('File', file.path, true); push('Kind', symbol.kind); push('Receiver', symbol.receiver);
    push('Signature', symbol.signature, true);
    push('Lines', `${symbol.line || '?'}–${symbol.end_line || symbol.line || '?'}`);
    push('Documentation', symbol.doc); push('Exported', symbol.exported ? 'Yes' : 'No');
    const dl = document.createElement('dl');
    for (const [label, value, asCode] of rows) {
      const dd = document.createElement('dd');
      dd.append(asCode ? text('code', value) : text('span', value));
      dl.append(text('dt', label), dd);
    }
    detailsHost.append(dl);
  }
  function symbolButton(file, symbol) {
    const element = document.createElement('button');
    element.type = 'button';
    const name = text('span', symbol.name); name.className = 'sym-name';
    const meta = document.createElement('span'); meta.className = 'sym-meta';
    const kind = text('span', symbol.kind); kind.className = 'badge';
    const loc = text('span', `${file.path}:${symbol.line || '?'}`); loc.className = 'sym-loc';
    meta.append(kind, loc);
    element.append(name, meta);
    element.addEventListener('click', () => showDetails(file, symbol));
    return element;
  }
  function renderSymbols() {
    symbolsHost.replaceChildren();
    const query = search.value.toLowerCase();
    const searching = query.length > 0;
    const matches = allSymbols.filter(({file, symbol}) => {
      if (exported.checked && !symbol.exported) return false;
      if (searching) return [symbol.name, symbol.receiver, symbol.signature, file.path]
        .some(value => (value || '').toLowerCase().includes(query));
      return activeFile?.path === file.path;
    });
    setHeading(headings.symbols, 'Symbols', matches.length);
    const shown = matches.slice(0, SEARCH_RESULT_LIMIT);
    if (searching || exported.checked) {
      status.textContent = `${shown.length} of ${matches.length} matching embedded symbols${matches.length > SEARCH_RESULT_LIMIT ? ' (first 300 shown)' : ''}.`;
    } else status.textContent = activeFile ? `${matches.length} embedded symbols in selected file.` : 'Select a file or search all embedded symbols.';
    if (!shown.length) symbolsHost.append(text('p', 'No matching embedded symbols in this view.'));
    for (const {file, symbol} of shown) symbolsHost.append(symbolButton(file, symbol));
  }
  document.addEventListener('keydown', event => {
    if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
    const tag = document.activeElement?.tagName || '';
    const typing = /^(input|textarea|select)$/i.test(tag);
    if (event.key === '/' && !typing) {
      event.preventDefault();
      search.focus(); search.select();
    } else if (event.key === 'Escape' && document.activeElement === search) {
      search.value = ''; renderSymbols(); search.blur();
    }
  });
  search.addEventListener('input', renderSymbols);
  exported.addEventListener('change', renderSymbols);
  renderGroups(); renderFiles(); renderSymbols();
})();
