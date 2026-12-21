"""Router access helpers for the portable installer."""
from __future__ import annotations

import json
import re
import shlex
import socket
import ssl
import urllib.request
from typing import Any

from .vendor.alienroot import web_client

try:
    import paramiko
except ImportError:  # pragma: no cover - handled in the UI dependency check
    paramiko = None  # type: ignore[assignment]


class RouterError(RuntimeError):
    pass


def has_paramiko() -> bool:
    return paramiko is not None


def tcp_open(host: str, port: int, timeout: float = 1.5) -> bool:
    try:
        with socket.create_connection((host, port), timeout=timeout):
            return True
    except OSError:
        return False


def https_answers(host: str, port: int = 443, timeout: float = 2.5) -> bool:
    """True when an HTTPS server answers on host:port."""
    try:
        with socket.create_connection((host, port), timeout=timeout) as raw:
            ctx = ssl.create_default_context()
            ctx.check_hostname = False
            ctx.verify_mode = ssl.CERT_NONE
            with ctx.wrap_socket(raw, server_hostname=host) as tls:
                tls.settimeout(timeout)
                tls.sendall(
                    b"HEAD / HTTP/1.0\r\nHost: " + host.encode("ascii") + b"\r\n\r\n"
                )
                return tls.recv(64).startswith(b"HTTP/")
    except (OSError, ssl.SSLError, ValueError):
        return False


def luci_set_password(host: str, username: str, password: str, port: int = 80,
                      timeout: float = 8.0) -> bool:
    """Set an OpenWrt password through LuCI when the account has no password."""
    url = f"http://{host}:{port}/ubus"

    def call(session: str, obj: str, method: str, args: dict[str, Any]) -> dict[str, Any]:
        payload = json.dumps({
            "jsonrpc": "2.0", "id": 1, "method": "call",
            "params": [session, obj, method, args],
        }).encode("utf-8")
        req = urllib.request.Request(
            url, data=payload, headers={"Content-Type": "application/json"}
        )
        with urllib.request.urlopen(req, timeout=timeout) as response:
            return json.loads(response.read().decode("utf-8"))

    login = call("00000000000000000000000000000000", "session", "login",
                 {"username": username, "password": ""})
    result = login.get("result")
    if not isinstance(result, list) or result[0] != 0 or not isinstance(result[1], dict):
        return False
    session = result[1].get("ubus_rpc_session")
    if not session:
        return False
    changed = call(session, "luci", "setPassword",
                   {"username": username, "password": password})
    res = changed.get("result")
    return bool(
        isinstance(res, list) and res[0] == 0
        and isinstance(res[1], dict) and res[1].get("result")
    )


def luci_answers(host: str, port: int = 80, timeout: float = 2.5) -> bool:
    """True when OpenWrt LuCI answers over HTTP on host:port."""
    try:
        with socket.create_connection((host, port), timeout=timeout) as sock:
            sock.settimeout(timeout)
            sock.sendall(
                b"GET /cgi-bin/luci/ HTTP/1.0\r\nHost: "
                + host.encode("ascii")
                + b"\r\n\r\n"
            )
            data = b""
            while len(data) < 4096:
                chunk = sock.recv(1024)
                if not chunk:
                    break
                data += chunk
    except OSError:
        return False
    if not data.startswith(b"HTTP/"):
        return False
    text = data.decode("latin-1", "replace").lower()
    return "x-luci-login-required" in text or "cgi-bin/luci" in text


def local_ip_for(host: str, port: int = 443) -> str | None:
    """Return the local address that routes to host, if there is one."""
    try:
        sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        try:
            sock.connect((host, port))
            ip = sock.getsockname()[0]
        finally:
            sock.close()
    except OSError:
        return None
    if not ip or ip.startswith("127.") or ip == "0.0.0.0":
        return None
    return ip


