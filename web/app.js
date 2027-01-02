(() => {
  'use strict';

  const SENTINEL = '\u200B';
  const SETTINGS_KEY = 'desktap_settings_v1';

  const defaultSettings = {
    sensitivity: 1.6,
    scrollSpeed: 1.4,
    naturalScroll: true,
    tapToClick: true,
    scrollbarPosition: 'right', // 'right' | 'left' | 'off'
    scrollbarNaturalScroll: false,
    theme: 'system',
    micGain: 1.0,
    micNoiseSuppression: true,
    micEchoCancellation: true,
    micAutoGain: true,
    micMode: 'toggle', // 'toggle' | 'ptt'
  };

  let settings = loadSettings();
  let state = {
    hostName: 'Windows PC',
    hostVersion: '',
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
    audioStatus: {
      vbcableInstalled: false,
      vbcableInstalling: false,
      selectedDevice: '',
      devices: [],
      micActive: false,
      lastError: '',
    },
    micStreaming: false,
    micStarting: false,
    micSessionGen: 0,
    pttHeld: false,
    micCtx: null,
    micStream: null,
    micNode: null,
    micSource: null,
    micWorkletURL: null,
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
  const trackpadScrollbar = $('trackpad-scrollbar');
  const trackpadScrollThumb = $('trackpad-scroll-thumb');
  const trackpadHint = $('trackpad-hint');
  const gestureHud = $('gesture-hud');
  const quickKbdBtn = $('quick-kbd-btn');
  const quickTrackpadBtn = $('quick-trackpad-btn');
  const btnLeftClick = $('btn-left-click');
  const btnDragLock = $('btn-drag-lock');
  const btnRightClick = $('btn-right-click');

  const kbdLiveTab = $('kbd-live-tab');
  const kbdComposeTab = $('kbd-compose-tab');
  const kbdReleaseMods = $('kbd-release-mods');
  const liveTypeBox = $('live-type-box');
  const liveStatusLabel = $('live-status-label');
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
  const optScrollbarPosition = $('opt-scrollbar-position');
  const optScrollbarNatural = $('opt-scrollbar-natural');
  const optScrollbarNaturalRow = $('opt-scrollbar-natural-row');
  const optTheme = $('opt-theme');

  const confirmDialog = $('confirm-dialog');
  const confirmTitle = $('confirm-title');
  const confirmMessage = $('confirm-message');
  const closeConfirmBtn = $('close-confirm-btn');
  const confirmCancelBtn = $('confirm-cancel-btn');
  const confirmOkBtn = $('confirm-ok-btn');

  const tabMic = $('tab-mic');
  const micModeToggle = $('mic-mode-toggle');
  const micModePtt = $('mic-mode-ptt');
  const micStatePill = $('mic-state-pill');
  const micMainBtn = $('mic-main-btn');
  const micOrbLabel = $('mic-orb-label');
  const micVuFill = $('mic-vu-fill');
  const micHint = $('mic-hint');
  const micError = $('mic-error');
  const optMicGain = $('opt-mic-gain');
  const optMicGainVal = $('opt-mic-gain-val');
  const optMicNs = $('opt-mic-ns');
  const optMicEc = $('opt-mic-ec');
  const optMicAgc = $('opt-mic-agc');
  const optAudioDevice = $('opt-audio-device');
  const vbcableBadge = $('vbcable-badge');
  const vbcableDesc = $('vbcable-desc');
  const installVbcableBtn = $('install-vbcable-btn');
  const recheckVbcableBtn = $('recheck-vbcable-btn');
  const appVersionBadge = $('app-version-badge');
  const updateBadge = $('update-badge');
  const updateDesc = $('update-desc');
  const checkUpdateBtn = $('check-update-btn');
  const applyUpdateBtn = $('apply-update-btn');

  function loadSettings() {
    try {
      const raw = localStorage.getItem(SETTINGS_KEY);
      if (raw) {
        const parsed = JSON.parse(raw);
        // Migrate legacy boolean showScrollbar setting if present
        if (parsed.scrollbarPosition === undefined && typeof parsed.showScrollbar === 'boolean') {
          parsed.scrollbarPosition = parsed.showScrollbar ? 'right' : 'off';
        }
        delete parsed.showScrollbar;
        return { ...defaultSettings, ...parsed };
      }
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

  function applyScrollbarPosition(pos) {
    const normalized = pos === 'left' || pos === 'off' ? pos : 'right';
    const row = trackpadSurface ? trackpadSurface.parentElement : null;
    if (trackpadScrollbar) {
      trackpadScrollbar.hidden = normalized === 'off';
    }
    if (row) {
      row.classList.toggle('is-scrollbar-left', normalized === 'left');
    }
    if (optScrollbarNatural) {
      optScrollbarNatural.disabled = normalized === 'off';
    }
    if (optScrollbarNaturalRow) {
      optScrollbarNaturalRow.classList.toggle('is-disabled', normalized === 'off');
    }
  }

  function initSettingsUI() {
    applyTheme(settings.theme);
    applyScrollbarPosition(settings.scrollbarPosition);
    optSensitivity.value = String(settings.sensitivity);
    optSensitivityVal.textContent = `${settings.sensitivity.toFixed(1)}x`;
    optScroll.value = String(settings.scrollSpeed);
    optScrollVal.textContent = `${settings.scrollSpeed.toFixed(1)}x`;
    optNaturalScroll.checked = !!settings.naturalScroll;
    optTapClick.checked = !!settings.tapToClick;
    if (optScrollbarPosition) optScrollbarPosition.value = settings.scrollbarPosition || 'right';
    if (optScrollbarNatural) optScrollbarNatural.checked = !!settings.scrollbarNaturalScroll;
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
    if (optScrollbarPosition) {
      optScrollbarPosition.addEventListener('change', () => {
        settings.scrollbarPosition = optScrollbarPosition.value;
        applyScrollbarPosition(settings.scrollbarPosition);
        saveSettings();
      });
    }
    if (optScrollbarNatural) {
      optScrollbarNatural.addEventListener('change', () => {
        settings.scrollbarNaturalScroll = optScrollbarNatural.checked;
        saveSettings();
      });
    }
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
      if (data.version) {
        state.hostVersion = data.version;
        if (appVersionBadge) {
          appVersionBadge.textContent = `v${data.version}`;
        }
        if (updateBadge && updateBadge.className === 'driver-badge') {
          updateBadge.textContent = `v${data.version}`;
        }
      }
      hostBadge.textContent = `Host: ${state.hostName}`;
      pcNameEl.textContent = state.hostName;
      if (data.audio) applyAudioStatus(data.audio);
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
      if (data.audio) applyAudioStatus(data.audio);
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
    stopMic(false);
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
        if (msg.audio) applyAudioStatus(msg.audio);
        setPausedUI(!!msg.paused);
        setConnUI(state.paused ? 'warn' : '', state.paused ? 'Paused on PC' : 'Connected');
        state.pingTimer = setInterval(() => sendRaw({ type: 'ping' }), 25000);
      } else if (msg.type === 'audio_status' && msg.audio) {
        applyAudioStatus(msg.audio);
        if (!msg.audio.micActive && state.micStreaming) {
          stopMic(false);
        }
      } else if (msg.type === 'mic_error') {
        if (msg.audio) applyAudioStatus(msg.audio);
        stopMic(false);
        showMicError(msg.error || 'PC could not start virtual microphone.');
      } else if (msg.type === 'pause') {
        setPausedUI(!!msg.paused);
        if (msg.paused && state.micStreaming) {
          stopMic(false);
        }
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
      if (state.micStreaming) {
        stopMic(false);
      }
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
    mic: $('panel-mic'),
  };

  function setMode(mode) {
    if (mode === 'mic' && !state.audioStatus.vbcableInstalled) {
      return;
    }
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

  if (quickTrackpadBtn) {
    quickTrackpadBtn.addEventListener('click', () => {
      setMode('trackpad');
    });
  }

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

    // Dedicated right-side vertical scrollbar (works alongside 2-finger scroll)
    if (trackpadScrollbar) {
      let scrollPointerId = null;
      let lastScrollY = 0;
      let startScrollY = 0;

      const updateThumb = (dyFromStart) => {
        if (!trackpadScrollThumb) return;
        const maxOffset = Math.max(0, (trackpadScrollbar.clientHeight - trackpadScrollThumb.clientHeight) / 2 - 8);
        const clamped = Math.max(-maxOffset, Math.min(maxOffset, dyFromStart));
        trackpadScrollThumb.style.transform = `translateY(${clamped}px)`;
      };

      const endScroll = (e) => {
        if (scrollPointerId === null || (e && e.pointerId !== scrollPointerId)) return;
        scrollPointerId = null;
        trackpadScrollbar.classList.remove('is-scrolling');
        if (trackpadScrollThumb) {
          trackpadScrollThumb.style.transform = 'translateY(0px)';
        }
      };

      trackpadScrollbar.addEventListener('pointerdown', (e) => {
        e.preventDefault();
        scrollPointerId = e.pointerId;
        lastScrollY = e.clientY;
        startScrollY = e.clientY;
        trackpadScrollbar.classList.add('is-scrolling');
        try { trackpadScrollbar.setPointerCapture(e.pointerId); } catch (_) {}
      });

      trackpadScrollbar.addEventListener('pointermove', (e) => {
        if (scrollPointerId === null || e.pointerId !== scrollPointerId) return;
        e.preventDefault();
        const rawDY = e.clientY - lastScrollY;
        lastScrollY = e.clientY;
        const dir = settings.scrollbarNaturalScroll ? 1 : -1;
        const scale = 3.2 * settings.scrollSpeed;
        queueScrollDelta(0, rawDY * scale * dir);
        updateThumb(e.clientY - startScrollY);
        showHud('Scroll');
      });

      trackpadScrollbar.addEventListener('pointerup', endScroll);
      trackpadScrollbar.addEventListener('pointercancel', endScroll);
      trackpadScrollbar.addEventListener('lostpointercapture', endScroll);
    }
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
      liveTypeBox.classList.add('is-focused');
      liveStatusLabel.textContent = 'Streaming live';
      if (!liveInput.value.startsWith(SENTINEL)) {
        resetLiveInput();
      }
    });

    liveInput.addEventListener('blur', () => {
      liveTypeBox.classList.remove('is-focused');
      liveStatusLabel.textContent = 'Tap to type';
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

  // ---------- Phone Microphone Passthrough ----------
  function showMicError(msg) {
    if (!msg) {
      micError.textContent = '';
      micError.hidden = true;
      return;
    }
    micError.textContent = msg;
    micError.hidden = false;
  }

  function applyAudioStatus(st) {
    if (!st) return;
    state.audioStatus = { ...state.audioStatus, ...st };
    const installed = !!state.audioStatus.vbcableInstalled;
    const installing = !!state.audioStatus.vbcableInstalling;

    // Keep Mic tab disabled until VB-CABLE is installed on the PC
    tabMic.disabled = !installed;
    tabMic.title = installed
      ? 'Use phone microphone on PC'
      : 'Install VB-CABLE in Settings to enable Phone Mic';
    if (!installed && state.mode === 'mic') {
      setMode('trackpad');
    }

    // Settings driver status card
    if (installing) {
      vbcableBadge.textContent = 'Installing…';
      vbcableBadge.className = 'driver-badge is-busy';
      vbcableDesc.textContent = 'Installing VB-Audio Virtual Cable on your PC (approve UAC/driver prompt on PC if shown)…';
      installVbcableBtn.hidden = false;
      installVbcableBtn.disabled = true;
      installVbcableBtn.textContent = 'Installing on PC…';
    } else if (installed) {
      vbcableBadge.textContent = 'Ready';
      vbcableBadge.className = 'driver-badge is-ready';
      vbcableDesc.textContent = `Detected "${state.audioStatus.vbcableDevice || 'CABLE Input'}". Select "CABLE Output" as your Microphone in Windows, Discord, Zoom, or OBS.`;
      installVbcableBtn.hidden = true;
    } else {
      vbcableBadge.textContent = 'Not Installed';
      vbcableBadge.className = 'driver-badge';
      vbcableDesc.textContent = state.audioStatus.lastError
        ? `Last install attempt failed: ${state.audioStatus.lastError}`
        : 'Install VB-Audio Virtual Cable on your PC to enable Phone Microphone passthrough.';
      installVbcableBtn.hidden = false;
      installVbcableBtn.disabled = false;
      installVbcableBtn.textContent = 'Install VB-CABLE on PC';
    }

    // Populate audio output target dropdown
    const devices = Array.isArray(state.audioStatus.devices) ? state.audioStatus.devices : [];
    const curVal = state.audioStatus.selectedDevice || '';
    optAudioDevice.innerHTML = '';
    for (const d of devices) {
      const opt = document.createElement('option');
      opt.value = d.name;
      opt.textContent = d.isVBCable ? `${d.name} (Virtual Mic)` : d.name;
      if (d.name === curVal) opt.selected = true;
      optAudioDevice.appendChild(opt);
    }
    if (curVal) {
      micHint.textContent = `Routing audio to: ${curVal}`;
    }
  }

  function updateMicUI() {
    const live = state.micStreaming;
    const isPtt = settings.micMode === 'ptt';
    micMainBtn.classList.toggle('is-live', live);
    micMainBtn.setAttribute('aria-pressed', String(live));
    tabMic.classList.toggle('is-live-tab', live);
    micStatePill.classList.toggle('is-live', live);
    micStatePill.textContent = live ? 'LIVE' : 'Muted';
    if (live) {
      micOrbLabel.textContent = isPtt ? 'Speaking…' : 'Tap to Mute';
    } else {
      micOrbLabel.textContent = isPtt ? 'Hold to Talk' : 'Tap to Speak';
    }
    if (!live) {
      micVuFill.style.inlineSize = '0%';
    }
  }

  function sendPCMChunk(floatSamples) {
    if (!state.micStreaming || !state.ws || state.ws.readyState !== WebSocket.OPEN) return;
    const gain = settings.micGain || 1.0;
    const out = new Int16Array(floatSamples.length);
    let sumSq = 0;
    for (let i = 0; i < floatSamples.length; i++) {
      let s = floatSamples[i] * gain;
      if (s > 1) s = 1;
      else if (s < -1) s = -1;
      sumSq += s * s;
      out[i] = s < 0 ? (s * 0x8000) | 0 : (s * 0x7fff) | 0;
    }
    const rms = Math.sqrt(sumSq / floatSamples.length);
    const pct = Math.min(100, Math.round(rms * 260));
    micVuFill.style.inlineSize = `${pct}%`;

    // Guard against backpressure buildup on flaky Wi-Fi
    if (state.ws.bufferedAmount < 32768) {
      state.ws.send(out.buffer);
    }
  }

  async function startMic() {
    if (state.micStreaming || state.micStarting) return;
    if (settings.micMode === 'ptt' && !state.pttHeld) return;
    if (!state.audioStatus.vbcableInstalled) {
      showMicError('Install VB-CABLE in Settings first.');
      return;
    }
    if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
      showMicError('Microphone access requires HTTPS. Make sure you opened DeskTap via https://.');
      return;
    }
    showMicError('');
    const gen = ++state.micSessionGen;
    const isCanceled = () => gen !== state.micSessionGen || (settings.micMode === 'ptt' && !state.pttHeld);
    let stream = null;
    let ctx = null;
    let workletURL = null;
    state.micStarting = true;
    try {
      stream = await navigator.mediaDevices.getUserMedia({
        audio: {
          channelCount: 1,
          noiseSuppression: !!settings.micNoiseSuppression,
          echoCancellation: !!settings.micEchoCancellation,
          autoGainControl: !!settings.micAutoGain,
        },
        video: false,
      });
      if (isCanceled()) {
        try { stream.getTracks().forEach((t) => t.stop()); } catch (_) {}
        return;
      }

      const AudioCtx = window.AudioContext || window.webkitAudioContext;
      ctx = new AudioCtx({ sampleRate: 48000, latencyHint: 'interactive' });
      if (ctx.state === 'suspended') {
        await ctx.resume();
        if (isCanceled()) {
          try { stream.getTracks().forEach((t) => t.stop()); } catch (_) {}
          try { ctx.close(); } catch (_) {}
          return;
        }
      }
      const source = ctx.createMediaStreamSource(stream);

      let node = null;
      if (ctx.audioWorklet && typeof AudioWorkletNode !== 'undefined') {
        const workletCode = `
          class DeskTapMicProcessor extends AudioWorkletProcessor {
            constructor() {
              super();
              this._buf = new Float32Array(960);
              this._off = 0;
            }
            process(inputs) {
              const input = inputs[0];
              if (!input || !input[0]) return true;
              const ch = input[0];
              let i = 0;
              while (i < ch.length) {
                const take = Math.min(ch.length - i, this._buf.length - this._off);
                this._buf.set(ch.subarray(i, i + take), this._off);
                this._off += take;
                i += take;
                if (this._off >= this._buf.length) {
                  this.port.postMessage(this._buf.slice(0));
                  this._off = 0;
                }
              }
              return true;
            }
          }
          registerProcessor('desktap-mic-processor', DeskTapMicProcessor);
        `;
        workletURL = URL.createObjectURL(new Blob([workletCode], { type: 'application/javascript' }));
        await ctx.audioWorklet.addModule(workletURL);
        if (isCanceled()) {
          try { stream.getTracks().forEach((t) => t.stop()); } catch (_) {}
          try { ctx.close(); } catch (_) {}
          try { URL.revokeObjectURL(workletURL); } catch (_) {}
          return;
        }
        node = new AudioWorkletNode(ctx, 'desktap-mic-processor');
        node.port.onmessage = (ev) => sendPCMChunk(ev.data);
        source.connect(node);
        // Connect silently to destination so mobile browsers keep the worklet clock alive
        const silentGain = ctx.createGain();
        silentGain.gain.value = 0;
        node.connect(silentGain);
        silentGain.connect(ctx.destination);
      } else {
        // Fallback for older mobile browsers without AudioWorklet
        const sp = ctx.createScriptProcessor(1024, 1, 1);
        sp.onaudioprocess = (ev) => sendPCMChunk(ev.inputBuffer.getChannelData(0));
        source.connect(sp);
        sp.connect(ctx.destination);
        node = sp;
      }

      if (isCanceled()) {
        try { node.disconnect(); } catch (_) {}
        try { source.disconnect(); } catch (_) {}
        try { stream.getTracks().forEach((t) => t.stop()); } catch (_) {}
        try { ctx.close(); } catch (_) {}
        if (workletURL) {
          try { URL.revokeObjectURL(workletURL); } catch (_) {}
        }
        return;
      }

      state.micCtx = ctx;
      state.micStream = stream;
      state.micNode = node;
      state.micSource = source;
      state.micWorkletURL = workletURL;
      state.micStreaming = true;
      sendRaw({ type: 'mic_start', sampleRate: Math.round(ctx.sampleRate) });
      updateMicUI();
    } catch (err) {
      if (stream) {
        try { stream.getTracks().forEach((t) => t.stop()); } catch (_) {}
      }
      if (ctx) {
        try { ctx.close(); } catch (_) {}
      }
      if (workletURL) {
        try { URL.revokeObjectURL(workletURL); } catch (_) {}
      }
      if (gen === state.micSessionGen) {
        stopMic(false);
        showMicError(err && err.message ? `Microphone error: ${err.message}` : 'Microphone permission denied.');
      }
    } finally {
      if (gen === state.micSessionGen) {
        state.micStarting = false;
      }
    }
  }

  function stopMic(notifyServer = true) {
    state.micSessionGen++;
    state.micStarting = false;
    const wasStreaming = state.micStreaming;
    state.micStreaming = false;
    if (state.micNode) {
      try { state.micNode.disconnect(); } catch (_) {}
      state.micNode = null;
    }
    if (state.micSource) {
      try { state.micSource.disconnect(); } catch (_) {}
      state.micSource = null;
    }
    if (state.micStream) {
      try { state.micStream.getTracks().forEach((t) => t.stop()); } catch (_) {}
      state.micStream = null;
    }
    if (state.micCtx) {
      try { state.micCtx.close(); } catch (_) {}
      state.micCtx = null;
    }
    if (state.micWorkletURL) {
      try { URL.revokeObjectURL(state.micWorkletURL); } catch (_) {}
      state.micWorkletURL = null;
    }
    if (notifyServer && wasStreaming) {
      sendRaw({ type: 'mic_stop' });
    }
    updateMicUI();
  }

  function initMicUI() {
    const applyMicMode = (mode) => {
      settings.micMode = mode;
      saveSettings();
      const isPtt = mode === 'ptt';
      state.pttHeld = false;
      micModeToggle.classList.toggle('is-active', !isPtt);
      micModeToggle.setAttribute('aria-pressed', String(!isPtt));
      micModePtt.classList.toggle('is-active', isPtt);
      micModePtt.setAttribute('aria-pressed', String(isPtt));
      if (state.micStreaming || state.micStarting) stopMic(true);
      updateMicUI();
    };
    micModeToggle.addEventListener('click', () => applyMicMode('toggle'));
    micModePtt.addEventListener('click', () => applyMicMode('ptt'));

    // Toggle vs Push-to-Talk interactions on the big mic orb
    micMainBtn.addEventListener('pointerdown', (e) => {
      if (settings.micMode !== 'ptt') return;
      e.preventDefault();
      state.pttHeld = true;
      try { micMainBtn.setPointerCapture(e.pointerId); } catch (_) {}
      startMic();
    });
    const endPtt = () => {
      if (!state.pttHeld) return;
      state.pttHeld = false;
      stopMic(true);
    };
    micMainBtn.addEventListener('pointerup', endPtt);
    micMainBtn.addEventListener('pointercancel', endPtt);
    micMainBtn.addEventListener('lostpointercapture', endPtt);
    micMainBtn.addEventListener('click', () => {
      if (settings.micMode !== 'toggle') return;
      if (state.micStreaming) {
        stopMic(true);
      } else {
        startMic();
      }
    });

    // Audio controls
    optMicGain.value = String(settings.micGain);
    optMicGainVal.textContent = `${settings.micGain.toFixed(1)}x`;
    optMicNs.checked = !!settings.micNoiseSuppression;
    optMicEc.checked = !!settings.micEchoCancellation;
    optMicAgc.checked = !!settings.micAutoGain;

    optMicGain.addEventListener('input', () => {
      settings.micGain = parseFloat(optMicGain.value);
      optMicGainVal.textContent = `${settings.micGain.toFixed(1)}x`;
      saveSettings();
    });

    const restartIfStreaming = () => {
      if (state.micStreaming && settings.micMode === 'toggle') {
        stopMic(true);
        setTimeout(() => startMic(), 120);
      }
    };
    optMicNs.addEventListener('change', () => {
      settings.micNoiseSuppression = optMicNs.checked;
      saveSettings();
      restartIfStreaming();
    });
    optMicEc.addEventListener('change', () => {
      settings.micEchoCancellation = optMicEc.checked;
      saveSettings();
      restartIfStreaming();
    });
    optMicAgc.addEventListener('change', () => {
      settings.micAutoGain = optMicAgc.checked;
      saveSettings();
      restartIfStreaming();
    });

    optAudioDevice.addEventListener('change', async () => {
      if (!state.token) return;
      try {
        const res = await fetch('/api/audio/device', {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            Authorization: `Bearer ${state.token}`,
          },
          body: JSON.stringify({ device: optAudioDevice.value }),
        });
        if (res.ok) {
          applyAudioStatus(await res.json());
        }
      } catch (_) {}
    });

    // Settings VB-CABLE install & re-check buttons
    installVbcableBtn.addEventListener('click', async () => {
      if (!state.token) return;
      installVbcableBtn.disabled = true;
      installVbcableBtn.textContent = 'Starting installer on PC…';
      try {
        const res = await fetch('/api/audio/install-vbcable', {
          method: 'POST',
          headers: { Authorization: `Bearer ${state.token}` },
        });
        const data = await res.json();
        if (data && data.audio) applyAudioStatus(data.audio);
      } catch (_) {
        installVbcableBtn.disabled = false;
        installVbcableBtn.textContent = 'Install VB-CABLE on PC';
      }
    });

    recheckVbcableBtn.addEventListener('click', async () => {
      try {
        const res = await fetch('/api/audio/status', { cache: 'no-store' });
        if (res.ok) applyAudioStatus(await res.json());
      } catch (_) {}
    });

    applyMicMode(settings.micMode || 'toggle');
  }

  function initUpdateUI() {
    if (!checkUpdateBtn || !applyUpdateBtn) return;
    let pendingVersion = '';

    const setUpdateUI = (badgeText, badgeClass, descText, showApply, applyLabel) => {
      updateBadge.textContent = badgeText;
      updateBadge.className = badgeClass ? `driver-badge ${badgeClass}` : 'driver-badge';
      updateDesc.textContent = descText;
      applyUpdateBtn.hidden = !showApply;
      if (applyLabel) applyUpdateBtn.textContent = applyLabel;
    };

    checkUpdateBtn.addEventListener('click', async () => {
      if (!state.token) {
        setUpdateUI('Connect First', '', 'Connect to your PC before checking for updates.', false);
        return;
      }
      checkUpdateBtn.disabled = true;
      applyUpdateBtn.disabled = true;
      setUpdateUI('Checking…', 'is-busy', 'Checking GitHub Releases for a newer version…', false);
      try {
        const res = await fetch('/api/update/check', {
          method: 'POST',
          headers: { Authorization: `Bearer ${state.token}` },
        });
        const data = await res.json();
        if (!res.ok) {
          setUpdateUI('Check Failed', '', data.error || 'Could not check GitHub Releases.', false);
          return;
        }
        state.hostVersion = data.currentVersion || state.hostVersion;
        if (!data.updateAvailable) {
          pendingVersion = '';
          setUpdateUI(
            'Up to Date',
            'is-ready',
            `PC host is running the latest release (v${data.currentVersion}).`,
            false,
          );
          return;
        }
        pendingVersion = data.latestVersion;
        setUpdateUI(
          `v${data.latestVersion} Available`,
          'is-update',
          `New release v${data.latestVersion} is ready to install (current: v${data.currentVersion}).`,
          true,
          `Update to v${data.latestVersion}`,
        );
      } catch (_) {
        setUpdateUI('Check Failed', '', 'Network error while checking for updates.', false);
      } finally {
        checkUpdateBtn.disabled = false;
        applyUpdateBtn.disabled = false;
      }
    });

    applyUpdateBtn.addEventListener('click', async () => {
      if (!state.token) return;
      checkUpdateBtn.disabled = true;
      applyUpdateBtn.disabled = true;
      setUpdateUI(
        'Updating…',
        'is-busy',
        'Downloading, verifying SHA-256, and restarting DeskTap on your PC…',
        true,
        'Updating…',
      );
      try {
        const res = await fetch('/api/update/apply', {
          method: 'POST',
          headers: { Authorization: `Bearer ${state.token}` },
        });
        const data = await res.json();
        if (!res.ok) {
          setUpdateUI(
            'Update Failed',
            '',
            data.error || 'Could not download or apply the update.',
            !!pendingVersion,
            pendingVersion ? `Update to v${pendingVersion}` : 'Update & Restart PC',
          );
          return;
        }
        if (!data.updated) {
          pendingVersion = '';
          setUpdateUI(
            'Up to Date',
            'is-ready',
            `PC host is already running v${data.currentVersion || state.hostVersion}.`,
            false,
          );
          return;
        }

        const targetVer = data.restartingVersion || pendingVersion;
        pendingVersion = '';
        settingsDialog.close();
        returnToLockView('');
        setPinStatus(`Updating PC host to v${targetVer}… waiting for restart`);

        let updatedReady = false;
        for (let attempt = 0; attempt < 10; attempt++) {
          await new Promise((r) => setTimeout(r, 1200));
          const ok = await fetchInfo();
          if (ok && (!targetVer || state.hostVersion === targetVer)) {
            updatedReady = true;
            break;
          }
        }
        if (updatedReady) {
          setPinStatus(`Updated to v${state.hostVersion}! Tap Request PIN to reconnect.`, 'ok');
          setUpdateUI(`v${state.hostVersion}`, '', 'Check GitHub Releases for a newer DeskTap version on your PC.', false);
        } else {
          setPinStatus('Host is still restarting. Wait a moment and tap Request PIN.');
        }
      } catch (_) {
        setUpdateUI(
          'Update Failed',
          '',
          'Connection lost while starting update on PC.',
          !!pendingVersion,
          pendingVersion ? `Update to v${pendingVersion}` : 'Update & Restart PC',
        );
      } finally {
        checkUpdateBtn.disabled = false;
        applyUpdateBtn.disabled = false;
      }
    });
  }

  function initConfirmActions() {
    if (!confirmDialog) return;

    const sendPowerAction = async (action) => {
      if (!state.token) return;
      const label = action === 'restart' ? 'Restarting PC…' : 'Shutting down PC…';
      try {
        const res = await fetch('/api/system/power', {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            Authorization: `Bearer ${state.token}`,
          },
          body: JSON.stringify({ action }),
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) {
          alert(data.error || `Could not ${action} PC.`);
          return;
        }
        returnToLockView(label);
      } catch (_) {
        alert(`Network error sending ${action} request.`);
      }
    };

    const actions = {
      kill_window: {
        title: 'Kill active app?',
        getMessage: () => 'This sends Alt+F4 to close the currently focused window on your PC. Any unsaved work in that app may be lost.',
        confirmLabel: 'Kill App (Alt+F4)',
        run: async () => {
          sendRaw({ type: 'combo', modifiers: ['alt'], key: 'f4' });
          updateLastSent('alt+f4');
        },
      },
      restart: {
        title: 'Restart PC?',
        getMessage: () => `Are you sure you want to restart ${state.hostName}? All open apps will close and DeskTap will disconnect.`,
        confirmLabel: 'Restart PC',
        run: async () => {
          await sendPowerAction('restart');
        },
      },
      shutdown: {
        title: 'Shutdown PC?',
        getMessage: () => `Are you sure you want to shut down ${state.hostName}? All open apps will close and DeskTap will disconnect.`,
        confirmLabel: 'Shutdown PC',
        run: async () => {
          await sendPowerAction('shutdown');
        },
      },
    };

    let pendingAction = null;

    const closeConfirm = () => {
      pendingAction = null;
      if (confirmDialog.open) confirmDialog.close();
    };

    closeConfirmBtn.addEventListener('click', closeConfirm);
    confirmCancelBtn.addEventListener('click', closeConfirm);
    confirmDialog.addEventListener('close', () => {
      pendingAction = null;
    });

    confirmOkBtn.addEventListener('click', async () => {
      const act = pendingAction;
      closeConfirm();
      if (act) await act.run();
    });

    document.querySelectorAll('[data-confirm-action]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const cfg = actions[btn.dataset.confirmAction];
        if (!cfg) return;
        pendingAction = cfg;
        confirmTitle.textContent = cfg.title;
        confirmMessage.textContent = cfg.getMessage();
        confirmOkBtn.textContent = cfg.confirmLabel;
        confirmDialog.showModal();
        confirmCancelBtn.focus();
      });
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

  // Release keys & stop PTT if phone switches apps or locks screen
  document.addEventListener('visibilitychange', () => {
    if (document.hidden && state.wsReady) {
      sendRaw({ type: 'release_all' });
      if (settings.micMode === 'ptt' && (state.pttHeld || state.micStreaming || state.micStarting)) {
        state.pttHeld = false;
        stopMic(true);
      }
    }
  });

  // Boot
  initSettingsUI();
  initTrackpad();
  initKeyboard();
  initConfirmActions();
  initMicUI();
  initUpdateUI();
  fetchInfo().then((ok) => {
    if (ok) {
      requestPIN();
    }
  });
})();
