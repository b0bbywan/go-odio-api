// ── Toasts ──────────────────────────────────────────────────────────────────

function showToast(message, kind = 'error') {
	const container = document.getElementById('toast-container');
	if (!container) return;
	const promo = document.getElementById('pwa-promo');
	const toast = document.createElement('div');
	// Class names spelled out so Tailwind's content scanner picks them up.
	const variant = kind === 'success' ? 'toast-success' : 'toast-error';
	toast.className = `toast ${variant}`;
	toast.textContent = message;
	container.appendChild(toast);
	// Toast and PWA promo share the header centre slot — fully remove the
	// promo from layout (display:none, not visibility:hidden) so the toast
	// takes its place instead of stacking under it. Restore on last toast end.
	const promoWasVisible = promo && promo.style.display === 'flex';
	if (promoWasVisible) promo.style.display = 'none';
	requestAnimationFrame(() => toast.classList.add('toast-visible'));
	setTimeout(() => {
		toast.classList.remove('toast-visible');
		setTimeout(() => {
			toast.remove();
			if (promoWasVisible && container.children.length === 0) {
				promo.style.display = 'flex';
			}
		}, 200);
	}, 4000);
}

// ── PWA promo ───────────────────────────────────────────────────────────────

const PWA_PROMO_DISMISSED = 'odio.pwa-promo.dismissed';

// The promo stays `hidden` by default to avoid a flash on load if dismissed.
// We override with inline `display: flex` rather than a class because
// Tailwind compiles `.hidden` after `.flex` in output.css, so a plain `flex`
// utility would lose the cascade.
function dismissPwaPromo() {
	localStorage.setItem(PWA_PROMO_DISMISSED, '1');
	const el = document.getElementById('pwa-promo');
	if (el) el.style.display = '';
}

function goToPwa() {
	let path = `/#/i/${window.location.hostname}`;
	if (window.location.port && window.location.port !== '8018') {
		path += `/${window.location.port}`;
	}
	dismissPwaPromo();
	window.open(`https://pwa.odio.love${path}`, '_blank', 'noopener,noreferrer');
}

document.addEventListener('DOMContentLoaded', () => {
	if (localStorage.getItem(PWA_PROMO_DISMISSED) === '1') return;
	const el = document.getElementById('pwa-promo');
	if (el) el.style.display = 'flex';
});

// HTMX errors: 4xx/5xx and network failures. Shuffle/loop also wire their own
// hx-on::*-error to revert the optimistic icon — that runs independently.
document.body.addEventListener('htmx:responseError', e => {
	const xhr = e.detail.xhr;
	const text = (xhr.responseText || '').trim();
	showToast(text || `${xhr.status} ${xhr.statusText}`);
});
document.body.addEventListener('htmx:sendError', () => {
	showToast('Network error');
});

// ── Cover zoom ──────────────────────────────────────────────────────────────

// Fullscreen lightbox for a player cover. The overlay lives in base.gohtml,
// outside the SSE-swapped sections, so it survives section re-renders.
function openArtZoom(img) {
	const overlay = document.getElementById('art-overlay');
	if (!overlay) return;
	overlay.querySelector('img').src = img.src;
	overlay.classList.remove('hidden');
}

function closeArtZoom() {
	const overlay = document.getElementById('art-overlay');
	if (!overlay) return;
	overlay.classList.add('hidden');
	overlay.querySelector('img').removeAttribute('src');
}

document.addEventListener('keydown', e => {
	if (e.key === 'Escape') {
		closeArtZoom();
		closeServicePanel();
	}
});

// ── Tracklist view ──────────────────────────────────────────────────────────

// data-view on the player card switches the media slot between cover and
// tracklist (group-data-[view=tracklist]: variants drive visibility). Chosen
// views are remembered by card id and reapplied after SSE swaps, like
// detailsState; the entry is dropped when the tracklist no longer renders
// (shrunk below 2 tracks) so the card can't restore into an empty slot.
var tracklistViews = {};
var tracklistScroll = {};

function toggleTracklistView(btn) {
	const card = btn.closest('.player-card');
	const next = card.dataset.view === 'tracklist' ? 'cover' : 'tracklist';
	card.dataset.view = next;
	tracklistViews[card.id] = next;
}

// Swaps recreate the scroll container, so capture each tracklist's scrollTop
// before the message and reapply it after the view is restored (a hidden
// element has no scroll box — order matters).
document.addEventListener('htmx:sseBeforeMessage', function() {
	document.querySelectorAll('.player-card .tracklist').forEach(function(el) {
		const card = el.closest('.player-card');
		if (card) tracklistScroll[card.id] = el.scrollTop;
	});
});

