// Team voice: spoken replies from teammates and push-to-talk input.
// Everything runs through this Cully server and local engines. There is no
// external speech service and no always-listening mode: the microphone is open
// only while the push-to-talk control is held. Voice input is browser-only.
(function () {
  'use strict';
  const H = { 'X-Cully-UI': '1' };
  let status = { tts: { available: false, reason: 'Voice unavailable: status not loaded yet.' }, stt: { ready: false }, global: false };
  const queue = [];
  let playing = null;      // { audio, url, ctrl, src }
  let ctx = null;          // shared Web Audio context, only used when a media element is blocked
  let epoch = 0;           // bumped by stop() so in-flight requests are dropped
  const listeners = new Set();
  const emit = () => listeners.forEach((f) => { try { f(api); } catch (_) { /* listener errors are theirs */ } });

  async function refresh() {
    try {
      const res = await fetch('/api/team/voice', { credentials: 'same-origin' });
      const j = await res.json();
      if (res.ok) status = j;
      else status = { tts: { available: false, reason: j.reason || j.error || 'Voice unavailable.' }, stt: { ready: false }, global: false };
    } catch (_) {
      status = { tts: { available: false, reason: 'Voice unavailable: Cully could not be reached.' }, stt: { ready: false }, global: false };
    }
    emit();
    return status;
  }

  // One-click install of the local text-to-speech model; the server runs it and
  // we poll its progress until it is ready or failed.
  let pollTimer = 0;
  async function setupTTS() {
    try {
      const res = await fetch('/api/team/voice/setup', { method: 'POST', credentials: 'same-origin', headers: H });
      if (!res.ok && res.status !== 202) { const j = await res.json().catch(() => ({})); throw new Error(j.error || 'Could not start voice setup.'); }
    } catch (e) {
      status = Object.assign({}, status, { tts_setup: { state: 'failed', detail: e.message } }); emit(); return;
    }
    await refresh();
    watchSetup();
  }
  function watchSetup() {
    clearTimeout(pollTimer);
    const st = status.tts_setup && status.tts_setup.state;
    if (st !== 'installing') return;
    pollTimer = setTimeout(async () => { await refresh(); watchSetup(); }, 2000);
  }

  function cleanup() {
    if (!playing) return;
    const p = playing; playing = null;
    p.ctrl.abort();
    if (p.audio) { p.audio.onended = p.audio.onerror = null; p.audio.pause(); }
    if (p.src) { p.src.onended = null; try { p.src.stop(); } catch (_) { /* already stopped */ } }
    if (p.url) URL.revokeObjectURL(p.url);
  }

  async function next() {
    if (playing || !queue.length) return;
    const item = queue.shift();
    const my = epoch;
    const ctrl = new AbortController();
    playing = { audio: null, url: '', ctrl };
    try {
      const res = await fetch('/api/team/speak', {
        method: 'POST', credentials: 'same-origin', signal: ctrl.signal,
        headers: Object.assign({ 'Content-Type': 'application/json' }, H),
        body: JSON.stringify({ teammate: item.name, text: item.text }),
      });
      if (my !== epoch) return;
      if (!res.ok) {
        let j = {}; try { j = await res.json(); } catch (_) { /* not JSON */ }
        if (res.status === 503) { status.tts = { available: false, reason: j.reason || j.error }; emit(); }
        throw new Error(j.reason || j.error || 'Voice unavailable.');
      }
      const blob = await res.blob();
      if (my !== epoch) return;
      const url = URL.createObjectURL(blob);
      const audio = new Audio(url);
      playing.audio = audio; playing.url = url;
      const done = () => { if (my !== epoch) return; cleanup(); emit(); next(); };
      // The page CSP may block blob: media. Web Audio decodes the same bytes without a media element.
      let fell = false;
      const viaWebAudio = async () => {
        if (fell || my !== epoch) return; fell = true;
        try {
          const Ctx = window.AudioContext || window.webkitAudioContext;
          if (!Ctx) throw new Error('no Web Audio');
          ctx = ctx || new Ctx();
          if (ctx.state === 'suspended') await ctx.resume().catch(() => {});
          const buf = await ctx.decodeAudioData(await blob.arrayBuffer());
          if (my !== epoch || !playing) return;
          const src = ctx.createBufferSource(); src.buffer = buf; src.connect(ctx.destination);
          playing.src = src; src.onended = done; src.start();
          emit();
        } catch (_) { done(); }
      };
      audio.onended = done; audio.onerror = viaWebAudio;
      emit();
      try { await audio.play(); } catch (e) { if (e && e.name === 'AbortError') return; await viaWebAudio(); }
    } catch (e) {
      if (my !== epoch || (e && e.name === 'AbortError')) return;
      cleanup(); emit(); next();
    }
  }

  // Push to talk. Hold the control (or the chosen key) to record; release to
  // send the clip to the local speech-to-text engine. Talking stops teammates.
  function pushToTalk(el, onText, opts) {
    const o = opts || {};
    const key = o.key || '';
    let rec = null, stream = null, chunks = [], held = false;
    const err = (m) => { if (o.onError) o.onError(m); };
    async function start() {
      if (held) return; held = true;
      api.stop();
      if (!status.stt || !status.stt.ready) { held = false; err('Voice input unavailable: no local speech-to-text engine is set up.'); return; }
      if (!(navigator.mediaDevices && navigator.mediaDevices.getUserMedia && window.MediaRecorder)) { held = false; err('This browser cannot use the microphone on this address.'); return; }
      try { stream = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true } }); }
      catch (_) { held = false; err('Microphone access was refused or no microphone was found.'); return; }
      if (!held) { stream.getTracks().forEach((t) => t.stop()); return; } // released before the mic opened
      const mime = ['audio/webm;codecs=opus', 'audio/webm', 'audio/ogg;codecs=opus', 'audio/mp4'].find((m) => MediaRecorder.isTypeSupported(m)) || '';
      chunks = [];
      rec = new MediaRecorder(stream, mime ? { mimeType: mime } : undefined);
      rec.ondataavailable = (e) => { if (e.data.size) chunks.push(e.data); };
      rec.onstop = async () => {
        stream.getTracks().forEach((t) => t.stop());
        const blob = chunks.length ? new Blob(chunks, { type: rec.mimeType || mime || 'audio/webm' }) : null;
        rec = null; stream = null;
        if (o.onState) o.onState('idle');
        if (!blob) return;
        try {
          const res = await fetch('/api/voice/transcribe', { method: 'POST', credentials: 'same-origin', headers: Object.assign({ 'Content-Type': blob.type || 'audio/webm' }, H), body: blob });
          const j = await res.json();
          if (!res.ok) throw new Error(j.error || 'Could not turn that recording into text.');
          if (j.text) onText(j.text);
        } catch (e) { err(e.message); }
      };
      rec.start(250);
      if (o.onState) o.onState('listening');
    }
    function end() {
      if (!held) return; held = false;
      if (rec && rec.state !== 'inactive') rec.stop();
    }
    el.addEventListener('mousedown', (e) => { if (e.button === 0) { e.preventDefault(); start(); } });
    window.addEventListener('mouseup', end);
    el.addEventListener('blur', end);
    if (key) {
      document.addEventListener('keydown', (e) => { if (e.key === key && !e.repeat && !e.target.closest('input,textarea,[contenteditable]')) { e.preventDefault(); start(); } });
      document.addEventListener('keyup', (e) => { if (e.key === key) end(); });
    }
    window.addEventListener('blur', end);
    return { destroy() { end(); } };
  }

  const api = {
    available() { return !!(status.tts && status.tts.available); },
    reason() { return (status.tts && status.tts.reason) || ''; },
    inputAvailable() { return !!(status.stt && status.stt.ready); },
    status() { return status; },
    refresh,
    setupTTS,
    setupState() { return status.tts_setup || { state: 'none' }; },
    onChange(f) { listeners.add(f); return () => listeners.delete(f); },
    // Queue one teammate's reply; replies play one after another, never over each other.
    speak(name, text) {
      if (!api.available() || !name || !text) return false;
      queue.push({ name, text });
      next();
      return true;
    },
    // Stop talking now and drop everything waiting.
    stop() {
      epoch++;
      queue.length = 0;
      cleanup();
      emit();
    },
    speaking() { return !!playing || queue.length > 0; },
    stopOnSpeak: true,   // push-to-talk calls stop() as soon as you press
    pushToTalk,
    // Small status line for a panel: say plainly when voice is unavailable.
    describe() { return api.available() ? 'Voice: ' + status.tts.engine : (api.reason() || 'Voice unavailable.'); },
  };
  window.cullyTeamVoice = api;
  refresh().then(watchSetup);
})();
