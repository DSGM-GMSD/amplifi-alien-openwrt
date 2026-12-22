# Installing OpenWrt on the AmpliFi Alien (`AFi-ALN-R`)

Two paths are documented:

- **Path A** creates new UBI volumes on stock `4.0.8` and swaps their names.
  It does **not** open the router, keeps the stock firmware in flash, and was
  executed once on real hardware (2026-12-19).
- **Path B** boots the OpenWrt initramfs in RAM over UART + TFTP and installs
  with `sysupgrade`. It is the upstream-style path and does not need the stock
  root method, but it overwrites the active stock slot.

Both paths use the same community image:

- `openwrt-qualcommax-ipq807x-ubiquiti_afi-aln-r-initramfs-uImage.itb`
  (23,688,828 bytes, SHA-256
  `c0ce34981d23eee74c28d34891c947843d3ba44431ca2b88a9a070b9c734f28f`)
- `openwrt-qualcommax-ipq807x-ubiquiti_afi-aln-r-squashfs-sysupgrade.bin`
  (25,354,519 bytes, SHA-256
  `5eb3d58e2c41e95ccf16eb58f75cebcdff848b762c193a03ef6e7e91e85bca9e`)

Build: `OpenWrt SNAPSHOT r37154-726c639509`, kernel `6.18.55`, release `beta-2`
of <https://github.com/UnofficialVim/pj_openwrt/releases>. It is **not** an
official OpenWrt release. Verify the checksums before you flash.

> Read `hardware-and-flash.md` first. Do not delete `kernel_recovery`,
> `rootfs_recovery` or the `lcm` volume. There is no automatic rollback.

---

## Path A - install from stock 4.0.8 without opening the router

Tested once on stock `4.0.8` with root access. Requirements:

- Stock `4.0.8` and a root shell (UID 0) on the router. Get it with the local
  method from <https://github.com/DSGM-GMSD/amplifi-alien-root>.
- A backup of the flash volumes (at minimum `cfg` and `cfg2`).
- The two files `ow_kernel.itb` (5,897,784 bytes, SHA-256
  `172036b2418b2c2498bb0c4592741d3badfb681b6b2dcd4fe026d2bd022750ce`) and
  `ow_root.sqfs` (19,446,784 bytes, SHA-256
  `263e82636adf53b376eae768e25e23ae166e55e35646ae1d225f660450ff011a`).
  They are the `kernel` and `root` members of the `sysupgrade.bin` tar.
- About 25 MB free in `/tmp` (RAM) on the router.

The stock SSH server has no SFTP subsystem. Upload with
`ssh ubnt@<ROUTER_IP> 'cat > /tmp/ow_kernel.itb' < ow_kernel.itb` (or any
method that streams over SSH).

### A1. Preflight (read-only)

On the computer, set the LAN adapter to automatic (DHCP). Stock 4.0.8 uses
`192.168.170.1` and OpenWrt uses `192.168.1.1`; a manual static IP in the old
subnet can leave the computer without the router or Internet after the reboot.
The installer preview checks the active adapter and shows a warning when it
uses a static IPv4 address. Also check for a VPN, a proxy, or a static DNS
server that points to the old router address.

```sh
ubinfo /dev/ubi0            # expect 418 LEB free, 0 bad PEB
df -h /tmp
sha256sum /tmp/ow_kernel.itb /tmp/ow_root.sqfs
```

### A2. Create the new volumes

```sh
ubimkvol /dev/ubi0 -N kernel_ow -s 5897784      # 47 LEB
ubimkvol /dev/ubi0 -N rootfs_ow -s 19446784     # 154 LEB
ubimkvol /dev/ubi0 -N rootfs_data -m            # all remaining LEB (217)
```

Resolve the device nodes by name, do not assume IDs:

```sh
for v in kernel_ow rootfs_ow rootfs_data; do
  for d in /sys/class/ubi/ubi0_*; do
    [ "$(cat $d/name 2>/dev/null)" = "$v" ] && echo "$v -> /dev/$(basename $d)"
  done
done
```

