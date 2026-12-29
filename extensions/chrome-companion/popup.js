'use strict';

function sendMsg(msg) {
  return new Promise((resolve) => {
    chrome.runtime.sendMessage(msg, (resp) => resolve(resp || { ok: false }));
  });
}

function showError(msg) {
  const el = document.getElementById('errBox');
  if (!msg) {
    el.hidden = true;
    el.textContent = '';
    return;
  }
  el.hidden = false;
  el.textContent = msg;
}

async function refresh() {
  const res = await sendMsg({ type: 'get_popup_state' });
  if (!res.ok) {
    showError(res.error || 'Could not reach extension service worker.');
    return;
  }
  showError('');

  const dot = document.getElementById('connDot');
  const statusLine = document.getElementById('statusLine');
  const versionWarn = document.getElementById('versionWarn');
  if (res.connected) {
    dot.className = 'dot ok';
    statusLine.textContent = `Connected v${res.version || '?'} to modex-host (Zero-Trust Native Messaging)`;
  } else {
    dot.className = 'dot err';
    statusLine.textContent = res.lastError
      ? `Waiting for modex-host (${res.lastError})`
      : 'Waiting for modex-host — run modex browser install-extension';
  }
  if (res.versionMismatch && res.expectedExtensionVersion) {
    versionWarn.hidden = false;
    versionWarn.textContent = `Extension v${res.version} differs from host expected v${res.expectedExtensionVersion}. Reload in chrome://extensions.`;
  } else {
    versionWarn.hidden = true;
    versionWarn.textContent = '';
  }

  document.getElementById('allowListToggle').checked = Boolean(res.settings.allowTabListing);
  document.getElementById('autoAttachToggle').checked = Boolean(res.settings.autoAttachOnTarget);

  const active = res.activeTab;
  const activeTitle = document.getElementById('activeTitle');
  const activeUrl = document.getElementById('activeUrl');
  const shareBtn = document.getElementById('shareBtn');
  const pickElBtn = document.getElementById('pickElBtn');
  const blockHostBtn = document.getElementById('blockHostBtn');
  if (!active) {
    activeTitle.textContent = 'No active tab';
    activeUrl.textContent = '—';
    shareBtn.disabled = true;
    shareBtn.textContent = 'Share this tab';
    pickElBtn.disabled = true;
    blockHostBtn.hidden = true;
  } else {
    activeTitle.textContent = active.title || active.url || `Tab ${active.tab_id}`;
    activeUrl.textContent = active.blocked
      ? `Blocked by Zero-Trust guard (${active.host || active.url})`
      : active.url || 'Restricted page';
    const isShared = Boolean(active.shared || active.attached);
    shareBtn.disabled = Boolean(active.blocked) || (!isShared && !active.controllable);
    shareBtn.textContent = active.blocked ? 'Blocked' : isShared ? 'Detach this tab' : 'Share this tab';
    shareBtn.className = isShared ? 'primary-btn secondary' : 'primary-btn';
    shareBtn.onclick = async () => {
      const r = await sendMsg({ type: 'toggle_share_active', tab_id: active.tab_id });
      if (!r.ok) showError(r.error || 'Action failed');
      await refresh();
    };
    pickElBtn.disabled = !res.connected || !active.controllable || Boolean(active.blocked);
    pickElBtn.onclick = async () => {
      const r = await sendMsg({ type: 'start_element_picker', tab_id: active.tab_id });
      if (!r.ok) {
        showError(r.error || 'Could not start element picker');
        return;
      }
      window.close();
    };
    if (active.host) {
      blockHostBtn.hidden = false;
      blockHostBtn.textContent = active.blocked ? 'Unblock' : 'Block domain';
      blockHostBtn.onclick = async () => {
        const r = await sendMsg({ type: 'toggle_block_host', host: active.host, block: !active.blocked });
        if (!r.ok) showError(r.error || 'Action failed');
        await refresh();
      };
    } else {
      blockHostBtn.hidden = true;
    }
  }

  const denyListEl = document.getElementById('denyList');
  denyListEl.innerHTML = '';
  const denyItems = Array.isArray(res.domainDenylist) ? res.domainDenylist : [];
  for (const pat of denyItems) {
    const li = document.createElement('li');
    li.className = 'tab-item';
    const span = document.createElement('span');
    span.textContent = pat;
    const rm = document.createElement('button');
    rm.type = 'button';
    rm.textContent = 'Remove';
    rm.onclick = async () => {
      const next = denyItems.filter((x) => x !== pat);
      await sendMsg({ type: 'update_domain_lists', domainDenylist: next });
      await refresh();
    };
    li.appendChild(span);
    li.appendChild(rm);
    denyListEl.appendChild(li);
  }

  const sharedSection = document.getElementById('sharedSection');
  const sharedList = document.getElementById('sharedList');
  sharedList.innerHTML = '';
  const list = Array.isArray(res.sharedTabs) ? res.sharedTabs : [];
  sharedSection.hidden = list.length === 0;
  for (const item of list) {
    const li = document.createElement('li');
    li.className = 'tab-item';
    const span = document.createElement('span');
    span.textContent = item.title || item.url;
    span.title = item.url;
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.textContent = 'Detach';
    btn.onclick = async () => {
      await sendMsg({ type: 'detach_tab', tab_id: item.tab_id });
      await refresh();
    };
    li.appendChild(span);
    li.appendChild(btn);
    sharedList.appendChild(li);
  }
}

document.getElementById('allowListToggle').addEventListener('change', async (e) => {
  await sendMsg({ type: 'update_settings', patch: { allowTabListing: e.target.checked } });
  await refresh();
});

document.getElementById('autoAttachToggle').addEventListener('change', async (e) => {
  await sendMsg({ type: 'update_settings', patch: { autoAttachOnTarget: e.target.checked } });
  await refresh();
});

document.getElementById('panicBtn').addEventListener('click', async () => {
  await sendMsg({ type: 'detach_all' });
  await refresh();
});

document.getElementById('reconnectBtn').addEventListener('click', async () => {
  await sendMsg({ type: 'reconnect' });
  setTimeout(refresh, 250);
});

document.getElementById('addDenyBtn').addEventListener('click', async () => {
  const input = document.getElementById('denyInput');
  const val = String(input.value || '').trim();
  if (!val) return;
  const state = await sendMsg({ type: 'get_popup_state' });
  const cur = Array.isArray(state.domainDenylist) ? state.domainDenylist : [];
  if (!cur.includes(val.toLowerCase())) {
    await sendMsg({ type: 'update_domain_lists', domainDenylist: [...cur, val.toLowerCase()] });
  }
  input.value = '';
  await refresh();
});

refresh();
