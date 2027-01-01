(() => {
  'use strict';

  const SENTINEL = '\u200B';
  const SETTINGS_KEY = 'desktap_settings_v1';

  const defaultSettings = {
    sensitivity: 1.6,
    scrollSpeed: 1.4,
    naturalScroll: true,
    tapToClick: true,
    theme: 'system',
  };

  let settings = loadSettings();
  let state = {
    hostName: 'Windows PC',
    challengeId: null,
    pinExpiresAt: 0,
    pinTimer: null,
    token: null,
    ws: null,
    wsReady: false,
    reconnectTimer: null,
    pingTimer: null,
    paused: false,
    dragLocked: false,
    mode: 'trackpad',
    // Sticky modifier states: 'off' | 'armed' | 'locked'
    mods: { ctrl: 'off', alt: 'off', shift: 'off', win: 'off' },
    modLastTap: {},
    composing: false,
    lastLiveValue: SENTINEL,
    pendingMoveX: 0,
    pendingMoveY: 0,
    pendingScrollX: 0,
    pendingScrollY: 0,
    rafScheduled: false,
  };

  // DOM References
  const $ = (id) => document.getElementById(id);
  const lockView = $('lock-view');
  const controlView = $('control-view');
  const hostBadge = $('host-badge');
  const pinInstructions = $('pin-instructions');
  const pinForm = $('pin-form');
  const pinInput = $('pin-input');
  const pinStatus = $('pin-status');
  const unlockBtn = $('unlock-btn');
  const requestPinBtn = $('request-pin-btn');

  const connDot = $('conn-dot');
  const pcNameEl = $('pc-name');
  const connLabel = $('conn-label');
  const pausedBanner = $('paused-banner');
  const lockBtn = $('lock-btn');
  const settingsBtn = $('settings-btn');
  const settingsDialog = $('settings-dialog');
  const closeSettingsBtn = $('close-settings-btn');
  const settingsDoneBtn = $('settings-done-btn');

  const trackpadSurface = $('trackpad-surface');
  const trackpadHint = $('trackpad-hint');
  const gestureHud = $('gesture-hud');
  const quickKbdBtn = $('quick-kbd-btn');
  const btnLeftClick = $('btn-left-click');
  const btnDragLock = $('btn-drag-lock');
  const btnRightClick = $('btn-right-click');

  const kbdLiveTab = $('kbd-live-tab');
  const kbdComposeTab = $('kbd-compose-tab');
  const kbdReleaseMods = $('kbd-release-mods');
  const liveTypeBox = $('live-type-box');
  const liveInput = $('live-input');
  const lastSentEl = $('last-sent');
  const focusKbdBtn = $('focus-kbd-btn');
  const composeForm = $('compose-form');
  const composeInput = $('compose-input');
  const composeSendEnter = $('compose-send-enter');

  const optSensitivity = $('opt-sensitivity');
  const optSensitivityVal = $('opt-sensitivity-val');
  const optScroll = $('opt-scroll');
  const optScrollVal = $('opt-scroll-val');
  const optNaturalScroll = $('opt-natural-scroll');
  const optTapClick = $('opt-tap-click');
  const optTheme = $('opt-theme');

  function loadSettings() {
    try {
      const raw = localStorage.getItem(SETTINGS_KEY);
      if (raw) return { ...defaultSettings, ...JSON.parse(raw) };
    } catch (_) {}
    return { ...defaultSettings };
  }

  function saveSettings() {
    try {
      localStorage.setItem(SETTINGS_KEY, JSON.stringify(settings));
    } catch (_) {}
  }

  function applyTheme(theme) {
    if (theme === 'dark' || theme === 'light') {
      document.documentElement.setAttribute('data-theme', theme);
    } else {
      document.documentElement.removeAttribute('data-theme');
    }
  }

  function initSettingsUI() {
    applyTheme(settings.theme);
    optSensitivity.value = String(settings.sensitivity);
    optSensitivityVal.textContent = `${settings.sensitivity.toFixed(1)}x`;
    optScroll.value = String(settings.scrollSpeed);
    optScrollVal.textContent = `${settings.scrollSpeed.toFixed(1)}x`;
    optNaturalScroll.checked = !!settings.naturalScroll;
    optTapClick.checked = !!settings.tapToClick;
    optTheme.value = settings.theme;

    optSensitivity.addEventListener('input', () => {
      settings.sensitivity = parseFloat(optSensitivity.value);
      optSensitivityVal.textContent = `${settings.sensitivity.toFixed(1)}x`;
      saveSettings();
    });
    optScroll.addEventListener('input', () => {
      settings.scrollSpeed = parseFloat(optScroll.value);
      optScrollVal.textContent = `${settings.scrollSpeed.toFixed(1)}x`;
      saveSettings();
    });
    optNaturalScroll.addEventListener('change', () => {
      settings.naturalScroll = optNaturalScroll.checked;
      saveSettings();
    });
    optTapClick.addEventListener('change', () => {
      settings.tapToClick = optTapClick.checked;
      saveSettings();
    });
    optTheme.addEventListener('change', () => {
      settings.theme = optTheme.value;
      applyTheme(settings.theme);
      saveSettings();
    });

    settingsBtn.addEventListener('click', () => settingsDialog.showModal());
    closeSettingsBtn.addEventListener('click', () => settingsDialog.close());
    settingsDoneBtn.addEventListener('click', () => settingsDialog.close());
  }

  // ---------- Pairing & Auth ----------
  function setPinStatus(text, kind = '') {
    pinStatus.textContent = text;
    pinStatus.className = 'pin-status' + (kind ? ` is-${kind}` : '');
  }

  function stopPinTimer() {
    if (state.pinTimer) {
      clearInterval(state.pinTimer);
      state.pinTimer = null;
    }
  }

  async function fetchInfo() {
    try {
      const res = await fetch('/api/info', { cache: 'no-store' });
      if (!res.ok) throw new Error('Host unreachable');
      const data = await res.json();
      state.hostName = data.hostName || 'Windows PC';
      hostBadge.textContent = `Host: ${state.hostName}`;
      pcNameEl.textContent = state.hostName;
      return true;
    } catch (_) {
      hostBadge.textContent = 'Unable to reach DeskTap host';
      setPinStatus('Check that your phone is on the same Wi-Fi LAN.', 'error');
      return false;
    }
  }

  async function requestPIN() {
    stopPinTimer();
    requestPinBtn.disabled = true;
    setPinStatus('Requesting PIN on PC…');
    try {
      const res = await fetch('/api/session/request', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({}),
      });
      const data = await res.json();
      if (!res.ok) {
        setPinStatus(data.error || 'Could not request PIN.', 'error');
        requestPinBtn.disabled = false;
        return;
      }
      state.challengeId = data.challengeId;
      state.pinExpiresAt = Date.now() + (data.expiresIn || 60) * 1000;
      if (data.hostName) {
        state.hostName = data.hostName;
        hostBadge.textContent = `Host: ${state.hostName}`;
        pcNameEl.textContent = state.hostName;
      }

      pinInstructions.innerHTML = 'Enter the <strong>6-digit PIN</strong> displayed in the corner of your PC screen.';
      pinInput.disabled = false;
      pinInput.value = '';
      unlockBtn.disabled = false;
      requestPinBtn.textContent = 'Request New PIN';
      requestPinBtn.disabled = false;
      pinInput.focus();

      const updateCountdown = () => {
        const left = Math.max(0, Math.ceil((state.pinExpiresAt - Date.now()) / 1000));
        if (left <= 0) {
          stopPinTimer();
          state.challengeId = null;
          pinInput.disabled = true;
          unlockBtn.disabled = true;
          setPinStatus('PIN expired. Tap "Request New PIN" to try again.', 'error');
        } else {
          setPinStatus(`PIN active on PC · expires in ${left}s`);
        }
      };
      updateCountdown();
      state.pinTimer = setInterval(updateCountdown, 1000);
    } catch (_) {
      setPinStatus('Network error contacting PC.', 'error');
      requestPinBtn.disabled = false;
    }
  }

  async function verifyPIN() {
    if (!state.challengeId) {
      setPinStatus('Please request a PIN first.', 'error');
      return;
    }
    const cleanPin = pinInput.value.replace(/\D/g, '');
    if (cleanPin.length !== 6) {
      setPinStatus('Enter all 6 digits shown on your PC.', 'error');
      return;
    }

    unlockBtn.disabled = true;
    setPinStatus('Verifying PIN…');
    try {
      const res = await fetch('/api/session/verify', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ challengeId: state.challengeId, pin: cleanPin }),
      });
      const data = await res.json();
      if (!res.ok) {
        let msg = data.error || 'Incorrect PIN.';
        if (typeof data.remainingAttempts === 'number' && data.remainingAttempts > 0) {
          msg += ` (${data.remainingAttempts} left)`;
        }
        setPinStatus(msg, 'error');
        pinInput.value = '';
        if (res.status === 410 || res.status === 429 || data.remainingAttempts === 0) {
          stopPinTimer();
          state.challengeId = null;
          pinInput.disabled = true;
          unlockBtn.disabled = true;
        } else {
          unlockBtn.disabled = false;
          pinInput.focus();
        }
        return;
      }

      stopPinTimer();
      state.challengeId = null;
      state.token = data.token;
      state.paused = !!data.paused;
      if (data.hostName) {
        state.hostName = data.hostName;
        pcNameEl.textContent = state.hostName;
      }
      enterControllerView();
      connectWebSocket();
    } catch (_) {
      setPinStatus('Connection failed during verification.', 'error');
      unlockBtn.disabled = false;
    }
  }

  function enterControllerView() {
    lockView.hidden = true;
    controlView.hidden = false;
    setPausedUI(state.paused);
    resetLiveInput();
  }

  function returnToLockView(message = '') {
    closeWebSocket(true);
    state.token = null;
    state.dragLocked = false;
    btnDragLock.setAttribute('aria-pressed', 'false');
    trackpadSurface.classList.remove('is-dragging');
    clearAllModifiers(false);

    controlView.hidden = true;
    lockView.hidden = false;
    pinInput.value = '';
    pinInput.disabled = true;
    unlockBtn.disabled = true;
    requestPinBtn.textContent = 'Request PIN';
    requestPinBtn.disabled = false;
    if (message) {
      setPinStatus(message, 'error');
    } else {
      setPinStatus('');
    }
  }

  async function lockAndDisconnect() {
    const tok = state.token;
    returnToLockView('Session locked. Request a new PIN to reconnect.');
    if (tok) {
      try {
        await fetch('/api/session/logout', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ token: tok }),
        });
      } catch (_) {}
    }
  }

  // ---------- WebSocket Transport ----------
  function setConnUI(status, text) {
    connDot.className = 'conn-dot' + (status ? ` is-${status}` : '');
    connLabel.textContent = text;
  }

  function setPausedUI(paused) {
    state.paused = paused;
    pausedBanner.hidden = !paused;
    if (state.wsReady) {
      setConnUI(paused ? 'warn' : '', paused ? 'Paused on PC' : 'Connected');
    }
  }

  function closeWebSocket(permanent) {
    if (state.reconnectTimer) {
      clearTimeout(state.reconnectTimer);
      state.reconnectTimer = null;
    }
    if (state.pingTimer) {
      clearInterval(state.pingTimer);
      state.pingTimer = null;
    }
    state.wsReady = false;
    if (state.ws) {
      const sock = state.ws;
      state.ws = null;
      sock.onclose = null;
      sock.onerror = null;
      sock.onmessage = null;
      try { sock.close(); } catch (_) {}
    }
    if (!permanent && state.token) {
      setConnUI('warn', 'Reconnecting…');
    }
  }

  function connectWebSocket() {
    if (!state.token) return;
    closeWebSocket(false);

    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const ws = new WebSocket(`${proto}//${location.host}/ws`);
    state.ws = ws;
    setConnUI('warn', 'Connecting…');

    ws.onopen = () => {
      ws.send(JSON.stringify({ type: 'auth', token: state.token }));
    };

    ws.onmessage = (ev) => {
      let msg;
      try { msg = JSON.parse(ev.data); } catch (_) { return; }
      if (msg.type === 'ready') {
        state.wsReady = true;
        if (msg.hostName) pcNameEl.textContent = msg.hostName;
        setPausedUI(!!msg.paused);
        setConnUI(state.paused ? 'warn' : '', state.paused ? 'Paused on PC' : 'Connected');
        state.pingTimer = setInterval(() => sendRaw({ type: 'ping' }), 25000);
      } else if (msg.type === 'pause') {
        setPausedUI(!!msg.paused);
      } else if (msg.type === 'revoked') {
        const reasonMap = {
          replaced: 'Another device took over control.',
          expired: 'Session expired due to inactivity.',
          logout: 'Session ended.',
          invalid_token: 'Session is no longer valid.',
        };
        returnToLockView(reasonMap[msg.reason] || 'Disconnected from PC.');
      }
    };

    ws.onerror = () => {};

    ws.onclose = () => {
      state.wsReady = false;
      if (state.pingTimer) {
        clearInterval(state.pingTimer);
        state.pingTimer = null;
      }
      if (state.token) {
        setConnUI('offline', 'Reconnecting…');
        state.reconnectTimer = setTimeout(connectWebSocket, 1500);
      }
    };
  }

  function sendRaw(payload) {
    if (state.ws && state.ws.readyState === WebSocket.OPEN && state.wsReady) {
      state.ws.send(JSON.stringify(payload));
      return true;
    }
    return false;
  }

  // Batch high-frequency pointer & scroll deltas on animation frames
  function queuePointerDelta(dx, dy) {
    state.pendingMoveX += dx;
    state.pendingMoveY += dy;
    scheduleFlush();
  }

  function queueScrollDelta(dx, dy) {
    state.pendingScrollX += dx;
    state.pendingScrollY += dy;
    scheduleFlush();
  }

  function scheduleFlush() {
    if (state.rafScheduled) return;
    state.rafScheduled = true;
    requestAnimationFrame(() => {
      state.rafScheduled = false;
      if (state.pendingMoveX !== 0 || state.pendingMoveY !== 0) {
        sendRaw({ type: 'move', dx: state.pendingMoveX, dy: state.pendingMoveY });
        state.pendingMoveX = 0;
        state.pendingMoveY = 0;
      }
      if (state.pendingScrollX !== 0 || state.pendingScrollY !== 0) {
        sendRaw({ type: 'scroll', dx: state.pendingScrollX, dy: state.pendingScrollY });
        state.pendingScrollX = 0;
        state.pendingScrollY = 0;
      }
    });
  }

  // ---------- Mode Switching ----------
  const panels = {
    trackpad: $('panel-trackpad'),
    keyboard: $('panel-keyboard'),
    keys: $('panel-keys'),
  };

  function setMode(mode) {
    state.mode = mode;
    document.querySelectorAll('.tab-btn').forEach((btn) => {
      const active = btn.dataset.mode === mode;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-pressed', String(active));
    });
    Object.entries(panels).forEach(([k, el]) => {
      el.hidden = k !== mode;
    });
    if (mode === 'keyboard') {
      resetLiveInput();
      if (!liveTypeBox.hidden) {
        setTimeout(() => liveInput.focus(), 40);
      }
    }
  }

  document.querySelectorAll('.tab-btn').forEach((btn) => {
    btn.addEventListener('click', () => setMode(btn.dataset.mode));
  });

  quickKbdBtn.addEventListener('click', (e) => {
    e.stopPropagation();
    setMode('keyboard');
  });

  // ---------- Trackpad Gesture Engine ----------
  let hudTimer = null;
  function showHud(text) {
    gestureHud.textContent = text;
    gestureHud.classList.add('is-visible');
    clearTimeout(hudTimer);
    hudTimer = setTimeout(() => gestureHud.classList.remove('is-visible'), 900);
  }

  function applyAcceleration(delta) {
    const mag = Math.abs(delta);
    const boost = 1 + Math.min(mag / 26, 1.35);
    return delta * settings.sensitivity * boost;
  }

  function initTrackpad() {
    let gesture = null;
    let lastSingleTapTime = 0;
    let doubleTapDragging = false;

    const getCentroid = (touches) => {
      let x = 0, y = 0;
      for (let i = 0; i < touches.length; i++) {
        x += touches[i].clientX;
        y += touches[i].clientY;
      }
      return { x: x / touches.length, y: y / touches.length };
    };

    trackpadSurface.addEventListener('touchstart', (e) => {
      if (e.target.closest('button')) return;
      e.preventDefault();
      trackpadHint.classList.add('is-faded');

      const count = e.touches.length;
      const now = performance.now();
      const c = getCentroid(e.touches);

      if (!gesture) {
        // Double-tap-and-hold starts a drag
        if (count === 1 && settings.tapToClick && (now - lastSingleTapTime) < 260 && !state.dragLocked) {
          doubleTapDragging = true;
          sendRaw({ type: 'btn', button: 'left', down: true });
          trackpadSurface.classList.add('is-dragging');
          showHud('Dragging');
        }
        gesture = {
          startTime: now,
          maxFingers: count,
          startX: c.x,
          startY: c.y,
          lastX: c.x,
          lastY: c.y,
          totalDist: 0,
          prevCount: count,
        };
      } else {
        gesture.maxFingers = Math.max(gesture.maxFingers, count);
        gesture.lastX = c.x;
        gesture.lastY = c.y;
        gesture.prevCount = count;
      }
    }, { passive: false });

    trackpadSurface.addEventListener('touchmove', (e) => {
      if (!gesture) return;
      e.preventDefault();
      const count = e.touches.length;
      const c = getCentroid(e.touches);

      // Reset anchor if finger count changed mid-gesture
      if (count !== gesture.prevCount) {
        gesture.lastX = c.x;
        gesture.lastY = c.y;
        gesture.prevCount = count;
        return;
      }

      const rawDX = c.x - gesture.lastX;
      const rawDY = c.y - gesture.lastY;
      gesture.lastX = c.x;
      gesture.lastY = c.y;
      gesture.totalDist += Math.hypot(rawDX, rawDY);

      if (count === 1) {
        queuePointerDelta(applyAcceleration(rawDX), applyAcceleration(rawDY));
      } else if (count === 2) {
        const dir = settings.naturalScroll ? 1 : -1;
        const scale = 3.2 * settings.scrollSpeed;
        // Win32 WHEEL positive = scroll up; dragging down with natural scroll = scroll up
        queueScrollDelta(rawDX * scale * -dir, rawDY * scale * dir);
        if (gesture.totalDist > 12) {
          showHud('Scroll');
        }
      }
    }, { passive: false });

    const finishTouch = (e) => {
      if (!gesture) return;
      e.preventDefault();
      const remaining = e.touches.length;
      if (remaining > 0) {
        const c = getCentroid(e.touches);
        gesture.lastX = c.x;
        gesture.lastY = c.y;
        gesture.prevCount = remaining;
        return;
      }

      const duration = performance.now() - gesture.startTime;
      const wasTap = duration < 230 && gesture.totalDist < 12;

      if (doubleTapDragging) {
        doubleTapDragging = false;
        sendRaw({ type: 'btn', button: 'left', down: false });
        trackpadSurface.classList.remove('is-dragging');
        lastSingleTapTime = 0;
      } else if (wasTap && settings.tapToClick) {
        if (gesture.maxFingers === 1) {
          if (state.dragLocked) {
            toggleDragLock(false);
          } else {
            sendRaw({ type: 'click', button: 'left' });
            showHud('Left Click');
            lastSingleTapTime = performance.now();
          }
        } else if (gesture.maxFingers === 2) {
          sendRaw({ type: 'click', button: 'right' });
          showHud('Right Click');
        } else if (gesture.maxFingers >= 3) {
          sendRaw({ type: 'click', button: 'middle' });
          showHud('Middle Click');
        }
      }
      gesture = null;
    };

    trackpadSurface.addEventListener('touchend', finishTouch, { passive: false });
    trackpadSurface.addEventListener('touchcancel', finishTouch, { passive: false });

    // Mouse fallback for desktop browser preview/testing
    let mouseDown = false;
    let lastMX = 0, lastMY = 0;
    trackpadSurface.addEventListener('mousedown', (e) => {
      if (e.target.closest('button')) return;
      mouseDown = true;
      lastMX = e.clientX;
      lastMY = e.clientY;
      trackpadHint.classList.add('is-faded');
    });
    window.addEventListener('mousemove', (e) => {
      if (!mouseDown) return;
      queuePointerDelta(applyAcceleration(e.clientX - lastMX), applyAcceleration(e.clientY - lastMY));
      lastMX = e.clientX;
      lastMY = e.clientY;
    });
    window.addEventListener('mouseup', () => { mouseDown = false; });

    // Physical-style bottom mouse buttons
    btnLeftClick.addEventListener('click', () => {
      if (state.dragLocked) toggleDragLock(false);
      sendRaw({ type: 'click', button: 'left' });
      showHud('Left Click');
    });
    btnRightClick.addEventListener('click', () => {
      sendRaw({ type: 'click', button: 'right' });
      showHud('Right Click');
    });
    btnDragLock.addEventListener('click', () => toggleDragLock(!state.dragLocked));
  }

  function toggleDragLock(enable) {
    state.dragLocked = enable;
    btnDragLock.setAttribute('aria-pressed', String(enable));
    trackpadSurface.classList.toggle('is-dragging', enable);
    sendRaw({ type: 'btn', button: 'left', down: enable });
    showHud(enable ? 'Drag Locked' : 'Drag Released');
  }

  // ---------- Sticky Modifiers & Keyboard ----------
  function renderModifiers() {
    document.querySelectorAll('.mod-btn').forEach((btn) => {
      const mod = btn.dataset.mod;
      const st = state.mods[mod];
      btn.classList.toggle('is-armed', st === 'armed');
      btn.classList.toggle('is-locked', st === 'locked');
      btn.setAttribute('aria-pressed', String(st !== 'off'));
    });
  }

  function activeModifiersList() {
    return Object.entries(state.mods)
      .filter(([, v]) => v !== 'off')
      .map(([k]) => k);
  }

  function consumeArmedModifiers() {
    let changed = false;
    for (const mod of Object.keys(state.mods)) {
      if (state.mods[mod] === 'armed') {
        state.mods[mod] = 'off';
        changed = true;
      }
    }
    if (changed) renderModifiers();
  }

  function clearAllModifiers(notifyServer = true) {
    for (const mod of Object.keys(state.mods)) {
      state.mods[mod] = 'off';
    }
    renderModifiers();
    if (notifyServer) {
      sendRaw({ type: 'release_all' });
    }
  }

  function sendKeyWithModifiers(keyName) {
    const mods = activeModifiersList();
    if (mods.length > 0) {
      sendRaw({ type: 'combo', modifiers: mods, key: keyName });
      updateLastSent(`${mods.join('+')}+${keyName}`);
      consumeArmedModifiers();
    } else {
      sendRaw({ type: 'key', key: keyName });
      updateLastSent(keyName);
    }
  }

  function sendTextWithModifiers(text) {
    if (!text) return;
    const mods = activeModifiersList();
    // If Ctrl/Alt/Win is active and user typed 1 character, send as a shortcut combo
    const hasShortcutMod = mods.some((m) => m === 'ctrl' || m === 'alt' || m === 'win');
    if (hasShortcutMod && Array.from(text).length === 1) {
      sendRaw({ type: 'combo', modifiers: mods, key: text });
      updateLastSent(`${mods.join('+')}+${text}`);
      consumeArmedModifiers();
      return;
    }
    if (mods.includes('shift') && Array.from(text).length === 1) {
      sendRaw({ type: 'text', text: text.toUpperCase() });
      updateLastSent(text.toUpperCase());
      consumeArmedModifiers();
      return;
    }
    sendRaw({ type: 'text', text });
    updateLastSent(text.length > 24 ? `${text.slice(0, 24)}…` : text);
  }

  function updateLastSent(label) {
    lastSentEl.textContent = `Sent: ${label}`;
  }

  function resetLiveInput() {
    liveInput.value = SENTINEL;
    state.lastLiveValue = SENTINEL;
    try {
      liveInput.setSelectionRange(1, 1);
    } catch (_) {}
  }

  function initKeyboard() {
    // Sticky modifier taps (tap = armed, double-tap = locked, tap again = off)
    document.querySelectorAll('.mod-btn').forEach((btn) => {
      btn.addEventListener('click', () => {
        const mod = btn.dataset.mod;
        const now = performance.now();
        const prevTap = state.modLastTap[mod] || 0;
        state.modLastTap[mod] = now;

        const cur = state.mods[mod];
        if (cur === 'off') {
          state.mods[mod] = 'armed';
        } else if (cur === 'armed' && (now - prevTap) < 400) {
          state.mods[mod] = 'locked';
        } else {
          state.mods[mod] = 'off';
        }
        renderModifiers();
      });
    });

    kbdReleaseMods.addEventListener('click', () => {
      clearAllModifiers(true);
      updateLastSent('All keys released');
    });

    // Live vs Compose sub-tabs
    const setKbdSubMode = (compose) => {
      kbdLiveTab.classList.toggle('is-active', !compose);
      kbdLiveTab.setAttribute('aria-pressed', String(!compose));
      kbdComposeTab.classList.toggle('is-active', compose);
      kbdComposeTab.setAttribute('aria-pressed', String(compose));
      liveTypeBox.hidden = compose;
      composeForm.hidden = !compose;
      if (compose) {
        composeInput.focus();
      } else {
        resetLiveInput();
        liveInput.focus();
      }
    };
    kbdLiveTab.addEventListener('click', () => setKbdSubMode(false));
    kbdComposeTab.addEventListener('click', () => setKbdSubMode(true));
    focusKbdBtn.addEventListener('click', () => {
      resetLiveInput();
      liveInput.focus();
    });

    // Live Input streaming with IME safety & sentinel backspace
    liveInput.addEventListener('focus', () => {
      if (!liveInput.value.startsWith(SENTINEL)) {
        resetLiveInput();
      }
    });

    liveInput.addEventListener('compositionstart', () => {
      state.composing = true;
    });

    liveInput.addEventListener('compositionend', (e) => {
      state.composing = false;
      const inserted = (e.data || '').replaceAll(SENTINEL, '');
      if (inserted) {
        sendTextWithModifiers(inserted);
      }
      resetLiveInput();
    });

    liveInput.addEventListener('keydown', (e) => {
      if (e.isComposing || e.keyCode === 229 || state.composing) {
        return;
      }
      if (e.key === 'Enter') {
        e.preventDefault();
        sendKeyWithModifiers('enter');
        resetLiveInput();
      } else if (e.key === 'Backspace') {
        e.preventDefault();
        sendKeyWithModifiers('backspace');
        resetLiveInput();
      } else if (e.key === 'Tab') {
        e.preventDefault();
        sendKeyWithModifiers('tab');
      } else if (e.key === 'Escape') {
        e.preventDefault();
        sendKeyWithModifiers('escape');
      }
    });

    liveInput.addEventListener('input', (e) => {
      if (state.composing || e.isComposing) return;
      const val = liveInput.value;

      // Mobile virtual keyboard backspace removed our sentinel character
      if (val.length === 0 || e.inputType === 'deleteContentBackward') {
        sendKeyWithModifiers('backspace');
        resetLiveInput();
        return;
      }

      const cleaned = val.replaceAll(SENTINEL, '');
      if (cleaned.length > 0) {
        if (cleaned === '\n') {
          sendKeyWithModifiers('enter');
        } else {
          sendTextWithModifiers(cleaned);
        }
      }
      resetLiveInput();
    });

    // Compose & Send form (IME-safe Enter submit)
    composeInput.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && !e.shiftKey) {
        e.preventDefault();
        if (e.isComposing || e.keyCode === 229) return;
        composeForm.requestSubmit();
      }
    });

    const submitCompose = (appendEnter) => {
      const text = composeInput.value;
      if (text.length > 0) {
        sendRaw({ type: 'text', text });
        updateLastSent(text.length > 24 ? `${text.slice(0, 24)}…` : text);
      }
      if (appendEnter) {
        sendRaw({ type: 'key', key: 'enter' });
      }
      composeInput.value = '';
      composeInput.focus();
    };

    composeForm.addEventListener('submit', (e) => {
      e.preventDefault();
      submitCompose(false);
    });
    composeSendEnter.addEventListener('click', () => submitCompose(true));

    // Quick shortcut chips & Keys/Media deck with press-and-hold repeat on directional/vol/bksp
    const repeatableKeys = new Set([
      'backspace', 'delete', 'arrowup', 'arrowdown', 'arrowleft', 'arrowright',
      'volumeup', 'volumedown', 'pageup', 'pagedown',
    ]);

    document.querySelectorAll('[data-key], [data-combo]').forEach((btn) => {
      const key = btn.dataset.key;
      const combo = btn.dataset.combo;

      const trigger = () => {
        if (combo) {
          const parts = combo.split('+');
          const target = parts.pop();
          sendRaw({ type: 'combo', modifiers: parts, key: target });
          updateLastSent(combo);
        } else if (key) {
          sendKeyWithModifiers(key);
        }
      };

      if (key && repeatableKeys.has(key)) {
        let holdTimeout = null;
        let repeatInterval = null;
        let usedPointer = false;

        const stopRepeat = () => {
          clearTimeout(holdTimeout);
          clearInterval(repeatInterval);
          holdTimeout = null;
          repeatInterval = null;
        };

        btn.addEventListener('pointerdown', (e) => {
          if (e.button !== 0 && e.pointerType === 'mouse') return;
          usedPointer = true;
          trigger();
          holdTimeout = setTimeout(() => {
            repeatInterval = setInterval(trigger, 85);
          }, 360);
        });
        btn.addEventListener('pointerup', stopRepeat);
        btn.addEventListener('pointercancel', stopRepeat);
        btn.addEventListener('pointerleave', stopRepeat);
        btn.addEventListener('click', () => {
          if (usedPointer) {
            usedPointer = false;
            return;
          }
          trigger();
        });
      } else {
        btn.addEventListener('click', trigger);
      }
    });
  }

  // ---------- Form Wiring & Boot ----------
  pinForm.addEventListener('submit', (e) => {
    e.preventDefault();
    verifyPIN();
  });

  pinInput.addEventListener('input', () => {
    const digits = pinInput.value.replace(/\D/g, '').slice(0, 6);
    if (pinInput.value !== digits) pinInput.value = digits;
    if (digits.length === 6 && state.challengeId) {
      verifyPIN();
    }
  });

  requestPinBtn.addEventListener('click', requestPIN);
  lockBtn.addEventListener('click', lockAndDisconnect);

  // Release keys if phone switches apps or locks screen
  document.addEventListener('visibilitychange', () => {
    if (document.hidden && state.wsReady) {
      sendRaw({ type: 'release_all' });
    }
  });

  // Boot
  initSettingsUI();
  initTrackpad();
  initKeyboard();
  fetchInfo().then((ok) => {
    if (ok) {
      requestPIN();
    }
  });
})();
