# Optional extras and future installer options

The clean device support does not include these extras. They are optional and
stay outside the upstream PR. The portable installer (not built yet) should
list them as checkboxes, all unchecked. After an install they can be added
with `apk` (snapshots), or compiled into a custom image. Packages installed in
the overlay are lost on `sysupgrade`; packages compiled into the image are
not.

| Option | Packages | Notes |
|---|---|---|
| LuCI web UI | `luci`, `luci-mod-dashboard` | Needs the `luci` and `packages` feeds. `luci` brings `uhttpd`, `rpcd` and `cgi-io`; `luci-mod-dashboard` adds the Dashboard page. See `install-openwrt.md`, A5b. |
| Screen, touch, LED ring, speed test | `kmod-usb-acm`, `lua`, `speedtest-go`, `alien-screen`, `alien-stty` | See `display-led-extras.md` and `extras/install-extras.sh`. |
| Fan curve | `alien-fan` | LM63 hardware table from stock `fanctl`; see `display-led-extras.md`. `kmod-hwmon-lm63` is in the base image. |
| SQM | `luci-app-sqm`, `sqm-scripts`, `kmod-sched-cake`, `kmod-ifb`, `tc-tiny` (plus LuCI) | Off by default. Compile the kernel modules into the image: snapshot `kmod-*` packages do not match the clean kernel. See `install-openwrt.md`, A5c. |
| Adblock | `luci-app-adblock` (pulls `adblock`) | DNS-based ad blocking. Needs Internet access to download blocklists. Uses the existing `dnsmasq`; `dnsmasq-full` is not required. Configure in LuCI at Services -> Adblock. |
| usteer | `usteer`, `luci-app-usteer`, `wpad-mbedtls` | Off by default. Replace `wpad-basic-mbedtls` with `wpad-mbedtls` (they conflict) to get 802.11k/r/v. Set `ieee80211k=1` and `bss_transition=1` on the SSIDs (or in LuCI). Useful with two or more APs, or for 2.4/5 GHz band steering. |

## wpad variants

`wpad-basic-mbedtls` (the default in the clean image) includes WPA3-Personal
(`sae` and `sae-mixed`), PMF (802.11w) and WPA2. It does not include
802.11k/r/v, full WPA3-Enterprise or OWE. `wpad-mbedtls` adds those features.

Keep `wpad-basic-mbedtls` in the base image. Switch to `wpad-mbedtls` only
when the user selects `usteer` or needs those features, and remove
`wpad-basic-mbedtls` first.
