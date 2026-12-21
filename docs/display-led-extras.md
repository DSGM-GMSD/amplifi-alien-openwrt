# Screen, LED ring, touch, speed test and fan

Beta-2 keeps the stock screen binaries in the rootfs (`uictld`, `dfu-util`,
`alien_lcm_*.sh`) but has no init script for them. The display, LED ring and
speed test work with an external, user-space Lua daemon. It is not part of the
OpenWrt image.

Reference files:

- `extras/alien-screen.init` (procd service)
- `extras/alien-screen.lua` (daemon, about 20 KB)
- `extras/alien-stty` and `extras/alien-stty.c` (minimal static `stty` helper)
- `extras/install-extras.sh` (reinstall script after `sysupgrade`)

These files are experimental and come without warranty.

## 1. How the screen talks

- The screen is a USB CDC-ACM device: `/dev/ttyACM0`, 115200 8N1, raw mode.
- Protocol: one JSON object per line, request `id` and response `id` must
  match. Responses contain `"status":"ok"` or `"status":"error"`.
- Set the clock:

```json
{"id":1001,"system":{"set.clock":1766000000}}
```

  The value is local time as a Unix timestamp (`utc + offset`). The daemon
  computes the offset with `date +%z`, so the screen clock follows the router
  time zone (`system.@system[0].timezone` and `zonename` in
  `/etc/config/system`; apply with `/etc/init.d/system reload`).
- Update the UI:

```json
{"id":1002,"ui":{"state":"ready","notification":"","speedtest":true,"timeFormat":"24h",
 "version":"r0-0709b2a",
 "uptime":3600,"throughput.tx":0,"throughput.rx":0,
 "clients.ethernet":1,"clients.wireless":2,
 "ip.lan":"192.168.1.1","ip.wan":"203.0.113.5","ipv6":"disabled",
 "usage.cpu":3,"usage.ram":21,"experience":92,
 "experience.history":[...],"fan.rpm":2445,
 "clients":{"<mac>":{"name":"host","icon":0,"ip":"...",
 "type":"wireless","guest":false,"wifi6":true,"uptime":1766000000,
 "experience":92}}}}
```

  `"speedtest":true` is required for the speed test button to appear.
- Temperature unit: `"temperature.unit"` is `"f"` or `"c"`. The daemon reads
  `option temp_unit 'f'` (or `'c'`) from `/etc/config/alien-screen`; the
  default is `c` when the option is missing. When the LED slider changes, the
  daemon writes the screen options back to that file. Verified on hardware on
  2026-12-21: the daemon sent `"temperature.unit":"f"` and
  `"temperature.unit":"c"` and the screen answered `"status":"ok"`; after
  the change to `c`, the owner confirmed that the screen showed Celsius.
- Night screen off and day brightness: `/etc/config/alien-screen` accepts
  `option night_mode '1'` (or `'0'`), `option night_start 'HH:MM'`,
  `option night_end 'HH:MM'` (defaults `23:00` and `07:00`, router local time)
  and `option day_brightness 'N'` (0-100, default `100`). When night mode is
  on and the current time is inside the window (overnight windows are
  supported), the daemon sends `"brightness":0` and `"nightMode":true` in the
  UI message. Outside the window it sends `"brightness":N`
  (`day_brightness`) and `"nightMode":false`. Stock `uictld` uses these same
  LCD fields for its Night Mode. On hardware (2026-12-21) the LCD answered
  `"status":"ok"` to both messages with the default value 100; the visual
  result (backlight fully off) should be checked on the unit when you enable
  the schedule. The installer Settings step lets you enable this schedule and
  choose the day brightness.   The screen sends `"brightness":N` when you move
  the brightness slider on the LCD; the daemon saves that value as
  `day_brightness`, so it does not reset to 100 and it persists in
  `/etc/config/alien-screen`. Events are ignored while the night window is
  active. Verified on hardware on 2026-12-21: moving the LCD brightness slider
  logged `screen brightness: N` and saved `day_brightness '6'` (values 5 and 6
  were moved through); the display kept the chosen level. The published
  `alien-screen-2026.12.21-r2.apk` still sends 100 outside the night window and
  ignores the screen brightness event; build or reinstall the daemon from
  `extras/` or `feed/` to get `day_brightness`.
