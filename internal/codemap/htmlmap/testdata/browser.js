(() => {
  const result = document.createElement('output');
  result.id = 'result';
  document.body.append(result);
  function check(value, message) {
    if (!value) throw new Error(message);
  }
  try {
    const select = selector => document.querySelector(selector);
    const group = select('#groups button');
    const edge = select('path.edge');
    group.focus();
    group.click();
    check(document.activeElement === group, 'group lost keyboard focus');
    check(edge === select('path.edge') && edge.classList.contains('outgoing'), 'selection replaced the edge');
    const file = select('#files button');
    file.focus();
    file.click();
    check(document.activeElement === file, 'file lost keyboard focus');
    check(select('#search-status').textContent.includes('300 of 301'), 'file truncation was hidden');
    select('#symbols button:last-child').click();
    check(select('#search-status').textContent.includes('301 of 301'), 'last symbol was omitted');
    const last = select('#symbols button:last-child');
    check(document.activeElement === last, 'pagination lost focus');
    last.click();
    check(select('#details h4').textContent === 'Function301', 'wrong final symbol');
    select('#files button:last-child').click();
    check(!select('#details h4'), 'stale details after switching files');

    const search = select('#search');
    function query(value) {
      search.value = value;
      search.dispatchEvent(new Event('input'));
    }
    query('Function');
    select('#symbols button:last-child').click();
    const expanded = select('#symbols button:last-child');
    expanded.click();
    file.click();
    check(select('#symbols button:last-child') === expanded, 'file change collapsed global search');
    select('#groups button:last-child').click();
    check(select('#symbols button:last-child') === expanded, 'group change collapsed global search');
    check(select('#details h4')?.textContent === 'Function301', 'global selection lost');
    select('#files button').click();
    query('');
    check(!select('#details h4') && !select('#symbols button'), 'clearing search ignored the current file');
    query('Function2');
    select('#symbols button').click();
    query('Function2');
    check(select('#details h4'), 'lost details while the symbol was visible');
    query('no such symbol');
    check(!select('#details h4'), 'stale details after filtering');

    const frames = [];
    window.requestAnimationFrame = callback => frames.push(callback);
    window.dispatchEvent(new Event('resize'));
    window.dispatchEvent(new Event('resize'));
    check(frames.length === 1, 'resize was not coalesced');
    frames[0]();
    check(edge === select('path.edge') && edge.getAttribute('d'), 'resize replaced the edge');
    result.textContent = 'passed';
  } catch (error) {
    result.textContent = error.message;
  }
})();
