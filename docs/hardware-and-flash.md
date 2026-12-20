# Hardware, flash layout and boot chain

All data here was read from a real `AFi-ALN-R` running stock `4.0.8` and
OpenWrt `SNAPSHOT r37154-726c639509` (kernel `6.18.55`).

## 1. Hardware

| Item | Detail |
|---|---|
| Model | Ubiquiti AmpliFi Alien Router `AFi-ALN-R` |
| SoC | Qualcomm IPQ8074A, 4x ARM Cortex-A53 (aarch64) |
| RAM | 1 GB (about 885 MiB visible to Linux) |
| NAND | 256 MiB (W29N02GZ), one UBI partition for all firmware slots |
| SPI NOR | mx25u6435f: bootloader, calibration, device data |
| Radio 1 | IPQ8074 internal, `ath11k` (hw2.0), 2.4 GHz + 5 GHz, HE |
| Radio 2 | QCA9984 on PCIe (`ath10k-ct`), 5 GHz, VHT |
| Fan controller | LM63 on I2C bus 0, address `0x4c` |
| Display | USB CDC-ACM screen at `/dev/ttyACM0`, 115200 8N1, JSON lines |
| LED ring | 3 GPIOs: latch 530, clock 531, data 532, 6-bit level |
| Touch | Events arrive on the same `/dev/ttyACM0` line protocol |

The MeshPoint `AFi-ALN-P` uses the same SoC and flash layout, but only the
router was tested here.

## 2. Flash map

### NAND (`mtd0`, label `ubi`)

- Size: 256 MiB, erase block `0x20000`, UBI PEBs: 2048 (0 bad in the tested unit).
- UBI LEB size: 126,976 bytes (2 PEBs per LEB).
- There is no raw NAND partition for kernel or rootfs: **all firmware slots are
  UBI volumes**.

### SPI NOR partitions (by label)

`0:SBL1`, `0:MIBIB`, `0:BOOTCONFIG`, `0:QSEE`, `0:DEVCFG`, `0:APDP`, `0:RPM`,
`0:CDT`, `0:u-boot-env`, `0:u-boot`, `0:u-boot2`, `0:ART`, `0:eeprom`,
`0:reserved`, `0:prst`.

- `0:u-boot-env`: 64 KiB (`0x10000`), erase size `0x10000`. Empty in the tested
  unit (erased), so U-Boot uses its compiled default environment. `fw_env.config`
  in the OpenWrt image must use `0x10000` as erase size.
- `0:ART`: 256 KiB (`0x40000`). Holds the Wi-Fi calibration data used by
  `11-ath11k-caldata` (`0:ART`, offset `0x1000`, size `0x20000`).
- `0:eeprom`: 64 KiB (`0x10000`). Holds `label_mac` and calibration data used by
  the ath10k radio.
- `0:prst`: Ubiquiti persistent flags. `prst_tool -r misc` returns `SSH` when
  SSH is enabled. The stock system and the recovery image both start `dropbear`
  only when `misc` contains `SSH`.
- U-Boot, SBL, QSEE and the other boot partitions are not touched by OpenWrt.

## 3. UBI volumes

### Stock 4.0.8 (10 volumes, 418 LEB free)

| Name | LEB | Size (bytes) | Content |
|---|---:|---:|---|
| `kernel2` | 37 | 4,698,112 | stock 4.0.6 kernel |
| `rootfs2` | 158 | 20,062,208 | stock 4.0.6 rootfs |
| `cfg2` | 9 | 1,142,784 | stock config copy |
| `cfg` | 9 | 1,142,784 | active stock config |
| `kernel` | 37 | 4,698,112 | stock 4.0.8 kernel |
| `rootfs` | 158 | 20,062,208 | stock 4.0.8 rootfs |
| `stats` | 958 | 121,643,008 | stock statistics |
| `kernel_recovery` | 33 | 4,190,208 | factory recovery 3.4.1 kernel |
| `rootfs_recovery` | 95 | 12,062,720 | factory recovery 3.4.1 rootfs |
| `lcm` | 92 | 11,681,792 | display firmware |