- Network notification page: stock sends `"notification"` as `"pause"`,
  `"link"`, `"ip"` (the "No ip address" page), `"internet"` or `""` (no
  page). The screen keeps the last notification, so a daemon that never
  sends `"notification"` can stay on "No ip address" even while it receives
  `"status":"ok"` for its JSON messages. The daemon sends
  `"notification":""` when the WAN has an IPv4 address and `"ip"` when it
  does not.
- DFS page: stock sends `"dfs.status"` as `"scanning"` (the "Checking
  Channel availability" page), `"radar.detected"`, `"done"` (the "Success /
  WiFi channel changed" page) or sometimes `""`. The LCM firmware keeps the
  last value and these pages do not clear with a JSON value. The daemon does
  not send `"dfs.status"`. If the screen stays on a DFS page after a stock
  boot, reset the LCM module into normal mode using the kernel gpio-export
  lines: idle is `GPIO_DFU=1`, `GPIO_NRST=1`, `GPIO_RST=1` (pins 21 and 34
  are active low); write `GPIO_DFU=1`, `GPIO_NRST=0`, `GPIO_RST=0`, wait 1 s,
  then write `GPIO_NRST=1`, `GPIO_RST=1` and wait about 2 s for
  `/dev/ttyACM0` to return.
- Do not send `hostmsg=...` lines to `/dev/ttyACM0`. That port is the LCD
  application (`1f9b:1580`) and accepts JSON only; a `hostmsg` line gets
  `{"status":"error","error":"Failed to parse JSON message"}`. The stock
  `hostmsg` messages go to the LCD bootloader ttyACM (`483:5740`), which is
  not present during normal operation of the application.
- Speed test fields: `speedtest.status` (`download`, `upload`, `done`,
  `failed`), `speedtest.rx`, `speedtest.tx`, `speedtest.result.rx`,
  `speedtest.result.tx`, `speedtest.server.name`,
  `speedtest.server.location`, `speedtest.ping`.
- Setting a client entry to `null` removes it from the screen.
- Touch and button events arrive as lines on the same device. The daemon
  handles:

  - `"brightness.led":N` (0-100) -> sets the LED ring level.
  - `"brightness":N` (0-100) -> saves the daytime screen brightness
    (`day_brightness`) when not in the night window.
  - `"test":"internet.speed"` -> starts the speed test.

## 2. What the daemon shows

- Clock, uptime, firmware version (`ui.version`), temperature unit
  (`ui.temperature.unit`), LAN IP, WAN IP, IPv6 state, CPU and RAM usage. Stock `uictld` reads the version from
  `/etc/openwrt_version` and sends it in the same field; on OpenWrt that file
  holds the build revision (for example `r0-0709b2a`). Without it the screen
  shows `-`.
- WAN throughput in bit/s, measured from `/proc/net/dev` deltas each second.
- Connected clients: wired (bridge FDB on `lan1`-`lan4`) and wireless
  (`iw dev <if> station dump`), with DHCP hostname from `/tmp/dhcp.leases` or
  ARP fallback. Wi-Fi 6 clients are marked from HE MCS lines.
- Experience score: RSSI mapped from -90..-30 dBm to 0..100, averaged over
  wireless clients, with a 12-point history. Wired clients count as 100.
- Fan RPM from the LM63 `fan1_input` sysfs attribute.
- LED ring brightness: 6-bit value shifted out bit by bit to GPIO 532 (data)
  with GPIO 531 (clock) and latched with GPIO 530, using `/sys/class/gpio`.
  The daemon saves each slider value in `/etc/config/alien-screen`
  (`option led 'N'`, 0-100) and applies it at startup; without that file it
  starts at 0. The package installs `/lib/upgrade/keep.d/alien-screen` so
  `sysupgrade` keeps the file. The screen keeps its own slider value, so
  after the first install move the slider once if the LED and the screen
  show different levels.
- Speed test: runs `speedtest-go --json --no-upload`, then
  `--no-download -s <server id>`, parses the JSON, and sends progress and
  the final download/upload bit/s, ping and server name/location.
  `speedtest-go` must be installed on the router.

## 3. Install

The installer asks for the screen temperature unit, the optional night screen
off schedule and the router time zone in the Settings step (after Extras),
together with the root password and Wi-Fi settings. After the reboot it runs
the post-install automatically, with no more input in Finish: on a fresh
OpenWrt with an empty root password it first sets the root password entered in
Settings through LuCI (`luci.setPassword`), then continues over SSH. It
installs the selected extras, writes `/etc/config/alien-screen` (`temp_unit`,
`day_brightness`, `night_mode`, `night_start`, `night_end`), sets the OpenWrt time zone
(`timezone` and `zonename`), reloads the system service, and applies the Wi-Fi
settings. If a step fails, Finish shows the error and an "Apply setup again"
button. The Settings step also warns that holding the reset button for at least
5 seconds in OpenWrt erases the configuration and leaves the root password
empty (see `network-wifi.md`).

From a machine with SSH access and Internet:

```sh
sh extras/install-extras.sh root@192.168.1.1
```

The script downloads the package release (`alien-stty`, `alien-screen`,
`alien-fan` and the `amplifi-alien-extras` meta package), verifies
`sha256sums`, uploads the `.apk` files over SSH, installs them with `apk add
--allow-untrusted`, enables the services, restarts `alien-screen` and checks
that it runs. See `extras.md` for the release and the manual alternative.

Manual alternative:

```sh
scp extras/alien-screen.lua root@192.168.1.1:/usr/sbin/alien-screen
scp extras/alien-screen.init root@192.168.1.1:/etc/init.d/alien-screen
scp extras/alien-stty root@192.168.1.1:/usr/sbin/alien-stty
ssh root@192.168.1.1 'chmod 755 /usr/sbin/alien-screen /etc/init.d/alien-screen /usr/sbin/alien-stty'
ssh root@192.168.1.1 'apk add lua'    # or opkg install lua on older builds
ssh root@192.168.1.1 '/etc/init.d/alien-screen enable; /etc/init.d/alien-screen start'
```

It needs `lua` and the USB ACM driver (`kmod-usb-acm`), which provides
`/dev/ttyACM0`. The speed test also needs `speedtest-go` (`apk add speedtest-go`
or `opkg install speedtest-go`) and Internet access. On beta-2, `kmod-usb-acm`
was not in the image and the 2026-12-19 snapshot feed had no package for beta-2's
kernel hash (`6.18.55~453d3ff...`); a `cdc-acm.ko` from another `6.18.55`
configuration with the same `vermagic` (`6.18.55 SMP mod_unload aarch64`) loaded
with `insmod` and worked. Copy that `cdc-acm.ko` to `/lib/modules/6.18.55/`
and add `cdc-acm` to `/etc/modules.d/usb-acm` to load it at boot. The clean test
image built from `openwrt/main` on 2026-12-20 already had `kmod-usb-acm` and
`/dev/ttyACM0`.

The daemon runs `stty -F /dev/ttyACM0 115200 raw -echo -crtscts min 0 time 1`
before it opens the port. The 2026-12-20 snapshot does not provide
`coreutils-stty` and beta-2 has no `stty` applet, so `extras/alien-stty` is a
small static aarch64 helper (source in `extras/alien-stty.c`) that sets the
port to raw mode. The daemon uses `/usr/bin/stty` when it exists and otherwise
`/usr/sbin/alien-stty`. Without raw mode the screen answers
`{"status":"error","error":"Failed to parse JSON message"}` and does not
update, even when `/dev/ttyACM0` exists and the daemon is running. With raw
mode it answers `"status":"ok"` to the clock and UI messages every second;
verified on hardware on 2026-12-20, including across a reboot (service enabled
at boot, process running, no reload errors). `sysupgrade` recreates the
overlay, so run `extras/install-extras.sh` again after an upgrade. After a
stock firmware boot (for example during a rollback test), the LCM can retain
`"notification":"ip"`; the daemon sends `"notification":""` to clear it when
WAN is up. This snapshot build uses `apk`; older OpenWrt builds use `opkg`. The
init script uses procd and restarts the daemon on failure.

The daemon retries the display open every 2 seconds, so it can start before
the screen enumerates. If the screen is unplugged or resets, the daemon exits
and procd starts it again.

## 4. Limits

- The original wallpaper and stock UI layout are not available: they live in
  the LCM firmware in the `lcm` volume, which is not modified.
- The stock client fingerprint/MAC-vendor names are not included; the daemon
  shows DHCP names or IP/MAC.
- The stock mobile app and mesh services do not work with this daemon.
- The daemon is not upstreamed. Turning it into a package
  (`alien-screen`, feed or community package) is future work.
- Guest view: tested on hardware with a temporary guest AP and a local
  daemon patch (`clients.guest`, `guest.timeout`, `guest.remaining` and
  per-client `guest`). The screen showed `Guest`. The daemon in `extras/`
  does not tag guest clients by default; the test setup was reverted.

## 5. Fan and thermal control

- `alien-fan` is already in beta-2 (`/usr/sbin/alien-fan`, init
  `S11alien-fan`). It is a local package in the fork, not an upstream package.
- Controller: LM63 at I2C bus 0, address `0x4c`. Attributes:
  `hwmon*/name = lm63`, `fan1_input` (RPM), `pwm1`, `pwm1_enable`,
  `temp1_input` (millidegrees Celsius).
- Behavior: hardware lookup table driven by the LM63 `temp2` sensor with
  1 C hysteresis, copied from stock `fanctl`. Below the first point (58 C)
  the LM63 outputs 0 and the fan is off:

  | temp2 | PWM |
  |---:|---:|
  | 58 C | 31 |
  | 61 C | 63 |
  | 64 C | 95 |
  | 68 C | 127 |
  | 72 C | 159 |
  | 76 C | 191 |
  | 80 C | 223 |
  | 85 C | 255 |

- `alien-fan` writes the table at boot (`pwm1_auto_pointN_temp` /
  `pwm1_auto_pointN_pwm`), sets `pwm1_auto_point_temp_hyst` to 1000 mC and
  switches `pwm1_enable` to `2` (automatic). If the driver rejects the table,
  it falls back to manual full speed.
- `lm63` is a module and can load after `S11alien-fan` starts, so the script
  waits up to 60 s for the `lm63` hwmon device. The init script uses legacy
  `start()`/`stop()`: with the procd `rc.common`, the default `start()` is a
  no-op unless the script sets `USE_PROCD`. Verified with warm reboots:
  after forcing manual mode before reboot, the service restores `pwm1_enable=2`
  and the table on boot.
- The init script sets PWM to 255 on stop. Earlier beta-2 images used a
  user-space loop (`pwm1_enable=1`, off below 45 C, ramp 50-85 C, MIN 60);
  that loop is replaced by the stock hardware curve.
- Measured on the tested unit with the table active: `temp2` 52 C ->
  `pwm1_enable=2`, `pwm1=0`, 0 RPM. Manual test at the same temperature:
  PWM 63 -> 0 RPM, PWM 95 -> 792 RPM, PWM 127 -> 3638 RPM. Then the table
  was restored. Low PWM values (31-63) do not spin this fan.
- The PWM readback differs slightly from the written value (point 1 reads 36
  when 31 is written). The driver scales 0-255 to the chip PWM range; the
  stock driver uses the same formula.
- Other sensors present: `cpu0-3_thermal`, `cluster_thermal`, `nss*_thermal`,
  `wcss_phy*_thermal`, `ath10k_hwmon`, `ath11k_hwmon`.
- Polarity: mainline `lm63` has no `pwm1_polarity` attribute. The DTS sets
  `pwm-polarity = <0>`, as in the stock DTB; stock `fanctl` flips polarity on
  old BOM revisions (`AFi-ALN-R` rev < 34), which this script does not do.
- For an upstream submission this daemon should become a proper package or be
  replaced by a generic hwmon `pwm-fan`/thermal binding; it is removed from
  `DEVICE_PACKAGES` in the clean PR.
