"""State machine and router operations for AlienWRT Installer."""
from __future__ import annotations

import hashlib
import ipaddress
import json
import os
import platform
import re
import shlex
import shutil
import socket
import stat
import subprocess
import tempfile
import threading
import time
import urllib.request
from collections import deque
from datetime import datetime
from pathlib import Path
from typing import Any, Callable

from . import manifest as manifest_mod
from . import rooting
from .router import (
    RouterError,
    RouterSSH,
    collect_tmp_free_kb,
    collect_volumes,
    has_paramiko,
    https_answers,
    inspect_ssh,
    local_ip_for,
    luci_answers,
    luci_set_password,
    stock_web_firmware,
    try_ssh_login,
    tcp_open,
)

APP_VERSION = "0.1.0-preview"


class InstallerError(RuntimeError):
    pass


class InstallerEngine:
    def __init__(self, manifest: dict, *, demo: bool = False,
                 image_path: str | None = None):
        self.manifest = manifest
        self.demo = demo
        self.lock = threading.RLock()
        self.logs: deque[dict[str, Any]] = deque(maxlen=800)
        self.busy = False
        self.task: dict[str, Any] | None = None
        self.error: str | None = None
        self.mode = "install"
        self.mode_chosen = False
        self.host = "192.168.170.1"
        self.pc_ip = ""
        self._password = ""
        self.temp_dir = Path(tempfile.mkdtemp(prefix="alien-installer-"))
        self.connection = self._empty_connection()
        self.root = {"done": False, "method": None}
        self.backup = {"done": False, "path": None, "files": [], "simulated": False}
        self.image = {"ready": False, "source": None, "error": None}
        self.extras = {"selected": self._default_extras(), "saved": False}
        self.setup = self._default_setup()
        self.install = {
            "started": False, "completed": False, "rebooted": False,
            "failed": False, "message": None, "target_host": None,
            "verified": None, "verify_message": None,
        }
        self.restore = {
            "started": False, "completed": False, "message": None,
            "verified": None, "verify_message": None,
        }
        self.finish = {"post_installed": [], "applied": [], "post_error": None}
        self.host_network = self._detect_host_network()
        self._log("info", "AlienWRT Installer preview ready. No router has been contacted." if not demo
                  else "Demo mode: every action is simulated and no router is contacted.")
        if demo:
            self._set_demo_image()
        else:
            self._load_initial_image(image_path)

    # ------------------------------------------------------------------ state
    @staticmethod
    def _default_setup() -> dict[str, Any]:
        return {
            "saved": False,
            "temp_unit": "c",
            "day_brightness": 100,
            "night_mode": False,
            "night_start": "23:00",
            "night_end": "07:00",
            "timezone": "",
            "root_password": "",
            "wifi_enable": True,
            "wifi_band_mode": "combined",
            "wifi_ssid": "",
            "wifi_ssid_5g": "",
            "wifi_ssid_24g": "",
            "wifi_security": "sae-mixed",
            "wifi_key": "",
            "wifi_country": "",
        }

    def _setup_public(self) -> dict[str, Any]:
        public = {k: v for k, v in self.setup.items()
                  if k not in ("root_password", "wifi_key")}
        public["has_root_password"] = bool(self.setup.get("root_password"))
        public["has_wifi_key"] = bool(self.setup.get("wifi_key"))
        return public

    def _empty_connection(self) -> dict[str, Any]:
        return {
            "checked": False, "connected": False, "host": self.host,
            "pc_ip": self.pc_ip, "platform": None, "model": None,
            "firmware": None, "distro": None, "ssh_ready": False,
            "is_root": False, "ssh_user": None, "volumes": [], "ubi": {},
            "tmp_free_kb": None, "error": None, "compatible": False,
            "warnings": [],
        }

    def _log(self, level: str, text: str) -> None:
        with self.lock:
            cleaned = text
            if self._password:
                cleaned = cleaned.replace(self._password, "***")
            self.logs.append({
                "time": datetime.now().strftime("%H:%M:%S"),
                "level": level,
                "text": cleaned,
            })

    def log_callback(self, level: str, text: str) -> None:
        self._log(level, text)

    def _set_demo_image(self) -> None:
        rel = self.manifest["release"]
        self.image = {
            "ready": True,
            "source": "Demo image",
            "filename": rel["asset"],
            "sha256": rel["sha256"],
            "size": rel["size"],
            "members": rel["members"],
            "release": {
                "name": rel["name"], "version": rel["version"],
                "kernel": rel["kernel"], "notes": rel["notes"],
            },
            "error": None,
        }

    def _load_initial_image(self, image_path: str | None) -> None:
        candidate = manifest_mod.find_default_image(self.manifest, image_path)
        if candidate is not None:
            self.set_image_file(candidate, "Local build" if image_path else "Bundled image")

    def _extra_options(self) -> list[dict[str, Any]]:
        options = []
        for entry in self.manifest.get("extras", []):
            in_image = set(entry.get("in_image", []))
            missing = [p for p in entry["packages"] if p not in in_image]
            has_kmod = any(p.startswith("kmod-") for p in missing)
            installable = bool(entry.get("installable", True)) and not has_kmod
            if not missing:
                status = "included"
            elif not installable:
                status = "needs-image"
            else:
                status = "installable"
            options.append({
                "id": entry["id"], "label": entry["label"],
                "description": entry["description"],
                "missing": missing, "status": status,
                "removable": list(entry.get("removable", [])),
                "default": bool(entry.get("default")),
                "installable": installable,
            })
        return options

    def _default_extras(self) -> list[str]:
        return [
            o["id"] for o in self._extra_options()
            if o["status"] == "included"
            or (o.get("default") and o["status"] == "installable")
        ]

    def _steps(self) -> list[dict[str, str]]:
        conn = self.connection
        if self.mode == "install":
            connect_ok = bool(conn["checked"] and conn["connected"] and conn["compatible"])
            root_ok = bool(conn.get("is_root") and self.root["done"])
            prepare_ok = bool(self.backup["done"] and self.image.get("ready"))
            extras_ok = bool(self.extras["saved"])
            setup_ok = bool(self.setup["saved"])
            install_ok = bool(self.install["completed"])
            defs = [
                ("overview", "Start", self.mode_chosen, True),
                ("connect", "Connect", connect_ok, self.mode_chosen),
                ("root", "Root access", root_ok, connect_ok),
                ("prepare", "Backup and image", prepare_ok, root_ok),
                ("extras", "Extras", extras_ok, prepare_ok),
                ("setup", "Settings", setup_ok, prepare_ok and extras_ok),
                ("install", "Install", install_ok, prepare_ok and extras_ok and setup_ok),
                ("finish", "Finish", False, install_ok),
            ]
        else:
            connect_ok = bool(
                conn["checked"] and conn["connected"] and conn["compatible"]
                and conn["platform"] == "openwrt" and conn.get("is_root")
            )
            restore_ok = bool(self.restore["completed"])
            defs = [
                ("overview", "Start", self.mode_chosen, True),
                ("connect", "Connect", connect_ok, self.mode_chosen),
                ("restore", "Restore stock", restore_ok, connect_ok),
                ("finish", "Finish", False, restore_ok),
            ]
        steps = []
        current_found = False
        for step_id, label, done, unlocked in defs:
            if not unlocked:
                state = "locked"
            elif done:
                state = "done"
            elif not current_found:
                state = "current"
                current_found = True
            else:
                state = "upcoming"
            steps.append({"id": step_id, "label": label, "state": state})
        return steps

    def _dependencies(self) -> list[dict[str, Any]]:
        return [
            {"id": "paramiko", "label": "SSH library (paramiko)", "ok": has_paramiko(),
             "detail": "Needed for router operations."},
            {"id": "iperf3", "label": "iperf3", "ok": shutil.which("iperf3") is not None,
             "detail": "Needed only for the stock root step."},
            {"id": "openssl", "label": "openssl", "ok": shutil.which("openssl") is not None,
             "detail": "Needed only for the stock root step."},
        ]

    def state(self) -> dict[str, Any]:
        with self.lock:
            release = self.manifest["release"]
            default_backup = str(Path.home() / "AlienBackup" /
                                 ("afi-aln-r-" + datetime.now().strftime("%Y%m%d-%H%M%S")))
            return {
                "demo": self.demo,
                "busy": self.busy,
                "task": self.task,
                "error": self.error,
                "mode": self.mode,
                "mode_chosen": self.mode_chosen,
                "steps": self._steps(),
                "meta": {
                    "name": "AlienWRT Installer",
                    "version": APP_VERSION,
                    "status": self.manifest.get("status", "developer-preview"),
                    "published": False,
                    "platform": platform.system(),
                    "dependencies": self._dependencies(),
                    "default_backup_dir": default_backup,
                    "release": {
                        "name": release["name"], "version": release["version"],
                        "kernel": release["kernel"], "notes": release["notes"],
                        "asset": release["asset"], "sha256": release["sha256"],
                        "size": release["size"], "url": release.get("url"),
                    },
                },
                "host_network": dict(self.host_network),
                "connection": dict(self.connection),
                "root": dict(self.root),
                "backup": dict(self.backup),
                "image": dict(self.image),
                "extras": {**dict(self.extras), "options": self._extra_options()},
                "setup": self._setup_public(),
                "install": dict(self.install),
                "restore": dict(self.restore),
                "finish": dict(self.finish),
                "logs": list(self.logs),
            }

    @staticmethod
    def _detect_host_network() -> dict[str, Any]:
        info: dict[str, Any] = {
            "supported": False, "interface": "", "ipv4": "", "gateway": "",
            "static_ip": False, "source": "", "error": None,
        }
        system = platform.system()
        try:
            if system == "Windows":
                script = (
                    '[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; '
                    '$phys=@(Get-CimInstance Win32_NetworkAdapter -Filter "PhysicalAdapter=True AND NetConnectionStatus=2" | ForEach-Object {$_.Index}); '
                    '$cfgs=@(Get-CimInstance Win32_NetworkAdapterConfiguration -Filter "IPEnabled=True" | Where-Object { $_.DefaultIPGateway -and (@($_.IPAddress | Where-Object { $_ -match \'^\\d+\\.\\d+\\.\\d+\\.\\d+$\' }).Count -gt 0) }); '
                    '$pick=@($cfgs | Where-Object { $phys -contains $_.Index }); if ($pick.Count -eq 0) { $pick = $cfgs }; '
                    '$pick | ForEach-Object { [pscustomobject]@{ Description=$_.Description; DHCPEnabled=[bool]$_.DHCPEnabled; '
                    'IP=(@($_.IPAddress | Where-Object { $_ -match \'^\\d+\\.\\d+\\.\\d+\\.\\d+$\' })[0]); '
                    'Gateway=(@($_.DefaultIPGateway | Where-Object { $_ -match \'^\\d+\\.\\d+\\.\\d+\\.\\d+$\' })[0]) } } | Select-Object -First 1 | ConvertTo-Json -Compress'
                )
                proc = subprocess.run(
                    ["powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script],
                    capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=10,
                )
                if proc.returncode != 0:
                    info["error"] = "Could not read the Windows network adapter state"
                    return info
                text = (proc.stdout or "").strip()
                if not text or text == "null":
                    info["error"] = "No active IPv4 adapter with a default gateway was found"
                    return info
                pick = json.loads(text)
                info.update({
                    "supported": True, "source": "windows",
                    "interface": str(pick.get("Description") or ""),
                    "ipv4": str(pick.get("IP") or pick.get("Ip") or ""),
                    "gateway": str(pick.get("Gateway") or ""),
                    "static_ip": not bool(pick.get("DHCPEnabled")),
                })
            elif system == "Darwin":
                out = subprocess.run(["route", "-n", "get", "default"], capture_output=True, text=True, timeout=8).stdout
                iface = gateway = ""
                for line in out.splitlines():
                    s = line.strip()
                    if s.startswith("interface:"):
                        iface = s.split(":", 1)[1].strip()
                    elif s.startswith("gateway:"):
                        gateway = s.split(":", 1)[1].strip()
                if iface:
                    ip = subprocess.run(["ipconfig", "getifaddr", iface], capture_output=True, text=True, timeout=5).stdout.strip()
                    packet = subprocess.run(["ipconfig", "getpacket", iface], capture_output=True, text=True, timeout=5)
                    info.update(
                        {"supported": True, "source": "darwin", "interface": iface, "ipv4": ip, "gateway": gateway}
                    )
                    if packet.returncode == 0 and packet.stdout.strip():
                        info["static_ip"] = False
                    elif ip:
                        info["static_ip"] = True
            elif system == "Linux":
                routes = []
                with open("/proc/net/route", encoding="utf-8", errors="replace") as fh:
                    for line in fh:
                        parts = line.split()
                        if len(parts) >= 7 and parts[1] == "00000000":
                            try:
                                raw = bytes.fromhex(parts[2])
                                if len(raw) == 4:
                                    routes.append((int(parts[6]), parts[0], str(ipaddress.IPv4Address(raw[::-1]))))
                            except Exception:  # noqa: BLE001
                                continue
                if not routes:
                    info["error"] = "No active IPv4 default route was found"
                    return info
                _, iface, gateway = sorted(routes)[0]
                ip = ""
                try:
                    out = subprocess.run(
                        ["ip", "-4", "-o", "addr", "show", "dev", iface],
                        capture_output=True, text=True, timeout=5,
                    ).stdout
                    match = re.search(r"inet\s+(\d+\.\d+\.\d+\.\d+)/", out)
                    if match:
                        ip = match.group(1)
                except Exception:  # noqa: BLE001
                    pass
                dhcp = known = False
                try:
                    index = str(socket.if_nametoindex(iface))
                    for path in Path("/run/systemd/netif/leases").glob("*"):
                        if path.name == index or f"INTERFACE={iface}" in path.read_text(errors="replace"):
                            dhcp = known = True
                            break
                except Exception:  # noqa: BLE001
                    pass
                if not known:
                    for path in Path("/var/lib/dhcp").glob("dhclient*.leases"):
                        try:
                            if f'interface "{iface}"' in path.read_text(errors="replace"):
                                dhcp = known = True
                                break
                        except Exception:  # noqa: BLE001
                            pass
                if not known and shutil.which("nmcli"):
                    try:
                        out = subprocess.run(
                            ["nmcli", "-t", "-f", "NAME,DEVICE", "connection", "show", "--active"],
                            capture_output=True, text=True, timeout=5,
                        ).stdout
                        for line in out.splitlines():
                            parts = line.strip().split(":", 1)
                            if len(parts) == 2 and parts[1] == iface:
                                method = subprocess.run(
                                    ["nmcli", "-g", "ipv4.method", "connection", "show", "id", parts[0]],
                                    capture_output=True, text=True, timeout=5,
                                ).stdout.strip()
                                if method in ("manual", "auto"):
                                    dhcp, known = method == "auto", True
                                break
                    except Exception:  # noqa: BLE001
                        pass
                info.update({
                    "supported": known, "source": "linux", "interface": iface,
                    "ipv4": ip, "gateway": gateway, "static_ip": known and not dhcp,
                })
                if not known:
                    info["error"] = "Could not confirm whether this Linux connection uses DHCP"
        except Exception as exc:  # noqa: BLE001
            info["error"] = f"Could not check the host network settings: {exc}"
        return info

    # -------------------------------------------------------------- validation
    @staticmethod
    def _check_ipv4(value: Any, label: str) -> str:
        try:
            return str(ipaddress.IPv4Address(str(value).strip()))
        except Exception as exc:  # noqa: BLE001
            raise InstallerError(f"Enter a valid {label} IPv4 address") from exc

    def _require_idle(self) -> None:
        if self.busy:
            raise InstallerError("Another task is running. Wait for it to finish.")

    def _start_task(self, name: str, target: Callable[[], None]) -> None:
        with self.lock:
            self._require_idle()
            self.busy = True
            self.error = None
            self.task = {"name": name, "state": "running", "error": None,
                         "phase": "work", "message": None}

        def runner() -> None:
            try:
                target()
                if name in ("install", "restore") and not self.demo:
                    self._watch_after_reboot(name)
                elif name in ("install", "restore"):
                    self._demo_watch_after_reboot(name)
                if name == "install" and self.mode == "install":
                    self._auto_post_install()
            except Exception as exc:  # noqa: BLE001
                message = str(exc) or type(exc).__name__
                self._log("error", message)
                with self.lock:
                    self.task = {"name": name, "state": "failed", "error": message}
                    self.error = message
            else:
                with self.lock:
                    self.task = {"name": name, "state": "done", "error": None}
            finally:
                with self.lock:
                    self.busy = False

        threading.Thread(target=runner, daemon=True).start()

    # ------------------------------------------------------------------- mode
    def set_mode(self, payload: dict[str, Any]) -> None:
        mode = payload.get("mode")
        if mode not in ("install", "restore"):
            raise InstallerError("Choose install or restore mode")
        with self.lock:
            self._require_idle()
            if mode != self.mode:
                self.mode = mode
                self.host = "192.168.170.1" if mode == "install" else "192.168.1.1"
                self.pc_ip = ""
                self.connection = self._empty_connection()
                self.root = {"done": False, "method": None}
                self.backup = {"done": False, "path": None, "files": [], "simulated": False}
                self.extras = {"selected": self._default_extras(), "saved": False}
                self.setup = self._default_setup()
                self.install = {
                    "started": False, "completed": False, "rebooted": False,
                    "failed": False, "message": None, "target_host": None,
                    "verified": None, "verify_message": None,
                }
                self.restore = {
                    "started": False, "completed": False, "message": None,
                    "verified": None, "verify_message": None,
                }
                self.finish = {"post_installed": [], "applied": [], "post_error": None}
                self.error = None
            self.mode_chosen = True
        self._log("info", f"Mode selected: {mode}")

    def reset(self) -> None:
        with self.lock:
            self._require_idle()
            self.mode_chosen = False
            self.host = "192.168.170.1" if self.mode == "install" else "192.168.1.1"
            self.pc_ip = ""
            self.connection = self._empty_connection()
            self.root = {"done": False, "method": None}
            self.backup = {"done": False, "path": None, "files": [], "simulated": False}
            self.extras = {"selected": self._default_extras(), "saved": False}
            self.setup = self._default_setup()
            self.install = {
                "started": False, "completed": False, "rebooted": False,
                "failed": False, "message": None, "target_host": None,
                "verified": None, "verify_message": None,
            }
            self.restore = {
                "started": False, "completed": False, "message": None,
                "verified": None, "verify_message": None,
            }
            self.finish = {"post_installed": [], "applied": [], "post_error": None}
            self.error = None
            self.task = None
            self._password = ""
        self._log("info", "Session reset. The verified image stays loaded.")

    # ------------------------------------------------------------------ probe
    def probe(self, payload: dict[str, Any]) -> None:
        with self.lock:
            self._require_idle()
            host = self._check_ipv4(payload.get("host") or self.host, "router")
            raw_pc_ip = payload.get("pc_ip") or self.pc_ip
            if not raw_pc_ip and not self.demo:
                raw_pc_ip = local_ip_for(host) or ""
            if not raw_pc_ip:
                if not self.demo:
                    raise InstallerError(
                        "Could not detect the computer LAN IP used to reach the router. "
                        "Enter the Computer LAN IP and try again."
                    )
                raw_pc_ip = "192.168.1.50"
            pc_ip = self._check_ipv4(raw_pc_ip, "computer")
            password = str(payload.get("password") or "")
            if not self.demo and not password:
                raise InstallerError("Enter the router admin or root password")
            self.host = host
            self.pc_ip = pc_ip
            if password:
                self._password = password
            self.connection = self._empty_connection()
            self.connection["host"] = host
            self.connection["pc_ip"] = pc_ip
            self.error = None
        if self.demo:
            self._demo_probe()
            return
        try:
            self._real_probe(host, password)
        except Exception as exc:  # noqa: BLE001
            message = str(exc) or type(exc).__name__
            with self.lock:
                self.connection["checked"] = True
                self.connection["error"] = message
                self.connection["connected"] = False
                self.connection["compatible"] = False
            self._log("error", message)
            raise InstallerError(message) from exc
        with self.lock:
            self.connection["checked"] = True

    def _demo_probe(self) -> None:
        with self.lock:
            if self.mode == "restore":
                self.connection.update({
                    "checked": True, "connected": True, "platform": "openwrt",
                    "model": "AFi-ALN-R", "firmware": "SNAPSHOT r0-0709b2a",
                    "distro": "OpenWrt SNAPSHOT 6.18.68",
                    "ssh_ready": True, "is_root": True, "ssh_user": "root",
                    "compatible": True, "volumes": [
                        {"device": "ubi0_0", "name": "kernel", "bytes": 5843028},
                        {"device": "ubi0_1", "name": "rootfs", "bytes": 9881600},
                        {"device": "ubi0_2", "name": "kernel_stock", "bytes": 4698112},
                        {"device": "ubi0_3", "name": "rootfs_stock", "bytes": 20062208},
                        {"device": "ubi0_4", "name": "rootfs_data", "bytes": 0},
                    ],
                    "ubi": {"total_eraseblocks": 512, "avail_eraseblocks": 190,
                            "eraseblock_size": 131072, "bad_peb_count": 0},
                    "tmp_free_kb": 41820,
                    "warnings": ["Demo mode: values are simulated."],
                })
            else:
                already_root = self.root["done"]
                self.connection.update({
                    "checked": True, "connected": True, "platform": "stock",
                    "model": "AFi-ALN-R" if already_root else None,
                    "firmware": "4.0.8", "distro": "AmpliFi stock 4.0.8",
                    "ssh_ready": already_root, "is_root": already_root,
                    "ssh_user": "ubnt" if already_root else None,
                    "compatible": True, "volumes": [
                        {"device": "ubi0_0", "name": "kernel2", "bytes": 3022848},
                        {"device": "ubi0_1", "name": "rootfs2", "bytes": 12451840},
                        {"device": "ubi0_2", "name": "cfg", "bytes": 2097152},
                        {"device": "ubi0_3", "name": "cfg2", "bytes": 2097152},
                        {"device": "ubi0_4", "name": "kernel", "bytes": 4698112},
                        {"device": "ubi0_5", "name": "rootfs", "bytes": 20062208},
                        {"device": "ubi0_7", "name": "kernel_recovery", "bytes": 4186112},
                        {"device": "ubi0_8", "name": "rootfs_recovery", "bytes": 19791872},
                        {"device": "ubi0_9", "name": "lcm", "bytes": 4194304},
                    ],
                    "ubi": {"total_eraseblocks": 512, "avail_eraseblocks": 418,
                            "eraseblock_size": 131072, "bad_peb_count": 0},
                    "tmp_free_kb": 50176,
                    "warnings": ["Demo mode: values are simulated."],
                })
        if self.mode == "restore":
            self._log("ok", f"Demo connection ready: OpenWrt SNAPSHOT at {self.host}")
        else:
            self._log("ok", f"Demo connection ready: stock 4.0.8 at {self.host}")

    def _real_probe(self, host: str, password: str) -> None:
        self._log("info", f"Checking SSH on {host}")
        warnings: list[str] = []
        info = None
        volumes: dict[str, Any] = {"volumes": [], "ubi": {}}
        tmp_free = None
        ssh, detail = try_ssh_login(host, password, usernames=("ubnt", "root"))
        if ssh is not None:
            try:
                info = inspect_ssh(ssh)
                volumes = collect_volumes(ssh)
                tmp_free = collect_tmp_free_kb(ssh)
            finally:
                ssh.close()
        web_fw = None
        web_error = None
        if info is None:
            try:
                web_fw = stock_web_firmware(host, password)
            except RouterError as exc:
                web_error = str(exc)
        if info is None and web_fw is None:
            if tcp_open(host, 22):
                hint = (
                    "SSH is open, but login failed. In Restore mode use the OpenWrt root "
                    f"password. Detail: {detail or web_error}"
                )
            else:
                hint = web_error or detail or "Port 22 and HTTPS are not reachable"
            if self.mode == "install":
                if host != "192.168.170.1" and https_answers("192.168.170.1"):
                    hint = (
                        "Stock 4.0.8 uses 192.168.170.1 and it answers on this "
                        f"network. Use 192.168.170.1 as the Router IP. Detail: {hint}"
                    )
                elif host == "192.168.1.1":
                    hint = (
                        "Stock 4.0.8 uses 192.168.170.1. OpenWrt uses 192.168.1.1. "
                        f"Check the Router IP. Detail: {hint}"
                    )
            elif host != "192.168.1.1" and https_answers("192.168.1.1"):
                hint = (
                    "OpenWrt uses 192.168.1.1 and it answers on this network. "
                    f"Use 192.168.1.1 as the Router IP. Detail: {hint}"
                )
            raise InstallerError(
                f"Could not connect to the router at {host}. Check the LAN cable, IP, "
                f"password and firewall. Detail: {hint}"
            )
        if info is not None:
            conn_platform = info["platform"]
            conn_model = info["model"]
            conn_firmware = info["firmware"]
            conn_distro = info["distro"]
            ssh_ready = True
            is_root = info["is_root"]
            ssh_user = info["username"]
        else:
            conn_platform = "stock"
            conn_model = None
            conn_firmware = web_fw
            conn_distro = f"AmpliFi stock {web_fw}" if web_fw else "AmpliFi stock"
            ssh_ready = False
            is_root = False
            ssh_user = None
            warnings.append("Model and UBI layout are verified after root access.")
        compatible = True
        names = set(volumes.get("names", []))
        if self.mode == "install":
            if conn_platform == "openwrt":
                compatible = False
                warnings.append("This router already runs OpenWrt.")
                warnings.append(
                    "Use Restore stock 4.0.8 to swap the slots back; stock firmware is not required."
                )
            elif conn_platform != "stock":
                raise InstallerError(
                    f"Unsupported system on the router: {conn_distro or 'unknown'}. "
                    "Only stock 4.0.8 on AFi-ALN-R is supported."
                )
            else:
                if conn_firmware != self.manifest["target"]["stock_version"]:
                    raise InstallerError(
                        f"Stock firmware {conn_firmware or 'unknown'} is not supported. "
                        f"This installer is verified only on 4.0.8."
                    )
                if ssh_ready and info is not None and info.get("release_id") != "AFi-ALN-R":
                    raise InstallerError(
                        "The router did not report model AFi-ALN-R. Stop and check the device."
                    )
                if ssh_ready and info is not None and not {
                    "kernel", "rootfs", "kernel_recovery", "rootfs_recovery"
                }.issubset(names):
                    raise InstallerError(
                        "The UBI volume layout does not match a stock AFi-ALN-R. "
                        "No changes were made."
                    )
        else:
            if conn_platform == "stock":
                compatible = False
                warnings.append("Stock 4.0.8 is already running on this router.")
                warnings.append("Use Install OpenWrt if you want to switch to OpenWrt.")
            elif conn_platform != "openwrt":
                raise InstallerError(
                    "Restore stock needs OpenWrt running with root SSH. "
                    "The router reports an unknown system."
                )
            elif not is_root:
                raise InstallerError("SSH login worked, but the user is not root.")
            elif not {"kernel_stock", "rootfs_stock"}.issubset(names):
                compatible = False
                warnings.append("Stock volumes kernel_stock and rootfs_stock were not found.")
                warnings.append("The slot restore is not available; use the UART/recovery path.")
        with self.lock:
            self.connection.update({
                "checked": True, "connected": True, "platform": conn_platform,
                "model": conn_model, "firmware": conn_firmware,
                "distro": conn_distro, "ssh_ready": ssh_ready,
                "is_root": is_root, "ssh_user": ssh_user,
                "volumes": volumes.get("volumes", []), "ubi": volumes.get("ubi", {}),
                "tmp_free_kb": tmp_free, "compatible": compatible,
                "warnings": warnings, "error": None,
            })
            if is_root and compatible and self.mode == "install":
                self.root["done"] = True
                self.root["method"] = "existing"
        if compatible:
            self._log("ok", f"Connected: {conn_distro} on {host}")
        elif conn_platform == "openwrt":
            self._log("warn", f"OpenWrt detected on {host}. Switch to Restore stock 4.0.8.")
        else:
            self._log("warn", f"Stock 4.0.8 detected on {host}. Use Install OpenWrt.")

    # ------------------------------------------------------------------- root
    def run_root(self, payload: dict[str, Any]) -> None:
        with self.lock:
            self._require_idle()
            if self.mode != "install":
                raise InstallerError("Root step is only part of the install flow")
            if not self.connection["connected"] or self.connection["platform"] != "stock":
                raise InstallerError("Connect to a stock router first")
            if self.connection.get("is_root") and self.root["done"]:
                return
            consent = bool(payload.get("consent"))
            if not consent:
                raise InstallerError("Confirm that you own the router and allow the temporary root step")
            pc_ip = self._check_ipv4(payload.get("pc_ip") or self.pc_ip, "computer")
            self.pc_ip = pc_ip
            self.connection["pc_ip"] = pc_ip
            password = self._password
        if self.demo:
            self._start_task("root", self._demo_root)
        else:
            self._start_task("root", lambda: self._real_root(password, pc_ip))

    def _demo_root(self) -> None:
        for line in (
            "Reading original DHCP configuration (simulated)",
            "Building temporary update packages (simulated)",
            "Run A and Run B served on the LAN (simulated)",
            "Restarting DHCP and waiting for SSH (simulated)",
        ):
            self._log("info", line)
            time.sleep(0.55)
        with self.lock:
            self.root = {"done": True, "method": "local"}
            self.connection.update({
                "ssh_ready": True, "is_root": True, "ssh_user": "ubnt",
                "model": "AFi-ALN-R", "warnings": ["Demo mode: values are simulated."],
            })
        self._log("ok", "Root SSH is ready on stock 4.0.8 (simulated)")

    def _real_root(self, password: str, pc_ip: str) -> None:
        missing = rooting.missing_root_tools()
        if missing:
            raise InstallerError(
                "Missing tools on this computer for the root step: " + ", ".join(missing)
            )
        self._log("info", "Starting the local root method on stock 4.0.8")
        rooting.run_root_method(self.host, pc_ip, password, self._log)
        ssh, _detail = try_ssh_login(self.host, password, usernames=("ubnt", "root"))
        if ssh is None:
            raise InstallerError("Root reported success, but SSH login failed. Check the router.")
        try:
            info = inspect_ssh(ssh)
            volumes = collect_volumes(ssh)
            tmp_free = collect_tmp_free_kb(ssh)
        finally:
            ssh.close()
        if info["platform"] != "stock" or info.get("release_id") != "AFi-ALN-R":
            raise InstallerError("The router did not report stock AFi-ALN-R after the root step")
        with self.lock:
            self.root = {"done": True, "method": "local"}
            self.connection.update({
                "platform": "stock", "model": info["model"],
                "firmware": info["firmware"], "distro": info["distro"],
                "ssh_ready": True, "is_root": True, "ssh_user": info["username"],
                "volumes": volumes["volumes"], "ubi": volumes["ubi"],
                "tmp_free_kb": tmp_free,
                "warnings": [],
            })

    # ----------------------------------------------------------------- backup
    def backup_router(self, payload: dict[str, Any]) -> None:
        with self.lock:
            self._require_idle()
            if self.mode != "install":
                raise InstallerError("Backup is only part of the install flow")
            if not self.connection.get("is_root"):
                raise InstallerError("Root SSH is required before the backup")
            raw_path = str(payload.get("path") or "").strip()
            if raw_path:
                out_path = Path(os.path.expanduser(raw_path)).resolve()
            else:
                out_path = Path.home() / "AlienBackup" / (
                    "afi-aln-r-" + datetime.now().strftime("%Y%m%d-%H%M%S")
                )
            if self.demo:
                self._start_task("backup", lambda: self._demo_backup(out_path))
            else:
                self._start_task("backup", lambda: self._real_backup(out_path))

    def _demo_backup(self, out_path: Path) -> None:
        self._log("info", f"Saving configuration backup to {out_path} (simulated)")
        time.sleep(0.7)
        files = [
            {"name": "cfg.bin", "bytes": 2097152, "sha256": "simulated"},
            {"name": "cfg2.bin", "bytes": 2097152, "sha256": "simulated"},
        ]
        with self.lock:
            self.backup = {
                "done": True, "path": str(out_path), "files": files,
                "simulated": True,
            }
        self._log("ok", "Configuration backup ready (simulated)")

    def _real_backup(self, out_path: Path) -> None:
        vol_map = {v["name"]: v["device"] for v in self.connection["volumes"]}
        if "cfg" not in vol_map or "cfg2" not in vol_map:
            raise InstallerError("cfg/cfg2 volumes were not found in the UBI layout")
        self._log("info", f"Saving configuration backup to {out_path}")
        out_path.mkdir(parents=True, exist_ok=True)
        try:
            os.chmod(out_path, stat.S_IRWXU)
        except OSError:
            pass
        ssh, _detail = try_ssh_login(self.host, self._password, usernames=("ubnt", "root"))
        if ssh is None:
            raise InstallerError("SSH login failed for the backup")
        files = []
        try:
            for name in ("cfg", "cfg2"):
                rc, data, err = ssh.run_bytes(f"cat /dev/{vol_map[name]}", timeout=120)
                if rc != 0:
                    raise InstallerError(f"Could not read {name}: {err.strip()}")
                target = out_path / f"{name}.bin"
                with open(target, "wb") as handle:
                    handle.write(data)
                try:
                    os.chmod(target, stat.S_IRUSR | stat.S_IWUSR)
                except OSError:
                    pass
                digest = hashlib.sha256(data).hexdigest()
                files.append({"name": target.name, "bytes": len(data), "sha256": digest})
                self._log("ok", f"Saved {target.name} ({len(data)} bytes)")
        finally:
            ssh.close()
        meta = {
            "created": datetime.now().isoformat(timespec="seconds"),
            "private": True,
            "note": "Private backup. It contains router configuration. Do not publish it.",
            "files": files,
        }
        with open(out_path / "backup.json", "w", encoding="utf-8") as handle:
            json.dump(meta, handle, indent=2)
        with self.lock:
            self.backup = {
                "done": True, "path": str(out_path), "files": files,
                "simulated": False,
            }
        self._log("ok", "Backup finished and verified")

    # ------------------------------------------------------------------ image
    def set_image_file(self, path: Path, source: str, *, raise_error: bool = True) -> None:
        try:
            info = manifest_mod.verify_image(path, self.manifest)
            info["source"] = source
            info["error"] = None
            with self.lock:
                self.image = info
            self._log("ok", f"Image verified: {info['filename']} ({info['sha256'][:12]}...)")
        except Exception as exc:  # noqa: BLE001
            message = str(exc)
            with self.lock:
                self.image = {"ready": False, "source": source, "error": message}
            if raise_error:
                raise InstallerError(message) from exc

    def upload_image(self, temp_path: Path) -> None:
        try:
            self.set_image_file(temp_path, "Uploaded file")
        finally:
            if temp_path.exists() and temp_path.parent == self.temp_dir:
                pass  # keep the verified copy until the process exits

    # ----------------------------------------------------------------- extras
    def save_extras(self, payload: dict[str, Any]) -> None:
        selected = payload.get("selected")
        if not isinstance(selected, list):
            raise InstallerError("Extras must be a list")
        valid = {
            o["id"] for o in self._extra_options()
            if o["status"] in ("installable", "included")
        }
        clean = []
        for item in selected:
            if item not in valid:
                raise InstallerError(f"Extra '{item}' is not available after first boot")
            if item not in clean:
                clean.append(item)
        with self.lock:
            self._require_idle()
            self.extras["selected"] = clean
            self.extras["saved"] = True
        self._log("info", f"Extras saved: {', '.join(clean) if clean else 'none'}")

    # ----------------------------------------------------------------- setup
    @staticmethod
    def _valid_ssid(value: Any, label: str) -> str:
        ssid = str(value or "")
        if not ssid.strip():
            raise InstallerError(f"Enter the {label}")
        if len(ssid.encode("utf-8")) > 32:
            raise InstallerError(f"The {label} must be 32 bytes or fewer")
        if any(ord(ch) < 32 for ch in ssid):
            raise InstallerError(f"The {label} must be one line")
        return ssid

    @staticmethod
    def _valid_wifi_key(value: Any) -> str:
        key = str(value or "")
        if not 8 <= len(key) <= 63:
            raise InstallerError("The Wi-Fi password must have 8 to 63 characters")
        if any(ord(ch) < 32 or ord(ch) > 126 for ch in key):
            raise InstallerError("Use only printable ASCII characters in the Wi-Fi password")
        return key

    def save_setup(self, payload: dict[str, Any]) -> None:
        with self.lock:
            self._require_idle()
            current = dict(self.setup)
        raw_unit = payload.get("temp_unit")
        temp_unit = str(raw_unit if raw_unit is not None else current["temp_unit"]).strip().lower()
        if temp_unit not in ("f", "c"):
            raise InstallerError("Temperature unit must be f or c")
        raw_brightness = payload.get("day_brightness", current.get("day_brightness", 100))
        if raw_brightness is None or raw_brightness == "":
            raw_brightness = 100
        try:
            if isinstance(raw_brightness, bool):
                raise ValueError
            day_brightness = int(str(raw_brightness).strip())
        except (TypeError, ValueError):
            raise InstallerError("Day screen brightness must be a whole number from 0 to 100")
        if day_brightness < 0 or day_brightness > 100:
            raise InstallerError("Day screen brightness must be a whole number from 0 to 100")
        if "night_mode" in payload:
            night_mode = bool(payload.get("night_mode"))
        else:
            night_mode = bool(current.get("night_mode", False))
        raw_start = payload.get("night_start", current.get("night_start", "23:00"))
        raw_end = payload.get("night_end", current.get("night_end", "07:00"))
        night_start = str(raw_start if raw_start is not None else "23:00").strip() or "23:00"
        night_end = str(raw_end if raw_end is not None else "07:00").strip() or "07:00"
        clock_re = r"(?:[01]\d|2[0-3]):[0-5]\d"
        if not re.fullmatch(clock_re, night_start) or not re.fullmatch(clock_re, night_end):
            raise InstallerError("Night screen times must use HH:MM (for example 23:00)")
        if night_mode and night_start == night_end:
            raise InstallerError("Night screen start and end times must be different")
        raw_tz = payload.get("timezone")
        timezone_name = str(raw_tz if raw_tz is not None else current["timezone"]).strip()
        if timezone_name and (len(timezone_name) > 64 or not re.fullmatch(
                r"[A-Za-z0-9_+\-]+(?:/[A-Za-z0-9_+\-]+)*", timezone_name)):
            raise InstallerError("Invalid time zone name")
        password = str(payload.get("root_password") or "")
        if not password:
            password = current["root_password"]
        if not password:
            raise InstallerError("Enter a root password for OpenWrt")
        if len(password) < 8:
            raise InstallerError("The root password must have at least 8 characters")
        if "\n" in password or "\r" in password:
            raise InstallerError("The root password must be one line")
        if "wifi_enable" in payload:
            wifi_enable = bool(payload.get("wifi_enable"))
        else:
            wifi_enable = bool(current["wifi_enable"])
        band_mode = str(payload.get("wifi_band_mode") or current["wifi_band_mode"] or "combined")
        if band_mode not in ("combined", "separate"):
            raise InstallerError("Wi-Fi bands must be combined or separate")
        security = str(payload.get("wifi_security") or current["wifi_security"] or "sae-mixed")
        if security not in ("sae-mixed", "sae", "psk2"):
            raise InstallerError("Choose a supported Wi-Fi security mode")
        raw_country = payload.get("wifi_country")
        if raw_country is None:
            raw_country = current["wifi_country"]
        country = str(raw_country or "").strip().upper()
        if country and not re.fullmatch(r"[A-Z]{2}", country):
            raise InstallerError("Enter a two-letter Wi-Fi country code, for example MX")
        if wifi_enable:
            if band_mode == "combined":
                ssid = self._valid_ssid(payload.get("wifi_ssid"), "Wi-Fi name")
                ssid_5g = ssid
                ssid_24g = ssid
            else:
                ssid_5g = self._valid_ssid(payload.get("wifi_ssid_5g"), "5 GHz Wi-Fi name")
                ssid_24g = self._valid_ssid(payload.get("wifi_ssid_24g"), "2.4 GHz Wi-Fi name")
                ssid = ""
            raw_key = payload.get("wifi_key") or current["wifi_key"]
            if not raw_key:
                raise InstallerError("Enter a Wi-Fi password (8 to 63 characters)")
            key = self._valid_wifi_key(raw_key)
        else:
            ssid = ssid_5g = ssid_24g = ""
            raw_key = payload.get("wifi_key") or current["wifi_key"]
            key = self._valid_wifi_key(raw_key) if raw_key else ""
        with self.lock:
            self._require_idle()
            self.setup = {
                "saved": True,
                "temp_unit": temp_unit,
                "day_brightness": day_brightness,
                "night_mode": night_mode,
                "night_start": night_start,
                "night_end": night_end,
                "timezone": timezone_name,
                "root_password": password,
                "wifi_enable": wifi_enable,
                "wifi_band_mode": band_mode,
                "wifi_ssid": ssid,
                "wifi_ssid_5g": ssid_5g,
                "wifi_ssid_24g": ssid_24g,
                "wifi_security": security,
                "wifi_key": key,
                "wifi_country": country,
            }
        detail = f"Settings saved. Screen unit: {temp_unit.upper()}. Day brightness: {day_brightness}%"
        if night_mode:
            detail += f". Screen off at night: {night_start} to {night_end}"
        if timezone_name:
            detail += f". Time zone: {timezone_name}"
        if wifi_enable:
            if band_mode == "combined":
                detail += f". Wi-Fi: '{ssid}' on 2.4 and 5 GHz ({security})"
            else:
                detail += f". Wi-Fi: 2.4 GHz '{ssid_24g}', 5 GHz '{ssid_5g}' ({security})"
            if country:
                detail += f", country {country}"
        else:
            detail += ". Wi-Fi stays off"
        detail += ". Root password saved for the first login."
        self._log("info", detail)

    # ---------------------------------------------------------------- install
    def install_router(self, payload: dict[str, Any]) -> None:
        with self.lock:
            self._require_idle()
            if self.mode != "install":
                raise InstallerError("The router is not in install mode")
            if str(payload.get("confirm") or "").strip() != "INSTALL":
                raise InstallerError("Type INSTALL to confirm the installation")
            if not self.connection.get("is_root") or not self.root["done"]:
                raise InstallerError("Root access is required first")
            if self.connection["platform"] != "stock":
                raise InstallerError("Only stock 4.0.8 can use this install step")
            if not self.backup["done"]:
                raise InstallerError("Save a configuration backup first")
            if not self.image.get("ready"):
                raise InstallerError("A verified image is required")
            if not self.extras["saved"]:
                raise InstallerError("Save the extras choice first")
            if not self.setup["saved"]:
                raise InstallerError("Save the router settings first")
            self.install.update({
                "started": True, "completed": False, "rebooted": False,
                "failed": False, "message": None, "target_host": self.host,
                "verified": None, "verify_message": None,
            })
        if self.demo:
            self._start_task("install", self._demo_install)
        else:
            self._start_task("install", self._real_install)

    def _demo_install(self) -> None:
        steps = (
            "Checking SSH and the UBI layout (simulated)",
            "Extracting kernel and root from the verified image (simulated)",
            "Uploading ow_kernel.itb and ow_root.sqfs (simulated)",
            "Creating kernel_ow, rootfs_ow and rootfs_data (simulated)",
            "Writing and verifying both volumes (simulated)",
            "Renaming slots and rebooting (simulated)",
        )
        for line in steps:
            self._log("info", line)
            time.sleep(0.65)
        with self.lock:
            self.install.update({
                "completed": True, "rebooted": True,
                "message": "Router rebooted into OpenWrt (simulated)",
            })
        self._log("ok", "Installation finished (simulated). The stock volumes remain in flash.")

    @staticmethod
    def _run_checked(ssh: RouterSSH, command: str, what: str, timeout: float = 120) -> str:
        rc, out, err = ssh.run(command, timeout=timeout)
        if rc != 0:
            detail = (err or out).strip().splitlines()
            raise InstallerError(f"{what} failed: {detail[-1] if detail else rc}")
        return out

    def _real_install(self) -> None:
        release = self.manifest["release"]
        members = self.image["members"]
        k_size = members["kernel"]["size"]
        r_size = members["root"]["size"]
        k_sha = members["kernel"]["sha256"]
        r_sha = members["root"]["sha256"]
        ssh, _detail = try_ssh_login(self.host, self._password, usernames=("ubnt", "root"))
        if ssh is None:
            raise InstallerError("SSH root login failed before install")
        work_dir = self.temp_dir / "install"
        cleanup_vols = False
        try:
            info = inspect_ssh(ssh)
            if info["platform"] != "stock" or info.get("release_id") != "AFi-ALN-R":
                raise InstallerError("Router is not stock AFi-ALN-R; nothing was written")
            if info["uid"] != 0:
                raise InstallerError("SSH user is not root; nothing was written")
            volumes = collect_volumes(ssh)
            names = set(volumes["names"])
            for needed in ("kernel", "rootfs", "kernel_recovery", "rootfs_recovery"):
                if needed not in names:
                    raise InstallerError(f"Required stock volume '{needed}' is missing")
            for conflict in ("kernel_stock", "rootfs_stock"):
                if conflict in names:
                    raise InstallerError(
                        f"Volume '{conflict}' already exists. This router has a previous "
                        "install or a changed layout. Inspect it first."
                    )
            leftovers = [
                name for name in ("kernel_ow", "rootfs_ow", "rootfs_data")
                if name in names
            ]
            if leftovers:
                self._log(
                    "warn",
                    "Removing the previous OpenWrt volumes ("
                    + ", ".join(leftovers)
                    + "). Their settings and overlay are lost.",
                )
                for name in ("rootfs_data", "rootfs_ow", "kernel_ow"):
                    if name in names:
                        self._run_checked(
                            ssh, f"ubirmvol /dev/ubi0 -N {name}", f"Remove {name}"
                        )
                volumes = collect_volumes(ssh)
                names = set(volumes["names"])
            ubi = volumes["ubi"]
            avail = int(ubi.get("avail_eraseblocks", 0))
            eb = int(ubi.get("eraseblock_size", 131072))
            usable = max(1, eb - 4096)
            need_k = (k_size + usable - 1) // usable
            need_r = (r_size + usable - 1) // usable
            if avail < need_k + need_r + 8:
                raise InstallerError(
                    f"Not enough free UBI space: need {need_k + need_r + 8} blocks, "
                    f"found {avail}. No changes were made."
                )
            tmp_free = collect_tmp_free_kb(ssh)
            if tmp_free is not None and tmp_free < (k_size + r_size) // 1024 + 4096:
                raise InstallerError(
                    "Not enough free space in /tmp for both image files. Reboot the router and retry."
                )
            self._log("ok", "Device and UBI layout checked")
            self._log("info", "Extracting kernel and root from the verified sysupgrade tar")
            manifest_mod.extract_members(self.image["path"], self.manifest, work_dir)
            kernel_path = work_dir / "ow_kernel.itb"
            root_path = work_dir / "ow_root.sqfs"
            self._log("info", "Uploading ow_kernel.itb to /tmp")
            ssh.upload_bytes(kernel_path.read_bytes(), "/tmp/ow_kernel.itb", timeout=180)
            if ssh.remote_sha256("/tmp/ow_kernel.itb") != k_sha:
                raise InstallerError("Kernel hash mismatch after upload")
            self._log("ok", "Kernel uploaded and hash matches")
            self._log("info", "Uploading ow_root.sqfs to /tmp")
            ssh.upload_bytes(root_path.read_bytes(), "/tmp/ow_root.sqfs", timeout=240)
            if ssh.remote_sha256("/tmp/ow_root.sqfs") != r_sha:
                raise InstallerError("Root filesystem hash mismatch after upload")
            self._log("ok", "Root filesystem uploaded and hash matches")

            self._log("info", "Creating new UBI volumes")
            self._run_checked(
                ssh, f"ubimkvol /dev/ubi0 -N kernel_ow -s {k_size}", "Create kernel_ow"
            )
            cleanup_vols = True
            self._run_checked(
                ssh, f"ubimkvol /dev/ubi0 -N rootfs_ow -s {r_size}", "Create rootfs_ow"
            )
            self._run_checked(
                ssh, "ubimkvol /dev/ubi0 -N rootfs_data -m", "Create rootfs_data"
            )
            script = (
                "for v in kernel_ow rootfs_ow rootfs_data; do "
                " for d in /sys/class/ubi/ubi0_*; do "
                "  if [ \"$(cat $d/name 2>/dev/null)\" = \"$v\" ]; then "
                "   echo \"$v /dev/$(basename $d)\"; "
                "  fi; "
                " done; "
                "done; true"
            )
            out = self._run_checked(ssh, script, "Resolve UBI device nodes")
            nodes = {}
            for line in out.splitlines():
                parts = line.split()
                if len(parts) == 2 and parts[1].startswith("/dev/"):
                    nodes[parts[0]] = parts[1]
            for key in ("kernel_ow", "rootfs_ow", "rootfs_data"):
                if key not in nodes:
                    raise InstallerError(f"Cannot resolve the device node for {key}")
            self._log("ok", "Volumes created: kernel_ow, rootfs_ow, rootfs_data")

            self._log("info", "Writing kernel_ow")
            self._run_checked(
                ssh, f"ubiupdatevol {nodes['kernel_ow']} -s {k_size} /tmp/ow_kernel.itb",
                "Write kernel_ow", timeout=180,
            )
            if self._run_checked(
                ssh, f"head -c {k_size} {nodes['kernel_ow']} | sha256sum",
                "Verify kernel_ow", timeout=180,
            ).split()[0] != k_sha:
                raise InstallerError("Read-back hash mismatch for kernel_ow")
            self._log("ok", "kernel_ow verified")

            self._log("info", "Writing rootfs_ow")
            self._run_checked(
                ssh, f"ubiupdatevol {nodes['rootfs_ow']} -s {r_size} /tmp/ow_root.sqfs",
                "Write rootfs_ow", timeout=240,
            )
            if self._run_checked(
                ssh, f"head -c {r_size} {nodes['rootfs_ow']} | sha256sum",
                "Verify rootfs_ow", timeout=240,
            ).split()[0] != r_sha:
                raise InstallerError("Read-back hash mismatch for rootfs_ow")
            self._log("ok", "rootfs_ow verified")

            self._log("info", "Swapping slot names and rebooting")
            self._run_checked(
                ssh,
                "ubirename /dev/ubi0 kernel kernel_stock kernel_ow kernel "
                "rootfs rootfs_stock rootfs_ow rootfs && sync",
                "Rename UBI slots",
            )
            cleanup_vols = False
            self._log("ok", "Slot names swapped. Stock 4.0.8 remains as kernel_stock/rootfs_stock.")
            with self.lock:
                self.install["rebooted"] = True
                self.install["message"] = "Router is rebooting. Wait 1-2 minutes, then connect a LAN port."
                self.install["completed"] = True
            try:
                ssh.run("reboot", timeout=5)
            except Exception:  # noqa: BLE001
                pass
            self._log("ok", "Reboot command sent. Connect to 192.168.1.1 after 1-2 minutes.")
        except Exception:
            with self.lock:
                self.install["failed"] = True
            if cleanup_vols:
                self._log("warn", "Cleaning up new volumes after an error before the slot swap")
                for name in ("rootfs_data", "rootfs_ow", "kernel_ow"):
                    try:
                        ssh.run(f"ubirmvol /dev/ubi0 -N {name} 2>/dev/null || true", timeout=20)
                    except Exception:  # noqa: BLE001
                        pass
            raise
        finally:
            ssh.close()

    # ---------------------------------------------------------------- restore
    def restore_router(self, payload: dict[str, Any]) -> None:
        with self.lock:
            self._require_idle()
            if self.mode != "restore":
                raise InstallerError("The router is not in restore mode")
            if str(payload.get("confirm") or "").strip() != "RESTORE":
                raise InstallerError("Type RESTORE to confirm the rollback")
            if not self.connection.get("connected") or not self.connection.get("is_root"):
                raise InstallerError("Connect with OpenWrt root SSH first")
            if self.connection["platform"] != "openwrt":
                raise InstallerError("Restore needs OpenWrt running on the router")
            self.restore.update({
                "started": True, "completed": False, "message": None,
                "verified": None, "verify_message": None,
            })
            self.error = None
        if self.demo:
            self._start_task("restore", self._demo_restore)
        else:
            self._start_task("restore", self._real_restore)

    def _demo_restore(self) -> None:
        self._log("info", "Checking OpenWrt volumes (simulated)")
        time.sleep(0.6)
        self._log("info", "Swapping kernel/rootfs with kernel_stock/rootfs_stock (simulated)")
        time.sleep(0.6)
        with self.lock:
            self.restore.update({
                "completed": True,
                "message": "Router rebooted into stock 4.0.8 (simulated)",
            })
        self._log("ok", "Stock firmware is active again (simulated)")

    def _real_restore(self) -> None:
        ssh, _detail = try_ssh_login(self.host, self._password, usernames=("root", "ubnt"))
        if ssh is None:
            raise InstallerError("SSH root login failed before restore")
        try:
            info = inspect_ssh(ssh)
            if info["platform"] != "openwrt" or info["uid"] != 0:
                raise InstallerError("Router is not OpenWrt running as root")
            volumes = collect_volumes(ssh)
            names = set(volumes["names"])
            for needed in ("kernel", "rootfs", "kernel_stock", "rootfs_stock"):
                if needed not in names:
                    raise InstallerError(
                        f"Volume '{needed}' is missing. Stock slots are not available; "
                        "use the UART/recovery path."
                    )
            for conflict in ("kernel_ow", "rootfs_ow"):
                if conflict in names:
                    raise InstallerError(
                        f"Volume '{conflict}' already exists. Check the layout before renaming."
                    )
            self._log("info", "Swapping OpenWrt slots back to stock")
            self._run_checked(
                ssh,
                "ubirename /dev/ubi0 kernel kernel_ow kernel_stock kernel "
                "rootfs rootfs_ow rootfs_stock rootfs && sync",
                "Rename UBI slots",
            )
            with self.lock:
                self.restore.update({
                    "completed": True,
                    "message": "Router is rebooting into stock 4.0.8.",
                })
            try:
                ssh.run("reboot", timeout=5)
            except Exception:  # noqa: BLE001
                pass
            self._log("ok", "Stock firmware restored. Router IP returns to 192.168.170.1.")
        finally:
            ssh.close()

    # --------------------------------------------------------- reboot watcher
    def _mark_verified(self, name: str, ok: bool | None, message: str | None) -> None:
        with self.lock:
            target = self.install if name == "install" else self.restore
            target["verified"] = ok
            target["verify_message"] = message

    @staticmethod
    def _probe_after_reboot(name: str) -> bool:
        if name == "restore":
            return https_answers("192.168.170.1", 443)
        # Fresh OpenWrt has no SSH password yet, so SSH login with an empty
        # password fails. LuCI over HTTP is up as soon as the system boots.
        if luci_answers("192.168.1.1"):
            return True
        ssh, _detail = try_ssh_login("192.168.1.1", "", usernames=("root",), timeout=4.0)
        if ssh is None:
            return False
        try:
            return inspect_ssh(ssh)["platform"] == "openwrt"
        except Exception:  # noqa: BLE001
            return False
        finally:
            ssh.close()

    def _watch_after_reboot(self, name: str) -> None:
        host = "192.168.1.1" if name == "install" else "192.168.170.1"
        label = "OpenWrt" if name == "install" else "stock 4.0.8"
        with self.lock:
            self.task.update({
                "phase": "verify",
                "message": f"Waiting for {label} at {host}. The router reboots in 1-2 minutes.",
            })
        self._log("info", f"Watching {host} for {label} after the reboot (up to 6 minutes)")
        deadline = time.monotonic() + 360
        ready = False
        while time.monotonic() < deadline:
            time.sleep(4)
            if self._probe_after_reboot(name):
                ready = True
                break
        if ready:
            message = (
                f"OpenWrt answered at {host} after the reboot. The install succeeded."
                if name == "install" else
                f"Stock 4.0.8 answered at {host} after the reboot. The restore succeeded."
            )
            self._mark_verified(name, True, message)
            self._log("ok", message)
            return
        address = "192.168.1.1" if name == "install" else "192.168.170.1"
        message = (
            f"{label} did not answer at {address} within 6 minutes. Check the LAN cable and "
            "the computer IP; it should get a new DHCP address. The router may still be "
            "booting: check the router, then run Check connection on the Connect page."
        )
        self._mark_verified(name, False, message)
        raise InstallerError(message)

    def _demo_watch_after_reboot(self, name: str) -> None:
        host = "192.168.1.1" if name == "install" else "192.168.170.1"
        label = "OpenWrt" if name == "install" else "stock 4.0.8"
        with self.lock:
            self.task.update({
                "phase": "verify",
                "message": f"Waiting for {label} at {host} (simulated).",
            })
        self._log("info", f"Watching {host} for {label} (simulated)")
        time.sleep(1.5)
        message = f"{label} answered at {host} (simulated)."
        self._mark_verified(name, True, message)
        self._log("ok", message)

    # ----------------------------------------------------------- post install
    def _applied_items(self, selected: list[str], setup: dict[str, Any]) -> list[str]:
        items: list[str] = []
        parts: list[str] = []
        removed: list[str] = []
        for option in self._extra_options():
            if option["status"] == "installable" and option["id"] in selected:
                parts.append(option["label"])
            elif (option["status"] == "included" and option["id"] not in selected
                  and option.get("removable")):
                removed.append(option["label"])
        if parts:
            items.append("Extras: " + ", ".join(parts))
        if removed:
            items.append("Removed from image: " + ", ".join(removed))
        if "screen" in selected:
            unit = setup.get("temp_unit", "c")
            items.append(
                "Screen temperature unit: " + ("Fahrenheit" if unit == "f" else "Celsius")
            )
            brightness = setup.get("day_brightness", 100)
            if brightness is None:
                brightness = 100
            items.append(f"Screen brightness outside night: {brightness}%")
            if setup.get("night_mode"):
                items.append(
                    f"Screen off at night: {setup.get('night_start', '23:00')} to "
                    f"{setup.get('night_end', '07:00')} (router time)"
                )
        if setup.get("timezone"):
            items.append(f"Time zone: {setup['timezone']}")
        items.append("Root password: set")
        if setup.get("wifi_enable"):
            security = setup.get("wifi_security") or "sae-mixed"
            if setup.get("wifi_band_mode") == "separate":
                items.append(
                    f"Wi-Fi: {setup.get('wifi_ssid_24g')} (2.4 GHz) and "
                    f"{setup.get('wifi_ssid_5g')} (5 GHz), {security}"
                )
            else:
                items.append(
                    f"Wi-Fi: {setup.get('wifi_ssid')} (2.4 + 5 GHz), {security}"
                )
            if setup.get("wifi_country"):
                items.append(f"Wi-Fi country: {setup['wifi_country']}")
        else:
            items.append("Wi-Fi: not configured")
        return items

    def post_install(self, payload: dict[str, Any]) -> None:
        with self.lock:
            self._require_idle()
            if self.mode != "install" or not self.install["completed"]:
                raise InstallerError("Finish the OpenWrt install first")
            host = self._check_ipv4(payload.get("host") or "192.168.1.1", "router")
            password = str(payload.get("password") or self.setup.get("root_password") or "")
            if not self.demo and not password:
                raise InstallerError("Enter the OpenWrt root password")
            selected = list(payload.get("selected") or self.extras["selected"])
            valid = {
                o["id"] for o in self._extra_options()
                if o["status"] in ("installable", "included")
            }
            selected = [x for x in selected if x in valid]
            setup = dict(self.setup)
            self.finish["post_error"] = None
            self.finish["applied"] = []
        if self.demo:
            self._start_task("post-install", lambda: self._demo_post_install(selected, setup))
        else:
            self._start_task(
                "post-install",
                lambda: self._real_post_install(host, password, selected, setup),
            )

    def _auto_post_install(self) -> None:
        with self.lock:
            if not self.setup.get("saved"):
                raise InstallerError("No settings were saved. Go back to Settings and save them.")
            selected = list(self.extras["selected"])
            valid = {
                o["id"] for o in self._extra_options()
                if o["status"] in ("installable", "included")
            }
            selected = [x for x in selected if x in valid]
            setup = dict(self.setup)
            password = setup.get("root_password") or ""
            self.finish["post_error"] = None
            self.finish["applied"] = []
            self.task.update({
                "phase": "post-install",
                "message": "Configuring OpenWrt after the reboot: extras, Wi-Fi, time zone and screen.",
            })
        if self.demo:
            time.sleep(0.8)
            self._demo_post_install(selected, setup)
            return
        if not password:
            raise InstallerError("No root password saved. Go back to Settings and enter one.")
        self._log("info", "Installing extras and applying the saved settings after the reboot")
        try:
            self._real_post_install("192.168.1.1", password, selected, setup)
        except Exception as exc:
            with self.lock:
                self.finish["post_error"] = str(exc) or type(exc).__name__
            raise

    def _demo_post_install(self, selected: list[str],
                           setup: dict[str, Any] | None = None) -> None:
        installed: list[str] = []
        for option in self._extra_options():
            if option["status"] == "installable" and option["id"] in selected:
                self._log("info", f"Installing extra '{option['id']}' (simulated)")
                time.sleep(0.5)
                installed.append(option["id"])
            elif (option["status"] == "included" and option["id"] not in selected
                  and option.get("removable")):
                self._log("info", f"Removing extra '{option['id']}' (simulated)")
                time.sleep(0.3)
        with self.lock:
            self.finish["post_installed"] = installed
            self.finish["applied"] = self._applied_items(selected, setup or self.setup)
        self._log("ok", "Selected extras and settings applied (simulated)")

    def _connect_post_install(self, host: str, password: str) -> RouterSSH:
        ssh, detail = try_ssh_login(host, password, usernames=("root",))
        if ssh is not None:
            return ssh
        self._log("info", "SSH login with the entered password failed. Checking LuCI for an empty root password")
        try:
            if luci_set_password(host, "root", password):
                self._log("ok", "Root password set through LuCI")
                detail = None
        except Exception as exc:  # noqa: BLE001
            self._log("info", f"LuCI password setup was not available: {exc}")
        deadline = time.monotonic() + 300
        waited = 0
        while time.monotonic() < deadline:
            time.sleep(5)
            waited += 5
            ssh, detail = try_ssh_login(host, password, usernames=("root",), timeout=10.0)
            if ssh is not None:
                return ssh
            if detail and "Authentication" in detail:
                break
            if waited % 30 == 0:
                self._log("info", f"Waiting for SSH on {host} ({waited} s)")
        raise InstallerError(
            "SSH root login failed on the router. Check the OpenWrt root password. "
            f"Detail: {detail or 'no answer on port 22'}"
        )

    def _apply_timezone(self, ssh: RouterSSH, zonename: str) -> None:
        _rc, out, _err = ssh.run(
            "cat /usr/share/ucode/luci/zoneinfo.uc 2>/dev/null || true", timeout=15
        )
        match = re.search(r"'" + re.escape(zonename) + r"'\s*:\s*'([^']+)'", out or "")
        if not match:
            raise InstallerError(
                f"Time zone '{zonename}' was not found on the router. Choose another zone."
            )
        posix_tz = match.group(1)
        script = (
            f"uci set {shlex.quote('system.@system[0].timezone=' + posix_tz)}; "
            f"uci set {shlex.quote('system.@system[0].zonename=' + zonename)}; "
            "uci commit system; /etc/init.d/system reload"
        )
        self._run_checked(ssh, script, "Set router time zone")
        self._log("ok", f"Router time zone set to {zonename} ({posix_tz})")

    def _apply_screen_settings(self, ssh: RouterSSH, setup: dict[str, Any]) -> None:
        _rc, existing, _err = ssh.run(
            "cat /etc/config/alien-screen 2>/dev/null || true", timeout=10
        )
        match = re.search(r"option\s+led\s+['\"]?(\d+)", existing or "")
        led = match.group(1) if match else "0"
        temp_unit = setup.get("temp_unit") or "c"
        day_brightness = setup.get("day_brightness", 100)
        try:
            if isinstance(day_brightness, bool):
                raise ValueError
            day_brightness = int(str(day_brightness).strip())
        except (TypeError, ValueError):
            day_brightness = 100
        if day_brightness < 0 or day_brightness > 100:
            day_brightness = 100
        night_mode = "1" if setup.get("night_mode") else "0"
        night_start = setup.get("night_start") or "23:00"
        night_end = setup.get("night_end") or "07:00"
        content = (
            "config alien-screen 'settings'\n"
            f"\toption led '{led}'\n"
            f"\toption day_brightness '{day_brightness}'\n"
            f"\toption temp_unit '{temp_unit}'\n"
            f"\toption night_mode '{night_mode}'\n"
            f"\toption night_start '{night_start}'\n"
            f"\toption night_end '{night_end}'\n"
        )
        ssh.upload_bytes(content.encode("utf-8"), "/tmp/alien-screen.conf", timeout=30)
        script = (
            "mkdir -p /etc/config && mv /tmp/alien-screen.conf /etc/config/alien-screen && "
            "/etc/init.d/alien-screen enable && /etc/init.d/alien-screen restart && sleep 2 && "
            "ubus call service list '{\"name\":\"alien-screen\"}' | grep -q '\"running\": true'"
        )
        self._run_checked(ssh, script, "Apply screen settings", timeout=60)
        msg = (
            f"Screen temperature unit set to {temp_unit.upper()}; "
            f"brightness outside night {day_brightness}%"
        )
        if night_mode == "1":
            msg += f"; screen off at night {night_start} to {night_end}"
        self._log("ok", msg)

    def _apply_wifi(self, ssh: RouterSSH, setup: dict[str, Any]) -> None:
        if not setup.get("wifi_enable"):
            self._log("info", "Wi-Fi setup skipped; access points stay off")
            return
        band_mode = setup.get("wifi_band_mode") or "combined"
        if band_mode == "combined":
            ssid_5g = ssid_24g = setup.get("wifi_ssid") or ""
        else:
            ssid_5g = setup.get("wifi_ssid_5g") or ""
            ssid_24g = setup.get("wifi_ssid_24g") or ""
        security = setup.get("wifi_security") or "sae-mixed"
        encryption, pmf = {
            "sae-mixed": ("sae-mixed", "1"),
            "sae": ("sae", "2"),
            "psk2": ("psk2", "0"),
        }[security]
        key = setup.get("wifi_key") or ""
        country = setup.get("wifi_country") or ""
        args: list[str] = []

        def set_opt(config: str, option: str, value: str) -> None:
            args.append("uci set " + shlex.quote(f"wireless.{config}.{option}={value}"))

        for radio, ssid in (("default_radio1", ssid_5g), ("default_radio2", ssid_24g)):
            set_opt(radio, "ssid", ssid)
            set_opt(radio, "encryption", encryption)
            set_opt(radio, "key", key)
            set_opt(radio, "ieee80211w", pmf)
            set_opt(radio, "disabled", "0")
            if country:
                set_opt(radio.replace("default_", ""), "country", country)
        set_opt("default_radio0", "disabled", "1")
        script = (
            "; ".join(args) + "; uci commit wireless; wifi reload; sleep 6; iw dev"
        )
        self._log("info", "Applying Wi-Fi settings to the 5 GHz and 2.4 GHz radios")
        rc, out, err = ssh.run(script, timeout=90)
        if rc != 0:
            detail = (err or out or "").strip().splitlines()
            raise InstallerError(
                "Wi-Fi configuration failed: " + (detail[-1] if detail else str(rc))
            )
        expected = {ssid_5g, ssid_24g}
        missing = [s for s in expected if f"ssid {s}" not in (out or "")]
        if missing:
            rc, out, _err = ssh.run("sleep 6; iw dev", timeout=30)
            missing = [s for s in expected if f"ssid {s}" not in (out or "")]
        if missing:
            raise InstallerError(
                "The Wi-Fi access points did not start for: " + ", ".join(missing)
                + ". Check the Wi-Fi settings in LuCI."
            )
        if band_mode == "combined":
            self._log("ok", f"Wi-Fi configured: '{ssid_5g}' on 2.4 and 5 GHz ({security})")
        else:
            self._log("ok", f"Wi-Fi configured: '{ssid_24g}' (2.4 GHz) and '{ssid_5g}' (5 GHz) ({security})")

    def _real_post_install(self, host: str, password: str, selected: list[str],
                           setup: dict[str, Any] | None = None) -> None:
        setup = setup or self.setup
        ssh = self._connect_post_install(host, password)
        installed: list[str] = []
        try:
            info = inspect_ssh(ssh)
            if info["platform"] != "openwrt":
                raise InstallerError("The router at this address is not running OpenWrt")
            options = {o["id"]: o for o in self._extra_options()}
            needs_feed = any(
                eid in selected and options[eid]["missing"]
                and eid in ("luci", "adblock", "usteer", "screen", "https_dns", "ddns", "upnp")
                for eid in selected
            )
            if needs_feed:
                self._log("info", "Checking package feeds")
                rc, out, _ = ssh.run("cat /etc/apk/repositories.d/distfeeds.list 2>/dev/null || true")
                text = out
                added = False
                for path in ("luci/packages.adb", "packages/packages.adb"):
                    if path not in text:
                        added = True
                if added:
                    base = "https://downloads.openwrt.org/snapshots/packages/aarch64_cortex-a53"
                    script = (
                        "mkdir -p /etc/apk/repositories.d; "
                        "f=/etc/apk/repositories.d/customfeeds.list; "
                        f"grep -q 'aarch64_cortex-a53/luci/packages.adb' $f 2>/dev/null || "
                        f"echo '{base}/luci/packages.adb' >> $f; "
                        f"grep -q 'aarch64_cortex-a53/packages/packages.adb' $f 2>/dev/null || "
                        f"echo '{base}/packages/packages.adb' >> $f"
                    )
                    self._run_checked(ssh, script, "Add package feeds")
                self._run_checked(ssh, "apk update", "Update package lists", timeout=180)
            for eid in selected:
                option = options[eid]
                if not option["missing"]:
                    continue
                self._log("info", f"Installing extra: {option['label']}")
                if eid == "luci":
                    pkgs = " ".join(
                        ["luci"] if "luci" in option["missing"] else [] + option["missing"]
                    )
                    # luci-mod-dashboard is the usual missing package in the test image
                    pkgs = " ".join(
                        (["luci"] if "luci" in option["missing"] else [])
                        + [p for p in option["missing"] if p != "luci"]
                    )
                    self._run_checked(ssh, f"apk add {pkgs}", "Install LuCI", timeout=240)
                elif eid in ("adblock", "usteer"):
                    if eid == "adblock":
                        self._run_checked(
                            ssh, "apk add adblock luci-app-adblock",
                            "Install adblock", timeout=240,
                        )
                    else:
                        ssh.run("apk del wpad-basic-mbedtls 2>/dev/null || true", timeout=120)
                        self._run_checked(
                            ssh, "apk add wpad-mbedtls usteer luci-app-usteer",
                            "Install usteer", timeout=240,
                        )
                elif eid == "screen":
                    self._install_community_extras(ssh)
                elif eid == "sqm":
                    self._log("warn", "SQM kernel modules are not in this image. Skipping SQM.")
                    continue
                else:
                    pkgs = " ".join(option["missing"])
                    self._run_checked(
                        ssh, f"apk add {pkgs}", f"Install {option['label']}", timeout=240,
                    )
                installed.append(eid)
                self._log("ok", f"Installed: {option['label']}")
            removed: list[str] = []
            for option in self._extra_options():
                if option["status"] != "included" or option["id"] in selected:
                    continue
                removable = option.get("removable") or []
                if not removable:
                    continue
                self._log("info", f"Removing extra: {option['label']}")
                self._run_checked(
                    ssh, "apk del " + " ".join(removable),
                    f"Remove {option['label']}", timeout=240,
                )
                removed.append(option["id"])
                self._log("ok", f"Removed: {option['label']}")
            if setup.get("timezone"):
                self._apply_timezone(ssh, setup["timezone"])
            if "screen" in selected:
                self._apply_screen_settings(ssh, setup)
            self._apply_wifi(ssh, setup)
            if installed or removed:
                ssh.run("sync", timeout=20)
            with self.lock:
                self.finish["post_installed"] = installed
                self.finish["applied"] = self._applied_items(selected, setup)
                self.finish["post_error"] = None
            self._log("ok", "Post-install extras and settings finished")
        finally:
            ssh.close()

    def _download_release_asset(self, name: str, expected_sha: str, dest: Path) -> Path:
        rel = self.manifest["extras_release"]
        url = f"{rel['url']}/{name}"
        target = dest / name
        self._log("info", f"Downloading {name}")
        try:
            with urllib.request.urlopen(url, timeout=45) as response, open(target, "wb") as handle:
                shutil.copyfileobj(response, handle)
        except Exception as exc:  # noqa: BLE001
            raise InstallerError(f"Download failed for {name}: {exc}") from exc
        if manifest_mod.sha256_file(target) != expected_sha:
            raise InstallerError(f"Hash mismatch for downloaded {name}")
        return target

    def _install_community_extras(self, ssh: RouterSSH) -> None:
        rel = self.manifest["extras_release"]
        tmp = self.temp_dir / "extras"
        tmp.mkdir(parents=True, exist_ok=True)
        assets = []
        for name, expected in rel["assets"].items():
            assets.append(self._download_release_asset(name, expected, tmp))
        # Also fetch and verify the release checksum list.
        sums_path = tmp / rel["sha256sums"]
        try:
            with urllib.request.urlopen(f"{rel['url']}/{rel['sha256sums']}", timeout=30) as response:
                sums_path.write_bytes(response.read())
        except Exception as exc:  # noqa: BLE001
            raise InstallerError(f"Download failed for sha256sums: {exc}") from exc
        sums = {}
        for line in sums_path.read_text(encoding="utf-8").splitlines():
            parts = line.replace("*", " ").split()
            if len(parts) == 2:
                sums[parts[1]] = parts[0]
        for name, expected in rel["assets"].items():
            if sums.get(name) != expected:
                raise InstallerError(f"sha256sums entry mismatch for {name}")
        remote_dir = "/tmp/alien-extras"
        self._run_checked(ssh, f"mkdir -p {remote_dir}", "Create temp extras folder")
        for asset in assets:
            ssh.upload_bytes(asset.read_bytes(), f"{remote_dir}/{asset.name}", timeout=120)
        self._run_checked(ssh, "apk update 2>/dev/null || true", "Update package lists", timeout=180)
        self._run_checked(ssh, "apk add lua speedtest-go", "Install Lua and speedtest-go", timeout=240)
        self._run_checked(
            ssh,
            f"apk add --allow-untrusted --force-overwrite {remote_dir}/*.apk",
            "Install community extras", timeout=240,
        )
        script = (
            "/etc/init.d/alien-screen enable; /etc/init.d/alien-screen restart; "
            "/etc/init.d/alien-fan enable; /etc/init.d/alien-fan start || true; "
            "sleep 2; "
            "ubus call service list '{\"name\":\"alien-screen\"}' | grep -q '\"running\": true'"
        )
        self._run_checked(ssh, script, "Start alien-screen service", timeout=60)
        self._log("ok", "alien-screen is running")

    # -------------------------------------------------------------- shutdown
    def cleanup(self) -> None:
        self._password = ""
        shutil.rmtree(self.temp_dir, ignore_errors=True)
