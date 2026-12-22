# Upstream status and what is still needed

State as of 2026-12-22.

## 1. Open items

| Item | Where | State |
|---|---|---|
| Device support PR | <https://github.com/openwrt/openwrt/pull/21712> | Open draft, conflicts with `main`. Author `professor-jonny`. Commented on 2026-12-20 with clean-branch tests: <https://github.com/openwrt/openwrt/pull/21712#issuecomment-7885077911> |
| Board data file (BDF) PR | <https://github.com/openwrt/firmware_qca-wireless/pull/88> | Open since May 2025, not merged, no recent review. |
| Forum thread | <https://forum.openwrt.org/t/ipq8074a-add-support-for-ubiquiti-amplifi-alien-router/230912> | Active. Post 204 (2026-12-17) publishes the root method without UART. |
| Wiki (TOH inbox) | <https://openwrt.org/inbox/toh/ubiquiti/afi-aln-r_1> | Outdated (wrong device image and old IPs). Says "not supported". |
| Community fork | <https://github.com/UnofficialVim/pj_openwrt>, branch `openwrt-afi-aln-r-patch` | Commit `1e61b1e6`, release `beta-2` = `r37154-726c639509` with initramfs, factory.ubi, sysupgrade.bin, sha256sums and profiles.json. |
| Clean test branch | `DSGM-GMSD/openwrt`, branch `qualcommax-ipq807x-amplifi-alien` | Commit `37ddd51` from current `openwrt/main` (kernel `6.18.68`). Tested on hardware on 2026-12-20 with the BDF from #88 injected for the test. |

## 2. Verified facts that make upstream support realistic

- OpenWrt beta-2 boots persistently from NAND, with LAN1-LAN4, WAN, all three
  Wi-Fi radios, LM63 fan, failsafe and SSH/LuCI working.
- Beta-2 boots unsigned FIT images through U-Boot `bootm`.
- A config-keeping `sysupgrade` of beta-2 from running OpenWrt worked on
  hardware (reflash of the same build, 2026-12-19). Rollback to stock 4.0.8 via
  `ubirename` and the return to OpenWrt also worked. `sysupgrade -n` was not
  tested.
- Installing from stock `4.0.8` does not need UART: root on stock plus new UBI
  volumes and `ubirename` is enough. Stock stays in flash as `kernel_stock` /
  `rootfs_stock`.
- The display, touch, LED ring and speed test can run from user space
  (`alien-screen` daemon), outside the base support. On 2026-12-20 the clock and
  live UI fields updated on hardware and the service started cleanly after a
  reboot.
- A clean branch from `openwrt/main` (commit `37ddd51`, kernel `6.18.68`) was
  built and tested on hardware on 2026-12-20 with the BDF from #88 injected for
  the test. LAN/WAN, Wi-Fi, fan, the screen daemon and the reset button worked.
  A 10 s reset press erased the configuration and rebooted with default config.
- The PR #21712 comment with the clean-branch tests and open items was
  published on 2026-12-20:
  <https://github.com/openwrt/openwrt/pull/21712#issuecomment-7885077911>.
- The portable installer preview (Go backend, developer preview) ran a full
  install from stock `4.0.8` with automatic post-install and a restore to
  stock on hardware on 2026-12-21/22. The app's stock root step and the
  removal of unchecked extras were not yet run on hardware; see
  `installer/README.md`.
- `platform.sh` in the fork already uses `CI_UBIPART="ubi"` with
  `nand_do_upgrade`, and `02_network` already maps the ports.

## 3. Defects still present in the fork (against the PR review)

These must be fixed before a clean upstream PR:

### DTS (`ipq8074-afi-aln-r.dts`)

- `pins = "gpio44\0gpio45"` is not valid; use separate pinmux entries or the
  correct syntax.
- LCD pinctrl `drive-strength` is 10; check the expected value for this group.
- `ESS_PORT4` appears twice in `switch_lan_bmp`.
- MAC address collision between `dp1` and `wifi` with `label_mac 4`.
- `perst-gpio` should use the standard `perst-gpios` property.
- `gpio-export` is not accepted upstream; use the LED/GPIO bindings instead.
- `DEVICE_DTS_CONFIG := config@hk01` must match the actual DTS config name or
  be removed.
- NAND partition cells were a review item; the fork currently has them. Verify
  against `qcom,nand` binding.

### `uboot-envtools/files/qualcommax_ipq807x`

- Missing `;;` before `ubiquiti,afi-aln-r)`.
- `" 0x0"` has a leading space; should be `0x0`.
- Erase size is `0x2000`; must be `0x10000` (matches `0:u-boot-env`, 64 KiB,
  erase block `0x10000`).

### `base-files/etc/hotplug.d/firmware/11-ath11k-caldata`

- Extra tab before `;;`.
- Extraction is `"0:ART" 0x1000 0x20000`; keep and test after the syntax fix.

### `target/linux/qualcommax/image/ipq807x.mk`

