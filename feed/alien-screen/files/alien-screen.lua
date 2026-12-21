#!/usr/bin/lua
-- Minimal LCM UI daemon for AmpliFi Alien AFi-ALN-R on OpenWrt.
-- Sends JSON lines to the USB CDC-ACM screen (/dev/ttyACM0).

local DEV = "/dev/ttyACM0"
local INTERVAL = 1
local DEBUG = false

for _, a in ipairs(arg or {}) do
  if a == "-v" then DEBUG = true end
end

local function log(fmt, ...)
  io.stderr:write(os.date("%Y-%m-%d %H:%M:%S ") .. string.format(fmt, ...) .. "\n")
  io.stderr:flush()
end

local function readfile(path)
  local f = io.open(path, "r")
  if not f then return nil end
  local s = f:read("*a")
  f:close()
  return s
end

local function trim(s)
  s = (s or ""):gsub("^%s+", "")
  s = s:gsub("%s+$", "")
  return s
end

local function run(cmd)
  local p = io.popen(cmd .. " 2>/dev/null")
  if not p then return "" end
  local s = p:read("*a") or ""
  p:close()
  return s
end

local function device_exists(path)
  return run("test -c " .. path .. " && echo ok") == "ok\n"
end

local function utc_offset()
  local z = trim(run("date +%z"))
  local sign, hh, mm = z:match("^([+-])(%d%d)(%d%d)$")
  if not sign then return 0 end
  local sec = tonumber(hh) * 3600 + tonumber(mm) * 60
  if sign == "-" then sec = -sec end
  return sec
end

local LED_LATCH = "/sys/class/gpio/gpio530/value"
local LED_CLK = "/sys/class/gpio/gpio531/value"
local LED_DATA = "/sys/class/gpio/gpio532/value"

local function write_file(path, value)
  local f = io.open(path, "w")
  if not f then return false end
  f:write(value)
  f:close()
  return true
end

local function gpio_write(path, value)
  return write_file(path, value == 0 and "0" or "1")
end

local function led_init()
  for _, gpio in ipairs({530, 531, 532}) do
    local base = "/sys/class/gpio/gpio" .. gpio
    local f = io.open(base .. "/value", "r")
    if f then f:close() else write_file("/sys/class/gpio/export", tostring(gpio)) end
    write_file(base .. "/direction", "out")
  end
  gpio_write(LED_LATCH, 1)
  gpio_write(LED_CLK, 0)
  gpio_write(LED_DATA, 0)
end

local LED_CONF = "/etc/config/alien-screen"

local function clamp_led(level)
  return math.max(0, math.min(100, math.floor(tonumber(level) or 0)))
end

local function led_set_level(level)
  level = clamp_led(level)
  local byte = math.floor(level * 63 / 100 + 0.5)
  gpio_write(LED_LATCH, 0)
  for b = 7, 0, -1 do
    local bit = math.floor(byte / (2 ^ b)) % 2
    gpio_write(LED_DATA, bit)
    gpio_write(LED_CLK, 0)
    gpio_write(LED_CLK, 1)
    gpio_write(LED_CLK, 0)
  end
  gpio_write(LED_LATCH, 1)
  if DEBUG then log("LED brightness %d -> 0x%02x", level, byte) end
end

local function load_option(name)
  local s = readfile(LED_CONF) or ""
  return s:match("option%s+" .. name .. "%s+['\"]?([^'\"\n%s]+)")
end

local function load_led_level()
  local v = tonumber(load_option("led"))
  if v then return clamp_led(v) end
  return nil
end

local function load_temp_unit()
  local v = load_option("temp_unit")
  if v and v:lower() == "f" then return "f" end
  return "c"
end

local function clamp_brightness(level)
  return math.max(0, math.min(100, math.floor(tonumber(level) or 100)))
end

local function load_day_brightness()
  local v = tonumber(load_option("day_brightness"))
  if v then return clamp_brightness(v) end
  return 100
