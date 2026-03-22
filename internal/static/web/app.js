'use strict';

const POLL_INTERVAL = 2000;

const $ = id => document.getElementById(id);

const addForm       = $('add-form');
const magnetInput   = $('magnet-input');
const addError      = $('add-error');
const torrentListEl = $('torrent-list');
const playerSection = $('player-section');
const playerEl      = $('player');
const playerTitle   = $('player-title');

const btnPlayPause  = $('btn-play-pause');
const timeCurrent   = $('time-current');
const timeTotal     = $('time-total');
const seekBar       = $('seek-bar');
const btnMute       = $('btn-mute');
const volumeBar     = $('volume-bar');
const audioTrackEl  = $('audio-track');
const btnFullscreen = $('btn-fullscreen');

let pollTimer = null;

// currentTorrentId tracks which torrent is playing so seek requests know
// which stream URL to restart. seekLocked prevents seek bar updates while
// a new stream is loading.
let currentTorrentId   = null;
let seekLocked         = false;
let isSeeking          = false; // user is dragging the seek bar
let streamOffset       = 0;     // seconds from movie start that the current ffmpeg stream began at
let wasPlaying         = false; // was video playing before last loadStream call
let hideControlsTimer  = null;
let currentAudioTrack  = -1;    // -1 = default (no explicit selection)

// ---- API helpers ----

async function apiRequest(method, path, body) {
  const opts = { method, headers: { 'Content-Type': 'application/json' } };
  if (body !== undefined) opts.body = JSON.stringify(body);
  const res = await fetch(path, opts);
  const data = await res.json().catch(() => null);
  if (!res.ok) throw new Error(data?.error ?? `HTTP ${res.status}`);
  return data;
}

const api = {
  addTorrent:  magnet => apiRequest('POST', '/api/torrents', { magnet }),
  list:        () => apiRequest('GET', '/api/torrents'),
  get:         id => apiRequest('GET', `/api/torrents/${id}`),
  remove:      id => apiRequest('DELETE', `/api/torrents/${id}`),
  audioTracks: id => apiRequest('GET', `/api/torrents/${id}/audio-tracks`),
};

// ---- UI helpers ----

function formatBytes(bytes) {
  if (bytes === 0) return '0 B';
  const k = 1024;
  const sizes = ['B', 'KB', 'MB', 'GB'];
  const i = Math.floor(Math.log(bytes) / Math.log(k));
  return `${(bytes / Math.pow(k, i)).toFixed(1)} ${sizes[i]}`;
}

function formatTime(secs) {
  if (!isFinite(secs) || secs < 0) return '0:00';
  const s = Math.floor(secs);
  const m = Math.floor(s / 60);
  const h = Math.floor(m / 60);
  const mm = String(m % 60).padStart(2, '0');
  const ss = String(s % 60).padStart(2, '0');
  return h > 0 ? `${h}:${mm}:${ss}` : `${m}:${ss}`;
}

