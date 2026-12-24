# Changelog

## Unreleased

- PulseAudio: Multi Output plays every checked output at once: a null
  sink collects the sources and each output gets its own loopback from
  its monitor, held back by its delay so the faster outputs wait for the
  slower ones. The group is always there — it is an output, not a
  processing toggle.
- API: `GET /audio/multi_output` lists the group and its membership;
  `POST /audio/multi_output/{output}/{enable,disable,delay}` checks
  outputs in and out and moves their delays. Membership lives in the
  state dir, so a reboot keeps the group as it was left; an output that
  is away stays checked and joins again when it returns.
- API: an away Bluetooth output is labelled from the paired device list,
  since PulseAudio drops the sink's description with the sink.
- UI: under Default Sink, Multi Output shows its panel while it is the
  default sink — a check, the output's volume and a delay in ms per
  row, an away output grey; the group's own streams are no longer
  listed among the active clients.
- Bluetooth: `powerOnStart` no longer takes the process down when the
  adapter is not ready as the machine comes up; it retries in the
  background until it is.

## 0.19.5 — Your Services' Web Apps

_2026-12-24_

- Systemd: with proxy, odio-api serves a service's web app at its url,
  /apps/<name>/. proxy is a Unix socket or http://localhost:<port>. The
  app gets the prefix in X-Forwarded-Prefix and its redirects stay under
  it. The url answers 502 while the app is down.
- Systemd: customServices.system and customServices.user add services to
  the configured lists, or replace single entries, so a conf.d file no
  longer has to copy the whole list.
- Systemd: internal: true hides a service from the API and the UI.
- Proxy: the CORS headers of a proxied app, the admin included, are
  dropped in favour of api.cors.origins. Browsers rejected a response
  with both.

## 0.19.3 — Keys For Your Own Automations

_2026-12-17_

- Input: a key bound to the new event action is published on input.key on
  press and release, with "action": "event", and nothing runs on the node.

## 0.19.2 — Smoother Dashboard, Shared D-Bus

_2026-12-14_

- UI: an event updates its section in place instead of replacing it, so
  a slider being dragged, a tracklist's scroll and the panels opened or
  closed by hand stay as they are.
- UI: a slider is left alone while held and for 500ms after release, so
  volume and seek no longer jump back to the previous value.
- UI: the event stream opens with the current state of every section, so
  changes made while the page loaded or was disconnected show right away.
- UI: unmuting an MPRIS player brings back its previous volume instead of
  full volume.
- UI: the page renders when the audio or bluetooth fetch fails (at boot,
  before PulseAudio is up) instead of stopping at that section.
- UI: the PWA promo is hidden when the UI is shown inside the PWA.
- MPRIS: a player that takes its bus name before its object is ready
  (shairport-sync) is listed once it signals, instead of after a restart.
- MPRIS: a player's metadata keeps the same keys whether it was just
  loaded or updated by a signal.
- Systemd: enable and disable report the new unit file state once done.
  Disable stops the unit last.
- Systemd: an unexpected unit property type no longer makes odio-api
  panic.
- D-Bus: every backend shares one system and one session bus connection
  instead of opening its own, with fewer sockets and goroutines. A signal
  only reaches the subscriptions that match it, and every call has a
  timeout.
- Systemd: only the unit PropertiesChanged signals are subscribed to, so
  systemd's other signals no longer wake odio-api. Unit descriptions come
  from the unit listing, saving one call per unit.
- go-systemd and the deprecated amenzhinsky/rfkill are no longer used:
  systemd goes through the shared D-Bus layer, rfkill switches are read
  from /dev/rfkill.
- Every backend keeps its state in a lock-free value. The keyed cache with
  TTL is gone.
- Packaging: binaries are stripped and built with -trimpath, about a third
  smaller (amd64 20.8MB → 14.0MB).
- Packaging: packages are built with nfpm only, with an Arch Linux package
  (.pkg.tar.zst) next to the deb and rpm.

## 0.19.1 — Dashboard Resync After A Restart

_2026-11-28_

- UI: the dashboard re-fetches its sections when the event stream
  reconnects, so changes pushed while odio-api was restarting (in the
  middle of an upgrade, for instance) are no longer lost. Open or closed
  panels stay as they were.
- UI: /ui/events sends its headers on connect instead of with the first
  event, so a reconnect is seen right away: the upgrade ring is back on the
  right step about 3s after odio-api restarts, instead of 35s.
- UI: the upgrade ring tooltip follows the current step instead of
  staying on the step of the last full render.

## 0.19.0 — Audio Processing

_2026-11-24_