- `DEVICE_PACKAGES` contains `alien-fan` (fork-only local package) and
  `kmod-hci-uart` (Bluetooth is not supported upstream). Remove both; fan and
  screen are community extras. The image also lacks `kmod-usb-acm`, so the USB
  CDC-ACM screen has no `/dev/ttyACM0`. Add `kmod-usb-acm` to `DEVICE_PACKAGES`
  in the clean PR so the screen device exists; the UI daemon stays an extra.
- The BDF is provided as a local file in `package/firmware/ipq-wifi/files/`
  with a local Makefile patch. Upstream it must come from
  `firmware_qca-wireless` PR #88.

## 4. Plan for full official support

1. **Clean branch from current `openwrt/main`** (not from the fork) with only
   the base support:
   - DTS `ipq8074-afi-aln-r.dts` with the fixes above.
   - Image definition in `ipq807x.mk` (initramfs + squashfs sysupgrade, no
     local packages).
   - `02_network` entries for `lan1`-`lan4` and `wan`.
   - `11-ath11k-caldata` entry.
   - `uboot-envtools` entry.
   - `platform.sh` (`CI_UBIPART="ubi"`, `nand_do_upgrade`).

   The clean branch in the fork (`37ddd51`, 2026-12-20) contains these fixes and
   was tested on hardware with the BDF injected. Wait for a reply to the
   2026-12-20 comment on #21712 until early January 2027; if there is no reply,
   open a separate clean PR after resolving or refreshing BDF #88.
2. **Get BDF #88 merged or refreshed** in `firmware_qca-wireless`.
3. **Test a real `sysupgrade`** from OpenWrt, including a config-keeping
   upgrade and a `-n` upgrade, and test rollback to stock. Config-keeping
   reflash (same beta-2 build) and rollback to stock 4.0.8 (and back) were
   verified on hardware on 2026-12-19; `-n` is still pending. Record the
   evidence and attach it to the PR.
4. **Send the clean PR** with a test report: hardware version, stock version,
   image build, what works and what is not supported.
5. **Update the forum thread and the wiki TOH page** with the install steps,
   UBI layout, UART/TFTP procedure, root method without UART, and limits.
6. **Extras as community packages** (not blockers for base support):
   `alien-screen` (screen/touch/LED/speed test), `alien-fan`, Bluetooth,
   QCA9984 radio, audio and haptics. The optional package list for the
   installer is in [extras.md](extras.md).
7. **Portable installer** (Windows/Linux/macOS): the config-keeping
   `sysupgrade` and the rollback to stock 4.0.8 were verified on hardware on
   2026-12-19, and the full install from stock with automatic post-install and
   the restore to stock through the preview ran on hardware on 2026-12-21/22.
   It checks model and stock version,
   verifies hashes, walks the user through the root step and Plan A, and keeps
   the stock volumes for rollback. Optional checkboxes: LuCI with
   `luci-mod-dashboard` and the screen extras are checked by default; fan
   curve, SQM, `adblock` with `luci-app-adblock`, and `usteer` with
   `luci-app-usteer` (this one switches `wpad-basic-mbedtls` to
   `wpad-mbedtls`) are unchecked.
8. **WPA3-SAE tests** on the ath11k radios: verified on hardware on
   2026-12-21 with both `wpad-mbedtls 2026.12.03~96e58eab-r5` (the package
   that the `usteer` extra installs) and the default
   `wpad-basic-mbedtls 2026.12.03~96e58eab-r4`, on the clean build (kernel
   `6.18.68`). Pure WPA3 (`sae`, `ieee80211w=2`) connected with
   `auth_alg=sae`, MFP, the 4-way handshake and Internet access on both
   `radio1` (5 GHz) and `radio2` (2.4 GHz), and the phone reconnected by
   itself after a reboot (tested with `wpad-mbedtls`). Mixed mode
   (`sae-mixed`, `ieee80211w=1`) connected with SAE on 5 GHz (tested with
   `wpad-mbedtls`), but a retest on the `HOME-D967` AP with `usteer` after
   forgetting the network chose WPA2 (`auth_alg=open`, MFP active), so mixed
   mode does not guarantee SAE and pure WPA3 is needed to force it. WPA2-only
   fallback, QCA9984 (`radio0`), a cold boot and mixed mode with
   `wpad-basic-mbedtls` were not tested. No ath11k firmware
   or BDF errors appeared. Note: with `wpad-basic-mbedtls`, the APs do not
   start if `ieee80211k=1` or `bss_transition=1` is set (hostapd reports
   `unknown configuration item 'bss_transition'`); those options come from
   the `usteer` extra. Details are in `network-wifi.md` section 6.

## 5. How to help

- Test the clean image on other `AFi-ALN-R` units (US/EU versions, 4.0.6 and
  4.0.8) and post logs.
- Review the DTS and image patches.
- Test `sysupgrade -n`, and test config-keeping `sysupgrade` on other units,
  with backups; share the result.
- Test the screen daemon on other units and report protocol details.