### A3. Write and verify the images

Using the nodes from the previous step (`/dev/ubi0_10`, `/dev/ubi0_11` in the
tested unit):

```sh
ubiupdatevol /dev/ubi0_10 -s 5897784  /tmp/ow_kernel.itb
ubiupdatevol /dev/ubi0_11 -s 19446784 /tmp/ow_root.sqfs
head -c 5897784  /dev/ubi0_10 | sha256sum   # 172036b2...50ce
head -c 19446784 /dev/ubi0_11 | sha256sum   # 263e8263...011a
dmesg | tail -30                            # no UBI/ECC errors
```

If a hash does not match, stop and remove only the new volumes:

```sh
ubirmvol /dev/ubi0 -N rootfs_data
ubirmvol /dev/ubi0 -N rootfs_ow
ubirmvol /dev/ubi0 -N kernel_ow
```

### A4. Swap the names (point of no return for the next boot)

```sh
ubirename /dev/ubi0 kernel kernel_stock kernel_ow kernel rootfs rootfs_stock rootfs_ow rootfs
sync
reboot
```

Expected result:

- `kernel` (47 LEB) and `rootfs` (154 LEB) hold OpenWrt.
- `kernel_stock` (37) and `rootfs_stock` (158) hold stock `4.0.8`.
- `kernel2` / `rootfs2` (4.0.6), recovery, `cfg`, `cfg2`, `stats` and `lcm` are
  unchanged.
- `rootfs_data` (217 LEB) is the OpenWrt overlay.

### A5. First boot

Wait 1-2 minutes. OpenWrt starts with LAN `192.168.1.1/24` on `lan1`-`lan4`
(DHCP) and WAN on DHCP. Connect a PC to a LAN port and run:

```sh
ssh root@192.168.1.1     # empty password at first boot
passwd                   # set a root password immediately
```

On the tested clean snapshot (`r0-0709b2a`), SSH (dropbear) rejects an empty
root password with `Authentication failed`. LuCI at `http://192.168.1.1`
accepts `root` with an empty password, and `luci.setPassword` sets the root
password through ubus; the installer uses this path automatically on a fresh
install and then connects over SSH.

In OpenWrt a short press of the reset button reboots the router. Holding it
for at least 5 seconds while OpenWrt runs executes `factoryreset -y` and
reboots, which erases the configuration (Wi-Fi, root password and settings)
and leaves the root password empty. `kernel_stock` and `rootfs_stock` are not
touched. Holding the button while powering on enters failsafe mode instead.

Then check:

```sh
cat /etc/openwrt_release; uname -a
ubinfo /dev/ubi0
ip -4 addr; iw dev
```

### A5b. LuCI web UI (clean build)

The clean test build from `openwrt/main` has no web UI: only SSH is open.
On 2026-12-20 the `luci` and `packages` feeds were also missing from
`/etc/apk/repositories.d/distfeeds.list`. To install LuCI:

```sh
cat >> /etc/apk/repositories.d/customfeeds.list <<'EOT'
https://downloads.openwrt.org/snapshots/packages/aarch64_cortex-a53/luci/packages.adb
https://downloads.openwrt.org/snapshots/packages/aarch64_cortex-a53/packages/packages.adb
EOT
apk update
apk add luci
```

This installs `luci` with `uhttpd`, `rpcd` and `cgi-io`, enabled at boot.
Open `http://192.168.1.1/` and log in as root. A request to
`/cgi-bin/luci/` without a session returns 403 and the login page. The `luci`
meta package does not include the Dashboard page (CPU, memory and traffic
stats) that the community beta-2 image had; install it with
`apk add luci-mod-dashboard`. The feed list and the packages are in the
overlay, so `sysupgrade` removes them; repeat these steps after an upgrade.
They do survive reboots and power cuts: on 2026-12-20 the router was powered
off for several minutes and, after boot, the feeds, `luci`,
`luci-mod-dashboard`, `uhttpd`, `rpcd` and `alien-screen` were still there.