document.addEventListener('htmx:afterSwap', function() {
	Object.keys(tracklistViews).forEach(function(id) {
		const card = document.getElementById(id);
		if (!card) return;
		if (card.querySelector('.tracklist')) {
			card.dataset.view = tracklistViews[id];
		} else {
			delete tracklistViews[id];
		}
	});
	Object.keys(tracklistScroll).forEach(function(id) {
		const card = document.getElementById(id);
		const el = card && card.querySelector('.tracklist');
		if (el) {
			el.scrollTop = tracklistScroll[id];
		} else {
			delete tracklistScroll[id];
		}
	});
});

// ── Transport buttons ───────────────────────────────────────────────────────

// Both icons live in the button as <span>; group-data-[playing=true]: variants
// flip which one is visible. JS flips data-playing, the title and the matching
// seeker so its interpolation stops/starts without waiting for the next HTMX
// poll. Position is also snapshotted to the visible slider value: data-position
// only refreshes on player.updated swaps (not heartbeat ticks), so without
// the snapshot the slider would briefly snap back to a stale base on pause.
// Revert is the same operation (idempotent).
function optimisticTogglePlayPause(button, playerName) {
	const next = button.dataset.playing !== 'true';
	button.dataset.playing = next;
	button.title = next ? 'Pause' : 'Play';
	const slider = document.querySelector(`.seek-slider[data-player="${CSS.escape(playerName)}"]`);
	if (slider) {
		const frozen = slider.value;
		const now = new Date().toISOString();
		const val = next ? 'true' : 'false';
		slider.dataset.position = frozen;
		slider.dataset.positionUpdatedAt = now;
		slider.dataset.playing = val;
		const span = slider.previousElementSibling;
		if (span) {
			span.dataset.position = frozen;
			span.dataset.positionUpdatedAt = now;
			span.dataset.playing = val;
		}
	}
}
const revertPlayPause = optimisticTogglePlayPause;

// Shuffle / loop are wired with HTMX (hx-post + hx-vals), but the button still
// flips its visual state in this onclick handler so the icon doesn't lag behind
// the SSE refresh. The previous state is stashed in a data attribute so the
// hx-on::*-error revert can restore it without re-querying the server.

function optimisticToggleShuffle(btn) {
	const prev = btn.dataset.shuffle === 'true';
	btn.dataset.shufflePrev = prev;
	const next = !prev;
	btn.dataset.shuffle = next;
	btn.classList.toggle('btn-active', next);
	btn.title = `Shuffle ${next ? 'on' : 'off'}`;
}

function revertShuffle(btn) {
	const prev = btn.dataset.shufflePrev === 'true';
	btn.dataset.shuffle = prev;
	btn.classList.toggle('btn-active', prev);
	btn.title = `Shuffle ${prev ? 'on' : 'off'}`;
}

// data-loop drives both the icon swap (via group-data-[loop=Track]: variants)
// and the active highlight (.btn-active when loop !== "None").
const LOOP_CYCLE = {None: 'Playlist', Playlist: 'Track', Track: 'None'};

function optimisticCycleLoop(btn) {
	const prev = btn.dataset.loop || 'None';
	const next = LOOP_CYCLE[prev] || 'Playlist';
	btn.dataset.loopPrev = prev;
	btn.dataset.loop = next;
	btn.classList.toggle('btn-active', next !== 'None');
	btn.title = `Repeat: ${next}`;
}

function revertLoop(btn) {
	const prev = btn.dataset.loopPrev || 'None';
	btn.dataset.loop = prev;
	btn.classList.toggle('btn-active', prev !== 'None');
	btn.title = `Repeat: ${prev}`;
}

// ── Position seeker ──────────────────────────────────────────────────────────

function fmtMicros(us) {
	const total = Math.floor(us / 1_000_000);
	const m = Math.floor(total / 60);
	const s = total % 60;
	return `${m}:${s.toString().padStart(2, '0')}`;
}

// Returns the estimated current position in microseconds, interpolated from
// the cache timestamp embedded in the element's data attributes.
function currentPos(el) {
	const base = parseInt(el.dataset.position);
	if (el.dataset.playing !== 'true' || !el.dataset.positionUpdatedAt) return base;
	const elapsed = Date.now() - new Date(el.dataset.positionUpdatedAt).getTime(); // ms
	return base + elapsed * 1000 * (parseFloat(el.dataset.rate) || 1.0); // → µs
}

