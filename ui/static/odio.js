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
	// Embedded in the PWA's iframe: no point promoting the PWA.
	if (window.self !== window.top) return;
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
// tracklist (group-data-[view=tracklist]: variants drive visibility). The morph
// leaves the attribute alone, so the chosen view survives SSE updates.
function toggleTracklistView(btn) {
	const card = btn.closest('.player-card');
	card.dataset.view = card.dataset.view === 'tracklist' ? 'cover' : 'tracklist';
}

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
// flips its visual state itself so the icon doesn't lag behind the SSE refresh.
// The previous state is stashed in a data attribute so the hx-on::*-error
// revert can restore it without re-querying the server.
//
// Optimistic handlers run on htmx:trigger, not click: hx-vals reads what they
// set, and after a morph htmx re-registers hx-on, so a click handler would run
// after the request is built.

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
// A seeker being dragged is left where the user holds it.
function updatePositions() {
	document.querySelectorAll('.seek-slider').forEach(slider => {
		if (isSliderDragged(slider)) return;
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
	document.querySelectorAll('details.sink-dropdown').forEach(d => { d.open = false; });
}

// Close sink dropdown when clicking outside
document.addEventListener('click', function(e) {
	if (!e.target.closest('.sink-dropdown')) {
		closeSinkDropdown();
	}
});

// ── Held sliders ────────────────────────────────────────────────────────────

// Neither the seeker tick nor a morph moves a slider the user holds, nor for a
// grace period after, until their change comes back rendered; the last value
// refused meanwhile is applied when it ends.
const SLIDER_GRACE_MS = 500; // the 200 ms batch, plus render and network
let draggedSlider = null;
const sliderGrace = new WeakMap(); // slider → timer of its grace period
const deniedValue = new WeakMap(); // slider → server value refused while held

function isSliderDragged(el) {
	return el === draggedSlider;
}

function isSliderHeld(el) {
	return el === draggedSlider || sliderGrace.has(el);
}

function startSliderGrace(el) {
	clearTimeout(sliderGrace.get(el));
	sliderGrace.set(el, setTimeout(() => {
		sliderGrace.delete(el);
		if (el === draggedSlider) return;
		if (deniedValue.has(el)) setVolume(el, deniedValue.get(el));
		deniedValue.delete(el);
	}, SLIDER_GRACE_MS));
}

function isSlider(el) {
	return el instanceof HTMLInputElement && el.type === 'range';
}

document.addEventListener('pointerdown', e => {
	if (isSlider(e.target)) draggedSlider = e.target;
}, true);

function releaseSlider() {
	if (!draggedSlider) return;
	const el = draggedSlider;
	draggedSlider = null;
	startSliderGrace(el);
}
document.addEventListener('pointerup', releaseSlider, true);
document.addEventListener('pointercancel', releaseSlider, true);
// Alt-tab or a notification during a press: no pointerup reaches the page.
window.addEventListener('blur', releaseSlider);

// Keyboard steps never go through pointerdown.
document.addEventListener('input', e => {
	if (isSlider(e.target) && e.target !== draggedSlider) startSliderGrace(e.target);
}, true);

// ── Volume sliders ──────────────────────────────────────────────────────────

function isVolumeSlider(el) {
	return isSlider(el) && el.classList.contains('volume-slider');
}

function fillVolume(slider) {
	slider.style.setProperty('--fill', `${slider.value}%`);
}

function setVolume(slider, value) {
	slider.value = value;
	fillVolume(slider);
}

document.addEventListener('input', e => {
	if (isVolumeSlider(e.target)) fillVolume(e.target);
});

// iOS doesn't move a range input when a finger slides along it.
function followTouch(e) {
	const slider = e.target;
	if (e.pointerType !== 'touch' || !isVolumeSlider(slider)) return;
	const rect = slider.getBoundingClientRect();
	const prev = slider.value;
	// The input clamps and rounds.
	slider.value = (e.clientX - rect.left) / rect.width * 100;
	if (slider.value !== prev) slider.dispatchEvent(new Event('input', {bubbles: true}));
}
document.addEventListener('pointerdown', followTouch);
document.addEventListener('pointermove', followTouch);

// ── SSE morph ───────────────────────────────────────────────────────────────

// Attributes the user changes client-side: the morph must not reset them.
const CLIENT_OWNED = {
	open: el => el.tagName === 'DETAILS',
	'data-view': el => el.classList.contains('player-card'),
	value: el => isSliderHeld(el),
	style: el => isSliderHeld(el), // --fill goes with the value
};

Idiomorph.defaults.callbacks.beforeAttributeUpdated = function(name, el) {
	const owned = CLIENT_OWNED[name];
	if (owned && owned(el)) return false;
};

// The value a held slider was denied is applied once it is let go. Not for a
// seeker: its value is worked out from its position, never taken as rendered.
Idiomorph.defaults.callbacks.beforeNodeMorphed = function(el, to) {
	if (isSliderHeld(el) && !el.classList.contains('seek-slider') && to.hasAttribute('value')) {
		deniedValue.set(el, to.getAttribute('value'));
	}
};

// Back to the cover when the tracklist no longer renders (< 2 tracks).
Idiomorph.defaults.callbacks.afterNodeMorphed = function(el) {
	if (el.nodeType !== Node.ELEMENT_NODE || !el.classList.contains('player-card')) return;
	if (el.dataset.view === 'tracklist' && !el.querySelector('.tracklist')) {
		el.dataset.view = 'cover';
	}
};

// Open the bluetooth devices dropdown when a scan starts (with no device yet,
// the server renders it open).
function openBluetoothDevices() {
	const el = document.getElementById('bluetooth-devices');
	if (el) el.open = true;
}

// Bluetooth connect is synchronous and can take seconds; the section also
// re-renders as a scan streams in, which would swap away the in-flight button.
// Track connecting addresses and reapply the "Connecting…" state after each swap,
// clearing it once the row reports connected.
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

// Both icons are rendered in the button; toggling data-muted on the button
// flips which one is visible via Tailwind's group-data-[muted=true]: variants.
// Reverting an optimistic toggle is the same operation: flip data-muted again.
function optimisticToggleMute(button) {
	button.dataset.muted = button.dataset.muted === 'true' ? 'false' : 'true';
}
const revertMute = optimisticToggleMute;

// MPRIS has no backend mute property: we simulate it by sending volume=0 and
// remembering the previous volume so unmute can restore it. It is kept out of
// the DOM, which the server re-renders, and in localStorage so it survives a
// reload; the Map stands in where storage is blocked (an embedding page can
// deny it). The entry goes away on unmute, so only muted players leave one.
const PREV_VOLUME_KEY = 'odio.prev-volume.';
const UNMUTE_FALLBACK_VOLUME = 0.66; // nothing remembered: never jump to full volume
const prevVolumes = new Map();

function rememberVolume(player, volume) {
	prevVolumes.set(player, volume);
	try { localStorage.setItem(PREV_VOLUME_KEY + player, volume); } catch { /* blocked */ }
}

function recallVolume(player) {
	let volume = prevVolumes.get(player);
	try {
		volume = volume || parseFloat(localStorage.getItem(PREV_VOLUME_KEY + player));
		localStorage.removeItem(PREV_VOLUME_KEY + player);
	} catch { /* blocked */ }
	prevVolumes.delete(player);
	return volume > 0 && volume <= 1 ? volume : UNMUTE_FALLBACK_VOLUME;
}

// The sibling slider is moved optimistically so the change is immediate.
// data-target-volume is read by the button's hx-vals to build the POST body.
function optimisticToggleMuteMpris(button) {
	const slider = button.parentElement.querySelector('.volume-slider');
	if (!slider) return;
	const player = button.dataset.player;
	const isMuted = button.dataset.muted === 'true';
	if (isMuted) {
		const prev = recallVolume(player);
		setVolume(slider, Math.round(prev * 100));
		button.dataset.targetVolume = prev;
	} else {
		const current = parseInt(slider.value) / 100;
		if (current > 0) rememberVolume(player, current);
		setVolume(slider, 0);
		button.dataset.targetVolume = 0;
	}
	button.dataset.muted = isMuted ? 'false' : 'true';
}
const revertMuteMpris = optimisticToggleMuteMpris;