### A5c. SQM (optional extra)

SQM (Smart Queue Management) is generic OpenWrt, not part of the device
support. It is optional and off by default. On the clean image the kernel is
built from `openwrt/main` (6.18.68), so `kmod-sched-cake` and `kmod-ifb` from
the snapshot feed do not match the kernel. Compile SQM into the image:

- Add the `luci` and `packages` feeds as in A5b, then run
  `scripts/feeds update luci packages` and
  `scripts/feeds install luci luci-app-sqm`.
- Set in `.config`:

  ```text
  CONFIG_FEED_luci=y
  CONFIG_FEED_packages=y
  CONFIG_PACKAGE_luci=y
  CONFIG_PACKAGE_luci-app-sqm=y
  ```

  The `luci` meta package brings `uhttpd`, `rpcd` and LuCI. `luci-app-sqm`
alone does not bring a web server.
- Build and flash with a config-keeping `sysupgrade`.

On 2026-12-20 an image built this way was flashed on hardware. It contained
`sqm-scripts`, `luci-app-sqm`, `kmod-sched-cake`, `kmod-ifb`, `tc-tiny` and
`luci`. `sch_cake` and `ifb` loaded. With `/etc/config/sqm` (`wan`, download
`27000`, upload `2700`, `cake`, `piece_of_cake.qos`, `linklayer ethernet`,
`itarget`/`etarget auto`), `tc qdisc show` showed `cake` at 2700 Kbit on `wan`
and 27 Mbit on `ifb4wan`. Those rates were placeholders from an old
configuration: set your real line rate. No flow offloading was configured
(`fw4 print`).

Use LuCI at Network -> Smart Queue Management, or edit `/etc/config/sqm`.
Disable software and hardware flow offloading in the firewall, otherwise SQM
does not shape all traffic. `/etc/init.d/sqm status` can print "active with no
instances" while the qdiscs are active; check `tc qdisc show` and the LuCI
page.

Persistence: in this image SQM is in ROM, so it survives reboots, power cuts
and `sysupgrade`. `/etc/config/sqm` is in `/etc/config` and is kept by a
config-keeping `sysupgrade`. If `luci-app-sqm` is installed with `apk` in the
overlay instead, `sysupgrade` removes it. See `extras.md` for the other
optional packages.

### A5d. Install with the AlienWRT Installer preview

The portable installer in `installer/` (Go backend and browser UI) runs path
A, then installs the selected extras and applies the settings after the first
reboot. On 2026-12-22 a full install through the installer replaced the
previous OpenWrt volumes, booted OpenWrt at `192.168.1.1`, installed the
screen packages, set the time zone, screen settings, root password and Wi-Fi
(`sae-mixed` on 2.4 and 5 GHz), and left LuCI on port 80 and SSH on port 22.
Restore to stock 4.0.8 through the installer worked on 2026-12-21. The app's
stock root step and the removal of unchecked extras were not yet run on
hardware. See `installer/README.md` for limits and details.

### A6. Rollback to stock 4.0.8

From OpenWrt (SSH works):

```sh
ubirename /dev/ubi0 kernel kernel_ow kernel_stock kernel rootfs rootfs_ow rootfs_stock rootfs
sync
reboot
```

This command was tested on hardware on 2026-12-19. After the reboot the router
ran stock `4.0.8` on `192.168.170.1` with `cfg`/`cfg2` as before. The inverse
command from the stock shell returned to OpenWrt with `rootfs_data` intact:

```sh
ubirename /dev/ubi0 kernel kernel_stock kernel_ow kernel rootfs rootfs_stock rootfs_ow rootfs
sync
reboot
```

