package main

// Post-install operations: extras, time zone, screen unit and Wi-Fi.
// Ported from alien_installer/engine.py.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

func containsStr(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func copySetup(setup map[string]any) map[string]any {
	out := make(map[string]any, len(setup))
	for k, v := range setup {
		out[k] = v
	}
	return out
}

func (e *InstallerEngine) appliedItems(selected []string, setup map[string]any) []string {
	items := []string{}
	parts := []string{}
	removed := []string{}
	for _, o := range e.extraOptions() {
		id := mapStr(o, "id")
		label := mapStr(o, "label")
		switch mapStr(o, "status") {
		case "installable":
			if containsStr(selected, id) {
				parts = append(parts, label)
			}
		case "included":
			if !containsStr(selected, id) && len(stringSlice(o["removable"])) > 0 {
				removed = append(removed, label)
			}
		}
	}
	if len(parts) > 0 {
		items = append(items, "Extras: "+strings.Join(parts, ", "))
	}
	if len(removed) > 0 {
		items = append(items, "Removed from image: "+strings.Join(removed, ", "))
	}
	if containsStr(selected, "screen") {
		unit := mapStr(setup, "temp_unit")
		if unit == "" {
			unit = "c"
		}
		if unit == "f" {
			items = append(items, "Screen temperature unit: Fahrenheit")
		} else {
			items = append(items, "Screen temperature unit: Celsius")
		}
		dayBrightness := 100
		if v, ok := intFromAny(setup["day_brightness"]); ok && v >= 0 && v <= 100 {
			dayBrightness = v
		}
		items = append(items, fmt.Sprintf("Screen brightness outside night: %d%%", dayBrightness))
		if truthy(setup["night_mode"]) {
			ns := mapStr(setup, "night_start")
			if ns == "" {
				ns = "23:00"
			}
			ne := mapStr(setup, "night_end")
			if ne == "" {
				ne = "07:00"
			}
			items = append(items, fmt.Sprintf("Screen off at night: %s to %s (router time)", ns, ne))
		}
	}
	if tz := mapStr(setup, "timezone"); tz != "" {
		items = append(items, "Time zone: "+tz)
	}
	items = append(items, "Root password: set")
	if truthy(setup["wifi_enable"]) {
		security := mapStr(setup, "wifi_security")
		if security == "" {
			security = "sae-mixed"
		}
		if mapStr(setup, "wifi_band_mode") == "separate" {
			items = append(items, fmt.Sprintf(
				"Wi-Fi: %s (2.4 GHz) and %s (5 GHz), %s",
				mapStr(setup, "wifi_ssid_24g"), mapStr(setup, "wifi_ssid_5g"), security,
			))
		} else {
			items = append(items, fmt.Sprintf("Wi-Fi: %s (2.4 + 5 GHz), %s", mapStr(setup, "wifi_ssid"), security))
		}
		if c := mapStr(setup, "wifi_country"); c != "" {
			items = append(items, "Wi-Fi country: "+c)
		}
	} else {
		items = append(items, "Wi-Fi: not configured")
	}
	return items
}

func (e *InstallerEngine) postInstall(payload map[string]any) error {
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	if e.mode != "install" || !truthy(e.installState["completed"]) {
		e.mu.Unlock()
		return ierr("Finish the OpenWrt install first")
	}
	rawHost := mapStr(payload, "host")
	if rawHost == "" {
		rawHost = "192.168.1.1"
	}
	host, err := checkIPv4(rawHost, "router")
	if err != nil {
		e.mu.Unlock()
		return err
	}
	password := mapStr(payload, "password")
	if password == "" {
		password = mapStr(e.setup, "root_password")
	}
	if !e.demo && password == "" {
		e.mu.Unlock()
		return ierr("Enter the OpenWrt root password")
	}
	selectedSrc := append([]string{}, e.extrasSel...)
	if v, ok := payload["selected"]; ok && truthy(v) {
		selectedSrc = stringSlice(v)
	}
	valid := map[string]bool{}
	for _, o := range e.extraOptions() {
		status := mapStr(o, "status")
		if status == "installable" || status == "included" {
			valid[mapStr(o, "id")] = true
		}
	}
	selected := []string{}
	for _, x := range selectedSrc {
		if valid[x] {
			selected = append(selected, x)
		}
	}
	setup := copySetup(e.setup)
	e.finish["post_error"] = nil
	e.finish["applied"] = []string{}
	e.mu.Unlock()
	if e.demo {
		return e.startTask("post-install", func() error {
			e.demoPostInstall(selected, setup)
			return nil
		})
	}
	return e.startTask("post-install", func() error {
		return e.realPostInstall(host, password, selected, setup)
	})
}

func (e *InstallerEngine) autoPostInstall() error {
	e.mu.Lock()
	if !truthy(e.setup["saved"]) {
		e.mu.Unlock()
		return ierr("No settings were saved. Go back to Settings and save them.")
	}
	valid := map[string]bool{}
	for _, o := range e.extraOptions() {
		status := mapStr(o, "status")
		if status == "installable" || status == "included" {
			valid[mapStr(o, "id")] = true
		}
	}
	selected := []string{}
	for _, x := range e.extrasSel {
		if valid[x] {
			selected = append(selected, x)
		}
	}
	setup := copySetup(e.setup)
	password := mapStr(setup, "root_password")
	e.finish["post_error"] = nil
	e.finish["applied"] = []string{}
	if e.task != nil {
		e.task["phase"] = "post-install"
		e.task["message"] = "Configuring OpenWrt after the reboot: extras, Wi-Fi, time zone and screen."
	}
	demo := e.demo
	e.mu.Unlock()
	if demo {
		time.Sleep(800 * time.Millisecond)
		e.demoPostInstall(selected, setup)
		return nil
	}
	if password == "" {
		return ierr("No root password saved. Go back to Settings and enter one.")
	}
	e.log("info", "Installing extras and applying the saved settings after the reboot")
	if err := e.realPostInstall("192.168.1.1", password, selected, setup); err != nil {
		e.mu.Lock()
		e.finish["post_error"] = errorMessage(err)
		e.mu.Unlock()
		return err
	}
	return nil
}

func (e *InstallerEngine) demoPostInstall(selected []string, setup map[string]any) {
	installed := []string{}
	for _, o := range e.extraOptions() {
		id := mapStr(o, "id")
		switch mapStr(o, "status") {
		case "installable":
			if containsStr(selected, id) {
				e.log("info", fmt.Sprintf("Installing extra '%s' (simulated)", id))
				time.Sleep(500 * time.Millisecond)
				installed = append(installed, id)
			}
		case "included":
			if !containsStr(selected, id) && len(stringSlice(o["removable"])) > 0 {
				e.log("info", fmt.Sprintf("Removing extra '%s' (simulated)", id))
				time.Sleep(300 * time.Millisecond)
			}
		}
	}
	e.mu.Lock()
	e.finish["post_installed"] = installed
	e.finish["applied"] = e.appliedItems(selected, setup)
	e.mu.Unlock()
	e.log("ok", "Selected extras and settings applied (simulated)")
}

func isAuthFailure(detail string) bool {
	low := strings.ToLower(detail)
	return strings.Contains(low, "unable to authenticate") ||
		strings.Contains(low, "authentication") ||
		strings.Contains(low, "no supported methods remain")
}

func (e *InstallerEngine) connectPostInstall(host, password string) (*routerSSH, error) {
	ssh, detail := trySSHLogin(host, password, []string{"root"}, 6*time.Second)
	if ssh != nil {
		return ssh, nil
	}
	e.log("info", "SSH login with the entered password failed. Checking LuCI for an empty root password")
	changed, err := luciSetPassword(host, "root", password, 80, 8*time.Second)
	if err != nil {
		e.log("info", fmt.Sprintf("LuCI password setup was not available: %v", err))
	} else if changed {
		e.log("ok", "Root password set through LuCI")
		detail = ""
	}
	deadline := time.Now().Add(300 * time.Second)
	waited := 0
	for time.Now().Before(deadline) {
		time.Sleep(5 * time.Second)
		waited += 5
		ssh, detail = trySSHLogin(host, password, []string{"root"}, 10*time.Second)
		if ssh != nil {
			return ssh, nil
		}
		if detail != "" && isAuthFailure(detail) {
			break
		}
		if waited%30 == 0 {
			e.log("info", fmt.Sprintf("Waiting for SSH on %s (%d s)", host, waited))
		}
	}
	detailOr := detail
	if detailOr == "" {
		detailOr = "no answer on port 22"
	}
	return nil, ierrf("SSH root login failed on the router. Check the OpenWrt root password. Detail: %s", detailOr)
}

func (e *InstallerEngine) applyTimezone(ssh *routerSSH, zonename string) error {
	_, out, _, _ := ssh.run("cat /usr/share/ucode/luci/zoneinfo.uc 2>/dev/null || true", 15*time.Second)
	re := regexp.MustCompile(`'` + regexp.QuoteMeta(zonename) + `'\s*:\s*'([^']+)'`)
	match := re.FindStringSubmatch(out)
	if match == nil {
		return ierrf("Time zone '%s' was not found on the router. Choose another zone.", zonename)
	}
	posixTZ := match[1]
	script := "uci set " + shQuote("system.@system[0].timezone="+posixTZ) + "; " +
		"uci set " + shQuote("system.@system[0].zonename="+zonename) + "; " +
		"uci commit system; /etc/init.d/system reload"
	if _, err := runChecked(ssh, script, "Set router time zone", 120*time.Second); err != nil {
		return err
	}
	e.log("ok", fmt.Sprintf("Router time zone set to %s (%s)", zonename, posixTZ))
	return nil
}

func (e *InstallerEngine) applyScreenSettings(ssh *routerSSH, setup map[string]any) error {
	_, existing, _, _ := ssh.run("cat /etc/config/alien-screen 2>/dev/null || true", 10*time.Second)
	led := "0"
	if match := ledRe.FindStringSubmatch(existing); match != nil {
		led = match[1]
	}
	tempUnit := mapStr(setup, "temp_unit")
	if tempUnit == "" {
		tempUnit = "c"
	}
	dayBrightness := 100
	if v, ok := intFromAny(setup["day_brightness"]); ok && v >= 0 && v <= 100 {
		dayBrightness = v
	}
	nightMode := "0"
	if truthy(setup["night_mode"]) {
		nightMode = "1"
	}
	nightStart := mapStr(setup, "night_start")
	if nightStart == "" {
		nightStart = "23:00"
	}
	nightEnd := mapStr(setup, "night_end")
	if nightEnd == "" {
		nightEnd = "07:00"
	}
	content := "config alien-screen 'settings'\n" +
		"\toption led '" + led + "'\n" +
		"\toption day_brightness '" + fmt.Sprintf("%d", dayBrightness) + "'\n" +
		"\toption temp_unit '" + tempUnit + "'\n" +
		"\toption night_mode '" + nightMode + "'\n" +
		"\toption night_start '" + nightStart + "'\n" +
		"\toption night_end '" + nightEnd + "'\n"
	if err := ssh.uploadBytes([]byte(content), "/tmp/alien-screen.conf", 30*time.Second); err != nil {
		return err
	}
	script := `mkdir -p /etc/config && mv /tmp/alien-screen.conf /etc/config/alien-screen && ` +
		`/etc/init.d/alien-screen enable && /etc/init.d/alien-screen restart && sleep 2 && ` +
		`ubus call service list '{"name":"alien-screen"}' | grep -q '"running": true'`
	if _, err := runChecked(ssh, script, "Apply screen settings", 60*time.Second); err != nil {
		return err
	}
	msg := fmt.Sprintf("Screen temperature unit set to %s; brightness outside night %d%%", strings.ToUpper(tempUnit), dayBrightness)
	if nightMode == "1" {
		msg += "; screen off at night " + nightStart + " to " + nightEnd
	}
	e.log("ok", msg)
	return nil
}

var wifiProfiles = map[string][2]string{
	"sae-mixed": {"sae-mixed", "1"},
	"sae":       {"sae", "2"},
	"psk2":      {"psk2", "0"},
}

func (e *InstallerEngine) applyWifi(ssh *routerSSH, setup map[string]any) error {
	if !truthy(setup["wifi_enable"]) {
		e.log("info", "Wi-Fi setup skipped; access points stay off")
		return nil
	}
	bandMode := mapStr(setup, "wifi_band_mode")
	if bandMode == "" {
		bandMode = "combined"
	}
	var ssid5, ssid24 string
	if bandMode == "combined" {
		ssid5 = mapStr(setup, "wifi_ssid")
		ssid24 = ssid5
	} else {
		ssid5 = mapStr(setup, "wifi_ssid_5g")
		ssid24 = mapStr(setup, "wifi_ssid_24g")
	}
	security := mapStr(setup, "wifi_security")
	if security == "" {
		security = "sae-mixed"
	}
	profile, ok := wifiProfiles[security]
	if !ok {
		return ierr("Choose a supported Wi-Fi security mode")
	}
	encryption, pmf := profile[0], profile[1]
	key := mapStr(setup, "wifi_key")
	country := mapStr(setup, "wifi_country")
	args := []string{}
	setOpt := func(config, option, value string) {
		args = append(args, "uci set "+shQuote(fmt.Sprintf("wireless.%s.%s=%s", config, option, value)))
	}
	radios := []struct {
		radio string
		ssid  string
	}{{"default_radio1", ssid5}, {"default_radio2", ssid24}}
	for _, r := range radios {
		setOpt(r.radio, "ssid", r.ssid)
		setOpt(r.radio, "encryption", encryption)
		setOpt(r.radio, "key", key)
		setOpt(r.radio, "ieee80211w", pmf)
		setOpt(r.radio, "disabled", "0")
		if country != "" {
			setOpt(strings.Replace(r.radio, "default_", "", 1), "country", country)
		}
	}
	setOpt("default_radio0", "disabled", "1")
	script := strings.Join(args, "; ") + "; uci commit wireless; wifi reload; sleep 6; iw dev"
	e.log("info", "Applying Wi-Fi settings to the 5 GHz and 2.4 GHz radios")
	rc, out, errText, err := ssh.run(script, 90*time.Second)
	if err != nil {
		return err
	}
	if rc != 0 {
		raw := errText
		if strings.TrimSpace(raw) == "" {
			raw = out
		}
		detail := lastNonEmptyLine(raw)
		if detail == "" {
			detail = fmt.Sprint(rc)
		}
		return ierr("Wi-Fi configuration failed: " + detail)
	}
	expected := []string{ssid5}
	if ssid24 != ssid5 {
		expected = append(expected, ssid24)
	}
	missingFor := func(text string) []string {
		missing := []string{}
		for _, s := range expected {
			if !strings.Contains(text, "ssid "+s) {
				missing = append(missing, s)
			}
		}
		return missing
	}
	missing := missingFor(out)
	if len(missing) > 0 {
		_, out, _, err = ssh.run("sleep 6; iw dev", 30*time.Second)
		if err != nil {
			return err
		}
		missing = missingFor(out)
	}
	if len(missing) > 0 {
		return ierr("The Wi-Fi access points did not start for: " + strings.Join(missing, ", ") +
			". Check the Wi-Fi settings in LuCI.")
	}
	if bandMode == "combined" {
		e.log("ok", fmt.Sprintf("Wi-Fi configured: '%s' on 2.4 and 5 GHz (%s)", ssid5, security))
	} else {
		e.log("ok", fmt.Sprintf("Wi-Fi configured: '%s' (2.4 GHz) and '%s' (5 GHz) (%s)", ssid24, ssid5, security))
	}
	return nil
}

func (e *InstallerEngine) realPostInstall(host, password string, selected []string, setup map[string]any) error {
	if setup == nil {
		e.mu.RLock()
		setup = copySetup(e.setup)
		e.mu.RUnlock()
	}
	ssh, err := e.connectPostInstall(host, password)
	if err != nil {
		return err
	}
	defer ssh.close()
	installed := []string{}
	info, err := inspectSSH(ssh)
	if err != nil {
		return err
	}
	if mapStr(info, "platform") != "openwrt" {
		return ierr("The router at this address is not running OpenWrt")
	}
	options := map[string]map[string]any{}
	for _, o := range e.extraOptions() {
		options[mapStr(o, "id")] = o
	}
	feedIDs := map[string]bool{
		"luci": true, "adblock": true, "usteer": true, "screen": true,
		"https_dns": true, "ddns": true, "upnp": true,
	}
	needsFeed := false
	for _, eid := range selected {
		option := options[eid]
		if option != nil && len(stringSlice(option["missing"])) > 0 && feedIDs[eid] {
			needsFeed = true
			break
		}
	}
	if needsFeed {
		e.log("info", "Checking package feeds")
		_, out, _, _ := ssh.run("cat /etc/apk/repositories.d/distfeeds.list 2>/dev/null || true", 30*time.Second)
		added := false
		for _, path := range []string{"luci/packages.adb", "packages/packages.adb"} {
			if !strings.Contains(out, path) {
				added = true
			}
		}
		if added {
			base := "https://downloads.openwrt.org/snapshots/packages/aarch64_cortex-a53"
			script := "mkdir -p /etc/apk/repositories.d; " +
				"f=/etc/apk/repositories.d/customfeeds.list; " +
				"grep -q 'aarch64_cortex-a53/luci/packages.adb' $f 2>/dev/null || " +
				"echo '" + base + "/luci/packages.adb' >> $f; " +
				"grep -q 'aarch64_cortex-a53/packages/packages.adb' $f 2>/dev/null || " +
				"echo '" + base + "/packages/packages.adb' >> $f"
			if _, err := runChecked(ssh, script, "Add package feeds", 120*time.Second); err != nil {
				return err
			}
		}
		if _, err := runChecked(ssh, "apk update", "Update package lists", 180*time.Second); err != nil {
			return err
		}
	}
	for _, eid := range selected {
		option := options[eid]
		if option == nil {
			continue
		}
		missing := stringSlice(option["missing"])
		if len(missing) == 0 {
			continue
		}
		label := mapStr(option, "label")
		e.log("info", "Installing extra: "+label)
		switch eid {
		case "luci":
			pkgsList := []string{}
			if containsStr(missing, "luci") {
				pkgsList = append(pkgsList, "luci")
			}
			for _, p := range missing {
				if p != "luci" {
					pkgsList = append(pkgsList, p)
				}
			}
			if _, err := runChecked(ssh, "apk add "+strings.Join(pkgsList, " "), "Install LuCI", 240*time.Second); err != nil {
				return err
			}
		case "adblock":
			if _, err := runChecked(ssh, "apk add adblock luci-app-adblock", "Install adblock", 240*time.Second); err != nil {
				return err
			}
		case "usteer":
			_, _, _, _ = ssh.run("apk del wpad-basic-mbedtls 2>/dev/null || true", 120*time.Second)
			if _, err := runChecked(ssh, "apk add wpad-mbedtls usteer luci-app-usteer", "Install usteer", 240*time.Second); err != nil {
				return err
			}
		case "screen":
			if err := e.installCommunityExtras(ssh); err != nil {
				return err
			}
		case "sqm":
			e.log("warn", "SQM kernel modules are not in this image. Skipping SQM.")
			continue
		default:
			if _, err := runChecked(ssh, "apk add "+strings.Join(missing, " "), "Install "+label, 240*time.Second); err != nil {
				return err
			}
		}
		installed = append(installed, eid)
		e.log("ok", "Installed: "+label)
	}
	removed := []string{}
	for _, option := range e.extraOptions() {
		eid := mapStr(option, "id")
		if mapStr(option, "status") != "included" || containsStr(selected, eid) {
			continue
		}
		removable := stringSlice(option["removable"])
		if len(removable) == 0 {
			continue
		}
		label := mapStr(option, "label")
		e.log("info", "Removing extra: "+label)
		if _, err := runChecked(ssh, "apk del "+strings.Join(removable, " "), "Remove "+label, 240*time.Second); err != nil {
			return err
		}
		removed = append(removed, eid)
		e.log("ok", "Removed: "+label)
	}
	if tz := mapStr(setup, "timezone"); tz != "" {
		if err := e.applyTimezone(ssh, tz); err != nil {
			return err
		}
	}
	if containsStr(selected, "screen") {
		if err := e.applyScreenSettings(ssh, setup); err != nil {
			return err
		}
	}
	if err := e.applyWifi(ssh, setup); err != nil {
		return err
	}
	if len(installed) > 0 || len(removed) > 0 {
		_, _, _, _ = ssh.run("sync", 20*time.Second)
	}
	e.mu.Lock()
	e.finish["post_installed"] = installed
	e.finish["applied"] = e.appliedItems(selected, setup)
	e.finish["post_error"] = nil
	e.mu.Unlock()
	e.log("ok", "Post-install extras and settings finished")
	return nil
}

func (e *InstallerEngine) downloadReleaseAsset(name, expectedSHA, dest string) (string, error) {
	rel := e.manifest.ExtrasRelease
	url := rel.URL + "/" + name
	target := filepath.Join(dest, name)
	e.log("info", "Downloading "+name)
	client := &http.Client{Timeout: 45 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return "", ierrf("Download failed for %s: %v", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", ierrf("Download failed for %s: HTTP %d", name, resp.StatusCode)
	}
	out, err := os.Create(target)
	if err != nil {
		return "", ierrf("Download failed for %s: %v", name, err)
	}
	_, copyErr := io.Copy(out, resp.Body)
	closeErr := out.Close()
	if copyErr != nil {
		return "", ierrf("Download failed for %s: %v", name, copyErr)
	}
	if closeErr != nil {
		return "", ierrf("Download failed for %s: %v", name, closeErr)
	}
	digest, err := sha256File(target)
	if err != nil || digest != expectedSHA {
		return "", ierrf("Hash mismatch for downloaded %s", name)
	}
	return target, nil
}

func (e *InstallerEngine) installCommunityExtras(ssh *routerSSH) error {
	rel := e.manifest.ExtrasRelease
	tmp := filepath.Join(e.tempDir, "extras")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return ierr(errorMessage(err))
	}
	names := make([]string, 0, len(rel.Assets))
	for name := range rel.Assets {
		names = append(names, name)
	}
	sort.Strings(names)
	assets := make([]string, 0, len(names))
	for _, name := range names {
		asset, err := e.downloadReleaseAsset(name, rel.Assets[name], tmp)
		if err != nil {
			return err
		}
		assets = append(assets, asset)
	}
	// Also fetch and verify the release checksum list.
	sumsPath := filepath.Join(tmp, rel.SHA256Sums)
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(rel.URL + "/" + rel.SHA256Sums)
	if err != nil {
		return ierrf("Download failed for sha256sums: %v", err)
	}
	sumsBody, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil {
		return ierrf("Download failed for sha256sums: %v", readErr)
	}
	if resp.StatusCode >= 400 {
		return ierrf("Download failed for sha256sums: HTTP %d", resp.StatusCode)
	}
	if err := os.WriteFile(sumsPath, sumsBody, 0o600); err != nil {
		return ierrf("Download failed for sha256sums: %v", err)
	}
	sums := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(string(sumsBody), "\r\n", "\n"), "\n") {
		parts := strings.Fields(strings.ReplaceAll(line, "*", " "))
		if len(parts) == 2 {
			sums[parts[1]] = parts[0]
		}
	}
	for _, name := range names {
		if sums[name] != rel.Assets[name] {
			return ierrf("sha256sums entry mismatch for %s", name)
		}
	}
	remoteDir := "/tmp/alien-extras"
	if _, err := runChecked(ssh, "mkdir -p "+remoteDir, "Create temp extras folder", 120*time.Second); err != nil {
		return err
	}
	for _, asset := range assets {
		data, err := os.ReadFile(asset)
		if err != nil {
			return ierr(errorMessage(err))
		}
		if err := ssh.uploadBytes(data, remoteDir+"/"+filepath.Base(asset), 120*time.Second); err != nil {
			return err
		}
	}
	if _, err := runChecked(ssh, "apk update 2>/dev/null || true", "Update package lists", 180*time.Second); err != nil {
		return err
	}
	if _, err := runChecked(ssh, "apk add lua speedtest-go", "Install Lua and speedtest-go", 240*time.Second); err != nil {
		return err
	}
	if _, err := runChecked(ssh, "apk add --allow-untrusted --force-overwrite "+remoteDir+"/*.apk", "Install community extras", 240*time.Second); err != nil {
		return err
	}
	script := `/etc/init.d/alien-screen enable; /etc/init.d/alien-screen restart; ` +
		`/etc/init.d/alien-fan enable; /etc/init.d/alien-fan start || true; ` +
		`sleep 2; ` +
		`ubus call service list '{"name":"alien-screen"}' | grep -q '"running": true'`
	if _, err := runChecked(ssh, script, "Start alien-screen service", 60*time.Second); err != nil {
		return err
	}
	e.log("ok", "alien-screen is running")
	return nil
}
