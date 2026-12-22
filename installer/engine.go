package main

// State machine and router operations for AlienWRT Installer.
// Ported from alien_installer/engine.py.

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const appVersion = "0.1.0-preview"

var (
	timezoneRe = regexp.MustCompile(`^[A-Za-z0-9_+\-]+(?:/[A-Za-z0-9_+\-]+)*$`)
	countryRe  = regexp.MustCompile(`^[A-Z]{2}$`)
	clockRe    = regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`)
	ledRe      = regexp.MustCompile(`option\s+led\s+['"]?(\d+)`)
)

type InstallerEngine struct {
	mu        sync.RWMutex
	manifest  *Manifest
	demo      bool
	logs      []map[string]any
	busy      bool
	task      map[string]any
	errMsg    any
	mode      string
	modeChose bool
	host      string
	pcIP      string
	password  string
	tempDir   string

	hostNetwork  map[string]any
	connection   map[string]any
	rootState    map[string]any
	backupState  map[string]any
	imageState   map[string]any
	extrasSel    []string
	extrasSaved  bool
	setup        map[string]any
	installState map[string]any
	restoreState map[string]any
	finish       map[string]any
}

func defaultSetup() map[string]any {
	return map[string]any{
		"saved":          false,
		"temp_unit":      "c",
		"day_brightness": 100,
		"night_mode":     false,
		"night_start":    "23:00",
		"night_end":      "07:00",
		"timezone":       "",
		"root_password":  "",
		"wifi_enable":    true,
		"wifi_band_mode": "combined",
		"wifi_ssid":      "",
		"wifi_ssid_5g":   "",
		"wifi_ssid_24g":  "",
		"wifi_security":  "sae-mixed",
		"wifi_key":       "",
		"wifi_country":   "",
	}
}

func emptyConnection(host, pcIP string) map[string]any {
	return map[string]any{
		"checked":     false,
		"connected":   false,
		"host":        host,
		"pc_ip":       pcIP,
		"platform":    nil,
		"model":       nil,
		"firmware":    nil,
		"distro":      nil,
		"ssh_ready":   false,
		"is_root":     false,
		"ssh_user":    nil,
		"volumes":     []map[string]any{},
		"ubi":         map[string]any{},
		"tmp_free_kb": nil,
		"error":       nil,
		"compatible":  false,
		"warnings":    []string{},
	}
}

func defaultInstallState() map[string]any {
	return map[string]any{
		"started":        false,
		"completed":      false,
		"rebooted":       false,
		"failed":         false,
		"message":        nil,
		"target_host":    nil,
		"verified":       nil,
		"verify_message": nil,
	}
}

func defaultRestoreState() map[string]any {
	return map[string]any{
		"started":        false,
		"completed":      false,
		"message":        nil,
		"verified":       nil,
		"verify_message": nil,
	}
}

func defaultFinish() map[string]any {
	return map[string]any{
		"post_installed": []string{},
		"applied":        []string{},
		"post_error":     nil,
	}
}

func newEngine(manifest *Manifest, demo bool, imagePath string) (*InstallerEngine, error) {
	tempDir, err := os.MkdirTemp("", "alien-installer-")
	if err != nil {
		return nil, err
	}
	e := &InstallerEngine{
		manifest:     manifest,
		demo:         demo,
		logs:         []map[string]any{},
		mode:         "install",
		host:         "192.168.170.1",
		pcIP:         "",
		tempDir:      tempDir,
		hostNetwork:  detectHostNetwork(),
		connection:   emptyConnection("192.168.170.1", ""),
		rootState:    map[string]any{"done": false, "method": nil},
		backupState:  map[string]any{"done": false, "path": nil, "files": []map[string]any{}, "simulated": false},
		imageState:   map[string]any{"ready": false, "source": nil, "error": nil},
		extrasSaved:  false,
		setup:        defaultSetup(),
		installState: defaultInstallState(),
		restoreState: defaultRestoreState(),
		finish:       defaultFinish(),
	}
	e.extrasSel = e.defaultExtras()
	if demo {
		e.log("info", "Demo mode: every action is simulated and no router is contacted.")
		e.setDemoImage()
	} else {
		e.log("info", "AlienWRT Installer preview ready. No router has been contacted.")
		if err := e.loadInitialImage(imagePath); err != nil {
			return nil, err
		}
	}
	return e, nil
}

func (e *InstallerEngine) loadInitialImage(imagePath string) error {
	candidate := findDefaultImage(e.manifest, imagePath)
	if candidate == "" {
		return nil
	}
	source := "Bundled image"
	if imagePath != "" {
		source = "Local build"
	}
	return e.setImageFile(candidate, source, true)
}

func (e *InstallerEngine) log(level, text string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cleaned := text
	if e.password != "" {
		cleaned = strings.ReplaceAll(cleaned, e.password, "***")
	}
	entry := map[string]any{
		"time":  time.Now().Format("15:04:05"),
		"level": level,
		"text":  cleaned,
	}
	if len(e.logs) >= 800 {
		e.logs = e.logs[1:]
	}
	e.logs = append(e.logs, entry)
}

func (e *InstallerEngine) setDemoImage() {
	rel := e.manifest.Release
	e.imageState = map[string]any{
		"ready":    true,
		"source":   "Demo image",
		"filename": rel.Asset,
		"sha256":   rel.SHA256,
		"size":     rel.Size,
		"members":  rel.Members,
		"release": map[string]any{
			"name": rel.Name, "version": rel.Version,
			"kernel": rel.Kernel, "notes": rel.Notes,
		},
		"error": nil,
	}
}

func (e *InstallerEngine) extraOptions() []map[string]any {
	options := []map[string]any{}
	for _, entry := range e.manifest.Extras {
		inImage := map[string]bool{}
		for _, p := range entry.InImage {
			inImage[p] = true
		}
		missing := []string{}
		for _, p := range entry.Packages {
			if !inImage[p] {
				missing = append(missing, p)
			}
		}
		hasKmod := false
		for _, p := range missing {
			if strings.HasPrefix(p, "kmod-") {
				hasKmod = true
				break
			}
		}
		installableDefault := true
		if entry.Installable != nil {
			installableDefault = *entry.Installable
		}
		installable := installableDefault && !hasKmod
		status := "installable"
		if len(missing) == 0 {
			status = "included"
		} else if !installable {
			status = "needs-image"
		}
		removable := entry.Removable
		if removable == nil {
			removable = []string{}
		}
		options = append(options, map[string]any{
			"id":          entry.ID,
			"label":       entry.Label,
			"description": entry.Description,
			"missing":     missing,
			"removable":   removable,
			"status":      status,
			"default":     entry.Default,
			"installable": installable,
		})
	}
	return options
}

func (e *InstallerEngine) defaultExtras() []string {
	out := []string{}
	for _, o := range e.extraOptions() {
		status := mapStr(o, "status")
		if status == "included" || (status == "installable" && truthy(o["default"])) {
			out = append(out, mapStr(o, "id"))
		}
	}
	return out
}

func (e *InstallerEngine) stepsLocked() []map[string]string {
	conn := e.connection
	type stepDef struct {
		id, label string
		done      bool
		unlocked  bool
	}
	defs := []stepDef{}
	if e.mode == "install" {
		connectOK := truthy(conn["checked"]) && truthy(conn["connected"]) && truthy(conn["compatible"])
		rootOK := truthy(conn["is_root"]) && truthy(e.rootState["done"])
		prepareOK := truthy(e.backupState["done"]) && truthy(e.imageState["ready"])
		extrasOK := e.extrasSaved
		setupOK := truthy(e.setup["saved"])
		installOK := truthy(e.installState["completed"])
		defs = []stepDef{
			{"overview", "Start", e.modeChose, true},
			{"connect", "Connect", connectOK, e.modeChose},
			{"root", "Root access", rootOK, connectOK},
			{"prepare", "Backup and image", prepareOK, rootOK},
			{"extras", "Extras", extrasOK, prepareOK},
			{"setup", "Settings", setupOK, prepareOK && extrasOK},
			{"install", "Install", installOK, prepareOK && extrasOK && setupOK},
			{"finish", "Finish", false, installOK},
		}
	} else {
		connectOK := truthy(conn["checked"]) && truthy(conn["connected"]) && truthy(conn["compatible"]) &&
			mapStr(conn, "platform") == "openwrt" && truthy(conn["is_root"])
		restoreOK := truthy(e.restoreState["completed"])
		defs = []stepDef{
			{"overview", "Start", e.modeChose, true},
			{"connect", "Connect", connectOK, e.modeChose},
			{"restore", "Restore stock", restoreOK, connectOK},
			{"finish", "Finish", false, restoreOK},
		}
	}
	steps := make([]map[string]string, 0, len(defs))
	currentFound := false
	for _, d := range defs {
		state := "upcoming"
		if !d.unlocked {
			state = "locked"
		} else if d.done {
			state = "done"
		} else if !currentFound {
			state = "current"
			currentFound = true
		}
		steps = append(steps, map[string]string{"id": d.id, "label": d.label, "state": state})
	}
	return steps
}

func (e *InstallerEngine) dependencies() []map[string]any {
	return []map[string]any{
		{
			"id":     "iperf3",
			"label":  "iperf3",
			"ok":     iperf3Present(),
			"detail": iperf3DependencyDetail(),
		},
	}
}

func (e *InstallerEngine) setupPublicLocked() map[string]any {
	public := map[string]any{}
	for k, v := range e.setup {
		if k == "root_password" || k == "wifi_key" {
			continue
		}
		public[k] = deepCopy(v)
	}
	public["has_root_password"] = mapStr(e.setup, "root_password") != ""
	public["has_wifi_key"] = mapStr(e.setup, "wifi_key") != ""
	return public
}

func (e *InstallerEngine) stateJSON() map[string]any {
	e.mu.RLock()
	defer e.mu.RUnlock()
	release := e.manifest.Release
	defaultBackup := filepath.Join(userHome(), "AlienBackup", "afi-aln-r-"+time.Now().Format("20060102-150405"))
	status := e.manifest.Status
	if status == "" {
		status = "developer-preview"
	}
	extrasSelected := append([]string{}, e.extrasSel...)
	if extrasSelected == nil {
		extrasSelected = []string{}
	}
	var taskCopy any
	if e.task != nil {
		taskCopy = deepCopy(e.task)
	}
	extras := map[string]any{
		"selected": extrasSelected,
		"saved":    e.extrasSaved,
		"options":  e.extraOptions(),
	}
	return map[string]any{
		"demo":        e.demo,
		"busy":        e.busy,
		"task":        taskCopy,
		"error":       deepCopy(e.errMsg),
		"mode":        e.mode,
		"mode_chosen": e.modeChose,
		"steps":       e.stepsLocked(),
		"meta": map[string]any{
			"name":               "AlienWRT Installer",
			"version":            appVersion,
			"status":             status,
			"published":          false,
			"platform":           platformLabel(),
			"dependencies":       e.dependencies(),
			"default_backup_dir": defaultBackup,
			"release": map[string]any{
				"name":    release.Name,
				"version": release.Version,
				"kernel":  release.Kernel,
				"notes":   release.Notes,
				"asset":   release.Asset,
				"sha256":  release.SHA256,
				"size":    release.Size,
				"url":     release.URL,
			},
		},
		"host_network": deepCopy(e.hostNetwork),
		"connection":   deepCopy(e.connection),
		"root":         deepCopy(e.rootState),
		"backup":       deepCopy(e.backupState),
		"image":        deepCopy(e.imageState),
		"extras":       extras,
		"setup":        e.setupPublicLocked(),
		"install":      deepCopy(e.installState),
		"restore":      deepCopy(e.restoreState),
		"finish":       deepCopy(e.finish),
		"logs":         deepCopy(e.logs),
	}
}

// ------------------------------------------------------------------ validation

func checkIPv4(value, label string) (string, error) {
	text := strings.TrimSpace(value)
	ip := net.ParseIP(text)
	if ip == nil {
		return "", ierrf("Enter a valid %s IPv4 address", label)
	}
	v4 := ip.To4()
	if v4 == nil {
		return "", ierrf("Enter a valid %s IPv4 address", label)
	}
	return v4.String(), nil
}

func (e *InstallerEngine) requireIdleLocked() error {
	if e.busy {
		return ierr("Another task is running. Wait for it to finish.")
	}
	return nil
}

func (e *InstallerEngine) startTask(name string, target func() error) error {
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	e.busy = true
	e.errMsg = nil
	e.task = map[string]any{
		"name":    name,
		"state":   "running",
		"error":   nil,
		"phase":   "work",
		"message": nil,
	}
	e.mu.Unlock()

	go func() {
		var runErr error
		func() {
			defer func() {
				if r := recover(); r != nil {
					runErr = fmt.Errorf("%v", r)
				}
			}()
			if err := target(); err != nil {
				runErr = err
				return
			}
			if name == "install" || name == "restore" {
				if !e.demo {
					runErr = e.watchAfterReboot(name)
				} else {
					e.demoWatchAfterReboot(name)
				}
				if runErr != nil {
					return
				}
			}
			e.mu.RLock()
			mode := e.mode
			e.mu.RUnlock()
			if name == "install" && mode == "install" {
				runErr = e.autoPostInstall()
			}
		}()
		if runErr != nil {
			message := errorMessage(runErr)
			e.log("error", message)
			e.mu.Lock()
			e.task = map[string]any{"name": name, "state": "failed", "error": message}
			e.errMsg = message
			e.mu.Unlock()
		} else {
			e.mu.Lock()
			e.task = map[string]any{"name": name, "state": "done", "error": nil}
			e.mu.Unlock()
		}
		e.mu.Lock()
		e.busy = false
		e.mu.Unlock()
	}()
	return nil
}

// ------------------------------------------------------------------------ mode

func (e *InstallerEngine) resetFlowLocked() {
	if e.mode == "install" {
		e.host = "192.168.170.1"
	} else {
		e.host = "192.168.1.1"
	}
	e.pcIP = ""
	e.connection = emptyConnection(e.host, "")
	e.rootState = map[string]any{"done": false, "method": nil}
	e.backupState = map[string]any{"done": false, "path": nil, "files": []map[string]any{}, "simulated": false}
	e.extrasSel = e.defaultExtras()
	e.extrasSaved = false
	e.setup = defaultSetup()
	e.installState = defaultInstallState()
	e.restoreState = defaultRestoreState()
	e.finish = defaultFinish()
	e.errMsg = nil
}

func (e *InstallerEngine) setMode(payload map[string]any) error {
	mode := mapStr(payload, "mode")
	if mode != "install" && mode != "restore" {
		return ierr("Choose install or restore mode")
	}
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	if mode != e.mode {
		e.mode = mode
		e.resetFlowLocked()
	}
	e.modeChose = true
	e.mu.Unlock()
	e.log("info", "Mode selected: "+mode)
	return nil
}

func (e *InstallerEngine) reset() error {
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	e.modeChose = false
	e.resetFlowLocked()
	e.task = nil
	e.password = ""
	e.mu.Unlock()
	e.log("info", "Session reset. The verified image stays loaded.")
	return nil
}

// ----------------------------------------------------------------------- probe

func (e *InstallerEngine) probe(payload map[string]any) error {
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	rawHost := mapStr(payload, "host")
	if rawHost == "" {
		rawHost = e.host
	}
	host, err := checkIPv4(rawHost, "router")
	if err != nil {
		e.mu.Unlock()
		return err
	}
	rawPC := mapStr(payload, "pc_ip")
	if rawPC == "" {
		rawPC = e.pcIP
	}
	if rawPC == "" && !e.demo {
		rawPC = localIPFor(host)
	}
	if rawPC == "" {
		if !e.demo {
			e.mu.Unlock()
			return ierr("Could not detect the computer LAN IP used to reach the router. Enter the Computer LAN IP and try again.")
		}
		rawPC = "192.168.1.50"
	}
	pcIP, err := checkIPv4(rawPC, "computer")
	if err != nil {
		e.mu.Unlock()
		return err
	}
	password := mapStr(payload, "password")
	if !e.demo && password == "" {
		e.mu.Unlock()
		return ierr("Enter the router admin or root password")
	}
	e.host = host
	e.pcIP = pcIP
	if password != "" {
		e.password = password
	}
	e.connection = emptyConnection(host, pcIP)
	e.errMsg = nil
	e.mu.Unlock()
	if e.demo {
		e.demoProbe()
		return nil
	}
	if err := e.realProbe(host, password); err != nil {
		message := errorMessage(err)
		e.mu.Lock()
		e.connection["checked"] = true
		e.connection["error"] = message
		e.connection["connected"] = false
		e.connection["compatible"] = false
		e.mu.Unlock()
		e.log("error", message)
		return ierr(message)
	}
	e.mu.Lock()
	e.connection["checked"] = true
	e.mu.Unlock()
	return nil
}

func (e *InstallerEngine) updateConnection(values map[string]any) {
	e.mu.Lock()
	for k, v := range values {
		e.connection[k] = v
	}
	e.mu.Unlock()
}

func (e *InstallerEngine) demoProbe() {
	e.mu.Lock()
	host := e.host
	if e.mode == "restore" {
		volumes := []map[string]any{
			{"device": "ubi0_0", "name": "kernel", "bytes": 5843028},
			{"device": "ubi0_1", "name": "rootfs", "bytes": 9881600},
			{"device": "ubi0_2", "name": "kernel_stock", "bytes": 4698112},
			{"device": "ubi0_3", "name": "rootfs_stock", "bytes": 20062208},
			{"device": "ubi0_4", "name": "rootfs_data", "bytes": 0},
		}
		updates := map[string]any{
			"checked": true, "connected": true, "platform": "openwrt",
			"model": "AFi-ALN-R", "firmware": "SNAPSHOT r0-0709b2a",
			"distro":    "OpenWrt SNAPSHOT 6.18.68",
			"ssh_ready": true, "is_root": true, "ssh_user": "root",
			"compatible": true, "volumes": volumes,
			"ubi": map[string]any{"total_eraseblocks": 512, "avail_eraseblocks": 190,
				"eraseblock_size": 131072, "bad_peb_count": 0},
			"tmp_free_kb": 41820,
			"warnings":    []string{"Demo mode: values are simulated."},
		}
		for k, v := range updates {
			e.connection[k] = v
		}
	} else {
		alreadyRoot := truthy(e.rootState["done"])
		var model any
		var sshUser any
		if alreadyRoot {
			model = "AFi-ALN-R"
			sshUser = "ubnt"
		}
		volumes := []map[string]any{
			{"device": "ubi0_0", "name": "kernel2", "bytes": 3022848},
			{"device": "ubi0_1", "name": "rootfs2", "bytes": 12451840},
			{"device": "ubi0_2", "name": "cfg", "bytes": 2097152},
			{"device": "ubi0_3", "name": "cfg2", "bytes": 2097152},
			{"device": "ubi0_4", "name": "kernel", "bytes": 4698112},
			{"device": "ubi0_5", "name": "rootfs", "bytes": 20062208},
			{"device": "ubi0_7", "name": "kernel_recovery", "bytes": 4186112},
			{"device": "ubi0_8", "name": "rootfs_recovery", "bytes": 19791872},
			{"device": "ubi0_9", "name": "lcm", "bytes": 4194304},
		}
		updates := map[string]any{
			"checked": true, "connected": true, "platform": "stock",
			"model": model, "firmware": "4.0.8", "distro": "AmpliFi stock 4.0.8",
			"ssh_ready": alreadyRoot, "is_root": alreadyRoot, "ssh_user": sshUser,
			"compatible": true, "volumes": volumes,
			"ubi": map[string]any{"total_eraseblocks": 512, "avail_eraseblocks": 418,
				"eraseblock_size": 131072, "bad_peb_count": 0},
			"tmp_free_kb": 50176,
			"warnings":    []string{"Demo mode: values are simulated."},
		}
		for k, v := range updates {
			e.connection[k] = v
		}
	}
	mode := e.mode
	e.mu.Unlock()
	if mode == "restore" {
		e.log("ok", "Demo connection ready: OpenWrt SNAPSHOT at "+host)
	} else {
		e.log("ok", "Demo connection ready: stock 4.0.8 at "+host)
	}
}

func namesSet(names []string) map[string]bool {
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	return set
}

func hasAllNames(set map[string]bool, needed ...string) bool {
	for _, n := range needed {
		if !set[n] {
			return false
		}
	}
	return true
}

func (e *InstallerEngine) realProbe(host, password string) error {
	e.log("info", "Checking SSH on "+host)
	warnings := []string{}
	var info map[string]any
	var volumes map[string]any = map[string]any{"volumes": []map[string]any{}, "ubi": map[string]any{}}
	var tmpFree any
	ssh, detail := trySSHLogin(host, password, []string{"ubnt", "root"}, 6*time.Second)
	if ssh != nil {
		func() {
			defer ssh.close()
			inspected, err := inspectSSH(ssh)
			if err != nil {
				detail = errorMessage(err)
				return
			}
			info = inspected
			vols, err := collectVolumes(ssh)
			if err != nil {
				return
			}
			volumes = vols
			if tmp, ok := collectTmpFreeKB(ssh); ok {
				tmpFree = tmp
			}
		}()
	}
	webFW := ""
	webErrText := ""
	if info == nil {
		fw, err := stockWebFirmware(host, password, 8*time.Second)
		if err != nil {
			webErrText = errorMessage(err)
		} else {
			webFW = fw
		}
	}
	if info == nil && webFW == "" {
		hint := ""
		if tcpOpen(host, 22, 1500*time.Millisecond) {
			hint = fmt.Sprintf(
				"SSH is open, but login failed. In Restore mode use the OpenWrt root password. Detail: %s",
				firstNonEmpty(detail, webErrText),
			)
		} else {
			hint = firstNonEmpty(webErrText, detail, "Port 22 and HTTPS are not reachable")
		}
		if e.mode == "install" {
			if host != "192.168.170.1" && httpsAnswers("192.168.170.1", 443, 2500*time.Millisecond) {
				hint = "Stock 4.0.8 uses 192.168.170.1 and it answers on this network. Use 192.168.170.1 as the Router IP. Detail: " + hint
			} else if host == "192.168.1.1" {
				hint = "Stock 4.0.8 uses 192.168.170.1. OpenWrt uses 192.168.1.1. Check the Router IP. Detail: " + hint
			}
		} else if host != "192.168.1.1" && httpsAnswers("192.168.1.1", 443, 2500*time.Millisecond) {
			hint = "OpenWrt uses 192.168.1.1 and it answers on this network. Use 192.168.1.1 as the Router IP. Detail: " + hint
		}
		return ierrf(
			"Could not connect to the router at %s. Check the LAN cable, IP, password and firewall. Detail: %s",
			host, hint,
		)
	}
	var connPlatform, connFirmware, connDistro string
	var connModel, sshUser any
	var sshReady, isRoot bool
	var releaseID string
	if info != nil {
		connPlatform = mapStr(info, "platform")
		connModel = nilIfEmpty(mapStr(info, "model"))
		connFirmware = mapStr(info, "firmware")
		connDistro = mapStr(info, "distro")
		sshReady = true
		isRoot = truthy(info["is_root"])
		sshUser = nilIfEmpty(mapStr(info, "username"))
		releaseID = mapStr(info, "release_id")
	} else {
		connPlatform = "stock"
		connModel = nil
		connFirmware = webFW
		if webFW != "" {
			connDistro = "AmpliFi stock " + webFW
		} else {
			connDistro = "AmpliFi stock"
		}
		sshReady = false
		isRoot = false
		sshUser = nil
		warnings = append(warnings, "Model and UBI layout are verified after root access.")
	}
	compatible := true
	names := namesSet(stringSlice(volumes["names"]))
	if e.mode == "install" {
		if connPlatform == "openwrt" {
			compatible = false
			warnings = append(warnings, "This router already runs OpenWrt.")
			warnings = append(warnings, "Use Restore stock 4.0.8 to swap the slots back; stock firmware is not required.")
		} else if connPlatform != "stock" {
			distro := connDistro
			if distro == "" {
				distro = "unknown"
			}
			return ierrf("Unsupported system on the router: %s. Only stock 4.0.8 on AFi-ALN-R is supported.", distro)
		} else {
			if connFirmware != e.manifest.Target.StockVersion {
				fw := connFirmware
				if fw == "" {
					fw = "unknown"
				}
				return ierrf("Stock firmware %s is not supported. This installer is verified only on 4.0.8.", fw)
			}
			if sshReady && info != nil && releaseID != "AFi-ALN-R" {
				return ierr("The router did not report model AFi-ALN-R. Stop and check the device.")
			}
			if sshReady && info != nil && !hasAllNames(names, "kernel", "rootfs", "kernel_recovery", "rootfs_recovery") {
				return ierr("The UBI volume layout does not match a stock AFi-ALN-R. No changes were made.")
			}
		}
	} else {
		if connPlatform == "stock" {
			compatible = false
			warnings = append(warnings, "Stock 4.0.8 is already running on this router.")
			warnings = append(warnings, "Use Install OpenWrt if you want to switch to OpenWrt.")
		} else if connPlatform != "openwrt" {
			return ierr("Restore stock needs OpenWrt running with root SSH. The router reports an unknown system.")
		} else if !isRoot {
			return ierr("SSH login worked, but the user is not root.")
		} else if !hasAllNames(names, "kernel_stock", "rootfs_stock") {
			compatible = false
			warnings = append(warnings, "Stock volumes kernel_stock and rootfs_stock were not found.")
			warnings = append(warnings, "The slot restore is not available; use the UART/recovery path.")
		}
	}
	volList, _ := volumes["volumes"].([]map[string]any)
	if volList == nil {
		volList = []map[string]any{}
	}
	ubiMap, _ := volumes["ubi"].(map[string]any)
	if ubiMap == nil {
		ubiMap = map[string]any{}
	}
	e.mu.Lock()
	e.connection["checked"] = true
	e.connection["connected"] = true
	e.connection["platform"] = connPlatform
	e.connection["model"] = connModel
	e.connection["firmware"] = nilIfEmpty(connFirmware)
	e.connection["distro"] = connDistro
	e.connection["ssh_ready"] = sshReady
	e.connection["is_root"] = isRoot
	e.connection["ssh_user"] = sshUser
	e.connection["volumes"] = deepCopy(volList)
	e.connection["ubi"] = deepCopy(ubiMap)
	e.connection["tmp_free_kb"] = tmpFree
	e.connection["compatible"] = compatible
	e.connection["warnings"] = warnings
	e.connection["error"] = nil
	if isRoot && compatible && e.mode == "install" {
		e.rootState["done"] = true
		e.rootState["method"] = "existing"
	}
	e.mu.Unlock()
	if compatible {
		e.log("ok", fmt.Sprintf("Connected: %s on %s", connDistro, host))
	} else if connPlatform == "openwrt" {
		e.log("warn", fmt.Sprintf("OpenWrt detected on %s. Switch to Restore stock 4.0.8.", host))
	} else {
		e.log("warn", fmt.Sprintf("Stock 4.0.8 detected on %s. Use Install OpenWrt.", host))
	}
	return nil
}

// ------------------------------------------------------------------------ root

func (e *InstallerEngine) runRoot(payload map[string]any) error {
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	if e.mode != "install" {
		e.mu.Unlock()
		return ierr("Root step is only part of the install flow")
	}
	if !truthy(e.connection["connected"]) || mapStr(e.connection, "platform") != "stock" {
		e.mu.Unlock()
		return ierr("Connect to a stock router first")
	}
	if truthy(e.connection["is_root"]) && truthy(e.rootState["done"]) {
		e.mu.Unlock()
		return nil
	}
	if !truthy(payload["consent"]) {
		e.mu.Unlock()
		return ierr("Confirm that you own the router and allow the temporary root step")
	}
	rawPC := mapStr(payload, "pc_ip")
	if rawPC == "" {
		rawPC = e.pcIP
	}
	pcIP, err := checkIPv4(rawPC, "computer")
	if err != nil {
		e.mu.Unlock()
		return err
	}
	e.pcIP = pcIP
	e.connection["pc_ip"] = pcIP
	password := e.password
	host := e.host
	e.mu.Unlock()
	if e.demo {
		return e.startTask("root", e.demoRoot)
	}
	return e.startTask("root", func() error { return e.realRoot(host, password, pcIP) })
}

func (e *InstallerEngine) demoRoot() error {
	lines := []string{
		"Reading original DHCP configuration (simulated)",
		"Building temporary update packages (simulated)",
		"Run A and Run B served on the LAN (simulated)",
		"Restarting DHCP and waiting for SSH (simulated)",
	}
	for _, line := range lines {
		e.log("info", line)
		time.Sleep(550 * time.Millisecond)
	}
	e.mu.Lock()
	e.rootState = map[string]any{"done": true, "method": "local"}
	e.connection["ssh_ready"] = true
	e.connection["is_root"] = true
	e.connection["ssh_user"] = "ubnt"
	e.connection["model"] = "AFi-ALN-R"
	e.connection["warnings"] = []string{"Demo mode: values are simulated."}
	e.mu.Unlock()
	e.log("ok", "Root SSH is ready on stock 4.0.8 (simulated)")
	return nil
}

func (e *InstallerEngine) realRoot(host, password, pcIP string) error {
	missing := missingRootTools()
	if len(missing) > 0 {
		return ierr("Missing tools on this computer for the root step: " + strings.Join(missing, ", "))
	}
	if osName() == "windows" {
		e.log("info", "If Windows shows a security or firewall window for iperf3, allow it. The root step needs iperf3 to read files from the router.")
	}
	e.log("info", "Starting the local root method on stock 4.0.8")
	if err := runRootMethod(host, pcIP, password, e.log); err != nil {
		return err
	}
	ssh, _ := trySSHLogin(host, password, []string{"ubnt", "root"}, 6*time.Second)
	if ssh == nil {
		return ierr("Root reported success, but SSH login failed. Check the router.")
	}
	var info map[string]any
	var volumes map[string]any
	var tmpFree any
	var workErr error
	func() {
		defer ssh.close()
		info, workErr = inspectSSH(ssh)
		if workErr != nil {
			return
		}
		volumes, workErr = collectVolumes(ssh)
		if workErr != nil {
			return
		}
		if tmp, ok := collectTmpFreeKB(ssh); ok {
			tmpFree = tmp
		}
	}()
	if workErr != nil {
		return workErr
	}
	if mapStr(info, "platform") != "stock" || mapStr(info, "release_id") != "AFi-ALN-R" {
		return ierr("The router did not report stock AFi-ALN-R after the root step")
	}
	volList, _ := volumes["volumes"].([]map[string]any)
	if volList == nil {
		volList = []map[string]any{}
	}
	ubiMap, _ := volumes["ubi"].(map[string]any)
	if ubiMap == nil {
		ubiMap = map[string]any{}
	}
	e.mu.Lock()
	e.rootState = map[string]any{"done": true, "method": "local"}
	e.connection["platform"] = "stock"
	e.connection["model"] = info["model"]
	e.connection["firmware"] = info["firmware"]
	e.connection["distro"] = info["distro"]
	e.connection["ssh_ready"] = true
	e.connection["is_root"] = true
	e.connection["ssh_user"] = info["username"]
	e.connection["volumes"] = deepCopy(volList)
	e.connection["ubi"] = deepCopy(ubiMap)
	e.connection["tmp_free_kb"] = tmpFree
	e.connection["warnings"] = []string{}
	e.mu.Unlock()
	return nil
}

// ---------------------------------------------------------------------- backup

func (e *InstallerEngine) backupRouter(payload map[string]any) error {
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	if e.mode != "install" {
		e.mu.Unlock()
		return ierr("Backup is only part of the install flow")
	}
	if !truthy(e.connection["is_root"]) {
		e.mu.Unlock()
		return ierr("Root SSH is required before the backup")
	}
	rawPath := strings.TrimSpace(mapStr(payload, "path"))
	outPath := ""
	if rawPath != "" {
		resolved, err := expandUserPath(rawPath)
		if err != nil {
			e.mu.Unlock()
			return ierr(errorMessage(err))
		}
		outPath = resolved
	} else {
		outPath = filepath.Join(userHome(), "AlienBackup", "afi-aln-r-"+time.Now().Format("20060102-150405"))
	}
	e.mu.Unlock()
	if e.demo {
		return e.startTask("backup", func() error { return e.demoBackup(outPath) })
	}
	return e.startTask("backup", func() error { return e.realBackup(outPath) })
}

func (e *InstallerEngine) demoBackup(outPath string) error {
	e.log("info", fmt.Sprintf("Saving configuration backup to %s (simulated)", outPath))
	time.Sleep(700 * time.Millisecond)
	files := []map[string]any{
		{"name": "cfg.bin", "bytes": 2097152, "sha256": "simulated"},
		{"name": "cfg2.bin", "bytes": 2097152, "sha256": "simulated"},
	}
	e.mu.Lock()
	e.backupState = map[string]any{"done": true, "path": outPath, "files": files, "simulated": true}
	e.mu.Unlock()
	e.log("ok", "Configuration backup ready (simulated)")
	return nil
}

func (e *InstallerEngine) realBackup(outPath string) error {
	e.mu.Lock()
	host := e.host
	password := e.password
	volMap := map[string]string{}
	if vols, ok := e.connection["volumes"].([]map[string]any); ok {
		for _, v := range vols {
			name, _ := v["name"].(string)
			device, _ := v["device"].(string)
			if name != "" && device != "" {
				volMap[name] = device
			}
		}
	}
	e.mu.Unlock()
	if volMap["cfg"] == "" || volMap["cfg2"] == "" {
		return ierr("cfg/cfg2 volumes were not found in the UBI layout")
	}
	e.log("info", "Saving configuration backup to "+outPath)
	if err := os.MkdirAll(outPath, 0o700); err != nil {
		return ierr(errorMessage(err))
	}
	_ = os.Chmod(outPath, 0o700)
	ssh, _ := trySSHLogin(host, password, []string{"ubnt", "root"}, 6*time.Second)
	if ssh == nil {
		return ierr("SSH login failed for the backup")
	}
	files := []map[string]any{}
	readErr := func() error {
		defer ssh.close()
		for _, name := range []string{"cfg", "cfg2"} {
			rc, data, errText, err := ssh.runBytes("cat /dev/"+volMap[name], 120*time.Second)
			if err != nil {
				return err
			}
			if rc != 0 {
				return ierrf("Could not read %s: %s", name, strings.TrimSpace(errText))
			}
			target := filepath.Join(outPath, name+".bin")
			if err := os.WriteFile(target, data, 0o600); err != nil {
				return ierr(errorMessage(err))
			}
			_ = os.Chmod(target, 0o600)
			digest := sha256Bytes(data)
			files = append(files, map[string]any{"name": name + ".bin", "bytes": len(data), "sha256": digest})
			e.log("ok", fmt.Sprintf("Saved %s (%d bytes)", name+".bin", len(data)))
		}
		return nil
	}()
	if readErr != nil {
		return readErr
	}
	meta := map[string]any{
		"created": time.Now().Format("2006-01-02T15:04:05"),
		"private": true,
		"note":    "Private backup. It contains router configuration. Do not publish it.",
		"files":   files,
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outPath, "backup.json"), metaBytes, 0o600); err != nil {
		return ierr(errorMessage(err))
	}
	e.mu.Lock()
	e.backupState = map[string]any{"done": true, "path": outPath, "files": files, "simulated": false}
	e.mu.Unlock()
	e.log("ok", "Backup finished and verified")
	return nil
}

