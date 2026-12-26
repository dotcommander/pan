(() => {
  'use strict';
  const SYMBOL_PAGE_SIZE = 300;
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
  const detailsPrompt = detailsHost.firstElementChild;
  const selectionStatus = document.getElementById('selection-status');
  const neighborsHost = document.getElementById('neighbors');
  const neighborsPrompt = neighborsHost.firstElementChild;
  const search = document.getElementById('search');
  const exported = document.getElementById('exported');
  const resetView = document.getElementById('reset-view');
  const status = document.getElementById('search-status');
  const headings = {
    groups: document.getElementById('groups-heading'),
    files: document.getElementById('files-heading'),
    symbols: document.getElementById('symbols-heading'),
  };
  const overviewCount = document.getElementById('overview-count');
  let activeGroup = null, activeFile = null;
  let selectedSymbol = null;
  const groupButtons = new Map();
  const groupByFile = new Map();
  for (const node of nodes) {
    for (const path of node.file_paths || []) if (!groupByFile.has(path)) groupByFile.set(path, node);
  }
  const graphView = window.PanGraph.draw(graph, showNeighbors);
  if (overviewCount) overviewCount.textContent = String(nodes.length);

  function syncReset() {
    if (resetView) resetView.hidden = !(activeGroup || activeFile || selectedSymbol || search.value || exported.checked);
  }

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
  function showNeighbors(id, byID, { outgoing, incoming, omitted }) {
    const node = byID.get(id);
    neighborsHost.replaceChildren(text('h3', `${node.directory} · ${node.language}`));
    neighborsHost.append(text('p', `${(node.package_names || []).join(', ') || 'No recorded package name'} · ${(node.file_paths || []).length} selected files`));
    for (const [heading, matches, target] of [
      ['Imports in this map', outgoing, 'to'], ['Imported by in this map', incoming, 'from']
    ]) {
      neighborsHost.append(text('h4', heading));
      const sorted = matches.map(record => record.edge).sort((a, b) =>
        compare(byID.get(a[target]).directory, byID.get(b[target]).directory) ||
        compare(byID.get(a[target]).language, byID.get(b[target]).language));
      appendList(neighborsHost, sorted.map(edge => {
        const peer = byID.get(edge[target]);
        return evidenceItem(peer.directory, peer.language, edge.evidence_files);
      }), 'None observed among selected groups');
    }
    if (omitted.length) {
      omitted.sort((a, b) => compare(a.target_directory, b.target_directory));
      neighborsHost.append(text('h4', 'Resolved targets omitted by selection'));
      appendList(neighborsHost, omitted.map(item =>
        evidenceItem(item.target_directory, item.reason, item.evidence_files)), '');
    }
    chooseGroup(node);
  }
  function chooseGroup(node) {
    if (activeGroup === node) return;
    groupButtons.get(activeGroup?.id)?.setAttribute('aria-pressed', 'false');
    groupButtons.get(node.id).setAttribute('aria-pressed', 'true');
    activeGroup = node; activeFile = null;
    renderFiles();
    if (!search.value) renderSymbols();
    syncReset();
  }
  function renderGroups() {
    groupsHost.replaceChildren();
    setHeading(headings.groups, 'Groups', nodes.length);
    if (!nodes.length) groupsHost.append(text('p', 'No selected groups.'));
    for (const node of nodes) {
      const control = button(`${node.directory} · ${node.language}`, () => graphView.select(node.id), false);
      groupButtons.set(node.id, control);
      groupsHost.append(control);
    }
  }
  function selectFilePath(path) {
    if (activeFile?.path === path) return;
    filesHost.querySelector('[aria-pressed="true"]')?.setAttribute('aria-pressed', 'false');
    for (const control of filesHost.querySelectorAll('button')) {
      if (control.textContent === path) {
        control.setAttribute('aria-pressed', 'true');
        break;
      }
    }
    activeFile = byPath.get(path) || null;
    if (!search.value) renderSymbols();
    syncReset();
  }
  function renderFiles() {
    filesHost.replaceChildren();
    if (!activeGroup) { setHeading(headings.files, 'Files', null); filesHost.append(text('p', 'Select a group.')); return; }
    const paths = (activeGroup.file_paths || []).filter(path => byPath.has(path)).sort(compare);
    setHeading(headings.files, 'Files', paths.length);
    if (!paths.length) filesHost.append(text('p', 'No selected files in this group.'));
    for (const path of paths) {
      const control = button(path, () => selectFilePath(path), false);
      filesHost.append(control);
    }
  }
  function entries() {
    const found = [];
    for (const file of files) for (const symbol of file.symbols || []) found.push({
      file, symbol, searchFields: [symbol.name, symbol.receiver, symbol.signature, file.path]
        .map(value => (value || '').toLowerCase()),
    });
    return found.sort((a, b) => compare(a.file.path, b.file.path) ||
      (a.symbol.line || 0) - (b.symbol.line || 0) ||
      compare(a.symbol.kind, b.symbol.kind) || compare(a.symbol.name, b.symbol.name));
  }
  const allSymbols = entries();
  function showDetails(file, symbol) {
    if (selectedSymbol === symbol) return;
    visibleButtons.get(selectedSymbol)?.setAttribute('aria-pressed', 'false');
    selectedSymbol = symbol;
    if (!symbol) {
      detailsHost.replaceChildren(detailsPrompt);
      selectionStatus.textContent = '';
      syncReset();
      return;
    }
    visibleButtons.get(symbol).setAttribute('aria-pressed', 'true');
    selectionStatus.textContent = `Selected ${symbol.name}, ${file.path}:${symbol.line || '?'}.`;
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
    const actions = document.createElement('div');
    actions.className = 'detail-actions';
    const ownerNode = groupByFile.get(file.path);
    if (ownerNode) {
      const reveal = text('button', 'Reveal in group');
      reveal.type = 'button';
      reveal.className = 'detail-action';
      reveal.dataset.action = 'reveal';
      reveal.addEventListener('click', () => {
        graphView.select(ownerNode.id);
        selectFilePath(file.path);
        filesHost.querySelector('[aria-pressed="true"]')?.focus();
      });
      actions.append(reveal);
    }
    const copy = text('button', 'Copy path:line');
    copy.type = 'button';
    copy.className = 'detail-action';
    copy.dataset.action = 'copy';
    copy.addEventListener('click', () => {
      const loc = `${file.path}:${symbol.line || 1}`;
      navigator.clipboard?.writeText?.(loc).catch(() => {});
      copy.textContent = 'Copied';
      selectionStatus.textContent = `Copied ${loc}.`;
    });
    actions.append(copy);
    detailsHost.append(actions);
    syncReset();
  }
  function symbolButton(file, symbol) {
    const element = button('', () => showDetails(file, symbol), false);
    element.setAttribute('aria-controls', 'details');
    const name = text('span', symbol.name); name.className = 'sym-name';
    const meta = document.createElement('span'); meta.className = 'sym-meta';
    const kind = text('span', symbol.kind); kind.className = 'badge';
    const loc = text('span', `${file.path}:${symbol.line || '?'}`); loc.className = 'sym-loc';
    meta.append(kind, loc);
    element.append(name, meta);
    return element;
  }
  let visibleButtons = new Map();
  let pendingRender = null;
  function renderSymbols() {
    if (pendingRender !== null) {
      cancelAnimationFrame(pendingRender);
      pendingRender = null;
    }
    const query = search.value.toLowerCase();
    const searching = query.length > 0;
    const matches = allSymbols.filter(({file, symbol, searchFields}) => {
      if (exported.checked && !symbol.exported) return false;
      if (searching) return searchFields.some(value => value.includes(query));
      return activeFile ? activeFile.path === file.path : exported.checked;
    });
    setHeading(headings.symbols, 'Symbols', matches.length);
    const firstPage = matches.slice(0, SYMBOL_PAGE_SIZE);
    if (selectedSymbol && !firstPage.some(entry => entry.symbol === selectedSymbol)) {
      showDetails(null, null);
    }
    let shown = 0;
    const more = text('button', 'Show more symbols');
    more.type = 'button';
    more.addEventListener('click', () => appendPage(matches.slice(shown, shown + SYMBOL_PAGE_SIZE)));
    function appendPage(page) {
      const controls = page.map(({file, symbol}) => {
        const control = visibleButtons.get(symbol) || symbolButton(file, symbol);
        if (shown) visibleButtons.set(symbol, control);
        return control;
      });
      if (!shown) {
        const keep = new Set(controls);
        for (const child of [...symbolsHost.children]) if (!keep.has(child)) child.remove();
        visibleButtons = new Map(page.map(({symbol}, index) => [symbol, controls[index]]));
      }
      let cursor = shown ? more : symbolsHost.firstElementChild;
      for (const control of controls) {
        if (control === cursor) cursor = cursor.nextElementSibling;
        else symbolsHost.insertBefore(control, cursor);
      }
      if (!matches.length) symbolsHost.append(text('p', 'No matching embedded symbols in this view.'));
      const continuing = shown > 0;
      shown += controls.length;
      if (shown < matches.length) symbolsHost.append(more);
      else more.remove();
      if (continuing) controls[0].focus();
      status.textContent = activeFile || searching || exported.checked
        ? `${shown} of ${matches.length} ${searching || exported.checked ? 'matching embedded symbols' : 'embedded symbols in selected file'}.`
        : 'Select a file or search all embedded symbols.';
    }
    appendPage(firstPage);
    syncReset();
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
    } else if (!typing && (event.key === 'ArrowDown' || event.key === 'ArrowUp' || event.key === 'Home' || event.key === 'End')) {
      const parent = document.activeElement?.parentElement;
      if (parent === groupsHost || parent === filesHost || parent === symbolsHost) {
        const items = [...parent.querySelectorAll('button')];
        const idx = items.indexOf(document.activeElement);
        if (idx !== -1 && items.length > 0) {
          event.preventDefault();
          const next = event.key === 'Home' ? 0
            : event.key === 'End' ? items.length - 1
            : event.key === 'ArrowDown' ? (idx + 1) % items.length
            : (idx - 1 + items.length) % items.length;
          items[next].focus();
        }
      }
    }
  });
  resetView?.addEventListener('click', () => {
    search.value = '';
    exported.checked = false;
    graphView.clear();
    groupButtons.get(activeGroup?.id)?.setAttribute('aria-pressed', 'false');
    activeGroup = null;
    activeFile = null;
    if (neighborsPrompt) neighborsHost.replaceChildren(neighborsPrompt);
    showDetails(null, null);
    renderFiles();
    renderSymbols();
    syncReset();
  });
  search.addEventListener('input', () => {
    if (pendingRender === null) pendingRender = requestAnimationFrame(() => {
      pendingRender = null;
      renderSymbols();
    });
  });
  exported.addEventListener('change', renderSymbols);
  renderGroups(); renderFiles(); renderSymbols();
})();