end

local function valid_clock(value, fallback)
  local h, m = tostring(value or ""):match("^(%d%d):(%d%d)$")
  if h and m and tonumber(h) < 24 and tonumber(m) < 60 then return value end
  return fallback
end

local function clock_minutes(value)
  local h, m = tostring(value or ""):match("^(%d%d):(%d%d)$")
  h, m = tonumber(h), tonumber(m)
  if not h or not m or h > 23 or m > 59 then return nil end
  return h * 60 + m
end

local temp_unit = load_temp_unit()
local day_brightness = load_day_brightness()
local night_mode_raw = load_option("night_mode")
local night_mode = night_mode_raw == "1" or
  (night_mode_raw and night_mode_raw:lower() == "true") or
  (night_mode_raw and night_mode_raw:lower() == "yes") or false
local night_start = valid_clock(load_option("night_start"), "23:00")
local night_end = valid_clock(load_option("night_end"), "07:00")

local function save_settings(level)
  local tmp = LED_CONF .. ".tmp"
  local f = io.open(tmp, "w")
  if not f then return false end
  f:write("config alien-screen 'settings'\n\toption led '", clamp_led(level),
          "'\n\toption day_brightness '", day_brightness,
          "'\n\toption temp_unit '", temp_unit,
          "'\n\toption night_mode '", night_mode and "1" or "0",
          "'\n\toption night_start '", night_start,
          "'\n\toption night_end '", night_end, "'\n")
  f:close()
  return os.rename(tmp, LED_CONF) and true or false
end

local function night_screen_active()
  if not night_mode then return false end
  local start_m = clock_minutes(night_start)
  local end_m = clock_minutes(night_end)
  if not start_m or not end_m or start_m == end_m then return false end
  local now = os.date("*t")
  local cur = now.hour * 60 + now.min
  if start_m < end_m then return cur >= start_m and cur < end_m end
  return cur >= start_m or cur < end_m
end

local led_saved = nil
local led_pending = nil
local brightness_pending = false
local speedtest_start

local function handle_event(line)
  local v = tonumber(line:match('"brightness%.led"%s*:%s*(%d+)'))
  if v then
    v = clamp_led(v)
    led_set_level(v)
    if v ~= led_saved then led_pending = v end
    return true
  end
  local b = tonumber(line:match('"brightness"%s*:%s*(%d+)'))
  if b then
    if not night_screen_active() then
      b = clamp_brightness(b)
      if b ~= day_brightness then
        log("screen brightness: %d", b)
        day_brightness = b
        brightness_pending = true
      end
    end
    return true
  end
  if line:match('"test"%s*:%s*"internet%.speed"') then
    speedtest_start()
    return true
  end
  return false
end

local function uptime()
  local s = readfile("/proc/uptime") or "0"
  return tonumber(s:match("^(%S+)")) or 0
end