- PulseAudio: three opt-in features under pulseaudio.processing load
  server modules. mono makes a mono remap sink the default output;
  networkSink loads module-native-protocol-tcp, announced over zeroconf,
  with an ACL limited to loopback and the private subnets of bind plus
  extraAcl (PipeWire ignores it: acl must be false there);
  zeroconfDiscover adds the PulseAudio servers of the LAN as tunnel sinks.
- PulseAudio: onBoot sets each feature's state when the session starts,
  then the last state asked for survives an audio server or odio-api
  restart. A module of odio's unloaded by someone else turns its feature
  off; modules loaded by anyone else are never touched.
- API: GET /audio/processing, also processing in GET /audio, lists the
  enabled features with their state; POST
  /audio/processing/{feature}/enable|disable toggles one. Changes are
  published as audio.processing.updated.
- UI: a toggle per enabled feature under the default output, with the
  error shown when a feature cannot be applied.
- PulseAudio: clients and outputs are reloaded when the audio server
  restarts, instead of keeping the previous ones.
- UI: a section opened or closed by hand no longer flips back after a
  click on a button inside it.

## 0.18.2 — Reboot Required And Upgrade Tracking

_2026-11-08_

- Power: power.rebootRequiredFile points at the flag the distro raises
  when a reboot is pending (/run/reboot-required on Debian, Ubuntu and
  Raspberry Pi OS). GET /power and power.updated report reboot_required
  and the packages behind it, and the dashboard's reboot button shows it.
- Upgrade: a run started from the admin app or a shell is followed like
  one started through the API. It no longer ends with the first of
  several playbooks, a unit failing straight away is reported as failed,
  and a run still going when odio-api restarts is followed to its end.
- Systemd: without utmp, a user unit starting is now announced, not only
  its final state.
- Examples: share/examples/apt-upgrade/ drives the upgrade backend on
  Debian, Ubuntu and Raspberry Pi OS.
- Packaging: the unit restarts odio-api after 5s instead of 12s.

## 0.18.1 — Start With The Session

_2026-10-18_

- Packaging: odio-api starts with the user session instead of waiting
  for default.target, which held the API behind mpd's startup (~85s on
  a Pi B+). Players and the audio server are picked up when they appear.
- Zeroconf: a publish failing because the network has no address yet no
  longer stops odio-api; it is retried in the background until the
  service is announced.
- PulseAudio: a server not answering yet at startup no longer stops
  odio-api; the connection is retried in the background. Requests made
  while disconnected get a 503 instead of crashing the API.

## 0.18.0 — Remote Controls

_2026-10-13_

- Input: new backend reading remote controls through evdev, so a key
  press drives the active player and the default output with no client.
  Infrared receivers and gpio-keys buttons are picked up automatically,
  HDMI-CEC adapters with input.cec, Bluetooth and USB remotes when named
  in input.devices. Handled devices are grabbed and hotplug is followed.
  Disabled by default; the user must be in the input group.
- Input: media keys are bound out of the box and input.bindings maps any
  key to a player, volume, power, service or bluetooth action. Bound keys
  are published as input.key and device changes as input.updated; GET
  /input lists the devices and the effective bindings.
- PulseAudio: pulseaudio.volumeStep sets how far volume.up and
  volume.down move the default output (default 0.05).
- UI: the footer shows one icon per handled remote, red when a device is
  not readable, updated as remotes come and go.

## 0.17.4 — Admin App Proxy And Service Open Modes

_2026-09-20_

- UI: an admin web app listening on a Unix socket (api.ui.adminSocket) is
  proxied at /ui/admin/ and its link opens in the same tab. The proxy
  sends X-Forwarded-Prefix, so the app roots its URLs under that path
  (odioctl >= 0.4.0). The link falls back to api.ui.admin while the
  socket is missing, and an api.ui.admin pointing at a socket is ignored
  with a warning.
- Systemd: a configured service's url now carries an open mode, tab
  (default), panel or self. panel opens the app in a frame over the
  dashboard, a side drawer or a bottom sheet on phones, unloaded on close;
  self hands the tab over to an app that links back to odio, myMPD for
  instance. The mode reaches /services and service.updated beside the URL.

## 0.17.3 — Systemd User Unit Tracking

_2026-09-13_

- Systemd: user units caught mid-transition when odio-api starts are now
  followed until they settle. fsnotify only reports invocation links, so
  a unit still activating at startup (odio-screen waiting for odio-api to
  serve its UI) stayed listed as not running.
- Systemd: a restart no longer leaves a user unit shown as inactive. Its
  start event landed while the stop was still being watched and was
  dropped; the watcher now reads the state again before settling.

## 0.17.2 — Framebuffer Browser UI Fixes

_2026-09-12_

