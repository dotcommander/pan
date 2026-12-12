// Drive the page's own polling loop without a network connection or real delays.
(() => {
  const timers = new Map();
  let sequence = 0;
  window.setTimeout = callback => { timers.set(++sequence, callback); return sequence; };
  window.clearTimeout = id => timers.delete(id);

  async function poll(status, expected, error = '') {
    if (timers.size !== 1) throw Error('expected one pending poll');
    const [[id, check]] = timers;
    timers.delete(id);
    window.fetch = async () => {
      if (!status) throw TypeError('offline');
      return new Response(null, {status, headers: {'Pan-Refresh-Error': encodeURIComponent(error)}});
    };
    await check();
    const notice = document.querySelector('[role="status"]');
    if (expected ? !notice?.textContent.includes(expected) : notice) {
      throw Error(`after ${status}: expected ${expected || 'no notice'}, got ${notice?.textContent}`);
    }
  }

  document.addEventListener('DOMContentLoaded', async () => {
    const result = document.querySelector('output');
    try {
      await poll(0, '');
      await poll(0, 'Live updates unavailable');
      await poll(304, '');
      await poll(503, '');
      await poll(503, 'Live updates unavailable');
      await poll(404, 'Source missing');
      await poll(304, 'new.yaml: invalid', 'new.yaml: invalid');
      await poll(304, '');
      window.dispatchEvent(new Event('pagehide'));
      if (timers.size) throw Error('pending poll after pagehide');
      result.textContent = 'passed';
    } catch (error) {
      result.textContent = error.message;
    }
  });
})();