class RouterSSH:
    """Small SSH wrapper that avoids SFTP on stock Dropbear."""

    def __init__(self, host: str, user: str, password: str, port: int = 22,
                 timeout: float = 10.0):
        if paramiko is None:
            raise RouterError(
                "SSH support needs paramiko. Run: python -m pip install paramiko"
            )
        self.host = host
        self.user = user
        self.password = password
        self.port = port
        self.timeout = timeout
        self.client: Any = None

    def connect(self) -> "RouterSSH":
        client = paramiko.SSHClient()
        client.set_missing_host_key_policy(paramiko.AutoAddPolicy())
        client.connect(
            self.host,
            port=self.port,
            username=self.user,
            password=self.password,
            timeout=self.timeout,
            banner_timeout=self.timeout,
            auth_timeout=self.timeout,
            allow_agent=False,
            look_for_keys=False,
        )
        self.client = client
        return self

    def close(self) -> None:
        if self.client is not None:
            try:
                self.client.close()
            finally:
                self.client = None

    def __enter__(self) -> "RouterSSH":
        return self.connect()

    def __exit__(self, *_exc: object) -> None:
        self.close()

    def run(self, command: str, timeout: float = 30.0) -> tuple[int, str, str]:
        assert self.client is not None
        _stdin, stdout, stderr = self.client.exec_command(command, timeout=timeout)
        out = stdout.read().decode("utf-8", "replace")
        err = stderr.read().decode("utf-8", "replace")
        rc = stdout.channel.recv_exit_status()
        return rc, out, err

    def run_bytes(self, command: str, timeout: float = 180.0) -> tuple[int, bytes, str]:
        assert self.client is not None
        _stdin, stdout, stderr = self.client.exec_command(command, timeout=timeout)
        data = stdout.read()
        err = stderr.read().decode("utf-8", "replace")
        rc = stdout.channel.recv_exit_status()
        return rc, data, err

    def upload_bytes(self, data: bytes, remote_path: str, timeout: float = 120.0) -> None:
        assert self.client is not None
        quoted = shlex.quote(remote_path)
        channel = self.client.get_transport().open_session()
        channel.settimeout(timeout)
        channel.exec_command(f"umask 077; cat > {quoted}")
        chunk_size = 32768
        try:
            for offset in range(0, len(data), chunk_size):
                channel.sendall(data[offset:offset + chunk_size])
            channel.shutdown_write()
            channel.status_event.wait(timeout)
            rc = channel.recv_exit_status()
            err = b""
            while channel.recv_stderr_ready():
                err += channel.recv_stderr(4096)
        finally:
            channel.close()
        if rc != 0:
            raise RouterError(
                f"Upload to {remote_path} failed: {err.decode('utf-8', 'replace').strip()}"
            )

    def remote_sha256(self, remote_path: str, timeout: float = 60.0) -> str:
        rc, out, err = self.run(f"sha256sum {shlex.quote(remote_path)}", timeout=timeout)
        if rc != 0:
            raise RouterError(f"Cannot hash {remote_path}: {err.strip()}")
        return out.strip().split()[0].lower()


def stock_web_firmware(host: str, password: str, timeout: float = 8.0) -> str | None:
    """Log in to stock AmpliFi HTTPS and read the firmware version."""
    try:
        cookie, _token = web_client.login(host, password)
        status, _headers, body = web_client.req(
            host, "GET", "/support.php", cookie=cookie, timeout=timeout
        )
    except Exception as exc:  # noqa: BLE001
        raise RouterError(f"Cannot log in to the stock web interface: {exc}") from exc
    if status != 200:
        raise RouterError(f"Stock web interface returned HTTP {status}")
    html = body.decode("utf-8", "replace")
    match = re.search(
        r"Current firmware version.*?<strong>\s*([^<]+?)\s*</strong>",
        html,
        re.IGNORECASE | re.DOTALL,
    )
    if not match:
        match = re.search(r"firmware[^0-9]{0,80}(4\.\d+\.\d+)", html, re.IGNORECASE)
    return match.group(1).strip() if match else None


def parse_openwrt_release(text: str) -> dict[str, str]:
    result: dict[str, str] = {}
    for line in text.splitlines():
        if "=" not in line:
            continue
        key, value = line.split("=", 1)
        key = key.strip()
        value = value.strip().strip("'\"")
        if key.startswith("DISTRIB_") or key in ("ID", "VERSION_ID", "PRETTY_NAME"):
            result[key] = value
    return result