- UI: the button reset is restated without :where() (chromium 88), which
  invalidated the whole rule on the QtWebEngine 5.15 browser the pi
  setups run: every button fell back to native chrome, a white box
  swallowing the icon drawn in currentColor.
- UI: the cover art and tracklist cap carries a vh fallback ahead of the
  cqw value (container queries, chromium 105), so the art keeps its
  aspect and the tracklist scrolls inside its card instead of pushing
  the page off the 480px tall screens.

## 0.17.1 — D-Bus Call Deadlines

_2026-09-09_

- MPRIS: D-Bus calls now carry a real deadline (mpris.timeout). The old
  wrapper never timed out, so a player that ignores calls on interfaces
  it does not implement (Kodi, on the TrackList probe) froze the listener
  until it left the bus and never showed up in /players.
- MPRIS: shutdown waits for the listener and heartbeat goroutines before
  closing the event channel, fixing a "send on closed channel" panic
  when a player appeared right before stop.
- Login1, Bluetooth: same deadline fix; Device1.Connect keeps the pairing
  timeout since a first connect bonds the device.

## 0.17.0 — PulseAudio Client Rewrite & Admin Link

_2026-09-08_

- PulseAudio: backend migrated from the unmaintained the-jonsey/pulseaudio
  client to jfreymuth/pulse. Subscription events are routed per facility
  so sink and stream changes refresh only their own cache; client and
  output caches are lock-free snapshots; volume writes carry one value
  per channel as the native protocol requires.
- Config: new api.ui.admin setting links an admin web app from the
  dashboard header, accepting the same forms as service URLs.
- Systemd: malformed _XX escapes in unit names are kept verbatim instead
  of decoding to a NUL byte.
