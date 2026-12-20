# AlienWRT Installer (developer preview)

AlienWRT Installer is a local installer for the Ubiquiti AmpliFi Alien Router
`AFi-ALN-R`. It runs a small Python server on `127.0.0.1` and opens a browser
interface. Nothing is uploaded to a remote service.

**Status:** developer preview. It is not published and it is not official
OpenWrt support. Publish it only after the device support and BDF are accepted
upstream. Do not use it on a router you cannot recover.

## Run it

Requirements: Python 3.10 or newer. SSH steps need `paramiko`:

```sh
python -m pip install paramiko
python installer/run.py
```

Useful flags:

```sh
python installer/run.py --demo                 # simulate every step, no router contact
python installer/run.py --no-open --port 8765  # do not open a browser, fixed port
python installer/run.py --image /path/to/openwrt-...-sysupgrade.bin
```

The stock root step also needs `iperf3` and `openssl` on `PATH`. The UI lists
which tools are missing. Future packaged builds can bundle these tools and the
image.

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
- **Extras.** Lists the extras from the manifest. Extras already in the image
  are informational. `luci-mod-dashboard` and the community screen/fan
  packages are marked by default and can be installed after first boot. SQM
  kernel modules must be built into the image.
- **Restore mode.** If `kernel_stock` and `rootfs_stock` exist on a running
  OpenWrt install, swaps the slots back and reboots into stock. It refuses to
  guess when the volume layout is unexpected.
- **Safety checks.** Model `AFi-ALN-R`, stock `4.0.8`, free UBI blocks, `/tmp`
  space, UBI node resolution by name, typed confirmation (`INSTALL` /
  `RESTORE`), hash checks, and cleanup of new volumes on errors before the slot
  rename. Passwords stay in memory for the session and are redacted from logs.

Rollback to stock was tested on hardware. This installer UI and its HTTP API
were tested in demo mode with a simulated end-to-end flow. Real install and
restore calls have not been run through the installer yet.

## API and security notes

- The server binds only to `127.0.0.1` on a random port.
- Every API call requires a per-page token (`X-Alien-Token`) and the CSP blocks
  external resources. Fonts are bundled locally.
- No password is written to disk or returned by `/api/state`. Router backups
  contain raw configuration, so they are saved with user-only permissions and
  must stay private.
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
(body) are bundled with their OFL licenses.

## Files

- `run.py`: entry point.
- `alien_installer/engine.py`: state machine and install/restore logic.
- `alien_installer/router.py`: SSH, stock web login, UBI and device probes.
- `alien_installer/rooting.py`: stock 4.0.8 root method orchestration.
- `alien_installer/manifest.py`: image manifest and tar verification.
- `alien_installer/server.py`: local HTTP API and static files.
- `assets/`: `index.html`, `app.css`, `app.js`, fonts and favicon.
- `images/manifest.json`: verified image and extras release data.