// ----------------------------------------------------------------------- image

func (e *InstallerEngine) setImageFile(path, source string, raiseError bool) error {
	info, err := verifyImage(path, e.manifest)
	if err != nil {
		message := errorMessage(err)
		e.mu.Lock()
		e.imageState = map[string]any{"ready": false, "source": source, "error": message}
		e.mu.Unlock()
		if raiseError {
			return ierr(message)
		}
		return nil
	}
	info["source"] = source
	info["error"] = nil
	e.mu.Lock()
	e.imageState = info
	e.mu.Unlock()
	digest := mapStr(info, "sha256")
	if len(digest) > 12 {
		digest = digest[:12]
	}
	e.log("ok", fmt.Sprintf("Image verified: %s (%s...)", mapStr(info, "filename"), digest))
	return nil
}

func (e *InstallerEngine) uploadImage(tempPath string) error {
	return e.setImageFile(tempPath, "Uploaded file", true)
}

// ---------------------------------------------------------------------- extras

func (e *InstallerEngine) saveExtras(payload map[string]any) error {
	raw, ok := payload["selected"]
	if !ok {
		return ierr("Extras must be a list")
	}
	selected, isList := raw.([]any)
	if !isList {
		if ss, ok := raw.([]string); ok {
			selected = make([]any, len(ss))
			for i, s := range ss {
				selected[i] = s
			}
			isList = true
		}
	}
	if !isList {
		return ierr("Extras must be a list")
	}
	valid := map[string]bool{}
	for _, o := range e.extraOptions() {
		status := mapStr(o, "status")
		if status == "installable" || status == "included" {
			valid[mapStr(o, "id")] = true
		}
	}
	clean := []string{}
	seen := map[string]bool{}
	for _, item := range selected {
		id, ok := item.(string)
		if !ok || !valid[id] {
			return ierrf("Extra '%v' is not available after first boot", item)
		}
		if !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	e.extrasSel = clean
	e.extrasSaved = true
	e.mu.Unlock()
	text := "none"
	if len(clean) > 0 {
		text = strings.Join(clean, ", ")
	}
	e.log("info", "Extras saved: "+text)
	return nil
}

// ----------------------------------------------------------------------- setup

func stringValue(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	if !truthy(v) {
		return ""
	}
	return fmt.Sprint(v)
}

func valueOrString(m map[string]any, key, fallback string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return fallback
	}
	return stringValue(v)
}

