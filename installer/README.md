# AlienWRT Installer (developer preview)

AlienWRT Installer is a local installer for the Ubiquiti AmpliFi Alien Router
`AFi-ALN-R`. It runs a small local server (Go backend, with the original Python
backend kept as a fallback) on `127.0.0.1` and opens a browser interface.
Nothing is uploaded to a remote service.

**Status:** developer preview. It is not published and it is not official
OpenWrt support. Publish it only after the device support and BDF are accepted
upstream. Do not use it on a router you cannot recover.

## Run it (Go backend)

Requirements: Go 1.23 or newer to build or run from source. The UI assets and
`images/manifest.json` are embedded in the binary. SSH, SRP and package code use
the Go standard library plus `golang.org/x/crypto/ssh`; no Python is needed.

```sh
cd installer
go run .                       # random free port and opens the browser
go run . --no-open --port 8765 # fixed port, do not open a browser
go run . --image /path/to/openwrt-...-sysupgrade.bin
```

Build a Windows binary:

```sh
go build -o alien-installer.exe .
```

Flags: `--demo` simulates every step without contacting a router; `--image`
uses a local sysupgrade image; `--no-open` disables the browser; `--port`
selects a fixed port. The stock root step (the normal way to install from
stock 4.0.8) needs `iperf3` on the computer. The Go binary embeds `iperf3`
for Windows amd64 and Linux amd64/arm64 (`tools/iperf3/`) and extracts it to a
temporary folder at run time; it uses `iperf3` from `PATH` only when no
bundled copy exists for the platform. **Packaged builds MUST include `iperf3`
for the target platform.** macOS builds must add `tools/iperf3/darwin-<arch>/`
before packaging; until then macOS needs `iperf3` on `PATH`. The UI shows the
tool as ready when it is bundled or on `PATH`. On Windows, a security or
firewall window can appear for `iperf3` when the root step starts; choose
Allow (or More info, then Run anyway). The UI and the log show this reminder.
The Python backend still needs `iperf3` and `openssl` on `PATH`. Packaged
builds must also include the image.

### Python backend (fallback)

Requirements: Python 3.10 or newer. SSH steps need `paramiko`:

```sh
python -m pip install paramiko
python installer/run.py
```

The Python entry point takes the same flags (`--demo`, `--no-open`, `--port`,
`--image`).

The verified image lives at `installer/images/<asset>` or is uploaded from the
UI. It must match `installer/images/manifest.json` (full SHA-256, size, and the
`kernel` and `root` members).

## What it does

