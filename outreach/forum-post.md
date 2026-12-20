# Forum post (English)

Thread: <https://forum.openwrt.org/t/ipq8074a-add-support-for-ubiquiti-amplifi-alien-router/230912>

Repository: <https://github.com/DSGM-GMSD/amplifi-alien-openwrt>

---

Progress update on the AmpliFi Alien `AFi-ALN-R` (IPQ8074A) with the community
OpenWrt snapshot `r37154-726c639509` (kernel 6.18.55) and a clean test branch
from current `openwrt/main` (kernel 6.18.68):

**Worked on real hardware (one `AFi-ALN-R`, stock 4.0.8):**

- Persistent OpenWrt from NAND with overlay in `rootfs_data`.
- LAN1-LAN4 and WAN at 1 Gbps, LuCI, SSH, failsafe, and all three Wi-Fi radios
  (ath11k 2.4/5 GHz and QCA9984 5 GHz).
- Fan control via the LM63 hardware lookup table, using the same curve as stock `fanctl`.
- Screen, touch, LED ring and speed test through a user-space daemon
  (`alien-screen`, Lua over `/dev/ttyACM0`, JSON lines). It is not part of the
  image, but it works and brings back the clock, clients, experience score and
  the speed test button. The 2026-12-20 snapshot lacks `coreutils-stty`, so the
  extras bundle a small static `stty` helper and an `install-extras.sh` script;
  `lua` and `kmod-usb-acm` are installed with `apk`.
- Reset button: a 10 s press runs factory reset and reboots into default
  OpenWrt (clean test branch).
- A clean test branch from current `openwrt/main` (commit `37ddd51`, kernel
  `6.18.68`) built with the BDF from PR #88 injected for the test. LAN/WAN,
  Wi-Fi, fan, live screen data after reboot and the reset button worked.
- 5 GHz finding: with country `MX`, channels 36-144 are limited to 24 dBm and
  channels 149-177 allow 30 dBm. Moving the ath11k 5 GHz AP to channel 149
  (HE80) raised it to 29 dBm and clearly improved the link.

**Install without opening the router:**

- Root on stock 4.0.8 is possible with the local method from
  <https://github.com/DSGM-GMSD/amplifi-alien-root> (admin password + LAN).
- From that shell, the install creates new UBI volumes (`kernel_ow`,
  `rootfs_ow`, `rootfs_data`) and swaps the names with one `ubirename`. The
  stock 4.0.8 stays in flash as `kernel_stock` / `rootfs_stock`, so rollback is
  another `ubirename`.
- No UART, no case opening, no `sysupgrade` needed. Tested once.
- The UART + TFTP initramfs path also works and is documented for recovery and
  for the standard `sysupgrade` route.

**Upgrade and rollback tested on hardware:**

- Reflashing beta-2 over itself from running OpenWrt with config kept worked:
  `/etc/config` files and the root password were preserved and the router
  booted. `sysupgrade` recreates the overlay, so reinstall `kmod-usb-acm`,
  `speedtest-go` and the extras (`extras/install-extras.sh`) after an upgrade.
- `ubirename` rollback booted stock 4.0.8, and the inverse command returned to
  OpenWrt with the overlay intact.

**Not yet verified:**

- `sysupgrade -n` from the initramfs, and upgrades between different builds.
- Bluetooth, audio/haptics, and the QCA9984 radio as a standalone AP.
- Anything other than one unit on stock 4.0.8.

**Docs and extras:** the repository at <https://github.com/DSGM-GMSD/amplifi-alien-openwrt> contains the hardware/flash map, UBI layout,
UART pinout, both install paths, rollback, Wi-Fi/caldata notes, the screen
protocol, the reference daemon, and a list of defects left in the current fork
patch set (DTS pinmux, `uboot-envtools` erase size, caldata syntax, non-upstream
packages in `DEVICE_PACKAGES`).

**Help wanted:** testers with other units (4.0.6/4.0.8, US/EU), reviews of
the DTS, and `sysupgrade -n` tests with backups would help a lot. BDF PR
<https://github.com/openwrt/firmware_qca-wireless/pull/88> also needs a
refresh. The clean branch is in the fork; a separate clean PR will follow if
#21712 gets no response.