func validSSID(value any, label string) (string, error) {
	ssid := stringValue(value)
	if strings.TrimSpace(ssid) == "" {
		return "", ierrf("Enter the %s", label)
	}
	if len([]byte(ssid)) > 32 {
		return "", ierrf("The %s must be 32 bytes or fewer", label)
	}
	for _, ch := range ssid {
		if ch < 32 {
			return "", ierrf("The %s must be one line", label)
		}
	}
	return ssid, nil
}

func validWifiKey(value any) (string, error) {
	key := stringValue(value)
	n := utf8.RuneCountInString(key)
	if n < 8 || n > 63 {
		return "", ierr("The Wi-Fi password must have 8 to 63 characters")
	}
	for _, ch := range key {
		if ch < 32 || ch > 126 {
			return "", ierr("Use only printable ASCII characters in the Wi-Fi password")
		}
	}
	return key, nil
}

func (e *InstallerEngine) saveSetup(payload map[string]any) error {
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	current := map[string]any{}
	for k, v := range e.setup {
		current[k] = v
	}
	e.mu.Unlock()

	tempUnit := strings.ToLower(strings.TrimSpace(valueOrString(payload, "temp_unit", stringValue(current["temp_unit"]))))
	if tempUnit != "f" && tempUnit != "c" {
		return ierr("Temperature unit must be f or c")
	}
	dayBrightness := 100
	if v, ok := intFromAny(current["day_brightness"]); ok {
		dayBrightness = v
	}
	if v, ok := payload["day_brightness"]; ok && v != nil {
		var n int
		if num, isNum := intFromAny(v); isNum {
			n = num
		} else {
			parsed, err := strconv.Atoi(strings.TrimSpace(stringValue(v)))
			if err != nil {
				return ierr("Day screen brightness must be a whole number from 0 to 100")
			}
			n = parsed
		}
		dayBrightness = n
	}
	if dayBrightness < 0 || dayBrightness > 100 {
		return ierr("Day screen brightness must be a whole number from 0 to 100")
	}
	nightMode := truthy(current["night_mode"])
	if v, ok := payload["night_mode"]; ok {
		nightMode = truthy(v)
	}
	nightStart := strings.TrimSpace(stringValue(current["night_start"]))
	if v, ok := payload["night_start"]; ok && v != nil {
		nightStart = strings.TrimSpace(stringValue(v))
	}
	if nightStart == "" {
		nightStart = "23:00"
	}
	nightEnd := strings.TrimSpace(stringValue(current["night_end"]))
	if v, ok := payload["night_end"]; ok && v != nil {
		nightEnd = strings.TrimSpace(stringValue(v))
	}
	if nightEnd == "" {
		nightEnd = "07:00"
	}
	if !clockRe.MatchString(nightStart) || !clockRe.MatchString(nightEnd) {
		return ierr("Night screen times must use HH:MM (for example 23:00)")
	}
	if nightMode && nightStart == nightEnd {
		return ierr("Night screen start and end times must be different")
	}
	timezoneName := strings.TrimSpace(valueOrString(payload, "timezone", stringValue(current["timezone"])))
	if timezoneName != "" {
		if utf8.RuneCountInString(timezoneName) > 64 || !timezoneRe.MatchString(timezoneName) {
			return ierr("Invalid time zone name")
		}
	}
	password := stringValue(payload["root_password"])
	if password == "" {
		password = stringValue(current["root_password"])
	}
	if password == "" {
		return ierr("Enter a root password for OpenWrt")
	}
	if utf8.RuneCountInString(password) < 8 {
		return ierr("The root password must have at least 8 characters")
	}
	if strings.ContainsAny(password, "\n\r") {
		return ierr("The root password must be one line")
	}
	var wifiEnable bool
	if v, ok := payload["wifi_enable"]; ok {
		wifiEnable = truthy(v)
	} else {
		wifiEnable = truthy(current["wifi_enable"])
	}
	bandMode := mapStr(payload, "wifi_band_mode")
	if bandMode == "" {
		bandMode = stringValue(current["wifi_band_mode"])
	}
	if bandMode == "" {
		bandMode = "combined"
	}
	if bandMode != "combined" && bandMode != "separate" {
		return ierr("Wi-Fi bands must be combined or separate")
	}
	security := mapStr(payload, "wifi_security")
	if security == "" {
		security = stringValue(current["wifi_security"])
	}
	if security == "" {
		security = "sae-mixed"
	}
	if security != "sae-mixed" && security != "sae" && security != "psk2" {
		return ierr("Choose a supported Wi-Fi security mode")
	}
	country := stringValue(current["wifi_country"])
	if v, ok := payload["wifi_country"]; ok && v != nil {
		country = stringValue(v)
	}
	country = strings.ToUpper(strings.TrimSpace(country))
	if country != "" && !countryRe.MatchString(country) {
		return ierr("Enter a two-letter Wi-Fi country code, for example MX")
	}
	var ssid, ssid5, ssid24, key string
	if wifiEnable {
		if bandMode == "combined" {
			s, err := validSSID(payload["wifi_ssid"], "Wi-Fi name")
			if err != nil {
				return err
			}
			ssid, ssid5, ssid24 = s, s, s
		} else {
			s5, err := validSSID(payload["wifi_ssid_5g"], "5 GHz Wi-Fi name")
			if err != nil {
				return err
			}
			s24, err := validSSID(payload["wifi_ssid_24g"], "2.4 GHz Wi-Fi name")
			if err != nil {
				return err
			}
			ssid5, ssid24, ssid = s5, s24, ""
		}
		rawKey := mapStr(payload, "wifi_key")
		if rawKey == "" {
			rawKey = stringValue(current["wifi_key"])
		}
		if rawKey == "" {
			return ierr("Enter a Wi-Fi password (8 to 63 characters)")
		}
		k, err := validWifiKey(rawKey)
		if err != nil {
			return err
		}
		key = k
	} else {
		ssid, ssid5, ssid24 = "", "", ""
		rawKey := mapStr(payload, "wifi_key")
		if rawKey == "" {
			rawKey = stringValue(current["wifi_key"])
		}
		if rawKey != "" {
			k, err := validWifiKey(rawKey)
			if err != nil {
				return err
			}
			key = k
		}
	}
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	e.setup = map[string]any{
		"saved":          true,
		"temp_unit":      tempUnit,
		"day_brightness": dayBrightness,
		"night_mode":     nightMode,
		"night_start":    nightStart,
		"night_end":      nightEnd,
		"timezone":       timezoneName,
		"root_password":  password,
		"wifi_enable":    wifiEnable,
		"wifi_band_mode": bandMode,
		"wifi_ssid":      ssid,
		"wifi_ssid_5g":   ssid5,
		"wifi_ssid_24g":  ssid24,
		"wifi_security":  security,
		"wifi_key":       key,
		"wifi_country":   country,
	}
	e.mu.Unlock()
	detail := "Settings saved. Screen unit: " + strings.ToUpper(tempUnit) + fmt.Sprintf(". Day brightness: %d%%", dayBrightness)
	if nightMode {
		detail += fmt.Sprintf(". Screen off at night: %s to %s", nightStart, nightEnd)
	}
	if timezoneName != "" {
		detail += ". Time zone: " + timezoneName
	}
	if wifiEnable {
		if bandMode == "combined" {
			detail += fmt.Sprintf(". Wi-Fi: '%s' on 2.4 and 5 GHz (%s)", ssid, security)
		} else {
			detail += fmt.Sprintf(". Wi-Fi: 2.4 GHz '%s', 5 GHz '%s' (%s)", ssid24, ssid5, security)
		}
		if country != "" {
			detail += ", country " + country
		}
	} else {
		detail += ". Wi-Fi stays off"
	}
	detail += ". Root password saved for the first login."
	e.log("info", detail)
	return nil
}

