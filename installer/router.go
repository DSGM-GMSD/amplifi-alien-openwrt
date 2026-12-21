package main

// Router access helpers for the portable installer.
// Ported from alien_installer/router.py, using golang.org/x/crypto/ssh
// instead of paramiko.

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

func tcpOpen(host string, port int, timeout time.Duration) bool {
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// httpsAnswers is true when an HTTPS server answers on host:port.
func httpsAnswers(host string, port int, timeout time.Duration) bool {
	if timeout <= 0 {
		timeout = 2500 * time.Millisecond
	}
	raw, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	if err != nil {
		return false
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(timeout))
	tlsConn := tls.Client(raw, &tls.Config{InsecureSkipVerify: true, ServerName: host}) //nolint:gosec // router self-signed certificate
	if err := tlsConn.Handshake(); err != nil {
		return false
	}
	req := "HEAD / HTTP/1.0\r\nHost: " + host + "\r\n\r\n"
	if _, err := tlsConn.Write([]byte(req)); err != nil {
		return false
	}
	buf := make([]byte, 64)
	n, err := tlsConn.Read(buf)
	if err != nil && n == 0 {
		return false
	}
	return strings.HasPrefix(string(buf[:n]), "HTTP/")
}

func ubusCall(client *http.Client, endpoint, session, obj, method string, args map[string]any) (map[string]any, error) {
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "call",
		"params":  []any{session, obj, method, args},
	}
	data, err := marshalCompact(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest("POST", endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// luciSetPassword sets an OpenWrt password through LuCI when the account has no password.
func luciSetPassword(host, username, password string, port int, timeout time.Duration) (bool, error) {
	if port == 0 {
		port = 80
	}
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	endpoint := fmt.Sprintf("http://%s/ubus", net.JoinHostPort(host, strconv.Itoa(port)))
	client := &http.Client{Timeout: timeout}
	login, err := ubusCall(client, endpoint, "00000000000000000000000000000000", "session", "login", map[string]any{
		"username": username,
		"password": "",
	})
	if err != nil {
		return false, err
	}
	result, ok := login["result"].([]any)
	if !ok || len(result) < 2 {
		return false, nil
	}
	if code, ok := intFromAny(result[0]); !ok || code != 0 {
		return false, nil
	}
	sessionObj, ok := result[1].(map[string]any)
	if !ok {
		return false, nil
	}
	session := mapStr(sessionObj, "ubus_rpc_session")
	if session == "" {
		return false, nil
	}
	changed, err := ubusCall(client, endpoint, session, "luci", "setPassword", map[string]any{
		"username": username,
		"password": password,
	})
	if err != nil {
		return false, err
	}
	res, ok := changed["result"].([]any)
	if !ok || len(res) < 2 {
		return false, nil
	}
	if code, ok := intFromAny(res[0]); !ok || code != 0 {
		return false, nil
	}
	detail, ok := res[1].(map[string]any)
	if !ok {
		return false, nil
	}
	return truthy(detail["result"]), nil
}

// luciAnswers is true when OpenWrt LuCI answers over HTTP on host:port.
func luciAnswers(host string, port int, timeout time.Duration) bool {
	if timeout <= 0 {
		timeout = 2500 * time.Millisecond
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	req := "GET /cgi-bin/luci/ HTTP/1.0\r\nHost: " + host + "\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		return false
	}
	var data []byte
	buf := make([]byte, 1024)
	for len(data) < 4096 {
		n, err := conn.Read(buf)
		if n > 0 {
			data = append(data, buf[:n]...)
		}
		if err != nil {
			break
		}
	}
	if !strings.HasPrefix(string(data), "HTTP/") {
		return false
	}
	text := strings.ToLower(string(data))
	return strings.Contains(text, "x-luci-login-required") || strings.Contains(text, "cgi-bin/luci")
}

// localIPFor returns the local address that routes to host, if there is one.
func localIPFor(host string) string {
	conn, err := net.DialTimeout("udp4", net.JoinHostPort(host, "443"), 2*time.Second)
	if err != nil {
		return ""
	}
	defer conn.Close()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr.IP == nil {
		return ""
	}
	ip := addr.IP.String()
	if ip == "" || strings.HasPrefix(ip, "127.") || ip == "0.0.0.0" {
		return ""
	}
	return ip
}

// routerSSH is a small SSH wrapper that avoids SFTP on stock Dropbear.
type routerSSH struct {
	host     string
	user     string
	password string
	port     int
	timeout  time.Duration
	client   *ssh.Client
}

func newRouterSSH(host, user, password string, port int, timeout time.Duration) *routerSSH {
	if port == 0 {
		port = 22
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &routerSSH{host: host, user: user, password: password, port: port, timeout: timeout}
}

func (s *routerSSH) connect() (*routerSSH, error) {
	cfg := &ssh.ClientConfig{
		User: s.user,
		Auth: []ssh.AuthMethod{
			ssh.Password(s.password),
			ssh.KeyboardInteractive(func(_ string, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = s.password
				}
				return answers, nil
			}),
		},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // local router, TOFU like paramiko AutoAddPolicy
		Timeout:         s.timeout,
	}
	addr := net.JoinHostPort(s.host, strconv.Itoa(s.port))
	raw, err := net.DialTimeout("tcp", addr, s.timeout)
	if err != nil {
		return nil, err
	}
	_ = raw.SetDeadline(time.Now().Add(s.timeout))
	conn, chans, reqs, err := ssh.NewClientConn(raw, addr, cfg)
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	_ = raw.SetDeadline(time.Time{})
	s.client = ssh.NewClient(conn, chans, reqs)
	return s, nil
}

func (s *routerSSH) close() {
	if s.client != nil {
		_ = s.client.Close()
		s.client = nil
	}
}

func (s *routerSSH) runBytes(command string, timeout time.Duration) (int, []byte, string, error) {
	if s.client == nil {
		return -1, nil, "", rerr("SSH is not connected")
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	sess, err := s.client.NewSession()
	if err != nil {
		return -1, nil, "", err
	}
	defer sess.Close()
	var outBuf, errBuf bytes.Buffer
	sess.Stdout = &outBuf
	sess.Stderr = &errBuf
	done := make(chan error, 1)
	go func() { done <- sess.Run(command) }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var runErr error
	select {
	case runErr = <-done:
	case <-timer.C:
		_ = sess.Close()
		<-done
		return -1, outBuf.Bytes(), errBuf.String(), fmt.Errorf("timeout after %.0fs", timeout.Seconds())
	}
	rc := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*ssh.ExitError); ok {
			rc = exitErr.ExitStatus()
		} else {
			return -1, outBuf.Bytes(), errBuf.String(), runErr
		}
	}
	return rc, outBuf.Bytes(), errBuf.String(), nil
}

func (s *routerSSH) run(command string, timeout time.Duration) (int, string, string, error) {
	rc, data, errText, err := s.runBytes(command, timeout)
	return rc, string(data), errText, err
}

func (s *routerSSH) uploadBytes(data []byte, remotePath string, timeout time.Duration) error {
	if s.client == nil {
		return rerr("SSH is not connected")
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	sess, err := s.client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	var errBuf bytes.Buffer
	sess.Stderr = &errBuf
	stdin, err := sess.StdinPipe()
	if err != nil {
		return err
	}
	if err := sess.Start("umask 077; cat > " + shQuote(remotePath)); err != nil {
		return err
	}
	writeDone := make(chan error, 1)
	go func() {
		_, werr := stdin.Write(data)
		cerr := stdin.Close()
		if werr == nil {
			werr = cerr
		}
		writeDone <- werr
	}()
	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-timer.C:
		_ = sess.Close()
		<-done
		<-writeDone
		return fmt.Errorf("Upload to %s failed: timeout", remotePath)
	}
	werr := <-writeDone
	if waitErr != nil {
		detail := strings.TrimSpace(errBuf.String())
		if detail == "" && werr != nil {
			detail = werr.Error()
		}
		if detail == "" {
			if exitErr, ok := waitErr.(*ssh.ExitError); ok {
				detail = fmt.Sprintf("exit status %d", exitErr.ExitStatus())
			} else {
				detail = waitErr.Error()
			}
		}
		return fmt.Errorf("Upload to %s failed: %s", remotePath, detail)
	}
	return nil
}

func (s *routerSSH) remoteSHA256(remotePath string, timeout time.Duration) (string, error) {
	rc, out, errText, err := s.run("sha256sum "+shQuote(remotePath), timeout)
	if err != nil {
		return "", err
	}
	if rc != 0 {
		return "", rerrf("Cannot hash %s: %s", remotePath, strings.TrimSpace(errText))
	}
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return "", rerrf("Cannot hash %s: empty output", remotePath)
	}
	return strings.ToLower(fields[0]), nil
}

// stockWebFirmware logs in to stock AmpliFi HTTPS and reads the firmware version.
func stockWebFirmware(host, password string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	cookie, _, err := stockWebLogin(host, password, 40*time.Second)
	if err != nil {
		return "", rerrf("Cannot log in to the stock web interface: %v", err)
	}
	status, _, body, err := stockReq(host, "GET", "/support.php", cookie, nil, "", timeout)
	if err != nil {
		return "", rerrf("Cannot log in to the stock web interface: %v", err)
	}
	if status != 200 {
		return "", rerrf("Stock web interface returned HTTP %d", status)
	}
	html := string(body)
	re1 := regexp.MustCompile(`(?is)Current firmware version.*?<strong>\s*([^<]+?)\s*</strong>`)
	re2 := regexp.MustCompile(`(?i)firmware[^0-9]{0,80}(4\.\d+\.\d+)`)
	if m := re1.FindStringSubmatch(html); m != nil {
		return strings.TrimSpace(m[1]), nil
	}
	if m := re2.FindStringSubmatch(html); m != nil {
		return strings.TrimSpace(m[1]), nil
	}
	return "", nil
}

func parseOpenWRTRelease(text string) map[string]string {
	result := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		idx := strings.Index(line, "=")
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		value := strings.Trim(strings.TrimSpace(line[idx+1:]), `'"`)
		if strings.HasPrefix(key, "DISTRIB_") || key == "ID" || key == "VERSION_ID" || key == "PRETTY_NAME" {
			result[key] = value
		}
	}
	return result
}