- UI: muted corked clients stay visible so they can be unmuted (#102).

## 0.16.2 — Bluetooth Client Volume Fix

_2026-08-16_

- PulseAudio: per-client volume and mute now resolve Bluetooth A2DP
  sources by the display name exposed by /audio/clients, fixing the
  failing slider for loopback streams (#137).

## 0.16.1 — Tracklist & Client Naming Fixes

_2026-07-23_

- MPRIS: duplicate TrackAdded signals no longer duplicate the cached
  tracklist entry (track IDs are unique per spec).
- PulseAudio: clients registering empty names (e.g. spotifyd) get a
  derived name — application.name, then the process binary — fixing
  the empty label and broken mute/volume routes (#130).

## 0.16.0 — MPRIS Tracklist

_2026-07-23_

- MPRIS TrackList interface support: tracklist loaded into the player
  cache, kept live via D-Bus signals, with dedicated SSE events.
- New endpoints: get the tracklist, jump to a track, add and remove
  tracks (capability-gated, tracks referenced by ID).
- UI: a toggle on the player card switches the cover to the tracklist
  (current track highlighted, tap to jump, per-track remove), with
  view and scroll position preserved across live refreshes.
- UI: tap the cover to zoom it fullscreen.

## 0.15.1 — Self-Upgrade Backend

_2026-06-23_

- New upgrade backend: pluggable detector/executor scripts with a
  persisted run lifecycle (idle/running/failed) surviving restarts.
- GET /upgrade status and POST trigger endpoints, with SSE progress
  events; internal units hidden from the public services list.
- UI: upgrade badge in the header with progress ring and failure state.
- Systemd backend: internal user units and fire-and-forget triggers.

## 0.14.0 — Bluetooth Device Management

_2026-06-03_

- Scan, connect and disconnect endpoints with a live device list
  (known + freshly discovered devices merged during scans).
- UI: bluetooth device list with connect/disconnect, scan toggle,
  connect spinner and client-side pairing countdown.
- Reworked signal handling into a single permanent D-Bus listener;
  adapter opens pairable mode only when bonding a new device.

## 0.13.2 — Player UX Polish

_2026-05-19_

- UI: collapsible player cards, lucide icons everywhere, transport
  controls unified on HTMX with error toasts, dismissible PWA promo.
- MPRIS fixes: capability changes propagated live, percent-encoded
  cover URIs, seeker stability against stale/bogus positions, player
  names from MPRIS Identity.
- New bluetooth.powerOnStart option to power the adapter at startup.

## 0.12.0 — Config Drop-ins & Service Links

_2026-05-01_

- conf.d drop-in snippets to override parts of the configuration.
- Optional URL attached to systemd services, rendered as a clickable
  link in the dashboard.

## 0.11.0 — Cover Art & Native SSE UI

_2026-04-07_

- New MPRIS cover endpoint serving player artwork to the UI.
- UI: switched to native HTMX SSE with server-rendered fragments
  (HTMX 2.0.8), ETag caching for embedded static assets.
- UI hides inactive MPRIS players and corked audio clients.

## 0.10.3 — Dashboard Restyle

_2026-04-02_

- UI restyled to match odio.love and the PWA.
- Configurable systemd fsnotify timeout (default 90s).
- Packaging: service unit ordered after default.target.

## 0.9.2 — Audio Outputs & Bluetooth Radio

_2026-03-19_

- PulseAudio sinks exposed as outputs with default-sink management,
  combined GET /audio endpoint and a sink selector in the UI.
- GET /audio/cookie serves the PulseAudio auth cookie.
- Soft-blocked bluetooth rfkill devices auto-unblock on power-up.
- Invalid config files now fail hard instead of silently using
  defaults; packages published to the odio APT repository.

## 0.8.1 — Real-Time Events

_2026-03-04_

- New GET /events SSE endpoint streaming state changes from all
  backends (audio, bluetooth, power).
- Event type filtering and configurable keepalive interval.
- Audio changes stream as delta events instead of full lists.

## 0.7.0 — Bluetooth Support

_2026-02-27_

- Added Bluetooth audio receiver (A2DP sink) support using D-Bus.
- During pairing, a NoInputNoOutput agent is activated for 60 seconds.

## 0.6.0 — Dashboard Integrated & Responsive

_2026-02-20_

- Built-in web UI at /ui (localhost:8018/ui)
- htmx + tailwind css with custom build
- 100% local, no external depedency
- Responsive design
- Auto-refresh only when tab visible and section uncollapsed
- Dynamic columns based on backend capabilities
- Power buttons with confirmation popup if power backend enabled
- Cover art support for MPRIS metadata
- Per-player & per-client volume controls
- Tested on amd64 (HTPC) and armhf (RPi Model B 2012)

## 0.5.1 — Fix systemd backend when only one of user/system scope is configured

_2026-02-16_

## 0.5.0

_2026-02-16_

- Add power managment backend via login1 dbus interface
- Manage reboot and poweroff
- fully configurable, disabled by default

## 0.4.0 — Major security and usability improvements

_2026-02-13_

- systemd: enforce strict permission validation on mutating operations;
  introduce safe handler patterns and comprehensive tests to mitigate
  privilege escalation risks
- Introduce zeroconf (Avahi/mDNS) support for automatic discovery of the API
  on local networks odio-api.local:8018
- Change default listen port to 8018 to avoid privileged port issues and reduce conflict and
  accidental exposure risks.
- Add new command-line flags: `--config <path>` and --version
- Correctly handle and report systemd configuration errors
- Disable systemd integration by default (must now be explicitly enabled in config)

## 0.3.3 — Fix "headless" mode

_2026-02-07_

- fix systemd utmp detection
- fix handling of long transitional unit states

## 0.3.2 — Add /server route

_2026-02-05_

## 0.3.1 — Fix Api port config

_2026-02-05_

## 0.3.0

_2026-02-05_

Complete implementation of MPRIS backend with auto-discovery, real-time event
listening, and full playback control for D-Bus media players.

- Add MPRIS D-Bus backend for media player control
- Add auto-discovery of MPRIS-compatible players (Spotify, VLC, Firefox, etc.)
- Add event-driven updates via D-Bus signals (PropertiesChanged, NameOwnerChanged)
- Add full playback control: Play, Pause, Stop, Next, Previous, Seek, SetPosition
- Add volume and playback mode management (Loop, Shuffle)
- Add metadata retrieval with proper type handling
- Add multi-player concurrent control support
- Add capability-based validation (CanPlay, CanPause, CanSeek, etc.)
- Add REST API endpoints for all MPRIS operations
- Add configuration options: mpris.enabled and mpris.timeout (default: 5s)
- Optimize D-Bus calls with batched GetAll operations (~85% reduction)
- Implement intelligent position heartbeat with lazy start/stop
- Add comprehensive timeout handling to all D-Bus operations
- Add unique name caching to eliminate repeated lookups
- Add semantic error types: PlayerNotFoundError, CapabilityError, ValidationError
- Add bus name validation against injection attacks
- Add prefixed logging ([mpris]) for observability
- Add padding on WARN and INFO logs for readability

## 0.2.0

_2026-02-03_

- feat: add configuration for services, port and headless mode
- feat: structured logging with configurable levels (DEBUG/INFO/WARN/ERROR/FATAL)
- feat: generic cache system with TTL
- feat: backend for service management
- feat: PulseAudio event listener and reconnection with backoff
- feat: comprehensive unit tests (cache 100%, logger 89.5%)
- fix: DBus resource cleanup
- improvement: better error handling and log messages

## 0.1.2

_2026-01-31_

- add volume in server response
- add bluetooth support in clients

## 0.1.1

_2026-01-31_

- Initial release