// --------------------------------------------------------------------- install

func (e *InstallerEngine) installRouter(payload map[string]any) error {
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	if e.mode != "install" {
		e.mu.Unlock()
		return ierr("The router is not in install mode")
	}
	if strings.TrimSpace(mapStr(payload, "confirm")) != "INSTALL" {
		e.mu.Unlock()
		return ierr("Type INSTALL to confirm the installation")
	}
	if !truthy(e.connection["is_root"]) || !truthy(e.rootState["done"]) {
		e.mu.Unlock()
		return ierr("Root access is required first")
	}
	if mapStr(e.connection, "platform") != "stock" {
		e.mu.Unlock()
		return ierr("Only stock 4.0.8 can use this install step")
	}
	if !truthy(e.backupState["done"]) {
		e.mu.Unlock()
		return ierr("Save a configuration backup first")
	}
	if !truthy(e.imageState["ready"]) {
		e.mu.Unlock()
		return ierr("A verified image is required")
	}
	if !e.extrasSaved {
		e.mu.Unlock()
		return ierr("Save the extras choice first")
	}
	if !truthy(e.setup["saved"]) {
		e.mu.Unlock()
		return ierr("Save the router settings first")
	}
	e.installState["started"] = true
	e.installState["completed"] = false
	e.installState["rebooted"] = false
	e.installState["failed"] = false
	e.installState["message"] = nil
	e.installState["target_host"] = e.host
	e.installState["verified"] = nil
	e.installState["verify_message"] = nil
	e.mu.Unlock()
	if e.demo {
		return e.startTask("install", e.demoInstall)
	}
	return e.startTask("install", e.realInstall)
}