// While dragging: update the position label without making any API call.
function onSeekerInput(slider) {
	slider.previousElementSibling.textContent = fmtMicros(parseInt(slider.value));
}

// On release: optimistically update data attributes so updatePositions
// interpolates from the new position instead of snapping back to the old
// cached one. The HTMX hx-post on the slider handles the server call.
function optimisticSeek(slider) {
	slider.dataset.position = parseInt(slider.value);
	slider.dataset.positionUpdatedAt = new Date().toISOString();
}

// Tick all seekers every 500 ms. Queries the live DOM each time so HTMX
// section replacements are handled automatically without re-initialisation.
function updatePositions() {
	document.querySelectorAll('.seek-slider').forEach(slider => {
		const pos = Math.min(currentPos(slider), parseInt(slider.max));
		slider.value = pos;
		slider.previousElementSibling.textContent = fmtMicros(pos);
	});
}
document.addEventListener('DOMContentLoaded', () => setInterval(updatePositions, 500));
document.addEventListener('htmx:afterSwap', updatePositions);

// ── Countdowns ───────────────────────────────────────────────────────────────

// Sections only re-render on SSE events, so a server-rendered deadline (e.g. the
// pairing timer) would freeze between events. Tick it down client-side from the
// absolute deadline in data-until. Queries the live DOM each time so HTMX
// section replacements need no re-initialisation (same approach as
// updatePositions). The element disappears on its own when the backend emits the
// state change that ends the countdown.
function updateCountdowns() {
	document.querySelectorAll('.countdown[data-until]').forEach(el => {
		const until = parseInt(el.dataset.until);
		const left = Math.max(0, Math.ceil((until - Date.now()) / 1000));
		el.textContent = `⏱ ${left}s`;
	});
}
document.addEventListener('DOMContentLoaded', () => {
	updateCountdowns();
	setInterval(updateCountdowns, 1000);
});
document.addEventListener('htmx:afterSwap', updateCountdowns);

// Resolve a service URL declared in the systemd config. Accepts ":port" /
// "/path" / "//host/..." / full URLs and fills the missing parts from the
// page's current location so the link works from any host the dashboard is
// reachable from.
function resolveServiceUrl(u) {
	if (u.startsWith(':')) {
		return window.location.protocol + '//' + window.location.hostname + u;
	} else if (u.startsWith('/') && !u.startsWith('//')) {
		return window.location.protocol + '//' + window.location.host + u;
	} else if (u.startsWith('//')) {
		return window.location.protocol + u;
	}
	return u;
}

function openServiceUrl(u) {
	if (!u) return;
	window.open(resolveServiceUrl(u), '_blank', 'noopener,noreferrer');
}

function openServiceHere(u) {
	if (!u) return;
	window.location.href = resolveServiceUrl(u);
}

// ── Service panel ───────────────────────────────────────────────────────────

function openServicePanel(u, title) {
	const panel = document.getElementById('service-panel');
	if (!panel || !u) return;
	panel.dataset.url = resolveServiceUrl(u);
	panel.querySelector('.service-panel-title').textContent = title;
	const frame = panel.querySelector('iframe');
	frame.title = title;
	frame.src = panel.dataset.url;
	panel.classList.remove('hidden');
	document.body.classList.add('panel-open');
}

function closeServicePanel() {
	const panel = document.getElementById('service-panel');
	if (!panel || panel.classList.contains('hidden')) return;
	panel.classList.add('hidden');
	document.body.classList.remove('panel-open');
	// Unloading drops the app's connections, and any playback it started.
	panel.querySelector('iframe').src = 'about:blank';
}

function openServicePanelInTab() {
	const panel = document.getElementById('service-panel');
	if (!panel) return;
	const u = panel.dataset.url;
	closeServicePanel();
	window.open(u, '_blank', 'noopener,noreferrer');
}

function closeSinkDropdown() {
	document.querySelectorAll('.sink-dropdown ul').forEach(ul => ul.classList.add('hidden'));
}

// Close sink dropdown when clicking outside
document.addEventListener('click', function(e) {
	if (!e.target.closest('.sink-dropdown')) {
		closeSinkDropdown();
	}
});