Do not remove `kernel_ow`, `rootfs_ow` or `rootfs_data` if you want to return to
OpenWrt; remove them only when you no longer need OpenWrt or its overlay.

After a boot into stock and a return to OpenWrt, the LCD can keep a stock
notification or DFS page. The screen daemon sends `"notification":""` when WAN
is up, and `display-led-extras.md` gives the GPIO reset of the LCD module for a
stale DFS page.

Slot 4.0.6 alternative (the sequence used by Ubiquiti `uh-fw-tool`):

```sh
ubirename /dev/ubi0 kernel kernel2 kernel2 kernel rootfs rootfs2 rootfs2 root
sync
reboot
```

### If OpenWrt does not boot

1. Hold reset for about 30 s at power-on. U-Boot erases `cfg`/`cfg2` and boots
   recovery 3.4.1 on `192.168.1.20`.
2. Log in with SSH `ubnt` / `ubnt` (works only if `prst` `misc` still contains
   `SSH`) or connect UART.
3. Run the rollback `ubirename` command from recovery and reboot.
4. `cfg`/`cfg2` are erased: restore your backup or configure the router again.

Without Ethernet in recovery and without a shell, UART is required.

---

## Path B - UART + TFTP initramfs, then sysupgrade

Use this path if you prefer the standard flow or do not have root on stock.

### B1. Prepare the PC

- Connect a 3.3 V USB-TTL adapter to the UART pads (see `hardware-and-flash.md`).
- Put the Ethernet cable from the PC in the router **WAN** port (U-Boot TFTP
  did not work on the LAN ports in the tested unit).
- Give the PC the static IP `192.168.10.1/24` (no gateway).
- Start a TFTP server on `192.168.10.1` serving the folder with the initramfs
  (for example `atftpd`, `dnsmasq --enable-tftp` or TFTPD64).
- Allow UDP 69 and ICMP in the PC firewall.

### B2. Enter U-Boot

Power on the router and press any key during `Hit any key to stop autoboot: 2`.
You get `IPQ807x#`. Do **not** run `saveenv`, `erase` or `ubi remove`.

```text
setenv ipaddr 192.168.10.10
setenv serverip 192.168.10.1
ping 192.168.10.1
tftpboot 0x44000000 192.168.10.1:openwrt-qualcommax-ipq807x-ubiquiti_afi-aln-r-initramfs-uImage.itb
bootm 0x44000000
```

The initramfs (23,688,828 bytes) runs in RAM. Nothing is written to NAND yet.
If the transfer fails once, try `tftpboot` again.

### B3. Verify in RAM

```sh
uname -a
ubinfo /dev/ubi0
ip -4 addr
iw dev
```

The 4 LAN ports, WAN, all three Wi-Fi radios, the LM63 fan and failsafe were
verified on this image in RAM.

### B4. Install to NAND

Serve the `sysupgrade.bin` from the PC and fetch it from the initramfs, then:

```sh
sysupgrade -n /tmp/openwrt-qualcommax-ipq807x-ubiquiti_afi-aln-r-squashfs-sysupgrade.bin
```

`sysupgrade -n` erases the `kernel` and `rootfs` volumes (stock 4.0.8) and
creates `kernel`, `rootfs` and `rootfs_data` (~412 LEB, about 52 MiB overlay).
`kernel2`/`rootfs2` (4.0.6), recovery, `cfg`/`cfg2`, `stats` and `lcm` stay
intact.