func (e *InstallerEngine) demoInstall() error {
	steps := []string{
		"Checking SSH and the UBI layout (simulated)",
		"Extracting kernel and root from the verified image (simulated)",
		"Uploading ow_kernel.itb and ow_root.sqfs (simulated)",
		"Creating kernel_ow, rootfs_ow and rootfs_data (simulated)",
		"Writing and verifying both volumes (simulated)",
		"Renaming slots and rebooting (simulated)",
	}
	for _, line := range steps {
		e.log("info", line)
		time.Sleep(650 * time.Millisecond)
	}
	e.mu.Lock()
	e.installState["completed"] = true
	e.installState["rebooted"] = true
	e.installState["message"] = "Router rebooted into OpenWrt (simulated)"
	e.mu.Unlock()
	e.log("ok", "Installation finished (simulated). The stock volumes remain in flash.")
	return nil
}

func lastNonEmptyLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t
		}
	}
	return ""
}

func runChecked(ssh *routerSSH, command, what string, timeout time.Duration) (string, error) {
	rc, out, errText, err := ssh.run(command, timeout)
	if err != nil {
		return "", err
	}
	if rc != 0 {
		raw := errText
		if strings.TrimSpace(raw) == "" {
			raw = out
		}
		detail := lastNonEmptyLine(raw)
		if detail == "" {
			detail = strconv.Itoa(rc)
		}
		return "", ierrf("%s failed: %s", what, detail)
	}
	return out, nil
}

