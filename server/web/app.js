// golaunch web UI — plain JavaScript, no build step. Everything is rendered with h() so text is never
// parsed as HTML.
'use strict';

const app = document.getElementById('app');
const nav = document.getElementById('nav');
let me = null;          // { user, github_enabled, has_github, version }
let cleanups = [];      // timers and streams to stop when the page changes

// ---------- helpers ----------

function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (v === true) el.setAttribute(k, '');
    else el.setAttribute(k, v);
  }
  for (const c of children.flat(Infinity)) {
    if (c === undefined || c === null || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return el;
}

function link(href, attrs, ...children) {
  return h('a', { href, 'data-link': true, ...attrs }, ...children);
}

class ApiError extends Error {
  constructor(status, message) { super(message); this.status = status; }
}

async function api(method, path, body) {
  const opts = { method, headers: {}, credentials: 'same-origin' };
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  if (res.status === 204) return null;
  const data = await res.json().catch(() => null);
  if (!res.ok) {
    if (res.status === 401 && !location.pathname.startsWith('/login')) go('/login');
    throw new ApiError(res.status, (data && data.error) || res.statusText);
  }
  return data;
}

function toast(msg, isError) {
  const el = document.getElementById('toast');
  el.textContent = msg;
  el.className = 'toast' + (isError ? ' error' : '');
  el.hidden = false;
  clearTimeout(toast.t);
  toast.t = setTimeout(() => { el.hidden = true; }, 3500);
}

function onError(err) { toast(err.message || String(err), true); }

function ago(unix) {
  if (!unix) return '';
  const s = Math.max(0, Math.floor(Date.now() / 1000 - unix));
  if (s < 60) return 'just now';
  if (s < 3600) return Math.floor(s / 60) + 'm ago';
  if (s < 86400) return Math.floor(s / 3600) + 'h ago';
  return Math.floor(s / 86400) + 'd ago';
}

function duration(start, end) {
  if (!start) return '';
  const s = Math.max(0, (end || Math.floor(Date.now() / 1000)) - start);
  if (s < 60) return s + 's';
  if (s < 3600) return Math.floor(s / 60) + 'm ' + (s % 60) + 's';
  return Math.floor(s / 3600) + 'h ' + Math.floor((s % 3600) / 60) + 'm';
}

function statusEl(status) {
  return h('span', { class: 'status s-' + status }, h('span', { class: 'dot' }), status);
}

function dot(status) { return h('span', { class: 'dot s-' + status, title: status }); }

function avatar(url, cls) {
  return url ? h('img', { class: 'avatar ' + (cls || ''), src: url, alt: '' }) : null;
}

function short(sha) { return sha ? sha.slice(0, 7) : ''; }

function every(ms, fn) {
  const id = setInterval(fn, ms);
  cleanups.push(() => clearInterval(id));
}

function render(...nodes) { app.replaceChildren(...nodes); }

function repoPath(full) { return '/repos/' + full; }

function apiRepo(full) { return '/api/repos/' + full; }

// ---------- router ----------

const routes = [
  [/^\/login$/, pageLogin],
  [/^\/$/, pageRepos],
  [/^\/add$/, pageAdd],
  [/^\/settings$/, pageSettings],
  [/^\/repos\/([^/]+\/[^/]+)$/, pageBuilds],
  [/^\/repos\/([^/]+\/[^/]+)\/builds\/(\d+)$/, pageBuild],
  [/^\/repos\/([^/]+\/[^/]+)\/secrets$/, pageSecrets],
  [/^\/repos\/([^/]+\/[^/]+)\/settings$/, pageRepoSettings],
  [/^\/repos\/([^/]+\/[^/]+)\/environments$/, pageEnvironments],
  [/^\/repos\/([^/]+\/[^/]+)\/environments\/([a-z0-9_-]+)$/, pageEnvironment],
];

function go(path) {
  if (path !== location.pathname + location.search) history.pushState(null, '', path);
  route();
}

async function route() {
  cleanups.forEach((fn) => fn());
  cleanups = [];
  const path = location.pathname.replace(/\/+$/, '') || '/';
  if (path !== '/login' && !me) {
    try { me = await api('GET', '/api/user'); } catch { return go('/login'); }
  }
  renderNav();
  for (const [re, page] of routes) {
    const m = path.match(re);
    if (m) {
      try { await page(...m.slice(1)); } catch (err) {
        render(h('div', { class: 'panel panel-pad' }, h('h2', {}, 'Something went wrong'), h('p', { class: 'muted' }, err.message)));
      }
      window.scrollTo(0, 0);
      return;
    }
  }
  render(h('div', { class: 'empty' }, 'Page not found. ', link('/', {}, 'Go home')));
}

document.addEventListener('click', (e) => {
  const a = e.target.closest('a[data-link]');
  if (!a || e.metaKey || e.ctrlKey || e.shiftKey || a.target === '_blank') return;
  e.preventDefault();
  go(a.getAttribute('href'));
});
window.addEventListener('popstate', route);
document.addEventListener('DOMContentLoaded', route);

function renderNav() {
  if (!me) { nav.replaceChildren(); return; }
  const u = me.user;
  nav.replaceChildren(
    link('/', { class: 'hide-sm' }, 'Repositories'),
    link('/settings', {}, avatar(u.avatar_url, 'small'), ' ', u.login),
    h('button', {
      class: 'link', onclick: async () => {
        await api('POST', '/logout').catch(() => {});
        me = null;
        go('/login');
      },
    }, 'Log out'),
  );
}

// ---------- pages ----------

async function pageLogin() {
  me = null;
  renderNav();
  const info = await api('GET', '/api/info');
  const err = new URLSearchParams(location.search).get('error');
  const input = h('input', { type: 'password', placeholder: 'Admin or personal token', class: 'full', autocomplete: 'off' });
  const form = h('form', {
    class: 'stack', onsubmit: async (e) => {
      e.preventDefault();
      try {
        await api('POST', '/login/token', { token: input.value });
        me = null;
        go('/');
      } catch (ex) { onError(ex); }
    },
  }, h('label', { class: 'field' }, h('span', {}, 'Log in with a token'), input),
  h('button', { class: 'full', type: 'submit' }, 'Log in with token'));

  render(h('div', { class: 'login' },
    h('h1', {}, 'Welcome to golaunch'),
    h('p', { class: 'muted' }, 'Open source CI/CD for small teams'),
    h('div', { class: 'panel panel-pad' },
      err ? h('div', { class: 'error-box' }, err) : null,
      info.github_enabled ? [
        h('a', { class: 'btn primary full center', href: '/login/github' }, 'Log in with GitHub'),
        h('div', { class: 'divider' }, 'or'),
      ] : null,
      form,
    ),
    h('p', { class: 'muted small' }, 'v' + info.version),
  ));
}

async function pageRepos() {
  const draw = async () => {
    const repos = await api('GET', '/api/repos');
    const list = repos.length === 0
      ? h('div', { class: 'empty' }, 'No repositories yet. ', link('/add', {}, 'Add your first one'), '.')
      : h('ul', { class: 'list' }, repos.map((r) => {
        const b = r.last_build;
        return h('li', {}, link(repoPath(r.full_name), { class: 'list-item' },
          dot(b ? b.status : 'skipped'),
          h('div', { class: 'list-main' },
            h('div', { class: 'list-title' }, r.full_name),
            h('div', { class: 'list-sub' }, b
              ? `#${b.number} · ${b.message || b.event} · ${b.branch || b.event} · ${ago(b.created_at)}`
              : 'No builds yet')),
          r.private ? h('span', { class: 'badge' }, 'private') : null,
          r.forge === 'git' ? h('span', { class: 'badge' }, 'git') : null,
        ));
      }));
    render(
      h('div', { class: 'page-head' }, h('h1', {}, 'Repositories'), link('/add', { class: 'btn primary' }, 'Add repository')),
      h('div', { class: 'panel' }, list),
    );
  };
  await draw();
  every(5000, () => draw().catch(() => {}));
}

async function pageAdd() {
  const parts = [h('div', { class: 'page-head' }, h('div', {}, h('div', { class: 'crumbs' }, link('/', {}, 'Repositories')), h('h1', {}, 'Add a repository')))];

  if (me.github_enabled && me.has_github) {
    const box = h('div', { class: 'panel' }, h('div', { class: 'empty' }, 'Loading your GitHub repositories…'));
    const filter = h('input', { placeholder: 'Filter…' });
    parts.push(h('div', { class: 'stack' },
      h('div', { class: 'row' }, h('h2', {}, 'From GitHub'), h('span', { class: 'spacer' }), filter),
      box));
    let all = [];
    const drawList = () => {
      const q = filter.value.toLowerCase();
      const shown = all.filter((r) => r.full_name.toLowerCase().includes(q));
      box.replaceChildren(shown.length === 0 ? h('div', { class: 'empty' }, 'No repositories match.') : h('ul', { class: 'list' }, shown.map((r) => {
        let action;
        if (r.active) action = link(repoPath(r.full_name), { class: 'btn' }, 'Open');
        else if (!r.admin) action = h('span', { class: 'muted small' }, 'Needs admin rights');
        else action = h('button', {
          class: 'primary', onclick: async (e) => {
            e.target.disabled = true;
            try {
              await api('POST', '/api/repos', { full_name: r.full_name });
              toast(r.full_name + ' activated');
              go(repoPath(r.full_name));
            } catch (ex) { onError(ex); e.target.disabled = false; }
          },
        }, 'Activate');
        return h('li', {}, h('div', { class: 'list-item' },
          h('div', { class: 'list-main' }, h('div', { class: 'list-title' }, r.full_name)),
          r.private ? h('span', { class: 'badge' }, 'private') : null, action));
      })));
    };
    filter.addEventListener('input', drawList);
    api('GET', '/api/github/repos').then((list) => { all = list; drawList(); })
      .catch((err) => box.replaceChildren(h('div', { class: 'empty' }, err.message)));
  } else if (me.github_enabled) {
    parts.push(h('div', { class: 'panel panel-pad' }, h('p', {}, 'Log in with GitHub to activate your GitHub repositories.'),
      h('a', { class: 'btn primary', href: '/login/github' }, 'Log in with GitHub')));
  }

  if (me.user.admin) {
    const name = h('input', { placeholder: 'team/app', required: true });
    const url = h('input', { placeholder: 'https://git.example.com/team/app.git', required: true, size: 40 });
    const branch = h('input', { placeholder: 'main', size: 10 });
    parts.push(h('div', { class: 'panel panel-pad' },
      h('h2', {}, 'Any git repository'),
      h('p', { class: 'muted small' }, 'No webhook is created; start builds from here, the CLI or the API.'),
      h('form', {
        class: 'inline', onsubmit: async (e) => {
          e.preventDefault();
          try {
            await api('POST', '/api/repos', { full_name: name.value.trim(), clone_url: url.value.trim(), default_branch: branch.value.trim() });
            go(repoPath(name.value.trim()));
          } catch (ex) { onError(ex); }
        },
      },
      h('label', { class: 'field' }, h('span', {}, 'Name'), name),
      h('label', { class: 'field' }, h('span', {}, 'Clone URL'), url),
      h('label', { class: 'field' }, h('span', {}, 'Default branch'), branch),
      h('button', { class: 'primary', type: 'submit' }, 'Add'))));
  }
  render(h('div', { class: 'stack' }, parts));
}

async function repoHeader(full, active) {
  const data = await api('GET', apiRepo(full));
  const r = data.repo;
  const tabs = [['Builds', repoPath(full), 'builds'], ['Environments', repoPath(full) + '/environments', 'environments']];
  if (data.can_manage) {
    tabs.push(['Secrets', repoPath(full) + '/secrets', 'secrets']);
    tabs.push(['Settings', repoPath(full) + '/settings', 'settings']);
  }
  return {
    data,
    head: h('div', {},
      h('div', { class: 'page-head' },
        h('div', {}, h('div', { class: 'crumbs' }, link('/', {}, 'Repositories')),
          h('h1', {}, r.full_name, ' ', r.trusted ? h('span', { class: 'badge' }, 'trusted') : null)),
        r.html_url ? h('a', { class: 'btn', href: r.html_url, target: '_blank', rel: 'noopener' }, 'View on GitHub') : null),
      h('nav', { class: 'tabs' }, tabs.map(([label, href, key]) => link(href, { class: key === active ? 'active' : '' }, label)))),
  };
}

async function pageBuilds(full) {
  const { data, head } = await repoHeader(full, 'builds');
  const branch = h('input', { placeholder: data.repo.default_branch, size: 14 });
  const runForm = h('form', {
    class: 'inline', onsubmit: async (e) => {
      e.preventDefault();
      try {
        const b = await api('POST', apiRepo(full) + '/builds', { branch: branch.value.trim() });
        go(repoPath(full) + '/builds/' + b.number);
      } catch (ex) { onError(ex); }
    },
  }, branch, h('button', { class: 'primary', type: 'submit' }, 'Run build'));

  const box = h('div', { class: 'panel' });
  let page = 1;
  const more = h('button', { onclick: () => { page++; draw(); } }, 'Older builds');
  const draw = async () => {
    const builds = await api('GET', `${apiRepo(full)}/builds?page=${page}`);
    more.classList.toggle('hidden', builds.length < 25);
    box.replaceChildren(builds.length === 0
      ? h('div', { class: 'empty' }, 'No builds yet. Push a commit or press “Run build”.')
      : h('ul', { class: 'list' }, builds.map((b) => h('li', {}, link(`${repoPath(full)}/builds/${b.number}`, { class: 'list-item' },
        dot(b.status),
        h('div', { class: 'list-main' },
          h('div', { class: 'list-title' }, `#${b.number} `, b.deploy_to ? h('span', { class: 'badge deploy' }, '→ ' + b.deploy_to) : null, ' ', b.message || '(no message)'),
          h('div', { class: 'list-sub' },
            [b.event === 'pull_request' ? `PR #${b.pr_number}` : b.event, b.branch, short(b.commit), b.author].filter(Boolean).join(' · '))),
        h('div', { class: 'small muted' }, b.started_at ? duration(b.started_at, b.finished_at) : '', h('br'), ago(b.created_at)),
      )))));
  };
  render(head, h('div', { class: 'row' }, h('span', { class: 'spacer' }), runForm), h('div', { class: 'stack' }, box, h('div', { class: 'center' }, more)));
  await draw();
  every(4000, () => draw().catch(() => {}));
}

// ANSI colour codes → spans. Unknown codes are dropped.
function ansiLine(text) {
  const out = [];
  const re = /\x1b\[([0-9;]*)m/g;
  let classes = [];
  let last = 0;
  let m;
  const push = (s) => { if (s) out.push(classes.length ? h('span', { class: classes.join(' ') }, s) : s); };
  while ((m = re.exec(text))) {
    push(text.slice(last, m.index));
    last = re.lastIndex;
    for (const code of (m[1] || '0').split(';').map(Number)) {
      if (code === 0) classes = [];
      else if (code === 1) classes.push('a-bold');
      else if (code === 2) classes.push('a-dim');
      else if (code === 3) classes.push('a-italic');
      else if (code === 4) classes.push('a-underline');
      else if ((code >= 30 && code <= 37) || (code >= 90 && code <= 97)) {
        classes = classes.filter((c) => !/^a-\d+$/.test(c));
        classes.push('a-' + code);
      } else if (code === 39) classes = classes.filter((c) => !/^a-\d+$/.test(c));
    }
  }
  push(text.slice(last));
  // Drop any other escape sequences (cursor movement etc.).
  return out.map((p) => (typeof p === 'string' ? p.replace(/\x1b\[[0-9;?]*[A-Za-z]/g, '') : p));
}

async function pageBuild(full, number) {
  const base = `${apiRepo(full)}/builds/${number}`;
  const { head } = await repoHeader(full, 'builds');
  const state = { build: null, steps: [], logs: {}, selected: null, userPicked: false };

  const headBox = h('div', { class: 'panel build-head' });
  const stepsBox = h('div', { class: 'panel steps' });
  const logTitle = h('strong', {}, '');
  const logInfo = h('span', {});
  const logBody = h('pre', { class: 'log-body' });
  const logBox = h('div', { class: 'log' }, h('div', { class: 'log-head' }, logTitle, h('span', { class: 'spacer' }), logInfo), logBody);

  render(head, headBox, h('div', { class: 'build-body' }, stepsBox, logBox));

  const drawHead = () => {
    const b = state.build;
    const actions = [];
    if (b.status === 'success' && !b.deploy_to) actions.push(deployControl(full, b.number));
    if (b.status === 'pending' || b.status === 'running' || b.status === 'blocked') {
      actions.push(h('button', {
        class: 'danger', disabled: b.cancel_requested, onclick: () => api('POST', base + '/cancel').catch(onError),
      }, b.cancel_requested ? 'Cancelling…' : 'Cancel'));
    } else {
      actions.push(h('button', {
        onclick: async () => {
          try {
            const nb = await api('POST', base + '/restart');
            go(`${repoPath(full)}/builds/${nb.number}`);
          } catch (ex) { onError(ex); }
        },
      }, 'Restart'));
    }
    let event = b.event === 'pull_request' ? `PR #${b.pr_number} (${b.pr_source_branch} → ${b.branch})` : b.event;
    if (b.deploy_to) event = `${b.deploy_kind || 'deploy'} → ${b.deploy_to}`;
    headBox.replaceChildren(
      h('div', { class: 'row' }, statusEl(b.status), h('span', { class: 'muted' }, `Build #${b.number}`), h('span', { class: 'spacer' }), actions),
      h('p', { class: 'build-title' }, b.message || '(no message)'),
      h('div', { class: 'meta' },
        b.author ? h('span', {}, avatar(b.author_avatar, 'small'), b.author) : null,
        h('span', {}, event),
        b.branch ? h('span', {}, '⎇ ', b.branch) : null,
        b.commit ? (b.link ? h('a', { href: b.link, target: '_blank', rel: 'noopener', class: 'mono' }, short(b.commit)) : h('span', { class: 'mono' }, short(b.commit))) : null,
        b.started_at ? h('span', {}, '⏱ ', duration(b.started_at, b.finished_at)) : h('span', {}, 'queued ' + ago(b.created_at)),
        b.runner ? h('span', {}, 'on ', b.runner) : null,
        b.fork ? h('span', { class: 'badge' }, 'fork: no secrets') : null),
      b.approved_by ? h('div', { class: 'meta' }, h('span', {}, '✔ approved by ', b.approved_by, ' ', ago(b.approved_at))) : null,
      b.status === 'blocked' ? h('div', { class: 'approval-box' },
        h('div', {}, h('strong', {}, `Waiting for approval to deploy to ${b.deploy_to}`), h('div', { class: 'small muted' }, `Started by ${b.created_by}. It runs once someone allowed to approve says yes.`)),
        h('span', { class: 'spacer' }),
        h('button', { class: 'primary', onclick: () => decide('approve') }, 'Approve'),
        h('button', { class: 'danger', onclick: () => decide('decline') }, 'Decline')) : null,
      b.error ? h('div', { class: 'error-box' }, b.error) : null,
    );
  };
  const decide = async (action) => {
    try { await api('POST', `${base}/${action}`); toast(action === 'approve' ? 'Approved' : 'Declined'); } catch (ex) { onError(ex); }
  };

  const pickDefault = () => {
    if (state.userPicked) return;
    const s = state.steps;
    const running = s.find((x) => x.status === 'running');
    const failed = s.find((x) => x.status === 'failure' || x.status === 'error');
    const lastDone = [...s].reverse().find((x) => x.status !== 'pending' && x.status !== 'skipped');
    const pick = running || failed || lastDone || s[0];
    if (pick && pick.num !== state.selected) { state.selected = pick.num; drawLog(); }
  };

  const drawSteps = () => {
    if (state.steps.length === 0) {
      stepsBox.replaceChildren(h('div', { class: 'empty small' }, state.build.status === 'pending' ? 'Waiting for a runner…' : 'No steps'));
      return;
    }
    stepsBox.replaceChildren(...state.steps.map((s) => h('button', {
      class: 'step' + (s.num === state.selected ? ' selected' : ''),
      onclick: () => { state.selected = s.num; state.userPicked = true; drawSteps(); drawLog(); },
      title: s.note || '',
    }, dot(s.status), h('span', { class: 'step-name' }, s.name, s.environment ? h('span', { class: 'env-tag' }, s.environment) : null), h('span', { class: 'step-time' }, s.started_at ? duration(s.started_at, s.finished_at) : ''))));
  };

  const lineEl = (l) => h('div', { class: 'log-line' }, h('span', { class: 'log-num' }, l.line),
    h('span', { class: l.text.startsWith('+ ') ? 'log-cmd' : '' }, ansiLine(l.text)));

  const drawLog = () => {
    const s = state.steps.find((x) => x.num === state.selected);
    logTitle.textContent = s ? s.name : '';
    logInfo.textContent = s ? [s.image, s.status, s.exit_code ? 'exit ' + s.exit_code : ''].filter(Boolean).join(' · ') : '';
    const lines = state.logs[state.selected] || [];
    const empty = s && s.status === 'skipped' ? 'Skipped' + (s.note ? ': ' + s.note : '.') : 'No output yet.';
    logBody.replaceChildren(...(lines.length ? lines.map(lineEl) : [h('div', { class: 'log-empty' }, empty)]));
    logBody.scrollTop = logBody.scrollHeight;
  };

  const es = new EventSource(base + '/stream');
  cleanups.push(() => es.close());
  es.addEventListener('reset', () => { state.logs = {}; });
  es.addEventListener('build', (e) => {
    const d = JSON.parse(e.data);
    state.build = d.build;
    state.steps = d.steps;
    drawHead();
    pickDefault();
    drawSteps();
    drawLog();
  });
  es.addEventListener('logs', (e) => {
    const lines = JSON.parse(e.data);
    const atBottom = logBody.scrollHeight - logBody.scrollTop - logBody.clientHeight < 40;
    let touched = false;
    for (const l of lines) {
      (state.logs[l.step] ||= []).push(l);
      if (l.step === state.selected) {
        if (logBody.firstChild && logBody.firstChild.classList && logBody.firstChild.classList.contains('log-empty')) logBody.replaceChildren();
        logBody.append(lineEl(l));
        touched = true;
      }
    }
    if (touched && atBottom) logBody.scrollTop = logBody.scrollHeight;
  });
  // Keep the timers moving while the build runs.
  every(1000, () => {
    if (state.build && !['pending', 'running'].includes(state.build.status)) return;
    if (state.build) { drawHead(); drawSteps(); }
  });
}

async function pageSecrets(full) {
  const { head } = await repoHeader(full, 'secrets');
  const box = h('div', { class: 'panel' });
  const name = h('input', { placeholder: 'DOCKER_PASSWORD', required: true, pattern: '[A-Za-z_][A-Za-z0-9_]*' });
  const value = h('input', { type: 'password', placeholder: 'value', required: true, autocomplete: 'off' });
  const draw = async () => {
    const list = await api('GET', apiRepo(full) + '/secrets');
    box.replaceChildren(list.length === 0 ? h('div', { class: 'empty' }, 'No secrets yet.') : h('table', { class: 'table' },
      h('tr', {}, h('th', {}, 'Name'), h('th', {}, 'Updated'), h('th', {})),
      list.map((s) => h('tr', {}, h('td', { class: 'mono' }, s.name), h('td', { class: 'muted' }, ago(s.updated_at)),
        h('td', {}, h('button', {
          class: 'danger', onclick: async () => {
            if (!confirm(`Delete secret ${s.name}?`)) return;
            try { await api('DELETE', `${apiRepo(full)}/secrets/${s.name}`); draw(); } catch (ex) { onError(ex); }
          },
        }, 'Delete'))))));
  };
  render(head, h('div', { class: 'stack' },
    h('div', { class: 'panel panel-pad' },
      h('h2', {}, 'Add or replace a secret'),
      h('p', { class: 'muted small' }, 'Values are encrypted, hidden in logs, and never given to pull requests from forks. A step only gets the secrets it lists under ', h('code', {}, 'secrets:'), '.'),
      h('form', {
        class: 'inline', onsubmit: async (e) => {
          e.preventDefault();
          try {
            await api('PUT', `${apiRepo(full)}/secrets/${name.value.trim()}`, { value: value.value });
            toast('Saved ' + name.value.trim());
            name.value = ''; value.value = '';
            draw();
          } catch (ex) { onError(ex); }
        },
      }, h('label', { class: 'field' }, h('span', {}, 'Name'), name), h('label', { class: 'field' }, h('span', {}, 'Value'), value),
      h('button', { class: 'primary', type: 'submit' }, 'Save'))),
    box));
  await draw();
}

async function pageRepoSettings(full) {
  const { data, head } = await repoHeader(full, 'settings');
  const r = data.repo;
  const timeout = h('input', { type: 'number', min: 1, max: 1440, value: r.timeout_minutes, size: 6 });
  const branch = h('input', { value: r.default_branch, size: 14 });
  const trusted = h('input', { type: 'checkbox', checked: r.trusted, disabled: !data.is_admin });
  const cloneURL = r.forge === 'git' ? h('input', { value: r.clone_url, size: 40, disabled: !data.is_admin }) : null;

  render(head, h('div', { class: 'stack' },
    h('form', {
      class: 'panel panel-pad stack', onsubmit: async (e) => {
        e.preventDefault();
        const body = { timeout_minutes: Number(timeout.value), default_branch: branch.value.trim() };
        if (data.is_admin) body.trusted = trusted.checked;
        if (cloneURL && data.is_admin) body.clone_url = cloneURL.value.trim();
        try { await api('PATCH', apiRepo(full), body); toast('Saved'); } catch (ex) { onError(ex); }
      },
    },
    h('h2', {}, 'Settings'),
    h('label', { class: 'field' }, h('span', {}, 'Build timeout (minutes)'), timeout),
    h('label', { class: 'field' }, h('span', {}, 'Default branch (for “Run build”)'), branch),
    cloneURL ? h('label', { class: 'field' }, h('span', {}, 'Clone URL'), cloneURL) : null,
    h('label', { class: 'check' }, trusted, h('span', {}, 'Trusted: steps may use ', h('code', {}, 'docker: true'), ' (mounts the Docker socket, which is root on the build machine).', data.is_admin ? '' : ' Only admins can change this.')),
    h('div', {}, h('button', { class: 'primary', type: 'submit' }, 'Save'))),
    h('div', { class: 'panel panel-pad' },
      h('h2', {}, 'Remove repository'),
      h('p', { class: 'muted small' }, 'Deletes the webhook and every build, log and secret for this repository.'),
      h('button', {
        class: 'danger', onclick: async () => {
          if (!confirm(`Remove ${full} and all its builds?`)) return;
          try { await api('DELETE', apiRepo(full)); toast('Removed'); go('/'); } catch (ex) { onError(ex); }
        },
      }, 'Remove ' + full))));
}

async function pageSettings() {
  const parts = [h('div', { class: 'page-head' }, h('h1', {}, 'Settings'))];

  // Tokens
  const tokBox = h('div', {});
  const tokName = h('input', { placeholder: 'my laptop', required: true });
  const shown = h('div', {});
  const drawTokens = async () => {
    const list = await api('GET', '/api/user/tokens');
    tokBox.replaceChildren(list.length === 0 ? h('p', { class: 'muted small' }, 'No tokens yet.') : h('table', { class: 'table' },
      h('tr', {}, h('th', {}, 'Name'), h('th', {}, 'Created'), h('th', {}, 'Last used'), h('th', {})),
      list.map((t) => h('tr', {}, h('td', {}, t.name), h('td', { class: 'muted' }, ago(t.created_at)), h('td', { class: 'muted' }, t.last_used_at ? ago(t.last_used_at) : 'never'),
        h('td', {}, h('button', {
          class: 'danger', onclick: async () => {
            if (!confirm('Delete token ' + t.name + '?')) return;
            try { await api('DELETE', '/api/user/tokens/' + t.id); drawTokens(); } catch (ex) { onError(ex); }
          },
        }, 'Delete'))))));
  };
  parts.push(h('div', { class: 'panel panel-pad stack' },
    h('h2', {}, 'API tokens'),
    h('p', { class: 'muted small' }, 'For the ', h('code', {}, 'golaunch'), ' command line tool and scripts. Set ', h('code', {}, 'GOLAUNCH_SERVER'), ' and ', h('code', {}, 'GOLAUNCH_TOKEN'), '.'),
    h('form', {
      class: 'inline', onsubmit: async (e) => {
        e.preventDefault();
        try {
          const res = await api('POST', '/api/user/tokens', { name: tokName.value.trim() });
          tokName.value = '';
          shown.replaceChildren(h('div', { class: 'secret-once' }, h('div', { class: 'small muted' }, 'Copy it now, it won’t be shown again:'), h('code', {}, res.token)));
          drawTokens();
        } catch (ex) { onError(ex); }
      },
    }, h('label', { class: 'field' }, h('span', {}, 'Name'), tokName), h('button', { class: 'primary', type: 'submit' }, 'Create token')),
    shown, tokBox));

  // Runners
  const runBox = h('div', {});
  const drawRunners = async () => {
    const list = await api('GET', '/api/runners');
    const now = Date.now() / 1000;
    runBox.replaceChildren(list.length === 0 ? h('p', { class: 'muted small' }, 'No runner has connected yet.') : h('table', { class: 'table' },
      h('tr', {}, h('th', {}, 'Runner'), h('th', {}, 'Status'), h('th', {}, 'Builds'), h('th', {}, 'Version'), h('th', {}, 'Last seen')),
      list.map((r) => {
        const online = now - r.last_seen_at < 60;
        return h('tr', {}, h('td', {}, r.name, ' ', h('span', { class: 'muted small' }, r.platform)),
          h('td', {}, statusEl(online ? (r.busy ? 'running' : 'success') : 'cancelled')),
          h('td', {}, `${r.busy} / ${r.capacity}`), h('td', { class: 'muted' }, r.version), h('td', { class: 'muted' }, ago(r.last_seen_at)));
      })));
  };
  parts.push(h('div', { class: 'panel panel-pad stack' }, h('h2', {}, 'Runners'), runBox));

  // Admin
  if (me.user.admin) {
    const s = await api('GET', '/api/admin/settings');
    const cmd = `docker run -d --name golaunch-runner --restart unless-stopped \\
  -v /var/run/docker.sock:/var/run/docker.sock \\
  -e GOLAUNCH_SERVER=${s.host} \\
  -e GOLAUNCH_RUNNER_SECRET=${s.runner_secret} \\
  ${s.runner_image || 'ghcr.io/sandeshjadhav22/golaunch:latest'} runner`;
    const secretBox = h('pre', { class: 'code-block hidden' }, cmd);
    parts.push(h('div', { class: 'panel panel-pad stack' },
      h('h2', {}, 'Add a runner'),
      h('p', { class: 'muted small' }, 'Run this on any machine with Docker. It contains the runner secret, so keep it private.'),
      h('button', { onclick: (e) => { secretBox.classList.toggle('hidden'); e.target.textContent = secretBox.classList.contains('hidden') ? 'Show command' : 'Hide command'; } }, 'Show command'),
      secretBox,
      h('p', { class: 'muted small' }, 'Admins: ', (s.admins || []).join(', ') || '—', ' · Allowed users: ', (s.allowed_users || []).join(', ') || '—', ' · GitHub: ', s.github_enabled ? 'on' : 'off')));
  }

  render(h('div', { class: 'stack' }, parts));
  await Promise.all([drawTokens(), drawRunners()]);
  every(5000, () => drawRunners().catch(() => {}));
}

// ---------- deployments ----------

// deployControl is a small "Deploy to [env] ▸" form for a successful build.
function deployControl(full, number) {
  const select = h('select', {}, h('option', { value: '' }, 'Deploy to…'));
  api('GET', apiRepo(full) + '/environments').then((envs) => {
    for (const e of envs) select.append(h('option', { value: e.name }, e.name + (e.require_approval ? ' (needs approval)' : '')));
  }).catch(() => {});
  return h('form', {
    class: 'inline', onsubmit: async (ev) => {
      ev.preventDefault();
      if (!select.value) return;
      try {
        const b = await api('POST', apiRepo(full) + '/deployments', { build: number, environment: select.value });
        go(`${repoPath(full)}/builds/${b.number}`);
      } catch (ex) { onError(ex); }
    },
  }, select, h('button', { type: 'submit' }, 'Deploy'));
}

function deployRow(full, d, actions) {
  return h('tr', {},
    h('td', {}, statusEl(d.status)),
    h('td', {}, h('span', { class: 'badge' }, d.kind)),
    h('td', {}, link(`${repoPath(full)}/builds/${d.build_number}`, {}, '#' + d.build_number), ' ', h('span', { class: 'mono' }, short(d.commit))),
    h('td', { class: 'muted small' }, d.message),
    h('td', { class: 'muted' }, d.started_by || '—', d.approved_by ? ` · ✔ ${d.approved_by}` : ''),
    h('td', { class: 'muted' }, ago(d.created_at)),
    h('td', {}, actions || null));
}

async function pageEnvironments(full) {
  const { head } = await repoHeader(full, 'environments');
  const box = h('div', { class: 'stack' });
  const draw = async () => {
    const envs = await api('GET', apiRepo(full) + '/environments');
    if (envs.length === 0) {
      box.replaceChildren(h('div', { class: 'panel empty' },
        'No environments yet. Add ', h('code', {}, 'environment: staging'), ' to a deploy step in .golaunch.yml and push.'));
      return;
    }
    box.replaceChildren(h('div', { class: 'env-grid' }, envs.map((e) => {
      const c = e.current;
      return link(`${repoPath(full)}/environments/${e.name}`, { class: 'panel env-card' },
        h('div', { class: 'row' }, h('strong', { class: 'env-name' }, e.name),
          e.require_approval ? h('span', { class: 'badge' }, '🔒 approval') : h('span', { class: 'badge' }, 'auto'),
          e.waiting ? h('span', { class: 'badge warn' }, `${e.waiting} waiting`) : null),
        c ? h('div', { class: 'stack-sm' },
          h('div', {}, h('span', { class: 'mono' }, short(c.commit)), ' · ', c.message || ''),
          h('div', { class: 'muted small' }, `build #${c.build_number} · ${c.kind} by ${c.started_by || '—'} · ${ago(c.created_at)}`))
          : h('div', { class: 'muted small' }, 'Nothing deployed yet'),
        e.last && e.last.status !== 'success' ? h('div', { class: 'small' }, 'Last attempt: ', statusEl(e.last.status)) : null);
    })));
  };
  render(head, box);
  await draw();
  every(5000, () => draw().catch(() => {}));
}

async function pageEnvironment(full, name) {
  const { head } = await repoHeader(full, 'environments');
  const base = `${apiRepo(full)}/environments/${name}`;
  const summary = h('div', { class: 'panel panel-pad stack-sm' });
  const historyBox = h('div', { class: 'panel' });
  const settingsBox = h('div', {});
  let current = null;

  const drawSummary = async () => {
    const { environment: e } = await api('GET', base);
    current = e.current;
    const buildInput = h('input', { placeholder: 'build # (default: latest green)', size: 26 });
    summary.replaceChildren(
      h('div', { class: 'row' }, h('h2', {}, e.name), e.require_approval ? h('span', { class: 'badge' }, '🔒 needs approval') : h('span', { class: 'badge' }, 'deploys automatically'),
        e.branches.length ? h('span', { class: 'badge' }, 'from ' + e.branches.join(', ')) : null),
      current ? h('div', {}, 'Live now: ', link(`${repoPath(full)}/builds/${current.build_number}`, {}, '#' + current.build_number), ' ', h('span', { class: 'mono' }, short(current.commit)), ' · ', current.message, h('span', { class: 'muted small' }, ` · ${ago(current.created_at)}`))
        : h('div', { class: 'muted' }, 'Nothing deployed yet.'),
      h('div', { class: 'row' },
        h('form', {
          class: 'inline', onsubmit: async (ev) => {
            ev.preventDefault();
            const body = { environment: name };
            if (buildInput.value.trim()) body.build = Number(buildInput.value.trim().replace('#', ''));
            try { const b = await api('POST', apiRepo(full) + '/deployments', body); go(`${repoPath(full)}/builds/${b.number}`); } catch (ex) { onError(ex); }
          },
        }, buildInput, h('button', { class: 'primary', type: 'submit' }, 'Deploy')),
        h('span', { class: 'spacer' }),
        h('button', {
          onclick: async () => {
            if (!confirm(`Roll ${name} back to the previous successful deployment?`)) return;
            try { const b = await api('POST', base + '/rollback', {}); go(`${repoPath(full)}/builds/${b.number}`); } catch (ex) { onError(ex); }
          },
        }, '↶ Roll back')));
  };

  const drawHistory = async () => {
    const [list, envs] = await Promise.all([
      api('GET', `${apiRepo(full)}/deployments?environment=${encodeURIComponent(name)}`),
      api('GET', apiRepo(full) + '/environments'),
    ]);
    const others = envs.map((e) => e.name).filter((n) => n !== name);
    historyBox.replaceChildren(list.length === 0 ? h('div', { class: 'empty' }, 'No deployments yet.') : h('table', { class: 'table' },
      h('tr', {}, h('th', {}, 'Status'), h('th', {}, 'Kind'), h('th', {}, 'Build'), h('th', {}, 'Message'), h('th', {}, 'By'), h('th', {}, 'When'), h('th', {})),
      list.map((d) => {
        const acts = [];
        if (d.status === 'success' && current && d.id !== current.id && d.commit !== current.commit) {
          acts.push(h('button', {
            onclick: async () => {
              if (!confirm(`Roll ${name} back to ${short(d.commit)}?`)) return;
              try { const b = await api('POST', base + '/rollback', { deployment: d.id }); go(`${repoPath(full)}/builds/${b.number}`); } catch (ex) { onError(ex); }
            },
          }, 'Roll back to this'));
        }
        if (d.status === 'success') {
          for (const o of others) {
            acts.push(h('button', {
              onclick: async () => {
                try { const b = await api('POST', apiRepo(full) + '/deployments', { build: d.build_number, environment: o }); go(`${repoPath(full)}/builds/${b.number}`); } catch (ex) { onError(ex); }
              },
            }, 'Promote → ' + o));
          }
        }
        return deployRow(full, d, h('div', { class: 'row' }, acts));
      })));
  };

  const drawSettings = async () => {
    const { environment: e, can_manage: canManage } = await api('GET', base);
    if (!canManage) { settingsBox.replaceChildren(); return; }
    const approval = h('input', { type: 'checkbox', checked: e.require_approval });
    const self = h('input', { type: 'checkbox', checked: e.allow_self_approval });
    const approvers = h('input', { value: e.approvers.join(', '), placeholder: 'empty: anyone who manages the repo', size: 34 });
    const branches = h('input', { value: e.branches.join(', '), placeholder: 'empty: any branch, e.g. main, release/*', size: 34 });
    const secBox = h('div', {});
    const secName = h('input', { placeholder: 'DEPLOY_KEY', required: true, pattern: '[A-Za-z_][A-Za-z0-9_]*' });
    const secValue = h('input', { type: 'password', placeholder: 'value', required: true, autocomplete: 'off' });
    const drawSecrets = async () => {
      const list = await api('GET', base + '/secrets');
      secBox.replaceChildren(list.length === 0 ? h('p', { class: 'muted small' }, 'No secrets for this environment. Steps fall back to the repository secrets.') : h('table', { class: 'table' },
        list.map((x) => h('tr', {}, h('td', { class: 'mono' }, x.name), h('td', { class: 'muted' }, ago(x.updated_at)),
          h('td', {}, h('button', { class: 'danger', onclick: async () => { if (!confirm(`Delete ${x.name}?`)) return; try { await api('DELETE', `${base}/secrets/${x.name}`); drawSecrets(); } catch (ex) { onError(ex); } } }, 'Delete'))))));
    };
    settingsBox.replaceChildren(h('div', { class: 'stack' },
      h('form', {
        class: 'panel panel-pad stack', onsubmit: async (ev) => {
          ev.preventDefault();
          try {
            await api('PUT', base, { require_approval: approval.checked, allow_self_approval: self.checked, approvers: approvers.value.split(','), branches: branches.value.split(',') });
            toast('Saved'); drawSummary();
          } catch (ex) { onError(ex); }
        },
      }, h('h2', {}, 'Rules'),
      h('label', { class: 'check' }, approval, h('span', {}, 'Require approval: deploys wait until someone approves, and pushes never deploy here on their own')),
      h('label', { class: 'field' }, h('span', {}, 'Who can approve (GitHub logins, comma-separated)'), approvers),
      h('label', { class: 'check' }, self, h('span', {}, 'People may approve their own deploys')),
      h('label', { class: 'field' }, h('span', {}, 'Branches that may deploy here'), branches),
      h('div', {}, h('button', { class: 'primary', type: 'submit' }, 'Save'))),
      h('div', { class: 'panel panel-pad stack' }, h('h2', {}, 'Secrets for ' + name),
        h('p', { class: 'muted small' }, 'These override repository secrets with the same name, but only for steps with ', h('code', {}, 'environment: ' + name), '.'),
        h('form', {
          class: 'inline', onsubmit: async (ev) => {
            ev.preventDefault();
            try { await api('PUT', `${base}/secrets/${secName.value.trim()}`, { value: secValue.value }); secName.value = ''; secValue.value = ''; toast('Saved'); drawSecrets(); } catch (ex) { onError(ex); }
          },
        }, h('label', { class: 'field' }, h('span', {}, 'Name'), secName), h('label', { class: 'field' }, h('span', {}, 'Value'), secValue), h('button', { class: 'primary', type: 'submit' }, 'Save')),
        secBox)));
    await drawSecrets();
  };

  render(head, h('div', { class: 'stack' },
    h('div', { class: 'crumbs' }, link(`${repoPath(full)}/environments`, {}, 'Environments')),
    summary, h('h2', {}, 'History'), historyBox, settingsBox));
  await drawSummary();
  await Promise.all([drawHistory(), drawSettings()]);
  every(5000, () => drawSummary().then(drawHistory).catch(() => {}));
}
