(() => {
  const result = document.createElement('output');
  result.id = 'result';
  document.body.append(result);
  function check(value, message) {
    if (!value) throw new Error(message);
  }
  try {
    const select = selector => document.querySelector(selector);
    const frames = new Map();
    let frameID = 0;
    window.requestAnimationFrame = callback => { frames.set(++frameID, callback); return frameID; };
    window.cancelAnimationFrame = id => frames.delete(id);
    function flushFrames() {
      const callbacks = [...frames.values()];
      frames.clear();
      callbacks.forEach(callback => callback());
    }
    const exported = select('#exported');
    exported.checked = true;
    exported.dispatchEvent(new Event('change'));
    check(select('#search-status').textContent.includes('300 of 302'), 'exports without a file were not global');
    exported.checked = false;
    exported.dispatchEvent(new Event('change'));
    const group = select('#groups button');
    const [edge, loop] = document.querySelectorAll('path.edge');
    loop.style.transition = 'none';
    const mutations = new MutationObserver(() => {});
    mutations.observe(loop, { attributes: true });
    const announcement = select('#selection-status');
    group.focus();
    group.click();
    check(document.activeElement === group, 'group lost keyboard focus');
    check(edge === select('path.edge') && edge.classList.contains('outgoing'), 'selection replaced the edge');
    check(!mutations.takeRecords().length && getComputedStyle(loop).opacity === '0.15', 'unrelated edge was touched or not dimmed');
    const file = select('#files button');
    file.focus();
    file.click();
    check(document.activeElement === file, 'file lost keyboard focus');
    check(select('#search-status').textContent.includes('300 of 301'), 'file truncation was hidden');
    select('#symbols button:last-child').click();
    check(select('#search-status').textContent.includes('301 of 301'), 'last symbol was omitted');
    const last = select('#symbols button:last-child');
    check(document.activeElement === last, 'pagination lost focus');
    check(last.getAttribute('aria-controls') === 'details' && last.getAttribute('aria-pressed') === 'false', 'missing symbol state');
    const first = select('#symbols button');
    first.click();
    check(first.getAttribute('aria-pressed') === 'true', 'first symbol not pressed');
    last.click();
    check(first.getAttribute('aria-pressed') === 'false' && last.getAttribute('aria-pressed') === 'true', 'symbol selection did not move');
    check(announcement.getAttribute('role') === 'status' && announcement.textContent.includes('Function301'), 'missing selection announcement');
    check(select('#details h4').textContent === 'Function301', 'wrong final symbol');
    select('#files button:last-child').click();
    check(!select('#details h4'), 'stale details after switching files');
    check(last.getAttribute('aria-pressed') === 'false' && !announcement.textContent && !select('#symbols [aria-pressed="true"]'), 'selection did not reset');
    exported.checked = true;
    exported.dispatchEvent(new Event('change'));
    check(select('#search-status').textContent.includes('1 of 1'), 'selected file did not scope exports');
    exported.checked = false;
    exported.dispatchEvent(new Event('change'));

    const search = select('#search');
    function query(value) {
      search.value = value;
      search.dispatchEvent(new Event('input'));
      flushFrames();
    }
    query('Function');
    select('#symbols button:last-child').click();
    const expanded = select('#symbols button:last-child');
    expanded.click();
    file.click();
    check(select('#symbols button:last-child') === expanded, 'file change collapsed global search');
    group.nextElementSibling.click();
    check(edge.classList.contains('incoming') && !edge.classList.contains('outgoing'), 'edge direction did not reverse');
    check(loop === select('path.edge:last-child') && !mutations.takeRecords().length, 'group switch touched unrelated path');
    mutations.disconnect();
    select('#groups button:last-child').click();
    check(loop.classList.contains('outgoing') && !loop.classList.contains('incoming') && loop.getAttribute('marker-end') === 'url(#pan-arrow-out)', 'wrong self-edge direction');
    check(document.querySelectorAll('#neighbors li strong').length === 2, 'self-edge missing from neighbor lists');
    check(edge.getAttribute('marker-end') === 'url(#pan-arrow)' && !edge.classList.contains('incoming'), 'previous edge not reset');
    check(select('#symbols button:last-child') === expanded, 'group change collapsed global search');
    check(select('#details h4')?.textContent === 'Function301', 'global selection lost');
    select('#files button').click();
    query('');
    check(!select('#details h4') && !select('#symbols button'), 'clearing search ignored the current file');
    query('Function2');
    const retained = select('#symbols button');
    retained.focus();
    retained.click();
    query('Function2');
    check(select('#symbols button') === retained, 'unchanged symbol button was replaced');
    check(document.activeElement === retained, 'unchanged symbol lost focus');
    check(select('#details h4') && retained.getAttribute('aria-pressed') === 'true', 'lost visible symbol selection');
    search.value = 'Other';
    search.dispatchEvent(new Event('input'));
    search.value = 'Function2';
    search.dispatchEvent(new Event('input'));
    check(frames.size === 1, 'search input was not coalesced');
    check(select('#symbols button') === retained, 'search rendered before the frame');
    flushFrames();
    check(select('#symbols button') === retained, 'coalesced search did not use final value');
    query('no such symbol');
    check(!select('#details h4') && !announcement.textContent && retained.getAttribute('aria-pressed') === 'false', 'stale selection after filtering');

    window.dispatchEvent(new Event('resize'));
    window.dispatchEvent(new Event('resize'));
    check(frames.size === 1, 'resize was not coalesced');
    flushFrames();
    check(edge === select('path.edge') && edge.getAttribute('d'), 'resize replaced the edge');

    const groupButtons = [...document.querySelectorAll('#groups button')];
    groupButtons[0].focus();
    document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }));
    check(document.activeElement === groupButtons[1], 'ArrowDown did not move focus in groups');
    document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true, cancelable: true }));
    check(document.activeElement === groupButtons[0], 'ArrowUp did not move focus back in groups');

    query('OtherExport');
    select('#symbols button').click();
    const reveal = select('#details [data-action="reveal"]');
    check(Boolean(reveal), 'missing reveal action in details');
    reveal.click();
    check(select('#groups button').getAttribute('aria-pressed') === 'true', 'reveal did not select owning group');
    check(select('#files button:last-child').getAttribute('aria-pressed') === 'true', 'reveal did not select owning file');
    const copy = select('#details [data-action="copy"]');
    check(Boolean(copy), 'missing copy action in details');
    copy.click();
    check(copy.textContent === 'Copied' && announcement.textContent.includes('b.go:1'), 'copy action did not update status');

    const reset = select('#reset-view');
    check(reset && !reset.hidden, 'reset view should be visible while filtered');
    reset.click();
    check(reset.hidden, 'reset view did not hide after reset');
    check(!search.value && !exported.checked && !select('#details h4'), 'reset view did not clear filters and details');
    check(!select('#groups [aria-pressed="true"]') && !select('#files [aria-pressed="true"]'), 'reset view did not clear group/file selection');
    result.textContent = 'passed';
  } catch (error) {
    result.textContent = error.message;
  }
})();
