# OpenWrt on the Ubiquiti AmpliFi Alien (`AFi-ALN-R`)

Field notes, installation guides and status for running OpenWrt on the
AmpliFi Alien Router `AFi-ALN-R` (Qualcomm IPQ8074A).

The goal is full, official OpenWrt support. This repository documents what was
verified on real hardware, how to install OpenWrt without opening the router,
and what is still missing upstream.

> **Status:** community work in progress. OpenWrt on the Alien is **not**
> officially supported yet. The images are an unofficial snapshot build.
> Read `docs/install-openwrt.md` completely before you start.

## Verified on hardware

Tested on one `AFi-ALN-R` (2026-12-16 to 2026-12-22) with the community
OpenWrt image `SNAPSHOT r37154-726c639509`, kernel `6.18.55` (beta-2):

Also tested on 2026-12-20: a clean test build from `openwrt/main` (commit
`37ddd51`, kernel `6.18.68`, branch `qualcommax-ipq807x-amplifi-alien` in the
fork) with the BDF from PR #88 injected for the test. LAN/WAN, Wi-Fi, fan,
reset button and the screen daemon worked. After a power cut of several
minutes, the configuration, the added feeds, LuCI and `alien-screen` were
still active (2026-12-20).

| Area | Result | Notes |
|---|---|---|
| Boot from NAND | Works | Persistent rootfs + overlay (`rootfs_data`) |
| LAN1-LAN4, WAN | Works | DSA `qca8k` + `qca_edma` + `qca-ppe` + `uniphy`; 1 Gbps links |
| SSH / LuCI | Works | `192.168.1.1` on LAN; root has an empty password at first boot. The clean test build has no LuCI by default; install it with `apk` (see install guide) |
| Wi-Fi 6 (IPQ8074) | Works | 2.4 GHz and 5 GHz (`ath11k`, HE20/HE80). WPA3-SAE not tested yet; see `docs/network-wifi.md` |
| Wi-Fi 5 (QCA9984) | Works | Third radio (`ath10k-ct`, VHT80); disabled by default |
| Fan (LM63) | Works | `alien-fan` service (also in `feed/`), LM63 hardware table with the stock curve (off below 58 C, PWM 31-255 from 58 to 85 C) |
| Failsafe | Works | `f` key on the serial console; reset button uses the same code |
| Reset button | Works | 10 s press runs factory reset and reboots with default config (clean test build, 2026-12-20) |
| Screen + touch + LED ring | Works (community daemon) | Not in the base image; clock and live fields verified on hardware 2026-12-20 and across reboot. Now in `feed/` as `alien-screen`/`alien-stty` packages; needs `kmod-usb-acm` and `lua`. See `docs/display-led-extras.md` |
| Speed test on screen | Works (community daemon) | Uses `speedtest-go`; needs Internet |
| SQM (`cake`) | Works (optional extra) | Built into the clean test image with LuCI on 2026-12-20; `cake` active on `wan` and `ifb4wan`; see `docs/install-openwrt.md` A5c |
| Root on stock 4.0.8 without UART | Works | Separate project, once tested |
| Persistent install without UART | Works | New UBI volumes + `ubirename` (see install guide, path A) |
| Portable installer (Go app, preview) | Works | Full install from stock 4.0.8 with automatic post-install, and restore to stock, ran end to end on hardware (2026-12-21/22). Unchecked-extra removal and the stock root step were not yet run from the app; see `installer/README.md` |
| `sysupgrade` from OpenWrt | Works (same build, config kept) | Reflashed beta-2 over beta-2 on hardware; config and root password kept. Overlay is recreated: reinstall extras and packages with `extras/install-extras.sh`. `-n` not tested |
| Screen UI after stock boot | Works | The LCM can keep a stock notification or DFS page; the daemon clears `notification` and the docs include the GPIO reset for the LCM module |
| Rollback by `ubirename` | Works | Tested to stock 4.0.8 and back to OpenWrt with config and overlay intact |
| Recovery mode SSH | Works if `prst` keeps the `SSH` flag | Reset clears `cfg`/`cfg2` |
| Bluetooth | Not ported | Stock driver exists; no OpenWrt integration |
| Original wallpaper / UI firmware | Not possible yet | Lives in the LCM firmware (`lcm` volume) |
| Stock mobile app / mesh features | No | Stock-only services |

