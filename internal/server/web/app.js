'use strict';

(() => {
  const $ = (id) => document.getElementById(id);
  const TOKEN_KEY = 'pcr_token';

  let memoryToken = '';
  let authFailed = false;

  function readToken() {
    try {
      const stored = localStorage.getItem(TOKEN_KEY);
      if (stored) return stored;
    } catch (_) { /* localStorage indisponível */ }
    return memoryToken;
  }

  function storeToken(token) {
    memoryToken = token || '';
    try { localStorage.setItem(TOKEN_KEY, memoryToken); } catch (_) { /* memória cobre */ }
  }

  function clearToken() {
    memoryToken = '';
    try { localStorage.removeItem(TOKEN_KEY); } catch (_) { /* ignorado */ }
  }

  function readPlayerId() {
    try { return localStorage.getItem('gpcr.player') || ''; } catch (_) { return ''; }
  }

  // apiURL anexa o token salvo respeitando uma query já existente. É usado em
  // toda chamada /api/*, então a UI funciona mesmo sem cookie.
  function apiURL(path) {
    const token = readToken();
    if (!token) return path;

    const hashAt = path.indexOf('#');
    const hash = hashAt >= 0 ? path.slice(hashAt) : '';
    const base = hashAt >= 0 ? path.slice(0, hashAt) : path;
    if (/([?&])t=/.test(base)) return path;

    const sep = base.includes('?') ? '&' : '?';
    return base + sep + 't=' + encodeURIComponent(token) + hash;
  }

  // O link do QR traz ?t=<token>. Guarda antes de limpar a barra de endereço.
  (function initTokenFromURL() {
    let params;
    try { params = new URLSearchParams(location.search); } catch (_) { return; }
    const token = params.get('t');
    if (!token) return;

    storeToken(token);
    params.delete('t');
    const query = params.toString();
    const clean = location.pathname + (query ? '?' + query : '') + location.hash;
    try { history.replaceState(null, '', clean); } catch (_) { /* URL antiga */ }
  })();

  const els = {
    conn: $('conn'),
    connText: $('connText'),
    players: $('players'),
    now: $('now'),
    cover: $('cover'),
    coverWrap: $('cover').parentElement,
    coverFallback: $('coverFallback'),
    status: $('status'),
    title: $('title'),
    artist: $('artist'),
    album: $('album'),
    seekCard: $('seekCard'),
    progress: $('progress'),
    progressFill: $('progressFill'),
    progressKnob: $('progressKnob'),
    cur: $('cur'),
    dur: $('dur'),
    controls: $('controls'),
    prev: $('prev'),
    playpause: $('playpause'),
    next: $('next'),
    volumeCard: $('volumeCard'),
    mute: $('mute'),
    volume: $('volume'),
    volumeLabel: $('volumeLabel'),
    settingsCard: $('settingsCard'),
    autostart: $('autostart'),
    autostartHint: $('autostartHint'),
    autostartError: $('autostartError'),
    empty: $('empty'),
    toast: $('toast'),
    ver: $('ver'),
  };

  const app = {
    state: null,
    activeId: readPlayerId(),
    es: null,
    retry: 0,
    retryTimer: null,
    pollTimer: null,
    connected: false,
    lastEventAt: 0,
    volumeTimer: null,
    volumeHoldUntil: 0,
    autostart: { available: false, loading: true },
    seek: { pos: 0, at: 0, playing: false, len: 0, canSeek: false },
  };

  function setConnected(ok) {
    app.connected = ok;
    els.conn.classList.toggle('online', ok);
    els.conn.classList.toggle('offline', !ok);
    els.connText.textContent = ok ? 'conectado' : 'reconectando';
  }

  // markAlive registra a última prova de vida do servidor (open, state ou
  // ping). O watchdog compara com Date.now() para achar socket meio-morto.
  function markAlive() {
    app.lastEventAt = Date.now();
  }

  let toastTimer = null;
  function toast(message) {
    els.toast.textContent = message;
    els.toast.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { els.toast.hidden = true; }, 3800);
  }

  function handleUnauthorized() {
    if (authFailed) return;
    authFailed = true;
    clearToken();
    stopPolling();
    if (app.retryTimer) {
      clearTimeout(app.retryTimer);
      app.retryTimer = null;
    }
    if (app.volumeTimer) {
      clearTimeout(app.volumeTimer);
      app.volumeTimer = null;
    }
    if (app.es) {
      app.es.close();
      app.es = null;
    }
    setConnected(false);
    els.connText.textContent = 'sessão expirada';
    toast('sessão expirada — abra o QR de pareamento de novo');
  }

  function reportError(err) {
    if (err && err.status === 401) return; // handleUnauthorized já avisou
    toast(err && err.message ? err.message : 'Falha na comunicação com o computador');
  }

  async function getJSON(path, options) {
    const res = await fetch(path, Object.assign({ cache: 'no-store', credentials: 'same-origin' }, options || {}));
    if (res.status === 401) {
      handleUnauthorized();
      const err = new Error('sessão expirada — abra o QR de pareamento de novo');
      err.status = 401;
      throw err;
    }
    if (!res.ok) {
      let message = 'Falha na comunicação com o computador';
      try {
        const body = await res.json();
        if (body && body.error) message = body.error;
      } catch (_) { /* resposta sem JSON */ }
      const err = new Error(message);
      err.status = res.status;
      throw err;
    }
    return res.json();
  }

  function postJSON(path, body) {
    return getJSON(path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  }

  function hash(text) {
    let h = 0;
    for (let i = 0; i < text.length; i++) {
      h = (h * 31 + text.charCodeAt(i)) | 0;
    }
    return (h >>> 0).toString(36);
  }

  function formatTime(ms) {
    if (!Number.isFinite(ms) || ms < 0) ms = 0;
    const total = Math.floor(ms / 1000);
    const s = total % 60;
    const m = Math.floor(total / 60) % 60;
    const h = Math.floor(total / 3600);
    const two = (n) => String(n).padStart(2, '0');
    return h > 0 ? `${h}:${two(m)}:${two(s)}` : `${m}:${two(s)}`;
  }

  function activePlayer() {
    if (!app.state) return null;
    const players = app.state.players || [];
    let p = players.find((item) => item.id === app.activeId);
    if (!p) p = players.find((item) => item.status === 'Playing') || players[0];
    if (p && p.id !== app.activeId) {
      app.activeId = p.id;
      try { localStorage.setItem('gpcr.player', p.id); } catch (_) { /* modo privado */ }
    }
    return p || null;
  }

  function renderPlayers(players, active) {
    els.players.textContent = '';
    if (!players || players.length <= 1) {
      els.players.hidden = true;
      return;
    }
    els.players.hidden = false;
    for (const p of players) {
      const chip = document.createElement('button');
      chip.type = 'button';
      chip.className = 'chip' + (active && p.id === active.id ? ' active' : '');
      chip.textContent = p.identity || p.name || p.id;
      chip.title = p.name || p.id;
      chip.addEventListener('click', () => {
        app.activeId = p.id;
        try { localStorage.setItem('gpcr.player', p.id); } catch (_) { /* ignorado */ }
        render();
      });
      els.players.appendChild(chip);
    }
  }

  function setCover(player) {
    const art = player && player.track ? player.track.artUrl : '';
    if (!art) {
      els.coverWrap.classList.add('no-art');
      els.cover.removeAttribute('src');
      return;
    }
    els.coverWrap.classList.remove('no-art');
    els.cover.onload = () => els.coverWrap.classList.remove('no-art');
    els.cover.onerror = () => {
      els.coverWrap.classList.add('no-art');
      els.cover.removeAttribute('src');
    };
    els.cover.src = apiURL(`/api/art/${encodeURIComponent(player.id)}?v=${hash(art)}`);
  }

  function renderNow(player) {
    const empty = !player;
    els.now.hidden = empty;
    els.seekCard.hidden = empty;
    els.controls.hidden = empty;
    els.empty.hidden = !empty;

    if (empty) {
      app.seek = { pos: 0, at: 0, playing: false, len: 0, canSeek: false };
      return;
    }

    const track = player.track || {};
    const status = player.status || 'Stopped';
    const statusMap = { Playing: 'Tocando', Paused: 'Pausado', Stopped: 'Parado' };
    els.status.textContent = statusMap[status] || status;
    els.status.className = 'status' + (status === 'Playing' ? ' playing' : status === 'Paused' ? ' paused' : '');
    els.title.textContent = track.title || player.identity || player.id || 'Sem título';
    els.artist.textContent = track.artist || '';
    els.album.textContent = track.album || '';
    setCover(player);

    const playing = status === 'Playing';
    els.playpause.classList.toggle('playing', playing);
    els.playpause.disabled = playing ? !player.canPause : !player.canPlay;
    els.prev.disabled = !player.canPrev;
    els.next.disabled = !player.canNext;

    const len = Number(track.lengthMs) || 0;
    const pos = Number(track.positionMs) || 0;
    app.seek = {
      pos: Math.max(0, Math.min(pos, len > 0 ? len : pos)),
      at: performance.now(),
      playing,
      len,
      canSeek: !!player.canSeek && len > 0,
    };
    els.progress.classList.toggle('disabled', !app.seek.canSeek);
    els.progress.setAttribute('aria-valuemax', String(len));
    els.dur.textContent = formatTime(len);
    paintProgress();
  }

  function paintProgress() {
    if (!app.state) return;
    const seek = app.seek;
    let pos = seek.pos;
    if (seek.playing) pos += performance.now() - seek.at;
    if (seek.len > 0) pos = Math.min(pos, seek.len);
    const pct = seek.len > 0 ? Math.max(0, Math.min(100, (pos / seek.len) * 100)) : 0;
    els.progressFill.style.width = pct + '%';
    els.progressKnob.style.left = pct + '%';
    els.cur.textContent = formatTime(pos);
    els.progress.setAttribute('aria-valuenow', String(Math.round(pos)));
  }

  function renderVolume(volume, supported) {
    if (!supported || !volume) {
      els.volumeCard.hidden = true;
      return;
    }
    els.volumeCard.hidden = false;
    if (Date.now() >= app.volumeHoldUntil) {
      els.volume.value = String(volume.level);
      els.volumeLabel.textContent = volume.level + '%';
    }
    els.mute.textContent = volume.muted ? '🔇' : '🔊';
    els.mute.classList.toggle('muted', !!volume.muted);
    els.mute.setAttribute('aria-label', volume.muted ? 'Desativar mudo' : 'Ativar mudo');
    els.mute.title = volume.muted ? 'Desmutar' : 'Mutar';
  }

  function showAutostartError(message) {
    els.autostartError.textContent = message;
    els.autostartError.hidden = false;
  }

  // O cartão de autostart é ajuste de desktop. O CSS o esconde em telas
  // estreitas ou ponteiro grosso; quando oculto (ou ausente) não vale gastar
  // GET /api/autostart nem registrar listeners.
  function autostartVisible() {
    if (!els.settingsCard || !els.autostart) return false;
    return els.settingsCard.offsetParent !== null;
  }

  function renderAutostart(info) {
    app.autostart.loading = false;
    app.autostart.available = !!(info && info.available);
    els.autostart.checked = !!(info && info.enabled);
    els.autostart.disabled = !app.autostart.available;
    els.settingsCard.classList.toggle('unavailable', !app.autostart.available);
    if (app.autostart.available) {
      els.autostartHint.hidden = false;
      els.autostartError.hidden = true;
      els.autostartError.textContent = '';
    } else {
      els.autostartHint.hidden = true;
      showAutostartError((info && info.error) || 'autostart indisponível');
    }
  }

  async function loadAutostart() {
    try {
      renderAutostart(await getJSON(apiURL('/api/autostart')));
    } catch (err) {
      app.autostart.loading = false;
      if (err.status === 401) return;
      showAutostartError(err.message || 'não foi possível ler o autostart');
      reportError(err);
    }
  }

  function render() {
    const state = app.state;
    if (!state) return;
    els.ver.textContent = state.version || '';
    const players = state.players || [];
    const active = activePlayer();
    renderPlayers(players, active);
    renderNow(active);
    const caps = state.capabilities || {};
    renderVolume(state.volume, !!caps.volume);
  }

  function applyState(state) {
    app.state = state;
    render();
  }

  async function fetchState() {
    if (authFailed) return false;
    try {
      const state = await getJSON(apiURL('/api/state'));
      applyState(state);
      // Sem EventSource o polling é a única via de estado: HTTP ok já significa
      // conectado (com SSE quem liga o indicador é o onopen/ping).
      if (!('EventSource' in window)) setConnected(true);
      return true;
    } catch (_) {
      // 401 já passou por handleUnauthorized; demais falhas viram bolinha
      // vermelha sem toast repetido a cada polling.
      return false;
    }
  }

  function stopPolling() {
    if (app.pollTimer) {
      clearInterval(app.pollTimer);
      app.pollTimer = null;
    }
  }

  function startPolling() {
    if (authFailed || app.pollTimer) return;
    fetchState();
    app.pollTimer = setInterval(fetchState, 3000);
  }

  function scheduleReconnect() {
    // Idempotente: um segundo 'error' do mesmo EventSource não pode consumir
    // outra tentativa do backoff (o timer já agendado é a tentativa pendente).
    if (authFailed || app.retryTimer) return;
    // Teto curto (8 s) de propósito: com o celular em segundo plano o
    // navegador congela timers, então backoff longo deixaria a PWA "presa"
    // por dezenas de segundos ao voltar para a aba.
    const base = Math.min(8000, 400 * Math.pow(2, app.retry));
    // Jitter de ±20% evita que abas/dispositivos reconectem em sincronia.
    const delay = Math.round(base * (0.8 + Math.random() * 0.4));
    app.retry = Math.min(app.retry + 1, 4);
    // Zera a referência ao disparar: o watchdog usa "sem retry pendente" para
    // saber que nada mais vai tentar reconectar.
    app.retryTimer = setTimeout(() => {
      app.retryTimer = null;
      connectSSE();
    }, delay);
  }

  // forceReconnect ignora o backoff: usado quando o estado muda de forma
  // detectável (aba visível, rede voltou, bfcache). connectSSE já fecha a
  // conexão anterior, então chamadas repetidas são seguras.
  function forceReconnect() {
    if (authFailed) return;
    app.retry = 0;
    if (app.retryTimer) {
      clearTimeout(app.retryTimer);
      app.retryTimer = null;
    }
    fetchState();
    connectSSE();
  }

  function connectSSE() {
    if (authFailed) return;
    if (!('EventSource' in window)) {
      startPolling();
      return;
    }
    if (app.es) {
      app.es.close();
      app.es = null;
    }
    const es = new EventSource(apiURL('/api/events'));
    app.es = es;

    es.onopen = () => {
      app.retry = 0;
      markAlive();
      stopPolling();
      setConnected(true);
    };
    es.addEventListener('ping', () => {
      markAlive();
      setConnected(true);
    });
    es.addEventListener('state', (event) => {
      try {
        applyState(JSON.parse(event.data));
        markAlive();
        setConnected(true);
      } catch (_) {
        /* evento malformado: o próximo tick corrige */
      }
    });
    es.onerror = () => {
      // Já substituído por outra conexão (forceReconnect/watchdog): ignora o
      // erro atrasado para não derrubar nem reagendar a conexão nova.
      if (app.es !== es) return;
      setConnected(false);
      es.close();
      app.es = null;
      if (authFailed) return;
      startPolling();
      scheduleReconnect();
    };
  }

  async function runAction(action, extra) {
    const player = activePlayer();
    if (!player) return;
    try {
      const body = Object.assign({ action }, extra || {});
      await postJSON(apiURL(`/api/players/${encodeURIComponent(player.id)}/action`), body);
    } catch (err) {
      reportError(err);
      fetchState();
    }
  }

  els.playpause.addEventListener('click', () => runAction('playpause'));
  els.prev.addEventListener('click', () => runAction('prev'));
  els.next.addEventListener('click', () => runAction('next'));

  function seekToClientX(clientX) {
    const seek = app.seek;
    const player = activePlayer();
    if (!player || !seek.canSeek || seek.len <= 0) return;
    const rect = els.progress.getBoundingClientRect();
    if (rect.width <= 0) return;
    const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
    const pos = Math.round(ratio * seek.len);
    seek.pos = pos;
    seek.at = performance.now();
    paintProgress();
    runAction('setpos', { positionMs: pos });
  }

  els.progress.addEventListener('click', (event) => seekToClientX(event.clientX));
  els.progress.addEventListener('keydown', (event) => {
    if (event.key !== 'Enter' && event.key !== ' ') return;
    event.preventDefault();
    const rect = els.progress.getBoundingClientRect();
    seekToClientX(rect.left + rect.width * 0.5);
  });

  els.volume.addEventListener('input', () => {
    const level = Number(els.volume.value);
    els.volumeLabel.textContent = level + '%';
    app.volumeHoldUntil = Date.now() + 1500;
    clearTimeout(app.volumeTimer);
    app.volumeTimer = setTimeout(async () => {
      try {
        await postJSON(apiURL('/api/volume'), { level });
      } catch (err) {
        reportError(err);
        fetchState();
      }
    }, 120);
  });

  els.mute.addEventListener('click', async () => {
    const volume = app.state && app.state.volume;
    if (!volume) return;
    const muted = !volume.muted;
    volume.muted = muted;
    renderVolume(volume, true);
    try {
      await postJSON(apiURL('/api/mute'), { muted });
    } catch (err) {
      reportError(err);
      fetchState();
    }
  });

  if (autostartVisible()) {
    els.autostart.addEventListener('change', async () => {
      if (app.autostart.loading) return;
      const enabled = els.autostart.checked;
      els.autostart.disabled = true;
      els.autostartError.hidden = true;
      try {
        renderAutostart(await postJSON(apiURL('/api/autostart'), { enabled }));
      } catch (err) {
        els.autostart.checked = !enabled;
        if (err.status !== 401) {
          showAutostartError(err.message || 'não foi possível atualizar o autostart');
          reportError(err);
        }
        els.autostart.disabled = !app.autostart.available;
      }
    });
  }

  els.conn.addEventListener('click', () => {
    if (authFailed) {
      toast('sessão expirada — abra o QR de pareamento de novo');
      return;
    }
    if (app.connected) return;
    fetchState();
  });

  // Ao voltar de outra aba o navegador pode ter congelado o EventSource e os
  // timers de backoff; reconecta na hora em vez de esperar o watchdog.
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible' && !authFailed) forceReconnect();
  });

  window.addEventListener('online', () => forceReconnect());

  // bfcache: a página volta congelada de outra navegação, com o SSE morto.
  window.addEventListener('pageshow', (event) => {
    if (event.persisted) forceReconnect();
  });

  // Watchdog de 5 s: o EventSource nem sempre emite erro quando o socket fica
  // meio-morto (Wi-Fi mudou, proxy derrubou em silêncio). Sem tráfego por mais
  // de 20 s (o ping chega a cada 10 s) forçamos uma reconexão limpa.
  setInterval(() => {
    if (document.visibilityState !== 'visible' || authFailed) return;
    // Sem EventSource quem cobre o estado é o polling; não há o que vigiar.
    if (!('EventSource' in window)) return;
    if (app.connected) {
      if (Date.now() - app.lastEventAt > 20000) connectSSE();
      return;
    }
    // Ninguém vai reconectar: sem retry agendado e sem tentativa em curso
    // (readyState 0 = CONNECTING). Aqui não se zera o backoff — este é o
    // caminho automático; o reset fica para gatilhos explícitos (aba visível,
    // rede voltou, bfcache).
    if (app.retryTimer) return;
    if (app.es && app.es.readyState === 0) return;
    connectSSE();
  }, 5000);

  setInterval(paintProgress, 500);
  setConnected(false);
  fetchState();
  if (autostartVisible()) loadAutostart();
  connectSSE();

  if ('serviceWorker' in navigator) {
    window.addEventListener('load', () => {
      navigator.serviceWorker.register('/sw.js').catch(() => {
        /* offline/PWA é melhoria; a UI funciona sem o service worker */
      });
    });
  }
})();