func inspectSSH(ssh *routerSSH) (map[string]any, error) {
	script := `echo __OS__; uname -s 2>/dev/null; uname -m 2>/dev/null; ` +
		`cat /etc/openwrt_release 2>/dev/null || true; ` +
		`echo __OSREL__; cat /etc/os-release 2>/dev/null || true; ` +
		`echo __ID__; id -u; id -un; ` +
		`echo __DT__; tr -d '\0' < /proc/device-tree/model 2>/dev/null || true`
	rc, out, errText, err := ssh.run(script, 20*time.Second)
	if err != nil {
		return nil, err
	}
	if rc != 0 {
		return nil, rerrf("Router inspection failed: %s", strings.TrimSpace(errText))
	}
	sections := map[string]string{}
	current := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "__") && strings.HasSuffix(line, "__") && len(line) >= 4 {
			current = strings.Trim(line, "_")
			sections[current] = ""
		} else if current != "" {
			sections[current] += line + "\n"
		}
	}
	release := parseOpenWRTRelease(sections["OS"] + sections["OSREL"])
	idLines := []string{}
	for _, l := range strings.Split(sections["ID"], "\n") {
		if t := strings.TrimSpace(l); t != "" {
			idLines = append(idLines, t)
		}
	}
	var uid any
	if len(idLines) > 0 {
		if n, err := strconv.Atoi(idLines[0]); err == nil {
			uid = n
		}
	}
	username := ssh.user
	if len(idLines) > 1 {
		username = idLines[1]
	}
	dtModel := strings.TrimSpace(sections["DT"])
	distribID := release["DISTRIB_ID"]
	distribRelease := release["DISTRIB_RELEASE"]
	description := release["DISTRIB_DESCRIPTION"]
	if description == "" {
		description = release["PRETTY_NAME"]
	}
	var platform, model, distro string
	if distribID == "AFi-ALN-R" {
		platform = "stock"
		model = "AFi-ALN-R"
		if distribRelease != "" {
			distro = "AmpliFi stock " + distribRelease
		} else {
			distro = "AmpliFi stock"
		}
	} else if strings.Contains(strings.ToLower(distribID+" "+description), "openwrt") {
		platform = "openwrt"
		if strings.Contains(strings.ToLower(dtModel), "amplifi") || strings.Contains(strings.ToLower(description), "afi-aln-r") {
			model = "AFi-ALN-R"
		} else {
			model = dtModel
		}
		if description != "" {
			distro = description
		} else {
			distro = "OpenWrt"
		}
	} else {
		platform = "unknown"
		if dtModel != "" {
			model = dtModel
		} else if distribID != "" {
			model = distribID
		} else {
			model = "Unknown"
		}
		if description != "" {
			distro = description
		} else {
			distro = "Unknown system"
		}
	}
	isRoot := false
	if n, ok := uid.(int); ok && n == 0 {
		isRoot = true
	}
	return map[string]any{
		"platform":   platform,
		"model":      model,
		"firmware":   nilIfEmpty(distribRelease),
		"distro":     distro,
		"uid":        uid,
		"username":   username,
		"is_root":    isRoot,
		"dt_model":   dtModel,
		"release_id": distribID,
	}, nil
}