function escapeHtml(str) {
  return String(str ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

function renderTorrent(t) {
  const pct = Math.round(t.progress * 100);
  const isFetching = t.status === 'fetching_metadata';
  const isError = t.status === 'error';
  const watchDisabled = isFetching || isError ? 'disabled' : '';

  const statusLine = isFetching
    ? `<div class="torrent-status fetching"><span class="spinner"></span> Fetching metadata…</div>`
    : isError
    ? `<div class="torrent-status error-status">Error: ${escapeHtml(t.error)}</div>`
    : '';

  const progressBlock = (!isFetching && !isError) ? `
    <div class="progress-bar-track">
      <div class="progress-bar-fill" style="width: ${pct}%"></div>
    </div>
    <div class="torrent-stats">
      <span>${pct}%</span>
      <span>${formatBytes(t.downloaded)} / ${formatBytes(t.file_size)}</span>
    </div>` : '';

  return `
    <div class="torrent-card" data-id="${t.id}">
      <div class="torrent-card-header">
        <div>
          <div class="torrent-name">${escapeHtml(t.name || t.id)}</div>
          <div class="torrent-file">${escapeHtml(t.selected_file)}</div>
        </div>
        <div class="torrent-actions">
          <button class="btn-watch" data-id="${t.id}" data-name="${escapeHtml(t.name)}" ${watchDisabled}>Watch</button>
          <button class="btn-delete" data-id="${t.id}">Remove</button>
        </div>
      </div>
      ${statusLine}
      ${progressBlock}
    </div>
  `;
}

async function refreshList() {
  try {
    const torrents = await api.list();
    if (torrents.length === 0) {
      torrentListEl.innerHTML = '<p class="empty">No active torrents.</p>';
    } else {
      torrentListEl.innerHTML = torrents.map(renderTorrent).join('');
    }
  } catch (err) {
    console.error('poll error:', err);
  }
}

function startPolling() {
  if (pollTimer) return;
  pollTimer = setInterval(refreshList, POLL_INTERVAL);
}

// ---- Player controls ----

function updateControls() {
  btnPlayPause.innerHTML = playerEl.paused ? '&#9654;' : '&#9646;&#9646;';

  const movieTime = playerEl.currentTime + streamOffset;
  const dur = playerEl.duration; // full movie duration (patched in moov atom)
  timeCurrent.textContent = formatTime(movieTime);
  timeTotal.textContent = formatTime(isFinite(dur) ? dur : 0);

  if (!isSeeking && !seekLocked && isFinite(dur) && dur > 0) {
    seekBar.value = Math.round((movieTime / dur) * 1000);
  }
}

playerEl.addEventListener('timeupdate', updateControls);
playerEl.addEventListener('durationchange', updateControls);
playerEl.addEventListener('play', updateControls);
playerEl.addEventListener('pause', updateControls);

playerEl.addEventListener('canplay', () => {
  seekLocked = false;
  updateControls();
});

btnPlayPause.addEventListener('click', () => {
  if (playerEl.paused) {
    playerEl.play().catch(() => {});
  } else {
    playerEl.pause();
  }
});

// While dragging: show live position but don't reload stream yet.
seekBar.addEventListener('input', () => {
  isSeeking = true;
  const dur = playerEl.duration;
  if (isFinite(dur) && dur > 0) {
    timeCurrent.textContent = formatTime((seekBar.value / 1000) * dur);
  }
});

// On release: reload stream at chosen position.
seekBar.addEventListener('change', () => {
  isSeeking = false;
  if (!currentTorrentId) return;
  wasPlaying = !playerEl.paused;
  const dur = playerEl.duration;
  const targetSecs = isFinite(dur) && dur > 0
    ? (seekBar.value / 1000) * dur
    : 0;
  loadStream(currentTorrentId, targetSecs);
  // Call play() here while still inside the user-gesture handler so the
  // browser doesn't block it under the autoplay policy.
  if (wasPlaying) playerEl.play().catch(() => {});
});

function updateVolumeIcon() {
  btnMute.innerHTML = (playerEl.muted || playerEl.volume === 0) ? '&#128263;' : '&#128266;';
}

btnMute.addEventListener('click', () => {
  playerEl.muted = !playerEl.muted;
  updateVolumeIcon();
});

volumeBar.addEventListener('input', () => {
  playerEl.volume = volumeBar.value / 100;
  playerEl.muted = playerEl.volume === 0;
  updateVolumeIcon();
});

playerEl.addEventListener('volumechange', () => {
  if (!playerEl.muted) volumeBar.value = Math.round(playerEl.volume * 100);
  updateVolumeIcon();
});

audioTrackEl.addEventListener('change', () => {
  if (!currentTorrentId) return;
  currentAudioTrack = parseInt(audioTrackEl.value, 10);
  wasPlaying = !playerEl.paused;
  loadStream(currentTorrentId, streamOffset + playerEl.currentTime, currentAudioTrack);
  if (wasPlaying) playerEl.play().catch(() => {});
});

btnFullscreen.addEventListener('click', () => {
  if (document.fullscreenElement) {
    document.exitFullscreen();
  } else {
    playerSection.requestFullscreen().catch(() => {});
  }
});

// ---- Fullscreen auto-hide controls ----

function showControls() {
  playerSection.classList.add('ctrl-visible');
  playerSection.style.cursor = '';
  clearTimeout(hideControlsTimer);
  if (document.fullscreenElement) {
    hideControlsTimer = setTimeout(() => {
      playerSection.classList.remove('ctrl-visible');
      playerSection.style.cursor = 'none';
    }, 3000);
  }
}

playerSection.addEventListener('mousemove', showControls);

document.addEventListener('fullscreenchange', () => {
  if (document.fullscreenElement) {
    showControls();
  } else {
    clearTimeout(hideControlsTimer);
    playerSection.classList.add('ctrl-visible');
    playerSection.style.cursor = '';
  }
});

// ---- Stream actions ----

async function watchTorrent(id, name) {
  currentTorrentId = id;
  currentAudioTrack = -1;
  playerSection.classList.remove('hidden');
  playerSection.classList.add('ctrl-visible');
  playerTitle.textContent = name;

  // Reset audio track select while we fetch new tracks.
  audioTrackEl.classList.add('hidden');
  audioTrackEl.innerHTML = '';

  loadStream(id, 0, -1);
  // play() is called here in the user-gesture context (button click).
  playerEl.play().catch(() => {});
  playerSection.scrollIntoView({ behavior: 'smooth' });

  // Fetch audio tracks asynchronously; populate select if more than one found.
  try {
    const tracks = await api.audioTracks(id);
    if (tracks.length > 1) {
      audioTrackEl.innerHTML = tracks.map((t, i) => {
        const label = t.title || (t.language && t.language !== 'und' ? t.language.toUpperCase() : `Track ${i + 1}`);
        return `<option value="${t.index}">${label}</option>`;
      }).join('');
      audioTrackEl.value = String(tracks[0].index);
      currentAudioTrack = tracks[0].index;
      audioTrackEl.classList.remove('hidden');
    }
  } catch (err) {
    console.warn('audio tracks fetch failed:', err);
  }
}

function loadStream(id, startSecs, audioTrack = currentAudioTrack) {
  seekLocked = true;
  streamOffset = startSecs;
  const params = new URLSearchParams();
  if (startSecs > 0) params.set('start', Math.floor(startSecs));
  if (audioTrack >= 0) params.set('audio', audioTrack);
  const qs = params.toString();
  playerEl.src = `/stream/${id}${qs ? '?' + qs : ''}`;
  // seekLocked is cleared in the 'canplay' handler once the new stream is ready.
}

async function deleteTorrent(id) {
  try {
    await api.remove(id);
    if (currentTorrentId === id) {
      currentTorrentId = null;
      playerEl.pause();
      playerEl.src = '';
      playerSection.classList.add('hidden');
    }
    refreshList();
  } catch (err) {
    alert(`Failed to remove: ${err.message}`);
  }
}

torrentListEl.addEventListener('click', e => {
  const watchBtn = e.target.closest('.btn-watch');
  if (watchBtn) {
    watchTorrent(watchBtn.dataset.id, watchBtn.dataset.name);
    return;
  }
  const deleteBtn = e.target.closest('.btn-delete');
  if (deleteBtn) {
    deleteTorrent(deleteBtn.dataset.id);
  }
});

addForm.addEventListener('submit', async e => {
  e.preventDefault();
  const magnet = magnetInput.value.trim();
  if (!magnet) return;

  addError.classList.add('hidden');
  const btn = addForm.querySelector('button');
  btn.disabled = true;
  btn.textContent = 'Adding…';

  try {
    await api.addTorrent(magnet);
    magnetInput.value = '';
    await refreshList();
  } catch (err) {
    addError.textContent = err.message;
    addError.classList.remove('hidden');
  } finally {
    btn.disabled = false;
    btn.textContent = 'Add';
  }
});

// ---- Init ----

refreshList();
startPolling();