func (e *InstallerEngine) realInstall() (err error) {
	e.mu.Lock()
	host := e.host
	password := e.password
	imagePath := mapStr(e.imageState, "path")
	e.mu.Unlock()
	rel := e.manifest.Release
	kSize := rel.Members["kernel"].Size
	rSize := rel.Members["root"].Size
	kSha := rel.Members["kernel"].SHA256
	rSha := rel.Members["root"].SHA256
	ssh, _ := trySSHLogin(host, password, []string{"ubnt", "root"}, 6*time.Second)
	if ssh == nil {
		return ierr("SSH root login failed before install")
	}
	defer ssh.close()
	workDir := filepath.Join(e.tempDir, "install")
	cleanupVols := false
	defer func() {
		if err != nil {
			e.mu.Lock()
			e.installState["failed"] = true
			e.mu.Unlock()
			if cleanupVols {
				e.log("warn", "Cleaning up new volumes after an error before the slot swap")
				for _, name := range []string{"rootfs_data", "rootfs_ow", "kernel_ow"} {
					_, _, _, _ = ssh.run(fmt.Sprintf("ubirmvol /dev/ubi0 -N %s 2>/dev/null || true", name), 20*time.Second)
				}
			}
		}
	}()

	info, err := inspectSSH(ssh)
	if err != nil {
		return err
	}
	if mapStr(info, "platform") != "stock" || mapStr(info, "release_id") != "AFi-ALN-R" {
		return ierr("Router is not stock AFi-ALN-R; nothing was written")
	}
	uid, uidOK := info["uid"].(int)
	if !uidOK || uid != 0 {
		return ierr("SSH user is not root; nothing was written")
	}
	volumes, err := collectVolumes(ssh)
	if err != nil {
		return err
	}
	names := namesSet(stringSlice(volumes["names"]))
	for _, needed := range []string{"kernel", "rootfs", "kernel_recovery", "rootfs_recovery"} {
		if !names[needed] {
			return ierrf("Required stock volume '%s' is missing", needed)
		}
	}
	for _, conflict := range []string{"kernel_stock", "rootfs_stock"} {
		if names[conflict] {
			return ierrf("Volume '%s' already exists. This router has a previous install or a changed layout. Inspect it first.", conflict)
		}
	}
	leftovers := []string{}
	for _, name := range []string{"kernel_ow", "rootfs_ow", "rootfs_data"} {
		if names[name] {
			leftovers = append(leftovers, name)
		}
	}
	if len(leftovers) > 0 {
		e.log("warn", "Removing the previous OpenWrt volumes ("+strings.Join(leftovers, ", ")+"). Their settings and overlay are lost.")
		for _, name := range []string{"rootfs_data", "rootfs_ow", "kernel_ow"} {
			if names[name] {
				if _, err = runChecked(ssh, "ubirmvol /dev/ubi0 -N "+name, "Remove "+name, 120*time.Second); err != nil {
					return err
				}
			}
		}
		volumes, err = collectVolumes(ssh)
		if err != nil {
			return err
		}
		names = namesSet(stringSlice(volumes["names"]))
	}
	ubi, _ := volumes["ubi"].(map[string]any)
	if ubi == nil {
		ubi = map[string]any{}
	}
	avail := int(asInt64(ubi["avail_eraseblocks"], 0))
	eb := asInt64(ubi["eraseblock_size"], 131072)
	usable := eb - 4096
	if usable < 1 {
		usable = 1
	}
	needK := (kSize + usable - 1) / usable
	needR := (rSize + usable - 1) / usable
	if int64(avail) < needK+needR+8 {
		return ierrf("Not enough free UBI space: need %d blocks, found %d. No changes were made.", needK+needR+8, avail)
	}
	if tmpFree, ok := collectTmpFreeKB(ssh); ok && int64(tmpFree) < (kSize+rSize)/1024+4096 {
		return ierr("Not enough free space in /tmp for both image files. Reboot the router and retry.")
	}
	e.log("ok", "Device and UBI layout checked")
	e.log("info", "Extracting kernel and root from the verified sysupgrade tar")
	if err = extractMembers(imagePath, e.manifest, workDir); err != nil {
		return err
	}
	kernelPath := filepath.Join(workDir, "ow_kernel.itb")
	rootPath := filepath.Join(workDir, "ow_root.sqfs")
	e.log("info", "Uploading ow_kernel.itb to /tmp")
	kernelData, err := os.ReadFile(kernelPath)
	if err != nil {
		return ierr(errorMessage(err))
	}
	if err = ssh.uploadBytes(kernelData, "/tmp/ow_kernel.itb", 180*time.Second); err != nil {
		return err
	}
	remoteK, err := ssh.remoteSHA256("/tmp/ow_kernel.itb", 60*time.Second)
	if err != nil {
		return err
	}
	if remoteK != kSha {
		return ierr("Kernel hash mismatch after upload")
	}
	e.log("ok", "Kernel uploaded and hash matches")
	e.log("info", "Uploading ow_root.sqfs to /tmp")
	rootData, err := os.ReadFile(rootPath)
	if err != nil {
		return ierr(errorMessage(err))
	}
	if err = ssh.uploadBytes(rootData, "/tmp/ow_root.sqfs", 240*time.Second); err != nil {
		return err
	}
	remoteR, err := ssh.remoteSHA256("/tmp/ow_root.sqfs", 60*time.Second)
	if err != nil {
		return err
	}
	if remoteR != rSha {
		return ierr("Root filesystem hash mismatch after upload")
	}
	e.log("ok", "Root filesystem uploaded and hash matches")

	e.log("info", "Creating new UBI volumes")
	if _, err = runChecked(ssh, fmt.Sprintf("ubimkvol /dev/ubi0 -N kernel_ow -s %d", kSize), "Create kernel_ow", 120*time.Second); err != nil {
		return err
	}
	cleanupVols = true
	if _, err = runChecked(ssh, fmt.Sprintf("ubimkvol /dev/ubi0 -N rootfs_ow -s %d", rSize), "Create rootfs_ow", 120*time.Second); err != nil {
		return err
	}
	if _, err = runChecked(ssh, "ubimkvol /dev/ubi0 -N rootfs_data -m", "Create rootfs_data", 120*time.Second); err != nil {
		return err
	}
	script := "for v in kernel_ow rootfs_ow rootfs_data; do " +
		" for d in /sys/class/ubi/ubi0_*; do " +
		"  if [ \"$(cat $d/name 2>/dev/null)\" = \"$v\" ]; then " +
		"   echo \"$v /dev/$(basename $d)\"; " +
		"  fi; " +
		" done; " +
		"done; true"
	out, err := runChecked(ssh, script, "Resolve UBI device nodes", 120*time.Second)
	if err != nil {
		return err
	}
	nodes := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		parts := strings.Fields(line)
		if len(parts) == 2 && strings.HasPrefix(parts[1], "/dev/") {
			nodes[parts[0]] = parts[1]
		}
	}
	for _, key := range []string{"kernel_ow", "rootfs_ow", "rootfs_data"} {
		if nodes[key] == "" {
			return ierrf("Cannot resolve the device node for %s", key)
		}
	}
	e.log("ok", "Volumes created: kernel_ow, rootfs_ow, rootfs_data")

	e.log("info", "Writing kernel_ow")
	if _, err = runChecked(ssh, fmt.Sprintf("ubiupdatevol %s -s %d /tmp/ow_kernel.itb", nodes["kernel_ow"], kSize), "Write kernel_ow", 180*time.Second); err != nil {
		return err
	}
	out, err = runChecked(ssh, fmt.Sprintf("head -c %d %s | sha256sum", kSize, nodes["kernel_ow"]), "Verify kernel_ow", 180*time.Second)
	if err != nil {
		return err
	}
	if fields := strings.Fields(out); len(fields) == 0 || fields[0] != kSha {
		return ierr("Read-back hash mismatch for kernel_ow")
	}
	e.log("ok", "kernel_ow verified")

	e.log("info", "Writing rootfs_ow")
	if _, err = runChecked(ssh, fmt.Sprintf("ubiupdatevol %s -s %d /tmp/ow_root.sqfs", nodes["rootfs_ow"], rSize), "Write rootfs_ow", 240*time.Second); err != nil {
		return err
	}
	out, err = runChecked(ssh, fmt.Sprintf("head -c %d %s | sha256sum", rSize, nodes["rootfs_ow"]), "Verify rootfs_ow", 240*time.Second)
	if err != nil {
		return err
	}
	if fields := strings.Fields(out); len(fields) == 0 || fields[0] != rSha {
		return ierr("Read-back hash mismatch for rootfs_ow")
	}
	e.log("ok", "rootfs_ow verified")

	e.log("info", "Swapping slot names and rebooting")
	if _, err = runChecked(ssh,
		"ubirename /dev/ubi0 kernel kernel_stock kernel_ow kernel rootfs rootfs_stock rootfs_ow rootfs && sync",
		"Rename UBI slots", 120*time.Second); err != nil {
		return err
	}
	cleanupVols = false
	e.log("ok", "Slot names swapped. Stock 4.0.8 remains as kernel_stock/rootfs_stock.")
	e.mu.Lock()
	e.installState["rebooted"] = true
	e.installState["message"] = "Router is rebooting. Wait 1-2 minutes, then connect a LAN port."
	e.installState["completed"] = true
	e.mu.Unlock()
	_, _, _, _ = ssh.run("reboot", 5*time.Second)
	e.log("ok", "Reboot command sent. Connect to 192.168.1.1 after 1-2 minutes.")
	return nil
}