- **Install mode, path A without UART.** Checks stock `4.0.8`, gets a root
  shell with the local method from
  [`amplifi-alien-root`](https://github.com/DSGM-GMSD/amplifi-alien-root),
  saves `cfg` and `cfg2`, verifies the image, writes `kernel_ow`, `rootfs_ow`
  and `rootfs_data`, checks the hashes read back from flash, then renames the
  slots and reboots. Stock stays in flash as `kernel_stock` / `rootfs_stock`.
- **Extras.** Lists the extras from the manifest. Packages already in the image
  are checked by default; unchecking one removes its removable packages with
  `apk del` after the first boot (base packages such as `wpad-mbedtls` and the
  SQM kernel modules stay; a sysupgrade to a new image restores them). The
  community screen/fan packages are checked by default and installed after
  the first boot. Extras with kernel modules not in the image show "Needs a
  custom image".
- **Settings.** New step after Extras. It collects the screen temperature unit
  (Celsius or Fahrenheit, default Celsius), screen brightness outside night
  hours (0-100, default 100; the screen slider also updates it), an optional
  night screen-off schedule (start and end time, router local time; off by
  default), router
  time zone (the UI preselects the browser time zone and offers 445 zones from
  LuCI), OpenWrt root password (with confirmation and a warning about the
  physical reset button), and Wi-Fi: one SSID for 2.4 and 5 GHz or separate
  SSIDs, WPA2 + WPA3 mixed (recommended), WPA3 only or WPA2 only, one
  passphrase of 8-63 printable ASCII characters, and an optional two-letter
  country code. Wi-Fi can also be left off for later in LuCI.
- **Automatic post-install.** After the reboot, the installer sets the root
  password through LuCI if the router still has an empty one, logs in over SSH,
  installs the selected extras, sets the time zone, sets `temp_unit`,
  `day_brightness`, `night_mode`, `night_start` and `night_end` in
  `/etc/config/alien-screen` when the screen extra is selected, and configures the Wi-Fi APs
  (`default_radio1` 5 GHz and `default_radio2` 2.4 GHz; the QCA9984 `radio0`
  stays off). It checks that the SSIDs come up with `iw dev`.
  Finish shows the applied items and an "Apply setup again" button if something
  failed.
- **Restore mode.** If `kernel_stock` and `rootfs_stock` exist on a running
  OpenWrt install, swaps the slots back and reboots into stock. It refuses to
  guess when the volume layout is unexpected.
- **Safety checks.** Model `AFi-ALN-R`, stock `4.0.8`, free UBI blocks, `/tmp`
  space, UBI node resolution by name, typed confirmation (`INSTALL` /
  `RESTORE`), hash checks, and cleanup of new volumes on errors before the slot
  rename. Passwords stay in memory for the session and are redacted from logs.
- **Host network check.** At startup the installer checks the active network
  adapter and shows a warning when the computer uses a static IPv4 address
  (Windows, macOS and Linux best effort). Stock 4.0.8 and OpenWrt use different
  LAN subnets, so a static address can leave the computer without the router
  or Internet after the reboot. Switch the adapter to automatic (DHCP) before
  install or restore. A VPN, a proxy, a static DNS address or a second active
  adapter can also block the new subnet; check them manually if the connection
  fails after the reboot.

Rollback to stock and the full demo flow were tested. Restore through the
installer ran on hardware on 2026-12-21: the router rebooted into stock 4.0.8
at `192.168.170.1` and answered over HTTP, HTTPS and SSH. On 2026-12-22 a
second full install ran end to end through the Go backend with the automatic
post-install: the installer replaced the previous OpenWrt volumes, OpenWrt
answered at `192.168.1.1`, and the post-install finished with the screen
extras installed (`alien-screen` running), the time zone set, the screen unit
Celsius and brightness 1% saved, the root password set, and Wi-Fi on 2.4 and
5 GHz with `sae-mixed` and country `MX`. After the install the PC had a DHCP
address in `192.168.1.1/24`, ping worked, LuCI answered on port 80, and SSH
was open on port 22 (port 443 is closed; `uhttpd` serves HTTP only). The root
access step of the app was skipped in this run because the router already had
root access on stock (`method: existing`). Unchecking an extra in the image and
removing it with `apk del` after the first boot was checked with `apk
--simulate` and in the demo flow, not yet on hardware. The first verification
attempt on 2026-12-21 timed out because SSH rejects an empty root password;
the watcher now uses LuCI for this check and waits up to 6 minutes.
Post-install extras, time zone, screen unit and Wi-Fi were also tested against
the running router on 2026-12-21 (`sae-mixed`, `sae` and `psk2`, combined and
separate SSIDs; the test Wi-Fi settings were then reverted to the default
disabled APs).

The Go backend was checked on 2026-12-21 against the running OpenWrt router
(SSH inspect and restore probe, time zone change and restore, screen unit
Celsius/Fahrenheit, combined and separate Wi-Fi with `sae-mixed` and `sae`, and
restoration of the original configuration), against a local SRP/SecretStream
mock (caps=1 WebSocket session plus RPC calls), against the real image (SHA-256
verification and kernel/root extraction), with OpenSSL cross-checking the
generated filterdns packages, and with the stock `dns-filter-db-updater.sh` in
an arm64 Docker container accepting the Go package. The full demo flow also
runs through the Go HTTP API. The host network check was tested on Windows
(DHCP adapter detected as automatic). The updated `alien-screen` daemon sent
`"brightness":0`/`"nightMode":true` inside a night window and
`"brightness":100`/`"nightMode":false` outside it (the old fixed day value);
the LCD answered `"status":"ok"` to both. The complete install flow with automatic post-install and the restore flow
have now run end to end with the Go backend on hardware (2026-12-21 and
2026-12-22). The stock root step (the local root method) has not been run end
to end from the app yet; the tested installs used a router that already had
root access on stock.

The manifest points to `extras-2026.12.21-r3`. That `alien-screen` package
includes the `temp_unit` option (Celsius/Fahrenheit), the night screen-off
schedule (`night_mode`, `night_start`, `night_end`), `day_brightness`
(0-100, default 100) outside the night window, and saving the screen's
`"brightness":N` event as `day_brightness`. Verified on hardware on
2026-12-21: moving the LCD brightness slider logged `screen brightness: N`
and saved `day_brightness` in `/etc/config/alien-screen` (values 5 and 6 were
moved through), and the screen kept the chosen level.

## API and security notes

- The server binds only to `127.0.0.1` on a random port.
- Every API call requires a per-page token (`X-Alien-Token`) and the CSP blocks
  external resources. Fonts are bundled locally.
- Secrets (router passwords, the new root password and the Wi-Fi key) stay in
  memory for the session, are redacted from logs, and are not returned by
  `/api/state` or written to disk. `/api/state` only reports
  `has_root_password` and `has_wifi_key` flags. Router backups contain raw
  configuration, so they are saved with user-only permissions and must stay
  private.
- The root-method modules in `alien_installer/vendor/alienroot` are vendored
  from `DSGM-GMSD/amplifi-alien-root` (MIT) so the installer does not depend on
  a second checkout.

## Interface design notes

The interface was built with design guidance from:

- [anthropics/skills](https://github.com/anthropics/skills) (`frontend-design`):
  one specific visual system tied to the product, clear hierarchy, readable
  line length, accessible focus states, and one memorable element.
- [nextlevelbuilder/ui-ux-pro-max-skill](https://github.com/nextlevelbuilder/ui-ux-pro-max-skill):
  accessibility and touch targets, semantic color tokens, SVG line icons,
  form feedback, responsive layout, and motion that respects
  `prefers-reduced-motion`.
- [heydamir/unslop](https://github.com/heydamir/unslop) by Damir Sokolovsky
  ([CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)): quiet chrome,
  one bright element, sentence-case copy, no gradients or glow, no emoji
  icons, and spacing on a 4px scale.

Design direction: "service bench". The main canvas is a pale mineral surface
with a graphite console on the right. The one bright element is an AmpliFi
Alien tower illustration whose ring follows the real installation sequence,
matching the LED band on the hardware. Space Grotesk (titles) and DM Sans
(body) are bundled with their OFL licenses. The top bar has a Donate button
that opens <https://ko-fi.com/dantesgonzalez> in a new tab.

## Files

- Go backend: `main.go`, `server.go`, `engine.go`, `postinstall.go`,
  `router.go`, `rooting.go`, `pkgs.go`, `srp.go`, `secretstream.go`, `ws.go`,
  `webclient.go`, `manifest.go`, `hostnet.go`, `util.go`, `tools.go`.
- `tools/iperf3/`: bundled `iperf3` binaries, license and notice.
- Python backend (fallback): `run.py` entry point.
- `alien_installer/engine.py`: state machine and install/restore logic.
- `alien_installer/router.py`: SSH, stock web login, UBI and device probes.
- `alien_installer/rooting.py`: stock 4.0.8 root method orchestration.
- `alien_installer/manifest.py`: image manifest and tar verification.
- `alien_installer/server.py`: local HTTP API and static files.
- `assets/`: `index.html`, `app.css`, `app.js`, `zones.js` (time zone list
  generated from LuCI `zoneinfo.uc`), fonts, `favicon.svg` and
  `alienwrt-logo.svg` (app logo) and `alienwrt-logo-full.svg` (sidebar
  lockup).
- `images/manifest.json`: verified image and extras release data.