func collectVolumes(ssh *routerSSH) (map[string]any, error) {
	script := `echo __VOLS__; ` +
		`for d in /sys/class/ubi/ubi0_*; do ` +
		`  [ -d "$d" ] || continue; ` +
		`  n=$(cat "$d/name" 2>/dev/null); ` +
		`  b=$(cat "$d/data_bytes" 2>/dev/null); ` +
		`  [ -n "$n" ] && echo "VOL|$(basename $d)|$n|$b"; ` +
		`done; ` +
		`echo __UBI__; ` +
		`for f in total_eraseblocks avail_eraseblocks eraseblock_size bad_peb_count; do ` +
		`  printf '%s=%s\n' "$f" "$(cat /sys/class/ubi/ubi0/$f 2>/dev/null)"; ` +
		`done; ` +
		`echo __UBINFO__; ubinfo /dev/ubi0 2>/dev/null || true`
	rc, out, errText, err := ssh.run(script, 20*time.Second)
	if err != nil {
		return nil, err
	}
	if rc != 0 {
		return nil, rerrf("Cannot read UBI volumes: %s", strings.TrimSpace(errText))
	}
	volumes := []map[string]any{}
	ubi := map[string]any{}
	section := ""
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		if strings.HasPrefix(line, "__") && strings.HasSuffix(line, "__") && len(line) >= 4 {
			section = strings.Trim(line, "_")
			continue
		}
		if section == "VOLS" && strings.HasPrefix(line, "VOL|") {
			parts := strings.Split(line, "|")
			if len(parts) >= 4 {
				var bytesVal any
				if parts[3] != "" {
					if n, err := strconv.Atoi(parts[3]); err == nil && n >= 0 {
						bytesVal = n
					}
				}
				volumes = append(volumes, map[string]any{
					"device": parts[1],
					"name":   parts[2],
					"bytes":  bytesVal,
				})
			}
		} else if section == "UBI" && strings.Contains(line, "=") {
			idx := strings.Index(line, "=")
			key := line[:idx]
			value := strings.TrimSpace(line[idx+1:])
			if value != "" {
				if n, err := strconv.Atoi(value); err == nil && n >= 0 {
					ubi[key] = n
				}
			}
		}
	}
	// Some UBI kernels do not expose sysfs counters; fall back to ubinfo text.
	if _, ok := ubi["avail_eraseblocks"]; !ok {
		text := out
		if idx := strings.Index(out, "__UBINFO__"); idx >= 0 {
			text = out[idx+len("__UBINFO__"):]
		}
		patterns := []struct {
			key string
			re  *regexp.Regexp
		}{
			{"total_eraseblocks", regexp.MustCompile(`(?i)Total amount of eraseblocks:\s+(\d+)`)},
			{"avail_eraseblocks", regexp.MustCompile(`(?i)Amount of available logical eraseblocks:\s+(\d+)`)},
			{"eraseblock_size", regexp.MustCompile(`(?i)Minimum input/output unit size:\s+(\d+)`)},
			{"bad_peb_count", regexp.MustCompile(`(?i)Bad PEB count:\s+(\d+)`)},
		}
		for _, p := range patterns {
			if m := p.re.FindStringSubmatch(text); m != nil {
				if n, err := strconv.Atoi(m[1]); err == nil {
					ubi[p.key] = n
				}
			}
		}
	}
	nameSet := map[string]bool{}
	for _, v := range volumes {
		if name, ok := v["name"].(string); ok {
			nameSet[name] = true
		}
	}
	names := make([]string, 0, len(nameSet))
	for name := range nameSet {
		names = append(names, name)
	}
	sort.Strings(names)
	return map[string]any{"volumes": volumes, "ubi": ubi, "names": names}, nil
}

func collectTmpFreeKB(ssh *routerSSH) (int, bool) {
	rc, out, _, err := ssh.run("df -Pk /tmp 2>/dev/null | awk 'NR==2 {print $4}'", 10*time.Second)
	if err != nil || rc != 0 {
		return 0, false
	}
	text := strings.TrimSpace(out)
	if text == "" {
		return 0, false
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// trySSHLogin returns the first working SSH connection, preferring the stock ubnt user.
func trySSHLogin(host, password string, usernames []string, timeout time.Duration) (*routerSSH, string) {
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	if !tcpOpen(host, 22, 1500*time.Millisecond) {
		return nil, ""
	}
	lastError := ""
	for _, user := range usernames {
		ssh, err := newRouterSSH(host, user, password, 22, timeout).connect()
		if err == nil {
			return ssh, user
		}
		lastError = errorMessage(err)
	}
	return nil, lastError
}