// --------------------------------------------------------------------- restore

func (e *InstallerEngine) restoreRouter(payload map[string]any) error {
	e.mu.Lock()
	if err := e.requireIdleLocked(); err != nil {
		e.mu.Unlock()
		return err
	}
	if e.mode != "restore" {
		e.mu.Unlock()
		return ierr("The router is not in restore mode")
	}
	if strings.TrimSpace(mapStr(payload, "confirm")) != "RESTORE" {
		e.mu.Unlock()
		return ierr("Type RESTORE to confirm the rollback")
	}
	if !truthy(e.connection["connected"]) || !truthy(e.connection["is_root"]) {
		e.mu.Unlock()
		return ierr("Connect with OpenWrt root SSH first")
	}
	if mapStr(e.connection, "platform") != "openwrt" {
		e.mu.Unlock()
		return ierr("Restore needs OpenWrt running on the router")
	}
	e.restoreState["started"] = true
	e.restoreState["completed"] = false
	e.restoreState["message"] = nil
	e.restoreState["verified"] = nil
	e.restoreState["verify_message"] = nil
	e.errMsg = nil
	e.mu.Unlock()
	if e.demo {
		return e.startTask("restore", e.demoRestore)
	}
	return e.startTask("restore", e.realRestore)
}

func (e *InstallerEngine) demoRestore() error {
	e.log("info", "Checking OpenWrt volumes (simulated)")
	time.Sleep(600 * time.Millisecond)
	e.log("info", "Swapping kernel/rootfs with kernel_stock/rootfs_stock (simulated)")
	time.Sleep(600 * time.Millisecond)
	e.mu.Lock()
	e.restoreState["completed"] = true
	e.restoreState["message"] = "Router rebooted into stock 4.0.8 (simulated)"
	e.mu.Unlock()
	e.log("ok", "Stock firmware is active again (simulated)")
	return nil
}