// Preserve <details> open/closed state across SSE innerHTML swaps.
// Capture state in sseBeforeMessage (fires before swap), restore in afterSwap.
var detailsState = {};
function captureDetailsState() {
	document.querySelectorAll('details[id]').forEach(function(d) {
		detailsState[d.id] = d.open;
	});
}
document.addEventListener('htmx:sseBeforeMessage', captureDetailsState);
document.addEventListener('htmx:afterSwap', function(e) {
	// A request with hx-swap="none" fires afterSwap too, on its own element;
	// restoring then would replay the state captured before the last message.
	if (!e.detail.elt.hasAttribute('sse-swap')) return;
	Object.keys(detailsState).forEach(function(id) {
		var el = document.getElementById(id);
		if (el && el.open !== detailsState[id]) {
			el.open = detailsState[id];
		}
	});
});

// SSE only streams changes: after a reconnect (odio-api restart), re-fetch each
// section so what was pushed while disconnected isn't lost.
var sseDropped = false;
document.addEventListener('htmx:sseError', function() { sseDropped = true; });
document.addEventListener('htmx:sseOpen', function() {
	if (!sseDropped) return;
	sseDropped = false;
	captureDetailsState();
	document.querySelectorAll('[sse-swap^="section-"]').forEach(function(el) {
		const name = el.getAttribute('sse-swap').slice('section-'.length);
		if (name === 'power') return; // no /ui/sections/power route
		if (el.querySelector('.sink-dropdown ul:not(.hidden)')) return; // same guard as SSE swaps
		// source=el so afterSwap sees an sse-swap element and restores <details>.
		htmx.ajax('GET', '/ui/sections/' + name, {source: el, target: el, swap: 'innerHTML'});
	});
});

// Open the bluetooth devices dropdown when a scan starts. The dropdown may not
// exist yet (no devices), so we record the intent in detailsState — the same map
// the preservation above uses — so it opens as soon as the first device renders,
// and stays open as more stream in.
function openBluetoothDevices() {
	detailsState['bluetooth-devices'] = true;
	const el = document.getElementById('bluetooth-devices');
	if (el) el.open = true;
}

// Bluetooth connect is synchronous and can take seconds; the section also
// re-renders as a scan streams in, which would swap away the in-flight button.
// Track connecting addresses and reapply the "Connecting…" state after each swap
// (same idea as detailsState), clearing it once the row reports connected.
var btConnecting = new Set();

function btShowConnecting(btn) {
	btn.innerHTML = '<span class="spinner"></span>';
	btn.classList.add('pointer-events-none');
}

function btConnect(btn, address) {
	btConnecting.add(address);
	btShowConnecting(btn);
}

function btConnectFailed(btn, address) {
	btConnecting.delete(address);
	btn.textContent = 'Connect';
	btn.classList.remove('pointer-events-none');
}

document.addEventListener('htmx:afterSwap', function() {
	if (btConnecting.size === 0) return;
	document.querySelectorAll('#bluetooth-devices li[data-address]').forEach(function(li) {
		if (!btConnecting.has(li.dataset.address)) return;
		if (li.dataset.connected === 'true') {
			btConnecting.delete(li.dataset.address); // connected → row now shows Disconnect
			return;
		}
		const btn = li.querySelector('button');
		if (btn) btShowConnecting(btn);
	});
});

// Block SSE swaps on the audio section while the sink dropdown is open
document.addEventListener('htmx:sseBeforeMessage', function(e) {
	if (e.detail.elt && e.detail.elt.querySelector('.sink-dropdown ul:not(.hidden)')) {
		e.preventDefault();
	}
});

// Both icons are rendered in the button; toggling data-muted on the button
// flips which one is visible via Tailwind's group-data-[muted=true]: variants.
// Reverting an optimistic toggle is the same operation: flip data-muted again.
function optimisticToggleMute(button) {
	button.dataset.muted = button.dataset.muted === 'true' ? 'false' : 'true';
}
const revertMute = optimisticToggleMute;

// MPRIS has no backend mute property: we simulate it by sending volume=0 and
// remembering the previous volume in data-prev-volume so unmute can restore it.
// The sibling slider is moved optimistically so the change is immediate.
// data-target-volume is read by the button's hx-vals to build the POST body.
function optimisticToggleMuteMpris(button) {
	const slider = button.parentElement.querySelector('.volume-slider');
	if (!slider) return;
	const isMuted = button.dataset.muted === 'true';
	if (isMuted) {
		const prev = parseFloat(button.dataset.prevVolume) || 1;
		slider.value = Math.round(prev * 100);
		button.dataset.targetVolume = prev;
	} else {
		const current = parseInt(slider.value) / 100;
		if (current > 0) button.dataset.prevVolume = current;
		slider.value = 0;
		button.dataset.targetVolume = 0;
	}
	setVolumeFill(slider);
	button.dataset.muted = isMuted ? 'false' : 'true';
}
const revertMuteMpris = optimisticToggleMuteMpris;