## Two ways to install OpenWrt

Both paths are documented in [docs/install-openwrt.md](docs/install-openwrt.md).

- **Path A - without opening the router (tested once).** Get a root shell on
  stock `4.0.8` with the local method from
  [amplifi-alien-root](https://github.com/DSGM-GMSD/amplifi-alien-root), then
  create new UBI volumes and swap their names with `ubirename`. The stock
  firmware stays in flash as `kernel_stock` / `rootfs_stock`, so you can go
  back with another `ubirename`.
- **Path B - with UART + TFTP.** Open the case, connect a 3.3 V USB-TTL
  adapter, boot the OpenWrt initramfs in RAM with `tftpboot`/`bootm`, then
  install with `sysupgrade`. This path does not need the stock root method,
  but `sysupgrade` overwrites the stock 4.0.8 slot.

Path A is the base for a future portable installer that does not open the
router.

## Repository map

- [docs/hardware-and-flash.md](docs/hardware-and-flash.md): SoC, radios, MTD
  map, UBI layout, UART pinout, U-Boot and recovery behavior.
- [docs/install-openwrt.md](docs/install-openwrt.md): preflight, both install
  paths, verification, rollback and recovery.
- [docs/network-wifi.md](docs/network-wifi.md): Ethernet layout, radios,
  calibration data, BDF, regulatory power and the 5 GHz channel finding.
- [docs/display-led-extras.md](docs/display-led-extras.md): screen protocol,
  LED ring, touch, speed test, fan and other extras.
- [docs/upstream-status.md](docs/upstream-status.md): open PRs, known defects
  in the current patch set, and the plan for upstream support.
- [docs/extras.md](docs/extras.md): optional extras and future installer
  options (LuCI, screen, fan, SQM, adblock, usteer) and wpad variants.
- [extras/](extras/): reference `alien-screen` Lua daemon, init script, minimal
  `stty` helper and `install-extras.sh` (experimental, outside the OpenWrt
  image).
- [feed/](feed/): community OpenWrt feed with the `alien-screen`, `alien-stty`,
  `alien-fan` and `amplifi-alien-extras` packages.
- [outreach/forum-post.md](outreach/forum-post.md): short update text for the
  OpenWrt forum thread.
- [installer/](installer/): portable installer preview (Go server and browser
  UI, with the Python version as a fallback). Not published yet; waits for
  official support. Run `cd installer && go run . --demo` to see the interface
  without a router.

## Related links

- Forum thread: <https://forum.openwrt.org/t/ipq8074a-add-support-for-ubiquiti-amplifi-alien-router/230912>
- Upstream PR (device support): <https://github.com/openwrt/openwrt/pull/21712>
- Board data file PR: <https://github.com/openwrt/firmware_qca-wireless/pull/88>
- Community build / fork: <https://github.com/UnofficialVim/pj_openwrt>
- OpenWrt wiki (inbox, outdated): <https://openwrt.org/inbox/toh/ubiquiti/afi-aln-r_1>
- Root method on stock 4.0.8: <https://github.com/DSGM-GMSD/amplifi-alien-root>
- Extras package release: <https://github.com/DSGM-GMSD/amplifi-alien-openwrt/releases/tag/extras-2026.12.21-r3>

## Safety

Installing OpenWrt replaces the firmware on your router and can leave it
unbootable. Keep a backup of the flash volumes and do not delete the
`kernel_recovery` / `rootfs_recovery` volumes. Only use this on hardware you
own. The authors are not responsible for damage, data loss or warranty issues.

## License

MIT - see [LICENSE](LICENSE).