func (e *InstallerEngine) realRestore() error {
	e.mu.Lock()
	host := e.host
	password := e.password
	e.mu.Unlock()
	ssh, _ := trySSHLogin(host, password, []string{"root", "ubnt"}, 6*time.Second)
	if ssh == nil {
		return ierr("SSH root login failed before restore")
	}
	defer ssh.close()
	info, err := inspectSSH(ssh)
	if err != nil {
		return err
	}
	uid, uidOK := info["uid"].(int)
	if mapStr(info, "platform") != "openwrt" || !uidOK || uid != 0 {
		return ierr("Router is not OpenWrt running as root")
	}
	volumes, err := collectVolumes(ssh)
	if err != nil {
		return err
	}
	names := namesSet(stringSlice(volumes["names"]))
	for _, needed := range []string{"kernel", "rootfs", "kernel_stock", "rootfs_stock"} {
		if !names[needed] {
			return ierrf("Volume '%s' is missing. Stock slots are not available; use the UART/recovery path.", needed)
		}
	}
	for _, conflict := range []string{"kernel_ow", "rootfs_ow"} {
		if names[conflict] {
			return ierrf("Volume '%s' already exists. Check the layout before renaming.", conflict)
		}
	}
	e.log("info", "Swapping OpenWrt slots back to stock")
	if _, err = runChecked(ssh,
		"ubirename /dev/ubi0 kernel kernel_ow kernel_stock kernel rootfs rootfs_ow rootfs_stock rootfs && sync",
		"Rename UBI slots", 120*time.Second); err != nil {
		return err
	}
	e.mu.Lock()
	e.restoreState["completed"] = true
	e.restoreState["message"] = "Router is rebooting into stock 4.0.8."
	e.mu.Unlock()
	_, _, _, _ = ssh.run("reboot", 5*time.Second)
	e.log("ok", "Stock firmware restored. Router IP returns to 192.168.170.1.")
	return nil
}

// -------------------------------------------------------------- reboot watcher

func (e *InstallerEngine) markVerified(name string, verified any, message any) {
	e.mu.Lock()
	if name == "install" {
		e.installState["verified"] = verified
		e.installState["verify_message"] = message
	} else {
		e.restoreState["verified"] = verified
		e.restoreState["verify_message"] = message
	}
	e.mu.Unlock()
}

func probeAfterReboot(name string) bool {
	if name == "restore" {
		return httpsAnswers("192.168.170.1", 443, 2500*time.Millisecond)
	}
	// Fresh OpenWrt has no SSH password yet, so SSH login with an empty
	// password fails. LuCI over HTTP is up as soon as the system boots.
	if luciAnswers("192.168.1.1", 80, 2500*time.Millisecond) {
		return true
	}
	ssh, _ := trySSHLogin("192.168.1.1", "", []string{"root"}, 4*time.Second)
	if ssh == nil {
		return false
	}
	defer ssh.close()
	info, err := inspectSSH(ssh)
	if err != nil {
		return false
	}
	return mapStr(info, "platform") == "openwrt"
}

func (e *InstallerEngine) watchAfterReboot(name string) error {
	host := "192.168.1.1"
	label := "OpenWrt"
	if name != "install" {
		host = "192.168.170.1"
		label = "stock 4.0.8"
	}
	e.mu.Lock()
	if e.task != nil {
		e.task["phase"] = "verify"
		e.task["message"] = fmt.Sprintf("Waiting for %s at %s. The router reboots in 1-2 minutes.", label, host)
	}
	e.mu.Unlock()
	e.log("info", fmt.Sprintf("Watching %s for %s after the reboot (up to 6 minutes)", host, label))
	deadline := time.Now().Add(360 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		time.Sleep(4 * time.Second)
		if probeAfterReboot(name) {
			ready = true
			break
		}
	}
	if ready {
		message := fmt.Sprintf("%s answered at %s after the reboot. The restore succeeded.", label, host)
		if name == "install" {
			message = fmt.Sprintf("OpenWrt answered at %s after the reboot. The install succeeded.", host)
		}
		e.markVerified(name, true, message)
		e.log("ok", message)
		return nil
	}
	address := "192.168.1.1"
	if name != "install" {
		address = "192.168.170.1"
	}
	message := fmt.Sprintf(
		"%s did not answer at %s within 6 minutes. Check the LAN cable and the computer IP; it should get a new DHCP address. The router may still be booting: check the router, then run Check connection on the Connect page.",
		label, address,
	)
	e.markVerified(name, false, message)
	return ierr(message)
}

func (e *InstallerEngine) demoWatchAfterReboot(name string) {
	host := "192.168.1.1"
	label := "OpenWrt"
	if name != "install" {
		host = "192.168.170.1"
		label = "stock 4.0.8"
	}
	e.mu.Lock()
	if e.task != nil {
		e.task["phase"] = "verify"
		e.task["message"] = fmt.Sprintf("Waiting for %s at %s (simulated).", label, host)
	}
	e.mu.Unlock()
	e.log("info", fmt.Sprintf("Watching %s for %s (simulated)", host, label))
	time.Sleep(1500 * time.Millisecond)
	message := fmt.Sprintf("%s answered at %s (simulated).", label, host)
	e.markVerified(name, true, message)
	e.log("ok", message)
}

// -------------------------------------------------------------------- shutdown

func (e *InstallerEngine) cleanup() {
	e.mu.Lock()
	e.password = ""
	e.mu.Unlock()
	_ = os.RemoveAll(e.tempDir)
	cleanupBundledTools()
}

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = deepCopy(val)
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = val
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = deepCopy(val)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(t))
		for i, m := range t {
			out[i] = deepCopy(m).(map[string]any)
		}
		return out
	case []map[string]string:
		out := make([]map[string]string, len(t))
		copy(out, t)
		return out
	case []string:
		out := make([]string, len(t))
		copy(out, t)
		return out
	case []byte:
		out := make([]byte, len(t))
		copy(out, t)
		return out
	}
	return v
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func asInt64(v any, fallback int64) int64 {
	switch t := v.(type) {
	case int:
		return int64(t)
	case int64:
		return t
	case float64:
		return int64(t)
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return n
		}
	}
	return fallback
}
