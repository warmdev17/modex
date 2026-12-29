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
  if (res.connected) {
    dot.className = 'dot ok';
    statusLine.textContent = 'Connected to modex-host (Zero-Trust Native Messaging)';
  } else {
    dot.className = 'dot err';
    statusLine.textContent = res.lastError
      ? `Waiting for modex-host (${res.lastError})`
      : 'Waiting for modex-host — run modex browser install-extension';
  }

  document.getElementById('allowListToggle').checked = Boolean(res.settings.allowTabListing);
  document.getElementById('autoAttachToggle').checked = Boolean(res.settings.autoAttachOnTarget);

  const active = res.activeTab;
  const activeTitle = document.getElementById('activeTitle');
  const activeUrl = document.getElementById('activeUrl');
  const shareBtn = document.getElementById('shareBtn');
  if (!active) {
    activeTitle.textContent = 'No active tab';
    activeUrl.textContent = '—';
    shareBtn.disabled = true;
    shareBtn.textContent = 'Share this tab';
  } else {
    activeTitle.textContent = active.title || active.url || `Tab ${active.tab_id}`;
    activeUrl.textContent = active.url || 'Restricted page';
    const isShared = Boolean(active.shared || active.attached);
    shareBtn.disabled = !isShared && !active.controllable;
    shareBtn.textContent = isShared ? 'Detach this tab' : 'Share this tab';
    shareBtn.className = isShared ? 'primary-btn secondary' : 'primary-btn';
    shareBtn.onclick = async () => {
      const r = await sendMsg({ type: 'toggle_share_active', tab_id: active.tab_id });
      if (!r.ok) showError(r.error || 'Action failed');
      await refresh();
    };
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

refresh();
