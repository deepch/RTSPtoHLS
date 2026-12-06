// RTSPtoHLS player. Plays a stream from config.json (window.PLAYLIST) or
// an arbitrary RTSP URL (window.RTSP_URL, registered with GET /stream/url)
// with hls.js, or with the browser's own HLS where hls.js cannot run
// (old iPhones). Reconnects when the stream fails.
(() => {
  const $ = (id) => document.getElementById(id);
  const video = $('video');
  const stage = $('stage');
  const logBox = $('log');
  const name = window.STREAM;
  const rtspURL = window.RTSP_URL;
  const lowLatency = !!window.LOW_LATENCY;
  const Hls = window.Hls;
  const useHlsJs = Hls && Hls.isSupported();

  let hls = null;
  let retry = null;
  let session = 0;
  let bytes = 0; // media bytes downloaded, for the bitrate

  const log = (msg) => {
    logBox.textContent += new Date().toLocaleTimeString() + '  ' + msg + '\n';
    logBox.scrollTop = logBox.scrollHeight;
  };

  const pill = (id, text) => {
    $(id).textContent = text;
    $(id).classList.toggle('hidden', !text);
  };

  // state: connecting | live | error
  const STATES = {
    connecting: { dot: 'bg-amber-400', text: 'CONNECTING', net: 'bg-amber-50 text-amber-700', nav: 'bg-amber-400' },
    live: { dot: 'bg-red-500 animate-pulse', text: 'LIVE', net: 'bg-green-50 text-green-700', nav: 'bg-green-500' },
    error: { dot: 'bg-slate-400', text: 'OFFLINE', net: 'bg-red-50 text-red-700', nav: 'bg-red-500' },
  };
  const protocol = lowLatency ? 'LL-HLS' : 'HLS';
  const setState = (state, label) => {
    const s = STATES[state];
    stage.dataset.state = state;
    $('badge-dot').className = 'size-1.5 rounded-full ' + s.dot;
    $('badge-text').textContent = s.text;
    $('net').className = 'rounded-md px-2 py-1 font-medium ' + s.net;
    $('net').textContent = label || state;
    if (state !== 'live') { pill('rate', ''); pill('lag', ''); }
    const nav = $('nav-dot');
    if (nav) nav.className = 'size-2 shrink-0 rounded-full ' + s.nav;
  };

  // Hide the password when showing a URL.
  if (rtspURL) {
    try {
      const u = new URL(rtspURL);
      if (u.password) u.password = '•••';
      $('title').textContent = u.toString();
    } catch { /* not parseable, keep as is */ }
  }

  const fail = (why, title) => {
    session++;
    if (hls) { hls.destroy(); hls = null; }
    log(why + ', reconnecting in 3s');
    $('error-text').textContent = why;
    $('error-title').textContent = title || "Can't reach the camera";
    setState('error', 'offline');
    if (retry) return;
    retry = setTimeout(() => { retry = null; start(); }, 3000);
  };

  const codecName = (c) => {
    if (c.startsWith('avc1')) return 'H.264';
    if (c.startsWith('hvc1') || c.startsWith('hev1')) return 'H.265';
    if (c.startsWith('mp4a')) return 'AAC';
    if (c === 'opus') return 'Opus';
    return c;
  };

  // The server answers playlist errors with the camera's message.
  async function explain(url) {
    try {
      const res = await fetch(url);
      if (!res.ok) return (await res.text()).trim() || res.statusText;
    } catch (e) { return e.message; }
    return '';
  }

  async function playlistURL() {
    if (!rtspURL) return window.PLAYLIST;
    const res = await fetch('/stream/url?url=' + encodeURIComponent(rtspURL));
    const body = await res.json().catch(() => ({ error: res.statusText }));
    if (!res.ok) throw new Error(body.error || res.statusText);
    return body.playlist;
  }

  async function start() {
    clearTimeout(retry);
    retry = null;
    const id = ++session;
    if (hls) { hls.destroy(); hls = null; }
    setState('connecting', 'connecting');
    let src;
    try {
      src = await playlistURL();
    } catch (e) {
      fail(e.message);
      return;
    }
    if (id !== session) return;
    log('playlist ' + src);

    if (!useHlsJs) {
      // Safari on iOS < 17.1: native HLS
      if (!video.canPlayType('application/vnd.apple.mpegurl')) {
        $('error-title').textContent = "This browser can't play the stream";
        $('error-text').textContent = 'Neither Media Source Extensions nor native HLS are available';
        setState('error', 'unsupported');
        return;
      }
      video.src = src;
      video.play().catch(() => {});
      return;
    }

    hls = new Hls({
      lowLatencyMode: lowLatency,
      // stay close to live; hls.js speeds up a little to catch up
      liveSyncDurationCount: lowLatency ? undefined : 2,
      maxLiveSyncPlaybackRate: 1.1,
      backBufferLength: 30,
      // the server holds the first playlist until the camera answers
      manifestLoadingTimeOut: 20000,
      manifestLoadingMaxRetry: 0, // this player retries by itself
      levelLoadingMaxRetry: 4,
    });
    const h = hls;
    h.on(Hls.Events.MANIFEST_PARSED, (_, data) => {
      const codecs = [];
      for (const l of data.levels || []) {
        if (l.videoCodec) codecs.push(codecName(l.videoCodec));
        if (l.audioCodec) codecs.push(codecName(l.audioCodec));
      }
      log('manifest loaded');
      if (codecs.length) pill('tracks', codecs.join(' + '));
    });
    // One fMP4 carries both tracks, so hls.js reports them as "audiovideo".
    h.on(Hls.Events.BUFFER_CODECS, (_, data) => {
      const codecs = Object.values(data)
        .flatMap((t) => String((t && (t.codec || t.levelCodec)) || '').split(','))
        .map((c) => c.trim()).filter(Boolean);
      if (!codecs.length) return;
      codecs.sort((a, b) => /^(mp4a|opus)/.test(a) - /^(mp4a|opus)/.test(b)); // video first
      pill('tracks', codecs.map(codecName).join(' + '));
      const audio = codecs.some((c) => /^(mp4a|opus)/.test(c));
      $('btn-sound').classList.toggle('hidden', !audio);
      $('btn-sound').classList.toggle('grid', audio);
    });
    h.on(Hls.Events.FRAG_LOADED, (_, data) => { bytes += (data.frag && data.frag.stats && data.frag.stats.loaded) || 0; });
    h.on(Hls.Events.ERROR, async (_, data) => {
      if (id !== session) return;
      if (!data.fatal) return;
      if (data.type === Hls.ErrorTypes.MEDIA_ERROR) {
        log('media error, recovering: ' + data.details);
        h.recoverMediaError();
        return;
      }
      const status = data.response && data.response.code;
      let why = data.details + (status ? ' (' + status + ')' : '');
      // hls.js keeps only the status text; ask again for the camera's message
      if (data.type === Hls.ErrorTypes.NETWORK_ERROR && status) why = (await explain(src)) || why;
      if (id !== session) return;
      const unsupported = /incompatible|codec/i.test(data.details);
      fail(why, unsupported ? "This browser can't play the stream" : status === 415 ? 'Codec not supported' : undefined);
    });
    h.loadSource(src);
    h.attachMedia(video);
  }

  // Latency and bitrate, once a second.
  setInterval(() => {
    if (stage.dataset.state !== 'live') return;
    if (hls) {
      if (Number.isFinite(hls.latency) && hls.latency > 0) pill('lag', hls.latency.toFixed(1) + ' s');
    } else if (video.seekable.length) {
      pill('lag', (video.seekable.end(video.seekable.length - 1) - video.currentTime).toFixed(1) + ' s');
    }
    if (video.paused && !document.hidden) video.play().catch(() => {});
  }, 1000);

  // Bitrate over the last 5 s (segments arrive in bursts).
  const samples = [];
  setInterval(() => {
    samples.push(bytes);
    if (samples.length > 6) samples.shift();
    if (stage.dataset.state !== 'live' || samples.length < 2) return;
    const mbps = ((samples[samples.length - 1] - samples[0]) * 8) / (samples.length - 1) / 1e6;
    if (mbps > 0) pill('rate', mbps >= 1 ? mbps.toFixed(1) + ' Mb/s' : Math.round(mbps * 1000) + ' kb/s');
  }, 1000);

  // A stalled live stream: show it, hls.js keeps retrying underneath.
  let lastTime = 0;
  let still = 0;
  setInterval(() => {
    const st = stage.dataset.state;
    if (st === 'error' || video.paused) return;
    if (video.currentTime === lastTime) {
      if (++still === 6 && st === 'live') { setState('connecting', 'waiting for camera'); log('no new video'); }
    } else {
      if (still >= 6 && st === 'connecting' && video.readyState >= 3) setState('live', protocol);
      still = 0;
    }
    lastTime = video.currentTime;
  }, 500);

  for (const ev of ['playing', 'loadeddata']) video.addEventListener(ev, () => {
    if (stage.dataset.state !== 'live') { setState('live', protocol); log('playing'); }
  });
  video.addEventListener('resize', () => {
    if (video.videoWidth) pill('res', video.videoWidth + '×' + video.videoHeight);
  });
  video.addEventListener('error', () => {
    if (useHlsJs) return; // hls.js reports its own errors
    const err = video.error;
    fail('video: ' + (err && err.message ? err.message : 'cannot play'));
  });

  const showSound = () => {
    $('icon-muted').classList.toggle('hidden', !video.muted);
    $('icon-sound').classList.toggle('hidden', video.muted);
    $('btn-sound').title = $('btn-sound').ariaLabel = video.muted ? 'Unmute' : 'Mute';
  };
  $('btn-sound').addEventListener('click', () => { video.muted = !video.muted; showSound(); });
  video.addEventListener('volumechange', showSound);
  if (!useHlsJs) { $('btn-sound').classList.remove('hidden'); $('btn-sound').classList.add('grid'); }

  $('btn-retry').addEventListener('click', start);
  $('btn-full').addEventListener('click', () => {
    if (document.fullscreenElement) document.exitFullscreen();
    else if (stage.requestFullscreen) stage.requestFullscreen();
    else if (video.webkitEnterFullscreen) video.webkitEnterFullscreen(); // iOS Safari
  });
  $('btn-pip').addEventListener('click', () => {
    if (document.pictureInPictureElement) document.exitPictureInPicture();
    else if (video.requestPictureInPicture) video.requestPictureInPicture().catch((e) => log('pip: ' + e.message));
  });
  $('btn-snap').addEventListener('click', () => {
    if (!video.videoWidth) return;
    const c = document.createElement('canvas');
    c.width = video.videoWidth;
    c.height = video.videoHeight;
    c.getContext('2d').drawImage(video, 0, 0);
    const a = document.createElement('a');
    a.download = (name || 'camera') + '-' + new Date().toISOString().replace(/[:.]/g, '-') + '.png';
    a.href = c.toDataURL('image/png');
    a.click();
  });
  video.addEventListener('dblclick', () => $('btn-full').click());

  addEventListener('keydown', (e) => {
    if (e.key === '/' && $('url') && document.activeElement.tagName !== 'INPUT') {
      e.preventDefault();
      $('url').focus();
    }
  });

  start();
})();