// ── Volume sliders ──────────────────────────────────────────────────────────

// After a change, the value the user set is held for this long: SSE events for
// state that was already on its way must not overwrite it (they made the
// slider flip back and forth before the server's value settled).
const VOLUME_HOLD_MS = 1500;
let lastVolumeSlider = null;
let lastVolumeInput = 0;
// Sections whose SSE swap was held back, re-fetched once the hold is over.
const deferredSwaps = new Set();
let refreshTimer = null;
// The volume bar currently held down, if any.
let pressedVolume = null;

// While the button is down on a volume bar, its SSE swaps are held too: a swap
// replaces the input and cancels the native drag. On release the hold restarts.
document.addEventListener('pointerdown', function(e) {
	if (e.button !== 0 || !e.target.closest) return;
	const slider = e.target.closest('input.volume-slider');
	if (!slider) return;
	pressedVolume = slider;
	lastVolumeSlider = slider;
	lastVolumeInput = Date.now();
});

function releaseVolume() {
	if (!pressedVolume) return;
	pressedVolume = null;
	lastVolumeInput = Date.now();
	refreshDeferredSwaps();
}
document.addEventListener('pointerup', releaseVolume);
document.addEventListener('pointercancel', releaseVolume);
// Alt-tab or a notification during a press: no pointerup reaches the page.
window.addEventListener('blur', releaseVolume);

// Any change, keyboard included, starts the hold.
document.addEventListener('input', function(e) {
	if (e.target.matches && e.target.matches('input.volume-slider')) {
		lastVolumeSlider = e.target;
		lastVolumeInput = Date.now();
	}
});

// Re-fetches the held sections once no drag is in progress and the hold is over.
// Re-fetching after the hold gives the server's real state, not a stale event.
function refreshDeferredSwaps() {
	if (refreshTimer) clearTimeout(refreshTimer);
	refreshTimer = null;
	if (!deferredSwaps.size) return;
	const wait = Math.max(0, lastVolumeInput + VOLUME_HOLD_MS - Date.now());
	refreshTimer = setTimeout(function() {
		refreshTimer = null;
		if (pressedVolume) return; // released later: releaseVolume refreshes
		if (Date.now() - lastVolumeInput < VOLUME_HOLD_MS) return refreshDeferredSwaps();
		// Same guards as the reconnect path: keep <details> state, and leave a
		// section alone while its sink dropdown is open.
		captureDetailsState();
		// A section whose sink dropdown is open stays deferred and is retried shortly.
		const kept = [];
		deferredSwaps.forEach(function(el) {
			const name = el.getAttribute('sse-swap') || '';
			if (!name.startsWith('section-')) return;
			if (el.querySelector('.sink-dropdown ul:not(.hidden)')) { kept.push(el); return; }
			htmx.ajax('GET', '/ui/sections/' + name.slice('section-'.length),
				{source: el, target: el, swap: 'innerHTML'});
		});
		deferredSwaps.clear();
		kept.forEach(function(el) { deferredSwaps.add(el); });
		if (kept.length) refreshTimer = setTimeout(refreshDeferredSwaps, 1000);
	}, wait + 50);
}

// Any swap, not only SSE, must not replace a volume slider that is held: the
// deferred refresh may still be in flight when the user presses a bar again.
document.addEventListener('htmx:beforeSwap', function(e) {
	const tgt = e.detail.target;
	// Section re-renders only (deferred refresh, reconnect), not the slider's own POST.
	if (!tgt || !tgt.matches || !tgt.matches('[sse-swap^="section-"]')) return;
	const held = (pressedVolume && tgt.contains(pressedVolume))
		|| (Date.now() - lastVolumeInput < VOLUME_HOLD_MS && lastVolumeSlider && tgt.contains(lastVolumeSlider));
	if (!held) return;
	e.detail.shouldSwap = false;
	deferredSwaps.add(tgt);
	refreshDeferredSwaps();
});

// Hold back an SSE swap that would replace the volume slider just changed.
document.addEventListener('htmx:sseBeforeMessage', function(e) {
	const elt = e.detail.elt;
	if (!elt) return;
	const held = (Date.now() - lastVolumeInput < VOLUME_HOLD_MS && lastVolumeSlider && elt.contains(lastVolumeSlider))
		|| (pressedVolume && elt.contains(pressedVolume));
	if (held) {
		deferredSwaps.add(elt);
		e.preventDefault();
		refreshDeferredSwaps();
	}
});