def inspect_ssh(ssh: RouterSSH) -> dict[str, Any]:
    script = (
        "echo __OS__; uname -s 2>/dev/null; uname -m 2>/dev/null; "
        "cat /etc/openwrt_release 2>/dev/null || true; "
        "echo __OSREL__; cat /etc/os-release 2>/dev/null || true; "
        "echo __ID__; id -u; id -un; "
        "echo __DT__; tr -d '\\0' < /proc/device-tree/model 2>/dev/null || true"
    )
    rc, out, err = ssh.run(script, timeout=20)
    if rc != 0:
        raise RouterError(f"Router inspection failed: {err.strip()}")
    sections: dict[str, str] = {}
    current = None
    for line in out.splitlines():
        if line.startswith("__") and line.endswith("__"):
            current = line.strip("_")
            sections[current] = ""
        elif current:
            sections[current] += line + "\n"
    release = parse_openwrt_release(sections.get("OS", "") + sections.get("OSREL", ""))
    id_lines = [l.strip() for l in sections.get("ID", "").splitlines() if l.strip()]
    uid = int(id_lines[0]) if id_lines and id_lines[0].isdigit() else None
    username = id_lines[1] if len(id_lines) > 1 else ssh.user
    dt_model = sections.get("DT", "").strip()
    distrib_id = release.get("DISTRIB_ID", "")
    distrib_release = release.get("DISTRIB_RELEASE", "")
    description = release.get("DISTRIB_DESCRIPTION", "") or release.get("PRETTY_NAME", "")
    if distrib_id == "AFi-ALN-R":
        platform = "stock"
        model = "AFi-ALN-R"
        firmware = distrib_release or None
        distro = f"AmpliFi stock {firmware}" if firmware else "AmpliFi stock"
    elif "openwrt" in (distrib_id + " " + description).lower():
        platform = "openwrt"
        model = "AFi-ALN-R" if "amplifi" in dt_model.lower() or "afi-aln-r" in description.lower() else dt_model
        firmware = distrib_release or None
        distro = description or "OpenWrt"
    else:
        platform = "unknown"
        model = dt_model or distrib_id or "Unknown"
        firmware = distrib_release or None
        distro = description or "Unknown system"
    return {
        "platform": platform,
        "model": model,
        "firmware": firmware,
        "distro": distro,
        "uid": uid,
        "username": username,
        "is_root": uid == 0,
        "dt_model": dt_model,
        "release_id": distrib_id,
    }


def collect_volumes(ssh: RouterSSH) -> dict[str, Any]:
    script = (
        "echo __VOLS__; "
        "for d in /sys/class/ubi/ubi0_*; do "
        "  [ -d \"$d\" ] || continue; "
        "  n=$(cat \"$d/name\" 2>/dev/null); "
        "  b=$(cat \"$d/data_bytes\" 2>/dev/null); "
        "  [ -n \"$n\" ] && echo \"VOL|$(basename $d)|$n|$b\"; "
        "done; "
        "echo __UBI__; "
        "for f in total_eraseblocks avail_eraseblocks eraseblock_size bad_peb_count; do "
        "  printf '%s=%s\\n' \"$f\" \"$(cat /sys/class/ubi/ubi0/$f 2>/dev/null)\"; "
        "done; "
        "echo __UBINFO__; ubinfo /dev/ubi0 2>/dev/null || true"
    )
    rc, out, err = ssh.run(script, timeout=20)
    if rc != 0:
        raise RouterError(f"Cannot read UBI volumes: {err.strip()}")
    volumes: list[dict[str, Any]] = []
    ubi: dict[str, Any] = {}
    section = None
    for line in out.splitlines():
        if line.startswith("__") and line.endswith("__"):
            section = line.strip("_")
            continue
        if section == "VOLS" and line.startswith("VOL|"):
            parts = line.split("|")
            if len(parts) >= 4:
                volumes.append({
                    "device": parts[1],
                    "name": parts[2],
                    "bytes": int(parts[3]) if parts[3].isdigit() else None,
                })
        elif section == "UBI" and "=" in line:
            key, value = line.split("=", 1)
            if value.strip().isdigit():
                ubi[key] = int(value.strip())
    # Some UBI kernels do not expose sysfs counters; fall back to ubinfo text.
    if "avail_eraseblocks" not in ubi:
        text = out.split("__UBINFO__", 1)[-1]
        for key, pattern in {
            "total_eraseblocks": r"Total amount of eraseblocks:\s+(\d+)",
            "avail_eraseblocks": r"Amount of available logical eraseblocks:\s+(\d+)",
            "eraseblock_size": r"Minimum input/output unit size:\s+(\d+)",
            "bad_peb_count": r"Bad PEB count:\s+(\d+)",
        }.items():
            match = re.search(pattern, text, re.IGNORECASE)
            if match:
                ubi[key] = int(match.group(1))
    names = {v["name"] for v in volumes}
    return {"volumes": volumes, "ubi": ubi, "names": sorted(names)}


def collect_tmp_free_kb(ssh: RouterSSH) -> int | None:
    rc, out, _err = ssh.run("df -Pk /tmp 2>/dev/null | awk 'NR==2 {print $4}'", timeout=10)
    if rc == 0:
        text = out.strip()
        if text.isdigit():
            return int(text)
    return None


def try_ssh_login(host: str, password: str, usernames: tuple[str, ...] = ("ubnt", "root"),
                  timeout: float = 6.0) -> tuple[RouterSSH | None, str | None]:
    """Return the first working SSH connection, preferring the stock ubnt user."""
    if not tcp_open(host, 22):
        return None, None
    last_error = None
    for user in usernames:
        try:
            ssh = RouterSSH(host, user, password, timeout=timeout).connect()
            return ssh, user
        except Exception as exc:  # noqa: BLE001
            last_error = str(exc)
    return None, last_error
