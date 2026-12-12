let stopped = false;
let notice = null;
let timer;
let request = null;
let failures = 0;

function showNotice(message) {
  if (!message) {
    notice?.remove();
    notice = null;
    return;
  }
  if (!notice) {
    notice = document.createElement('p');
    notice.setAttribute('role', 'status');
    document.body.prepend(notice);
  }
  if (notice.textContent !== message) notice.textContent = message;
}

function unavailable() {
  if (++failures === 2) showNotice('Live updates unavailable. This page may be out of date. Retrying…');
}

async function check() {
  request = new AbortController();
  const timeout = setTimeout(() => request.abort(), 5000);
  try {
    const response = await fetch(specURL || location.href, {
      method: 'HEAD', cache: 'no-store',
      headers: { 'If-None-Match': revision }, signal: request.signal
    });
    if (stopped) return;
    const etag = response.headers.get('ETag');
    if (response.ok && etag && etag !== revision) {
      stopped = true;
      if (specURL && location.pathname + location.search !== specURL) {
        location.replace(specURL + location.hash);
      } else {
        location.reload();
      }
      return;
    }
    if (response.status === 404) {
      showNotice('Source missing. Showing the last available page while waiting for it to return.');
    } else if (response.status === 304 || (response.ok && etag)) {
      const error = response.headers.get('Pan-Refresh-Error');
      showNotice(error ? 'Refresh failed. Showing the last available page. ' + decodeURIComponent(error) : '');
    } else {
      unavailable();
      return;
    }
    failures = 0;
  } catch (_) {
    if (!stopped) unavailable();
  } finally {
    clearTimeout(timeout);
    request = null;
    if (!stopped) timer = setTimeout(check, 1000);
  }
}
window.addEventListener('pagehide', () => {
  stopped = true;
  clearTimeout(timer);
  request?.abort();
});
window.addEventListener('pageshow', event => {
  if (event.persisted) {
    stopped = false;
    if (!request) timer = setTimeout(check, 1000);
  }
});
timer = setTimeout(check, 1000);