// ── Volume sliders: fill and touch ──────────────────────────────────────────

// Fills the bar up to the value (WebKit; Firefox fills through its own progress).
function setVolumeFill(slider) {
	slider.style.setProperty('--fill', slider.value + '%');
}

// Any change, keyboard included, moves the fill.
document.addEventListener('input', function(e) {
	if (e.target.matches && e.target.matches('input.volume-slider')) setVolumeFill(e.target);
});

// iPhone Safari: a drag that starts on the bar does not move a range input, and
// a press selects text (the loupe). On touch, the bar takes the gesture itself.
// Mouse and pen keep the native range behaviour.
const THUMB_PX = 14; // thumb width, must match input.css
let touchVolume = null;

function setVolumeFromX(slider, clientX) {
	const rect = slider.getBoundingClientRect();
	const ratio = (clientX - rect.left - THUMB_PX / 2) / (rect.width - THUMB_PX);
	const value = Math.round(Math.min(1, Math.max(0, ratio)) * 100);
	if (String(value) === slider.value) return;
	slider.value = value;
	setVolumeFill(slider);
	slider.dispatchEvent(new Event('input', { bubbles: true }));
}

// The 4px bar is a small target for a finger: a touch within TOUCH_PAD_PX above or
// below it takes the bar. Only the touch area grows; the bar looks the same.
const TOUCH_PAD_PX = 12;
function sliderAt(touch) {
	for (const el of document.querySelectorAll('input.volume-slider')) {
		const r = el.getBoundingClientRect();
		if (touch.clientX >= r.left && touch.clientX <= r.right
			&& touch.clientY >= r.top - TOUCH_PAD_PX && touch.clientY <= r.bottom + TOUCH_PAD_PX) {
			// An overlay (sink dropdown, service panel) may cover the bar: its taps are not ours.
			const top = document.elementFromPoint(touch.clientX, touch.clientY);
			if (top && top.closest && top.closest('.sink-dropdown, .service-panel')) return null;
			return el;
		}
	}
	return null;
}

// A touch near the bar is the bar's: the browser must not start a native range drag
// or a page scroll from it. The value changes only on a sideways move, or on a tap.
const TOUCH_CLAIM_PX = 8;
let touchPending = null; // {slider, x, y}: touch began near a bar, not decided yet

// A touch drag holds SSE swaps of its section like a mouse press does.
function beginTouchVolume(slider, clientX) {
	pressedVolume = slider;
	lastVolumeSlider = slider;
	lastVolumeInput = Date.now();
	setVolumeFromX(slider, clientX);
}
function endTouchVolume() {
	if (!touchVolume) return;
	touchVolume = null;
	releaseVolume();
}

document.addEventListener('touchstart', function(e) {
	const slider = e.touches.length === 1 ? sliderAt(e.touches[0]) : null;
	if (!slider) return;
	e.preventDefault(); // no native range drag, no page scroll from the bar
	touchPending = { slider: slider, x: e.touches[0].clientX, y: e.touches[0].clientY };
}, { passive: false });

document.addEventListener('touchmove', function(e) {
	if (touchVolume) {
		e.preventDefault();
		setVolumeFromX(touchVolume, e.touches[0].clientX);
		return;
	}
	if (!touchPending) return;
	const t = e.touches[0];
	const dx = t.clientX - touchPending.x;
	const dy = t.clientY - touchPending.y;
	if (Math.hypot(dx, dy) < TOUCH_CLAIM_PX) return;
	const slider = touchPending.slider;
	touchPending = null;
	if (Math.abs(dy) > Math.abs(dx)) return; // vertical: nothing changes
	e.preventDefault();
	touchVolume = slider;
	beginTouchVolume(slider, t.clientX);
}, { passive: false });

document.addEventListener('touchend', function(e) {
	if (touchPending) { // no move: a tap
		const slider = touchPending.slider;
		const t = e.changedTouches[0];
		touchPending = null;
		e.preventDefault(); // no synthetic mouse events after the tap
		beginTouchVolume(slider, t.clientX);
		releaseVolume();
		return;
	}
	endTouchVolume();
}, { passive: false });
document.addEventListener('touchcancel', function() {
	touchPending = null;
	endTouchVolume();
});