> **Tested partly.** On 2026-12-19 a config-keeping `sysupgrade` of this
> beta-2 image from a running OpenWrt install worked: it recreated `kernel`,
> `rootfs`, `rootfs_data` and a small `provisioning` volume, kept `/etc/config`
> and the root password, and booted. `sysupgrade -n` from the initramfs was
> **not** run. The handler is `platform.sh`: `CI_UBIPART="ubi"` +
> `nand_do_upgrade`, and `02_network` maps `lan1`-`lan4` and `wan`.
>
> `sysupgrade` recreates `rootfs_data`. Files stored only in the overlay (the
> screen daemon and the corrected fan script from `extras/`, or any other
> custom file outside `/etc/sysupgrade.conf`) are lost; reinstall them after
> the upgrade. Beta-2 also ships an older fan loop in its ROM, so restore the
> fan script and init from `extras/` if you want the stock LM63 curve.
>
> Packages installed in the overlay are lost too. In the tested unit that
> removed `kmod-usb-acm` (screen `/dev/ttyACM0`), `stty` and `speedtest-go`;
> beta-2 does not include `kmod-usb-acm` or `stty`, so the screen showed
> "No ip address" (the daemon got `Failed to parse JSON message`) until the
> module and extras were reinstalled. On 2026-12-20 `coreutils-stty` was no
> longer in the snapshot feed; `extras/install-extras.sh` reinstalls
> `alien-screen`, `lua` and the bundled `alien-stty` helper. Keep a list of
> extra packages and reinstall them after an upgrade.

After the reboot, connect to a LAN port and use `ssh root@192.168.1.1` with an
empty password; set a password with `passwd` at once.

### B5. Failsafe

The OpenWrt failsafe can be entered with `f` + Enter on the serial console
during preinit (verified). The reset button is mapped to `KEY_RESTART` and runs
the same preinit code; that route was not tested. In failsafe the router is at
`192.168.1.1` and does not touch NAND.

On the clean test build (2026-12-20), holding reset for 10 s while OpenWrt was
running erased the configuration and rebooted into OpenWrt with defaults
(`/etc/rc.button/reset` runs `factoryreset -y` after a long press). This is the
factory reset action, not a failsafe test.

### B6. Recovery (both paths)

- Reset held ~30 s at power-on: U-Boot clears `cfg`/`cfg2` and boots factory
  recovery 3.4.1 at `192.168.1.20`.
- Recovery SSH: `ubnt` / `ubnt`, only while `prst` `misc` contains `SSH`.
- Recovery accepts only signed Ubiquiti images. It cannot install OpenWrt
  directly, but its shell has `ubi-utils`.

---

## Untested items and risks

- First boot without UART is blind: no serial log if the kernel fails.
- `sysupgrade -n` from the initramfs (path B step B4) was not run. A
  config-keeping `sysupgrade` from a running OpenWrt install and the path A
  rollback to stock 4.0.8 (and back) were tested on hardware on 2026-12-19.
- `sysupgrade` recreates `rootfs_data`: overlay files not saved by the upgrade
  backup are lost. Reinstall the extras and any custom files after an upgrade.
- Stock root method is tested only on `4.0.8` of `AFi-ALN-R`.
- Keep `prst` `misc` = `SSH` until you finish, so recovery SSH stays available.
- The OpenWrt image is an unofficial snapshot. Upstream support is in progress
  (see `upstream-status.md`).

## Flash image hashes (beta-2)

| File | Bytes | SHA-256 |
|---|---:|---|
| `...-initramfs-uImage.itb` | 23,688,828 | `c0ce34981d23eee74c28d34891c947843d3ba44431ca2b88a9a070b9c734f28f` |
| `...-squashfs-sysupgrade.bin` | 25,354,519 | `5eb3d58e2c41e95ccf16eb58f75cebcdff848b762c193a03ef6e7e91e85bca9e` |
| sysupgrade member `kernel` (`ow_kernel.itb`) | 5,897,784 | `172036b2418b2c2498bb0c4592741d3badfb681b6b2dcd4fe026d2bd022750ce` |
| sysupgrade member `root` (`ow_root.sqfs`) | 19,446,784 | `263e82636adf53b376eae768e25e23ae166e55e35646ae1d225f660450ff011a` |
| `factory.ubi` (layout reference only) | 26,607,616 | `dd4f40601b3007b8469e01f460ea32d90e8a169914af7536f8d6f6c5c7ff1fe9` |