local function net_counters(dev)
  local s = readfile("/proc/net/dev") or ""
  local esc = dev:gsub("([^%w_])", "%%%1")
  for line in s:gmatch("[^\n]+") do
    local rest = line:match("^%s*" .. esc .. ":%s*(.-)$")
    if rest then
      local f = {}
      for v in rest:gmatch("%S+") do
        f[#f + 1] = tonumber(v) or 0
      end
      return f[1] or 0, f[9] or 0
    end
  end
  return 0, 0
end

local function cpu_sample()
  local s = readfile("/proc/stat") or ""
  local line = s:match("^cpu%s+([^\n]+)")
  if not line then return 0, 0 end
  local total, idle, n = 0, 0, 0
  for v in line:gmatch("%S+") do
    n = n + 1
    local x = tonumber(v) or 0
    if n <= 8 then total = total + x end
    if n == 4 or n == 5 then idle = idle + x end
  end
  return total, idle
end

local function ram_usage()
  local s = readfile("/proc/meminfo") or ""
  local mt = tonumber(s:match("MemTotal:%s+(%d+)")) or 0
  local ma = tonumber(s:match("MemAvailable:%s+(%d+)")) or mt
  if mt <= 0 then return 0 end
  return math.floor((mt - ma) * 100 / mt + 0.5)
end

local function fw_version()
  local v = trim(readfile("/etc/openwrt_version") or "")
  if v ~= "" then return v end
  local rel = readfile("/etc/os-release") or ""
  local pretty = rel:match('PRETTY_NAME="([^"]+)"')
  if pretty and pretty ~= "" then return pretty end
  return "OpenWrt"
end

local fan_path = nil
local function fan_rpm()
  if not fan_path then
    for i = 0, 20 do
      local base = "/sys/class/hwmon/hwmon" .. i
      if trim(readfile(base .. "/name")) == "lm63" then
        fan_path = base .. "/fan1_input"
        break
      end
    end
  end
  if not fan_path then return 0 end
  return math.floor(tonumber(trim(readfile(fan_path))) or 0)
end

local function ethernet_clients()
  local n = 0
  for i = 1, 4 do
    local c = readfile("/sys/class/net/lan" .. i .. "/carrier")
    if c and c:match("^1") then n = n + 1 end
  end
  return n
end

local function jesc(s)
  s = tostring(s or "")
  s = s:gsub("\\", "\\\\")
  s = s:gsub('"', '\\"')
  s = s:gsub("[%c]", "")
  return s
end

local function collect_clients()
  local leases = {}
  for line in (readfile("/tmp/dhcp.leases") or ""):gmatch("[^\n]+") do
    local _, mac, ip, host = line:match("^(%S+)%s+(%S+)%s+(%S+)%s+(%S+)")
    if mac then
      leases[mac:lower()] = { ip = ip, name = (host ~= "*" and host or nil) }
    end
  end

  local neigh = {}
  for line in run("ip neigh show dev br-lan"):gmatch("[^\n]+") do
    local ip, mac = line:match("^(%d+%.%d+%.%d+%.%d+).-lladdr%s+([0-9a-fA-F:]+)")
    if mac then neigh[mac:lower()] = ip end
  end

  local wired = {}
  for line in run("brctl showmacs br-lan"):gmatch("[^\n]+") do
    local port, mac, localflag = line:match("^%s*(%d+)%s+([0-9a-fA-F:]+)%s+(%S+)")
    port = tonumber(port)
    if mac and localflag == "no" and port and port <= 4 then
      wired[mac:lower()] = true
    end
  end

  local stations = {}
  local ifaces = {}
  for line in run("iw dev"):gmatch("[^\n]+") do
    local name = line:match("^%s*Interface%s+(%S+)")
    if name then ifaces[#ifaces + 1] = name end
  end
  for _, name in ipairs(ifaces) do
    local cur = nil
    for line in run("iw dev " .. name .. " station dump"):gmatch("[^\n]+") do
      local mac = line:match("^Station%s+([0-9a-fA-F:]+)")
      if mac then
        cur = mac:lower()
        stations[cur] = { wifi6 = false }
      elseif cur and line:match("HE%-MCS") then
        stations[cur].wifi6 = true
      elseif cur then
        local avg = line:match("^%s*signal avg:%s+(-?%d+)")
        local cur_sig = line:match("^%s*signal:%s+(-?%d+)")
        if avg then stations[cur].signal = tonumber(avg) end
        if cur_sig then stations[cur].signal_cur = tonumber(cur_sig) end
      end
    end
  end

  local function rssi_score(rssi)
    if not rssi then return 0 end
    local pct = math.floor((rssi + 90) * 100 / 60 + 0.5)
    if pct < 0 then pct = 0 end
    if pct > 100 then pct = 100 end
    return pct
  end

  local list = {}
  local wifi_count = 0
  for mac, st in pairs(stations) do
    wifi_count = wifi_count + 1
    local lease = leases[mac]
    local ip = (lease and lease.ip) or neigh[mac]
    local rssi = st.signal or st.signal_cur
    list[#list + 1] = {
      mac = mac,
      type = "wireless",
      name = (lease and lease.name) or ip or mac,
      ip = ip or "",
      wifi6 = st.wifi6,
      signal = rssi,
      experience = rssi_score(rssi),
    }
  end
  for mac in pairs(wired) do
    local lease = leases[mac]
    local ip = (lease and lease.ip) or neigh[mac]
    list[#list + 1] = {
      mac = mac,
      type = "wired",
      name = (lease and lease.name) or ip or mac,
      ip = ip or "",
      wifi6 = false,
      experience = 100,
    }
  end
  table.sort(list, function(a, b) return a.mac < b.mac end)
  return list, wifi_count
end

local KNOWN_FILE = "/tmp/alien-screen.clients"
local known_clients = {}
local client_first_seen = {}

for mac in (readfile(KNOWN_FILE) or ""):gmatch("%S+") do
  known_clients[mac] = true
end
for line in (readfile("/tmp/dhcp.leases") or ""):gmatch("[^\n]+") do
  local mac = line:match("^%S+%s+([0-9a-fA-F:]+)")
  if mac then known_clients[mac:lower()] = true end
end
for line in run("ip neigh show dev br-lan"):gmatch("[^\n]+") do
  local mac = line:match("lladdr%s+([0-9a-fA-F:]+)")
  if mac then known_clients[mac:lower()] = true end
end

local function clients_json(list)
  local current = {}
  local parts = {}
  for i, c in ipairs(list) do
    if i <= 15 then
      current[c.mac] = true
      if not client_first_seen[c.mac] then client_first_seen[c.mac] = os.time() end
      parts[#parts + 1] = string.format(
        '"%s":{"name":"%s","icon":0,"ip":"%s","type":"%s","guest":false,"wifi6":%s,"uptime":%d,"experience":%d}',
        c.mac, jesc(c.name), jesc(c.ip), c.type, c.wifi6 and "true" or "false", client_first_seen[c.mac], c.experience or 0
      )
    end
  end
  for mac in pairs(known_clients) do
    if not current[mac] then
      parts[#parts + 1] = string.format('"%s":null', mac)
      client_first_seen[mac] = nil
    end
  end
  known_clients = current
  local saved = {}
  for mac in pairs(current) do saved[#saved + 1] = mac end
  write_file(KNOWN_FILE, table.concat(saved, "\n") .. "\n")
  if #parts == 0 then return nil end
  return '"clients":{' .. table.concat(parts, ",") .. '}'
end

local function ipv4_of(dev)
  local out = run("ip -4 -o addr show dev " .. dev)
  return out:match("inet%s+([%d%.]+)/")
end

local function wan_device()
  local d = trim(run("ubus call network.interface.wan status | jsonfilter -e '@.l3_device'"))
  if d ~= "" then return d end
  return "wan"
end

local function ipv6_state(dev)
  local out = run("ip -6 -o addr show dev " .. dev .. " scope global")
  for line in out:gmatch("[^\n]+") do
    local a = line:match("inet6%s+([%x:]+)/")
    if a and not a:match("^[fF][cCdD]") and not a:match("^[fF][eE]") then
      return "active"
    end
  end
  local cfg = readfile("/etc/config/network") or ""
  if cfg:match("wan6") then return "enabled" end
  return "disabled"
end

while not device_exists(DEV) do
  if DEBUG then log("waiting for %s", DEV) end
  os.execute("sleep 2")
end

local stty_cmd = "/usr/sbin/alien-stty"
if run("test -x /usr/bin/stty && echo ok") == "ok\n" then stty_cmd = "/usr/bin/stty" end
os.execute(stty_cmd .. " -F " .. DEV .. " 115200 raw -echo -crtscts min 0 time 1 2>/dev/null")

local tty = io.open(DEV, "r+")
if not tty then
  log("cannot open %s", DEV)
  os.exit(1)
end

local seq = 1000
local function send(payload)
  seq = seq + 1
  local line = string.format('{"id":%d,%s}', seq, payload)
  local ok, werr = tty:write(line .. "\n")
  if not ok then return nil, "write failed: " .. tostring(werr) end
  tty:flush()
  if DEBUG then log("TX %s", line) end
  for _ = 1, 20 do
    local r = tty:read("*l")
    if r then
      if DEBUG then log("RX %s", r) end
      local rid = tonumber(r:match('"id"%s*:%s*(%d+)'))
      if rid == seq then
        if r:match('"status"%s*:%s*"error"') then return nil, r end
        if not r:match('"status"%s*:%s*"ok"') and not r:match('"version"') then
          return nil, r
        end
        return r
      end
      -- Handle unsolicited touch/status messages.
      handle_event(r)
    end
  end
  return nil, "timeout"
end

led_init()
led_saved = load_led_level() or 0
led_pending = nil
led_set_level(led_saved)
log("started on %s (LED level %d)", DEV, led_saved)

local ST_OUT = "/tmp/alien-speedtest.json"
local ST_RC = "/tmp/alien-speedtest.rc"
local speedtest_active = false
local speedtest_phase = nil
local speedtest_result = { rx = 0, tx = 0, ping = -1, name = "", loc = "" }

local function speedtest_remove()
  os.remove(ST_OUT)
  os.remove(ST_RC)
end

local function speedtest_launch(extra_args)
  speedtest_remove()
  os.execute("(speedtest-go --json " .. extra_args .. " > " .. ST_OUT .. " 2>/dev/null; echo $? > " .. ST_RC .. ") >/dev/null 2>&1 &")
end

local function speedtest_field(s, key)
  if not s then return nil end
  return s:match('"' .. key .. '"%s*:%s*"([^"]*)"') or s:match('"' .. key .. '"%s*:%s*([%-%d%.eE]+)')
end

local function speedtest_parse()
  local s = readfile(ST_OUT) or ""
  return {
    dl = tonumber(speedtest_field(s, "dl_speed") or "") or 0,
    ul = tonumber(speedtest_field(s, "ul_speed") or "") or 0,
    minlat = tonumber(speedtest_field(s, "min_latency") or "") or 0,
    id = speedtest_field(s, "id") or "",
    name = speedtest_field(s, "name") or "",
    sponsor = speedtest_field(s, "sponsor") or "",
    country = speedtest_field(s, "country") or "",
  }
end

speedtest_start = function()
  if speedtest_active then return end
  speedtest_active = true
  speedtest_phase = "download"
  speedtest_result = { rx = 0, tx = 0, ping = -1, name = "", loc = "" }
  speedtest_launch("--no-upload")
  log("speedtest started")
end

local function speedtest_tick(thr_rx, thr_tx)
  if not speedtest_active then return nil end
  local parts = {}
  local function add(k, v) parts[#parts + 1] = string.format('"%s":%s', k, v) end
  if speedtest_phase == "download" then
    local rc_txt = readfile(ST_RC)
    if rc_txt then
      local rc = tonumber(trim(rc_txt)) or 1
      local j = speedtest_parse()
      speedtest_remove()
      if rc ~= 0 or j.dl <= 0 then
        speedtest_active = false
        speedtest_phase = nil
        log("speedtest download failed (rc=%s)", tostring(rc))
        add("speedtest.status", '"failed"')
        return table.concat(parts, ",")
      end
      speedtest_result.rx = math.floor(j.dl * 8 + 0.5)
      speedtest_result.ping = math.floor(j.minlat / 1000000 + 0.5)
      speedtest_result.name = (j.sponsor ~= "" and j.sponsor) or j.name
      local loc = j.name
      if j.country ~= "" then
        loc = (loc ~= "" and (loc .. ", ") or "") .. j.country
      end
      speedtest_result.loc = loc
      speedtest_phase = "upload"
      speedtest_launch("--no-download" .. (j.id ~= "" and (" -s " .. j.id) or ""))
      add("speedtest.status", '"upload"')
      add("speedtest.result.rx", tostring(speedtest_result.rx))
      add("speedtest.rx", tostring(speedtest_result.rx))
      add("speedtest.tx", "0")
      add("speedtest.server.name", '"' .. jesc(speedtest_result.name) .. '"')
      add("speedtest.server.location", '"' .. jesc(speedtest_result.loc) .. '"')
      if speedtest_result.ping >= 0 then add("speedtest.ping", tostring(speedtest_result.ping)) end
    else
      add("speedtest.status", '"download"')
      add("speedtest.rx", tostring(thr_rx))
      add("speedtest.tx", "0")
      add("speedtest.result.rx", "0")
      add("speedtest.result.tx", "0")
    end
  elseif speedtest_phase == "upload" then
    local rc_txt = readfile(ST_RC)
    if rc_txt then
      local rc = tonumber(trim(rc_txt)) or 1
      local j = speedtest_parse()
      speedtest_remove()
      speedtest_active = false
      speedtest_phase = nil
      if rc ~= 0 or j.ul <= 0 then
        log("speedtest upload failed (rc=%s)", tostring(rc))
        add("speedtest.status", '"failed"')
        add("speedtest.result.rx", tostring(speedtest_result.rx))
        add("speedtest.result.tx", "0")
        return table.concat(parts, ",")
      end
      speedtest_result.tx = math.floor(j.ul * 8 + 0.5)
      log("speedtest done: rx=%d tx=%d", speedtest_result.rx, speedtest_result.tx)
      add("speedtest.status", '"done"')
      add("speedtest.result.rx", tostring(speedtest_result.rx))
      add("speedtest.result.tx", tostring(speedtest_result.tx))
      add("speedtest.rx", tostring(speedtest_result.rx))
      add("speedtest.tx", tostring(speedtest_result.tx))
      add("speedtest.server.name", '"' .. jesc(speedtest_result.name) .. '"')
      add("speedtest.server.location", '"' .. jesc(speedtest_result.loc) .. '"')
      if speedtest_result.ping >= 0 then add("speedtest.ping", tostring(speedtest_result.ping)) end
    else
      add("speedtest.status", '"upload"')
      add("speedtest.rx", tostring(speedtest_result.rx))
      add("speedtest.tx", tostring(thr_tx))
      add("speedtest.result.rx", tostring(speedtest_result.rx))
    end
  end
  if #parts == 0 then return nil end
  return table.concat(parts, ",")
end

speedtest_remove()

local exp_history = {}
local function update_experience_history(v)
  if #exp_history < 12 then
    while #exp_history < 12 do exp_history[#exp_history + 1] = v end
  else
    table.remove(exp_history, 1)
    exp_history[#exp_history + 1] = v
  end
end

local iter = 0
local fw_ver = fw_version()
local night_screen = nil
local wdev = nil
local prev_cpu_total, prev_cpu_idle = nil, nil
local prev_rx, prev_tx, prev_t = nil, nil, nil
local last_clock = 0

while true do
  iter = iter + 1
  if not wdev or iter % 30 == 1 then
    wdev = wan_device()
  end

  local up = math.floor(uptime())
  local rx, tx = net_counters(wdev)
  local tnow = uptime()
  local elapsed = prev_t and (tnow - prev_t) or 0
  local thr_tx, thr_rx = 0, 0
  if prev_rx and elapsed > 0.05 then
    thr_rx = math.floor(math.max(0, rx - prev_rx) * 8 / elapsed + 0.5)
    thr_tx = math.floor(math.max(0, tx - prev_tx) * 8 / elapsed + 0.5)
  end
  prev_rx, prev_tx, prev_t = rx, tx, tnow

  local ct, ci = cpu_sample()
  local cpu = 0
  if prev_cpu_total and ct > prev_cpu_total then
    local dt = ct - prev_cpu_total
    local di = ci - prev_cpu_idle
    if dt > 0 then
      cpu = math.floor(math.max(0, math.min(100, (dt - di) * 100 / dt)) + 0.5)
    end
  end
  prev_cpu_total, prev_cpu_idle = ct, ci

  local now = os.time()
  if last_clock == 0 or now - last_clock >= 60 then
    local local_now = now + utc_offset()
    local r, e = send(string.format('"system":{"set.clock":%d}', local_now))
    if not r then
      log("LCM clock update failed: %s", tostring(e))
      os.exit(1)
    end
    last_clock = now
  end

  local lan_ip = ipv4_of("br-lan") or "-"
  local wan_ip = ipv4_of(wdev) or ipv4_of("wan") or "-"
  local ipv6 = ipv6_state(wdev)
  local notification = (wan_ip == "-" or wan_ip == "") and "ip" or ""
  local eth = ethernet_clients()
  local client_list, wifi = collect_clients()
  local exp_sum, exp_n = 0, 0
  for _, c in ipairs(client_list) do
    if c.type == "wireless" then
      exp_sum = exp_sum + (c.experience or 0)
      exp_n = exp_n + 1
    end
  end
  local experience = 100
  if exp_n > 0 then experience = math.floor(exp_sum / exp_n + 0.5) end
  update_experience_history(experience)

  local night = night_screen_active()
  if night ~= night_screen then
    if night then
      log("night mode: screen off (%s to %s)", night_start, night_end)
    else
      log("night mode: screen on")
    end
    night_screen = night
  end
  local ui_body = string.format(
    '"state":"ready",' ..
    '"notification":"%s",' ..
    '"speedtest":true,' ..
    '"timeFormat":"24h",' ..
    '"brightness":%d,' ..
    '"nightMode":%s,' ..
    '"version":"%s",' ..
    '"temperature.unit":"%s",' ..
    '"uptime":%d,' ..
    '"throughput.tx":%d,' ..
    '"throughput.rx":%d,' ..
    '"clients.ethernet":%d,' ..
    '"clients.wireless":%d,' ..
    '"ip.lan":"%s",' ..
    '"ip.wan":"%s",' ..
    '"ipv6":"%s",' ..
    '"usage.cpu":%d,' ..
    '"usage.ram":%d,' ..
    '"experience":%d,' ..
    '"experience.history":[%s],' ..
    '"fan.rpm":%d',
    notification, night and 0 or day_brightness, night and "true" or "false", jesc(fw_ver), temp_unit, up, thr_tx, thr_rx, eth, wifi, lan_ip, wan_ip, ipv6, cpu, ram_usage(), experience,
    table.concat(exp_history, ","), fan_rpm()
  )
  local clients_part = clients_json(client_list)
  if clients_part then ui_body = ui_body .. "," .. clients_part end
  local st_part = speedtest_tick(thr_rx, thr_tx)
  if st_part then ui_body = ui_body .. "," .. st_part end
  local ui = '"ui":{' .. ui_body .. '}'

  local r, e = send(ui)
  if not r then
    log("LCM UI update failed: %s", tostring(e))
    os.exit(1)
  end

  local wait_start = uptime()
  while uptime() - wait_start < INTERVAL do
    local r = tty:read("*l")
    if r then
      if DEBUG then log("RX %s", r) end
      handle_event(r)
    end
  end

  if (led_pending and led_pending ~= led_saved) or brightness_pending then
    local new_led = led_pending or led_saved
    if save_settings(new_led) then
      led_saved = new_led
      brightness_pending = false
    end
    led_pending = nil
  end
end