After the install described in `install-openwrt.md` (path A):

| Name | LEB | Size (bytes) | Content |
|---|---:|---:|---|
| `kernel_stock` | 37 | 4,698,112 | stock 4.0.8 kernel (renamed) |
| `rootfs_stock` | 158 | 20,062,208 | stock 4.0.8 rootfs (renamed) |
| `kernel` | 47 | 5,967,872 | OpenWrt FIT kernel |
| `rootfs` | 154 | 19,554,304 | OpenWrt squashfs |
| `rootfs_data` | 217 | 27,553,792 | OpenWrt overlay (UBIFS) |

`kernel2`, `rootfs2`, `cfg`, `cfg2`, `stats`, `kernel_recovery`,
`rootfs_recovery` and `lcm` stay untouched.

## 4. U-Boot

- Version: `2016.01-01924-g7e43678d81-dirty (Jul 01 2022)`.
- Default environment (no saved environment):
  - `bootcmd=ubi part fs && ubi read 0x44000000 kernel && bootm`
  - `bootargs=console=ttyMSM0,115200 ubi.mtd=ubi rootfstype=squashfs rootwait`
  - `bootdelay=2`
  - `ipaddr=192.168.10.10`, `serverip=192.168.10.1`
- Any key stops the autoboot (`Hit any key to stop autoboot: 2`). Prompt:
  `IPQ807x#`.
- There is **no** `bootcount`, `bootlimit` or `altbootcmd`. U-Boot has no
  automatic rollback: if `kernel` or `rootfs` is bad, `bootm` fails and U-Boot
  drops to the serial prompt.
- U-Boot boots an unsigned FIT image with `bootm`. Secure boot fuses do not
  block the OpenWrt images.
- `tftpboot` worked only with the Ethernet cable in the **WAN** port in the
  tested unit. After OpenWrt boots, the four LAN ports and WAN all work.

## 5. UART

- 3.3 V USB-TTL adapter only. Never connect 5 V and never connect the VCC pin.
- 115200 8N1, no flow control, console `ttyMSM0`.
- Connector: 4 pads at the bottom edge of the main PCB, next to the LAN RF
  shield. Pin 1 GND (brown), pin 2 RX (black), pin 3 TX (white), pin 4 VCC
  (do not connect). Verify the pad order on your board before you connect.
- Connect GND first, then cross TX and RX.
- Linux: `picocom -b 115200 /dev/ttyUSB0`. Windows: PuTTY, serial, 115200 8N1.

## 6. Reset button and recovery

- Holding reset at power-on makes U-Boot **erase `cfg` and `cfg2`**
  (`reset button pressed: clearing cfg!`).
- Holding for about 30 s in total boots the factory recovery 3.4.1 from
  `kernel_recovery` / `rootfs_recovery`. Those volumes are never modified by
  the OpenWrt install.
- Recovery network: LAN `192.168.1.20`, web UI on 80/443, TFTP on 69, SSH
  `ubnt` / `ubnt` (only if `prst` `misc` still contains `SSH`).
- Recovery accepts **only signed Ubiquiti firmware**. Its web, TFTP and
  `sysupgrade` paths reject the OpenWrt tar image.
- A shell in recovery (SSH or UART) can still run `ubirename`, `ubimkvol`,
  `ubirmvol` and `ubiupdatevol`.

## 7. Stock root method (no UART)

On stock `4.0.8`, a local method gets a root shell (`ubnt`, UID 0) from the
administrator password and LAN access:

- Port 9016 `FwUpdate.SetFwUpdateConfig` points `fwupdated` to a LAN server.
- A crafted `filterdns` package writes a root script and a `leasetrigger`.
- One DHCP request runs the script as root.
- The script sets `SSH` in `prst` `misc` and starts `dropbear` on port 22.

It does not change `kernel`, `rootfs`, U-Boot or recovery. It leaves two
traces in flash: the `fwupdate` URL/channel in `cfg` and the `SSH` flag in
`prst`. See <https://github.com/DSGM-GMSD/amplifi-alien-root> for the scripts
and the cleanup steps.
