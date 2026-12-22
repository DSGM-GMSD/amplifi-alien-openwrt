# Optional extras and future installer options

The clean device support does not include these extras. They are optional and
stay outside the upstream PR. A portable installer preview is in `installer/`;
it is not published yet and waits for official support. The preview lists
these extras, with LuCI and the screen packages checked by default. Extras
already in the image are checked and can be unchecked; unchecked extras are
removed with `apk del` after the first boot (base packages stay, and a new
image restores them). That removal was checked with `apk --simulate` and in the
installer demo flow, not yet on hardware. After
Extras it has a Settings step (screen temperature unit, night screen
schedule, time zone, root password and Wi-Fi). After the reboot the installer
sets the root password, installs the selected extras and applies the settings
automatically. See
`installer/README.md` and `network-wifi.md` for the Wi-Fi options. After an
install the extras can also be added with `apk` (snapshots), or compiled into
a custom image. Packages installed in the overlay are lost on `sysupgrade`;
packages compiled into the image stay, except those you uncheck in Extras.

| Option | Packages | Notes |
|---|---|---|
| LuCI web UI | `luci`, `luci-mod-dashboard` | Needs the `luci` and `packages` feeds. `luci` brings `uhttpd`, `rpcd` and `cgi-io`; `luci-mod-dashboard` adds the Dashboard page. See `install-openwrt.md`, A5b. |
| Screen, touch, LED ring, speed test | `kmod-usb-acm`, `lua`, `speedtest-go`, `alien-screen`, `alien-stty` | See `display-led-extras.md` and `extras/install-extras.sh`. |
| Fan curve | `alien-fan` | LM63 hardware table from stock `fanctl`; see `display-led-extras.md`. `kmod-hwmon-lm63` is in the base image. |
| SQM | `luci-app-sqm`, `sqm-scripts`, `kmod-sched-cake`, `kmod-ifb`, `tc-tiny` (plus LuCI) | Off by default. Compile the kernel modules into the image: snapshot `kmod-*` packages do not match the clean kernel. See `install-openwrt.md`, A5c. |
| Adblock | `luci-app-adblock` (pulls `adblock`) | DNS-based ad blocking. Needs Internet access to download blocklists. Uses the existing `dnsmasq`; `dnsmasq-full` is not required. Configure in LuCI at Services -> Adblock. |
| usteer | `usteer`, `luci-app-usteer`, `wpad-mbedtls` | Off by default. Replace `wpad-basic-mbedtls` with `wpad-mbedtls` (they conflict) to get 802.11k/r/v. Set `ieee80211k=1` and `bss_transition=1` on the SSIDs (or in LuCI). Useful with two or more APs, or for 2.4/5 GHz band steering. |
| WireGuard VPN | `kmod-wireguard`, `wireguard-tools`, `luci-proto-wireguard` | Off by default. Build the kernel module into the image: snapshot `kmod-*` packages do not match the clean kernel. |
| DNS over HTTPS | `https-dns-proxy`, `luci-app-https-dns-proxy` | Off by default. Encrypts DNS queries. Needs Internet access and the `packages` feed. |
| Dynamic DNS | `ddns-scripts`, `ddns-scripts-services`, `luci-app-ddns` | Off by default. Updates a DNS name with the WAN IP. Needs the `packages` and `luci` feeds. |
| UPnP port mapping | `miniupnpd-nftables`, `luci-app-upnp` | Off by default. Opens ports on request for games and consoles. Uses nftables and reduces LAN security. |

## wpad variants

`wpad-basic-mbedtls` (the default in the clean image) includes WPA3-Personal
(`sae` and `sae-mixed`), PMF (802.11w) and WPA2. It does not include
802.11k/r/v, full WPA3-Enterprise or OWE. `wpad-mbedtls` adds those features.

Keep `wpad-basic-mbedtls` in the base image. Switch to `wpad-mbedtls` only
when the user selects `usteer` or needs those features, and remove
`wpad-basic-mbedtls` first.

## Prebuilt packages (release)

The four `.apk` files are attached to the GitHub release
`extras-2026.12.21-r3`, with a `sha256sums` file. That release contains the
`alien-screen` daemon with the `temp_unit` option (Celsius/Fahrenheit), the
night screen-off schedule (`night_mode`, `night_start`, `night_end`), the LED
ring level restore from `/etc/config/alien-screen`, and `day_brightness`
(0-100, default 100). Outside the night window the daemon sends
`day_brightness`; it also saves the `"brightness":N` event sent by the screen
brightness slider as `day_brightness`, so the chosen level is kept. Verified
on hardware on 2026-12-21. To install or reinstall
the extras on the router from a machine with SSH access and Internet:

