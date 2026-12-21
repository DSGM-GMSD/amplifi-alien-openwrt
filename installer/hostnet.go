package main

// Host network checks: warn when the computer uses a static IP address on the
// active network adapter. Stock 4.0.8 and OpenWrt use different LAN subnets,
// so a manual address can leave the computer without the router or Internet
// after the reboot.

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func newHostNetworkInfo() map[string]any {
	return map[string]any{
		"supported": false,
		"interface": "",
		"ipv4":      "",
		"gateway":   "",
		"static_ip": false,
		"source":    "",
		"error":     nil,
	}
}

func detectHostNetwork() map[string]any {
	info := newHostNetworkInfo()
	switch runtime.GOOS {
	case "windows":
		detectHostNetworkWindows(info)
	case "darwin":
		detectHostNetworkDarwin(info)
	case "linux":
		detectHostNetworkLinux(info)
	default:
		info["error"] = "Host network detection is not supported on this system"
	}
	return info
}

type windowsNetPick struct {
	Description string `json:"Description"`
	DHCPEnabled bool   `json:"DHCPEnabled"`
	IP          string `json:"IP"`
	Gateway     string `json:"Gateway"`
}

func detectHostNetworkWindows(info map[string]any) {
	script := `[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; ` +
		`$phys=@(Get-CimInstance Win32_NetworkAdapter -Filter "PhysicalAdapter=True AND NetConnectionStatus=2" | ForEach-Object {$_.Index}); ` +
		`$cfgs=@(Get-CimInstance Win32_NetworkAdapterConfiguration -Filter "IPEnabled=True" | Where-Object { $_.DefaultIPGateway -and (@($_.IPAddress | Where-Object { $_ -match '^\d+\.\d+\.\d+\.\d+$' }).Count -gt 0) }); ` +
		`$pick=@($cfgs | Where-Object { $phys -contains $_.Index }); if ($pick.Count -eq 0) { $pick = $cfgs }; ` +
		`$pick | ForEach-Object { [pscustomobject]@{ Description=$_.Description; DHCPEnabled=[bool]$_.DHCPEnabled; ` +
		`IP=(@($_.IPAddress | Where-Object { $_ -match '^\d+\.\d+\.\d+\.\d+$' })[0]); ` +
		`Gateway=(@($_.DefaultIPGateway | Where-Object { $_ -match '^\d+\.\d+\.\d+\.\d+$' })[0]) } } | Select-Object -First 1 | ConvertTo-Json -Compress`
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			info["error"] = "PowerShell timed out while checking the network adapter"
		} else {
			info["error"] = "Could not read the Windows network adapter state"
		}
		return
	}
	text := strings.TrimSpace(string(out))
	if text == "" || text == "null" {
		info["error"] = "No active IPv4 adapter with a default gateway was found"
		return
	}
	var pick windowsNetPick
	if err := json.Unmarshal([]byte(text), &pick); err != nil {
		info["error"] = "Could not parse the Windows network adapter state"
		return
	}
	info["supported"] = true
	info["source"] = "windows"
	info["interface"] = pick.Description
	info["ipv4"] = pick.IP
	info["gateway"] = pick.Gateway
	info["static_ip"] = !pick.DHCPEnabled
}

func detectHostNetworkDarwin(info map[string]any) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "route", "-n", "get", "default").Output()
	if err != nil {
		info["error"] = "Could not read the default route"
		return
	}
	iface, gateway := "", ""
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if value, ok := strings.CutPrefix(line, "interface:"); ok {
			iface = strings.TrimSpace(value)
		}
		if value, ok := strings.CutPrefix(line, "gateway:"); ok {
			gateway = strings.TrimSpace(value)
		}
	}
	if iface == "" {
		info["error"] = "No active default route was found"
		return
	}
	ipOut, _ := exec.CommandContext(ctx, "ipconfig", "getifaddr", iface).Output()
	ip := strings.TrimSpace(string(ipOut))
	packet, packetErr := exec.CommandContext(ctx, "ipconfig", "getpacket", iface).Output()
	info["supported"] = true
	info["source"] = "darwin"
	info["interface"] = iface
	info["ipv4"] = ip
	info["gateway"] = gateway
	if packetErr == nil && strings.TrimSpace(string(packet)) != "" {
		info["static_ip"] = false
	} else if ip != "" {
		info["static_ip"] = true
	}
}

func detectHostNetworkLinux(info map[string]any) {
	file, err := os.Open("/proc/net/route")
	if err != nil {
		info["error"] = "Could not read /proc/net/route"
		return
	}
	defer file.Close()
	iface, gateway, bestMetric := "", "", int64(1<<62)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 7 || fields[1] != "00000000" {
			continue
		}
		metric, _ := strconv.ParseInt(fields[6], 10, 64)
		if iface != "" && metric >= bestMetric {
			continue
		}
		raw, err := hex.DecodeString(fields[2])
		if err != nil || len(raw) != 4 {
			continue
		}
		gw := net.IPv4(raw[3], raw[2], raw[1], raw[0]).String()
		iface, gateway, bestMetric = fields[0], gw, metric
	}
	if iface == "" {
		info["error"] = "No active IPv4 default route was found"
		return
	}
	ip := ""
	if netIf, err := net.InterfaceByName(iface); err == nil {
		if addrs, err := netIf.Addrs(); err == nil {
			for _, addr := range addrs {
				if ipNet, ok := addr.(*net.IPNet); ok && ipNet.IP.To4() != nil {
					ip = ipNet.IP.To4().String()
					break
				}
			}
		}
	}
	if isDHCPLeaseLinux(iface) {
		info["supported"] = true
		info["source"] = "linux"
		info["interface"] = iface
		info["ipv4"] = ip
		info["gateway"] = gateway
		info["static_ip"] = false
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if nmcli, err := exec.LookPath("nmcli"); err == nil {
		connOut, err := exec.CommandContext(ctx, nmcli, "-t", "-f", "NAME,DEVICE", "connection", "show", "--active").Output()
		if err == nil {
			for _, line := range strings.Split(string(connOut), "\n") {
				parts := strings.SplitN(strings.TrimSpace(line), ":", 2)
				if len(parts) != 2 || parts[1] != iface {
					continue
				}
				methodOut, err := exec.CommandContext(ctx, nmcli, "-g", "ipv4.method", "connection", "show", "id", parts[0]).Output()
				if err != nil {
					break
				}
				method := strings.TrimSpace(string(methodOut))
				if method == "manual" || method == "auto" {
					info["supported"] = true
					info["source"] = "linux"
					info["interface"] = iface
					info["ipv4"] = ip
					info["gateway"] = gateway
					info["static_ip"] = method == "manual"
					return
				}
			}
		}
	}
	info["error"] = "Could not confirm whether this Linux connection uses DHCP"
}

func isDHCPLeaseLinux(iface string) bool {
	if netIf, err := net.InterfaceByName(iface); err == nil {
		index := strconv.Itoa(netIf.Index)
		entries, _ := filepath.Glob(filepath.Join("/run/systemd/netif/leases", "*"))
		for _, path := range entries {
			if filepath.Base(path) == index {
				return true
			}
			if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), "INTERFACE="+iface) {
				return true
			}
		}
	}
	entries, _ := filepath.Glob(filepath.Join("/var/lib/dhcp", "dhclient*.leases"))
	needle := fmt.Sprintf(`interface "%s"`, iface)
	for _, path := range entries {
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), needle) {
			return true
		}
	}
	return false
}
