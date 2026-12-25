(() => {
  'use strict';
  const $ = (id) => document.getElementById(id);
  const fragment = location.hash.slice(1);
  let token = sessionStorage.getItem('yuriscraper-token') || '';
  if (fragment.startsWith('token=')) {
    token = fragment.slice(6);
    sessionStorage.setItem('yuriscraper-token', token);
    history.replaceState(null, '', location.pathname + location.search);
  }
  const states = {
    planning: '准备中',
    downloading: '下载中',
    backfilling: '补下载中',
    exporting: '导出中',
    completed: '已完成',
    partial: '部分完成',
    failed: '失败',
    canceled: '已取消',
  };
  const terminal = new Set(['completed', 'partial', 'failed', 'canceled']);
  const speedNames = ['slow', 'normal', 'fast', 'turbo', 'extreme'];
  let lastRequest;
  async function start(path, body) {
    await api(path, body);
    lastRequest = { path, body };
    notice('任务已开始，已缓存的章节会直接复用。');
    await poll();
  }
  let previousTask = '';
  let previousState = '';
  let libraryLoaded = false;
  let polling = false;

  function notice(message, error = false) {
    const box = $('notice');
    box.textContent = message;
    box.classList.toggle('error', error);
    box.hidden = !message;
  }
  async function api(path, body) {
    const options = { headers: { Authorization: `Bearer ${token}` }, cache: 'no-store' };
    if (body !== undefined) {
      options.method = 'POST';
      options.headers['Content-Type'] = 'application/json';
      options.body = JSON.stringify(body);
    }
    const response = await fetch(path, options);
    if (!response.ok) {
      let message = `请求失败（${response.status}）`;
      try {
        const data = await response.json();
        if (data.error) message = data.error;
      } catch (_) {
        /* Use HTTP status. */
      }
      throw new Error(message);
    }
    return response.json();
  }
  function node(tag, className, text) {
    const el = document.createElement(tag);
    if (className) el.className = className;
    if (text !== undefined) el.textContent = text;
    return el;
  }
  function action(label, handler) {
    const button = node('button', 'small-button', label);
    button.type = 'button';
    button.addEventListener('click', () => run(button, handler));
    return button;
  }
  async function run(button, fn) {
    button.disabled = true;
    try {
      await fn();
    } catch (error) {
      notice(error.message || '请求失败，请重试。', true);
    } finally {
      button.disabled = false;
    }
  }
  function renderStatus(status) {
    $('connection').textContent = '已连接';
    $('login-form').hidden = status.authenticated;
    $('signed-in').hidden = !status.authenticated;
    $('auth-badge').textContent = status.authenticated ? '已登录' : '未登录';
    $('verification').hidden = !status.verifying;
    const task = status.task || {};
    const state = task.state || '';
    const active = !!state;
    $('task-empty').hidden = active;
    $('task-active').hidden = !active;
    $('task-badge').textContent = states[state] || state || '待机中';
    if (active) {
      $('task-title').textContent = task.title || '当前任务';
      $('task-current').textContent = task.current || '';
      $('progress-text').textContent = `${task.completed || 0} / ${task.total || 0}`;
      $('progress-bar').max = Math.max(task.total || 0, 1);
      $('progress-bar').value = Math.min(task.completed || 0, task.total || 0);
      $('metric-failed').textContent = task.failed || 0;
      $('metric-cached').textContent = task.cached || 0;
      const details = [];
      if (task.workers) details.push(`${task.workers} 个并发`);
      if (task.requests_per_second) details.push(`${task.requests_per_second} 请求/秒`);
      if (status.format) details.push(String(status.format).toUpperCase());
      if (task.output_file) details.push(`输出：${task.output_file}`);
      if (task.failed_file) details.push(`失败记录：${task.failed_file}`);
      $('task-detail').textContent = details.join(' · ');
      $('task-error').textContent = task.error || '';
      $('task-error').hidden = !task.error;
      $('task-controls').hidden = terminal.has(state);
      $('retry-task').hidden = !lastRequest || !['failed', 'canceled'].includes(state);
      const speed = speedNames.indexOf(String(task.speed || '').toLowerCase());
      if (speed >= 0 && document.activeElement !== $('speed')) $('speed').value = String(speed + 1);
    }
    if (terminal.has(state) && (task.id !== previousTask || state !== previousState)) refreshLibrary();
    previousTask = task.id || '';
    previousState = state;
  }
  async function poll() {
    if (polling) return;
    polling = true;
    try {
      renderStatus(await api('/api/status'));
    } catch (error) {
      $('connection').textContent = '连接失败';
      notice(
        token ? `无法连接工作台：${error.message}` : '缺少会话令牌，请通过程序提供的链接打开工作台。',
        true,
      );
    } finally {
      polling = false;
    }
  }
  async function refreshLibrary() {
    try {
      const books = await api('/api/library');
      const list = $('library');
      list.replaceChildren();
      $('library-count').textContent = String(books.length).padStart(2, '0');
      if (!books.length) list.append(node('p', 'empty-library', '书库还是空的，下载的作品会出现在这里。'));
      for (const book of books) {
        const row = node('div', 'library-item');
        const main = node('div', 'item-main');
        main.append(node('div', 'item-title', book.title || '未命名作品'));
        const meta = [
          book.author,
          book.source,
          book.format && String(book.format).toUpperCase(),
          states[book.state] || book.state,
          Number.isFinite(book.chapters) ? `${book.chapters} 章` : '',
        ].filter(Boolean);
        main.append(node('div', 'item-meta', meta.join(' · ')));
        const actions = node('div', 'item-actions');
        if (!book.missing)
          actions.append(
            action('打开', async () => {
              await api('/api/open', { id: book.id });
              notice('已请求打开作品。');
            }),
          );
        if (book.retryable && (book.state === 'partial' || book.missing)) {
          actions.append(
            action(book.state === 'partial' ? '回填失败章节' : '重新下载', () =>
              start('/api/retry', { id: book.id }),
            ),
          );
        }
        row.append(main, actions);
        list.append(row);
      }
      libraryLoaded = true;
    } catch (error) {
      if (!libraryLoaded)
        $('library').replaceChildren(node('p', 'empty-library', `书库读取失败：${error.message}`));
      else notice(`书库读取失败：${error.message}`, true);
    }
  }
  $('search-form').addEventListener('submit', (event) => {
    event.preventDefault();
    const form = event.currentTarget;
    const source = form.elements.source.value;
    const query = form.elements.query.value.trim();
    if (!query) return;
    run(form.querySelector('button'), async () => {
      $('results').replaceChildren(node('p', 'empty-library', '正在搜索…'));
      try {
        const results = await api('/api/search', { source, query });
        const list = $('results');
        list.replaceChildren();
        if (!results.length) list.append(node('p', 'empty-library', '没有找到结果，试试其他关键词。'));
        for (const book of results) {
          const row = node('div', 'result');
          const main = node('div', 'item-main');
          main.append(node('div', 'item-title', book.title || '未命名作品'));
          main.append(
            node(
              'div',
              'item-meta',
              [book.author, book.status, book.chapter_count ? `${book.chapter_count} 章` : '']
                .filter(Boolean)
                .join(' · '),
            ),
          );
          const button = action('下载', () =>
            start('/api/download', { source, url: book.book_url, title: book.title }),
          );
          row.append(main, button);
          list.append(row);
        }
      } catch (error) {
        $('results').replaceChildren(node('p', 'empty-library', '搜索未完成，请重试。'));
        throw error;
      }
    });
  });
  const urlSource = $('url-source');
  function updateTitleRequirement() {
    $('url-title').setCustomValidity('');
    $('url-title').required = urlSource.value === 'yamibo';
  }
  urlSource.addEventListener('change', updateTitleRequirement);
  updateTitleRequirement();
  $('url-form').addEventListener('submit', (event) => {
    event.preventDefault();
    const form = event.currentTarget;
    const title = form.elements.title.value.trim();
    if (form.elements.source.value === 'yamibo' && !title) {
      $('url-title').setCustomValidity('请输入书名');
      $('url-title').reportValidity();
      return;
    }
    run(form.querySelector('button'), async () => {
      await start('/api/download', {
        source: form.elements.source.value,
        url: form.elements.url.value.trim(),
        title,
      });
    });
  });
  $('url-title').addEventListener('input', (event) => event.target.setCustomValidity(''));
  $('login-form').addEventListener('submit', (event) => {
    event.preventDefault();
    const form = event.currentTarget;
    const username = form.elements.username.value;
    const password = form.elements.password.value;
    form.elements.password.value = '';
    run(form.querySelector('button'), async () => {
      await api('/api/login', { username, password });
      form.elements.username.value = '';
      notice('百合会登录成功。');
      await poll();
    });
  });
  $('retry-task').addEventListener('click', (event) =>
    run(event.currentTarget, () => start(lastRequest.path, lastRequest.body)),
  );
  $('refresh-library').addEventListener('click', () => refreshLibrary());
  $('cancel').addEventListener('click', (event) =>
    run(event.currentTarget, async () => {
      await api('/api/cancel', {});
      notice('已请求取消任务。');
      await poll();
    }),
  );
  $('speed').addEventListener('change', (event) => {
    const select = event.currentTarget;
    run(select, async () => {
      await api('/api/speed', { level: Number(select.value) });
      await poll();
    });
  });
  poll();
  refreshLibrary();
  setInterval(poll, 1000);
})();