```sh
sh extras/install-extras.sh root@192.168.1.1
```

The script downloads the release assets, verifies `sha256sums`, uploads the
packages and runs `apk add --allow-untrusted`. It needs `apk` on the router
(OpenWrt snapshots). The package dependencies (`lua`, `kmod-usb-acm`,
`kmod-hwmon-lm63`) must be present or available from the router feeds. The
release is unsigned; the script verifies the hashes before uploading.

Manual alternative, after downloading the four `.apk` files and verifying
them:

```sh
apk add --allow-untrusted /tmp/alien-stty.apk /tmp/alien-screen.apk \
  /tmp/alien-fan.apk /tmp/amplifi-alien-extras.apk
```

## Community feed

The `feed/` directory is an OpenWrt feed with these packages:

| Package | Contents | Depends |
|---|---|---|
| `alien-stty` | `/usr/sbin/alien-stty` (compiled C helper) | `libc` |
| `alien-screen` | `/usr/sbin/alien-screen`, `/etc/init.d/alien-screen`, `/lib/upgrade/keep.d/alien-screen` | `lua`, `kmod-usb-acm`, `alien-stty` |
| `alien-fan` | `/usr/sbin/alien-fan`, `/etc/init.d/alien-fan` | `kmod-hwmon-lm63` |
| `amplifi-alien-extras` | Meta package: screen and fan | `alien-screen`, `alien-fan` |

The `postinst` scripts enable `alien-screen` and `alien-fan` at boot. The files
in `feed/*/files` and `feed/alien-stty/src` are copies of the scripts in
`extras/`; keep them in sync when a script changes.

Add the feed to a build tree and build the meta package:

```sh
echo 'src-link alienextras /path/to/amplifi-alien-openwrt/feed' >> feeds.conf
scripts/feeds update alienextras
scripts/feeds install -a -p alienextras
make menuconfig        # Utilities -> amplifi-alien-extras
make package/feeds/alienextras/amplifi-alien-extras/compile
```

The build writes the `.apk` files to `bin/packages/<arch>/alienextras/` (tested
on 2026-12-20 with the `openwrt/main` tree, kernel `6.18.68`). The script
packages are `noarch`; `alien-stty` is `aarch64_cortex-a53`. Remove the
`src-link alienextras` line from `feeds.conf` before building a firmware image:
otherwise the generated `/etc/apk/repositories.d/distfeeds.list` includes a
`downloads.openwrt.org/.../alienextras/packages.adb` URL that does not exist.

On 2026-12-20 the four local `.apk` files were installed on the router with:

```sh
apk add --allow-untrusted /tmp/alien-stty.apk /tmp/alien-screen.apk \
  /tmp/alien-fan.apk /tmp/amplifi-alien-extras.apk
```

`--force-overwrite` is only needed when replacing files that were copied by
hand earlier. The packages appeared in `apk list -I`, `alien-screen` restarted
and stayed active, and `alien-fan` set `pwm1_enable=2` on the LM63. The `.apk`
files were unsigned local builds; for regular use, build them into the image
or publish them in a signed repository.

## Keeping extras across upgrades

The installer only covers the first install. A normal `sysupgrade` keeps
`/etc/config` and the files listed in `/etc/sysupgrade.conf`, but it recreates
the overlay. Packages installed with `apk` and files that live only in the
overlay are lost. Use these methods to keep the extras:

1. **Package them.** Build `alien-screen`, `alien-stty` and `alien-fan` as
   OpenWrt packages in a small community feed (or a single
   `amplifi-alien-extras` meta package). Packages that are part of the image
   are not lost on upgrade. With ASU/`owut`, the installed package list is
   kept and the new image includes those packages.
2. **Save plain files.** List script and config paths in
   `/etc/sysupgrade.conf` or `/lib/upgrade/keep.d/`. `sysupgrade` backs them
   up and restores them. This does not keep packages such as `lua` or
   `kmod-usb-acm`, and it does not keep the installed package list.
3. **Use ASU/`owut` for upgrades.** It rebuilds the image with the installed
   feed packages (LuCI, SQM, adblock, usteer, `lua`, and so on) against the
   new kernel and installs it with the configuration kept. This also avoids
   kernel module version mismatches. Files that are not packages still need
   method 1 or 2.
4. **Reinstall script.** Run `extras/install-extras.sh` after each upgrade
   while the extras are not packages.

The preview installer in `installer/` can install the chosen packages after
the first boot. It cannot make overlay files survive a plain `sysupgrade` on
its own. The real fix is the community `amplifi-alien-extras` package plus
ASU/`owut` (or Firmware Selector at install time). See `installer/README.md`
for the current preview, its limits and the interface design sources.
