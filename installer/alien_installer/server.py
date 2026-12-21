"""Local HTTP server for the portable installer UI."""
from __future__ import annotations

import json
import mimetypes
import secrets
import traceback
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlparse

from .engine import InstallerEngine, InstallerError
from .manifest import INSTALLER_DIR

ASSETS_DIR = INSTALLER_DIR / "assets"
MAX_UPLOAD = 128 * 1024 * 1024
MIME = {
    ".html": "text/html; charset=utf-8",
    ".css": "text/css; charset=utf-8",
    ".js": "text/javascript; charset=utf-8",
    ".ttf": "font/ttf",
    ".svg": "image/svg+xml",
}


class InstallerServer(ThreadingHTTPServer):
    daemon_threads = True

    def __init__(self, addr: tuple[str, int], engine: InstallerEngine):
        self.engine = engine
        self.token = secrets.token_urlsafe(24)
        super().__init__(addr, Handler)


class Handler(BaseHTTPRequestHandler):
    server_version = "AlienWRT-Installer/0.1"

    def log_message(self, *_args: object) -> None:
        return

    @property
    def engine(self) -> InstallerEngine:
        return self.server.engine  # type: ignore[attr-defined]

    def _send(self, status: int, body: bytes, content_type: str,
              extra: dict[str, str] | None = None) -> None:
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Referrer-Policy", "no-referrer")
        self.send_header(
            "Content-Security-Policy",
            "default-src 'self'; img-src 'self' data:; style-src 'self'; "
            "script-src 'self'; connect-src 'self'; font-src 'self'; "
            "frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
        )
        for key, value in (extra or {}).items():
            self.send_header(key, value)
        self.end_headers()
        self.wfile.write(body)

    def _json(self, status: int, payload: dict) -> None:
        self._send(status, json.dumps(payload).encode("utf-8"), "application/json; charset=utf-8")

    def _error(self, status: int, message: str) -> None:
        self._json(status, {"ok": False, "error": message})

    def _read_json(self) -> dict:
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError as exc:
            raise InstallerError("Invalid content length") from exc
        if length <= 0:
            return {}
        if length > 1024 * 1024:
            raise InstallerError("Request body is too large")
        raw = self.rfile.read(length)
        try:
            data = json.loads(raw.decode("utf-8"))
        except Exception as exc:  # noqa: BLE001
            raise InstallerError("Invalid JSON body") from exc
        if not isinstance(data, dict):
            raise InstallerError("JSON body must be an object")
        return data

    def _check_token(self) -> bool:
        token = self.server.token  # type: ignore[attr-defined]
        return secrets.compare_digest(self.headers.get("X-Alien-Token", ""), token)

    def do_GET(self) -> None:  # noqa: N802
        parsed = urlparse(self.path)
        if parsed.path == "/api/state":
            self._json(200, {"ok": True, "state": self.engine.state()})
            return
        if parsed.path in ("/", "/index.html"):
            html = (ASSETS_DIR / "index.html").read_text(encoding="utf-8")
            html = html.replace("__ALIEN_TOKEN__", self.server.token)  # type: ignore[attr-defined]
            self._send(200, html.encode("utf-8"), MIME[".html"])
            return
        if parsed.path.startswith("/assets/"):
            relative = parsed.path[len("/assets/"):]
            candidate = (ASSETS_DIR / relative).resolve()
            try:
                candidate.relative_to(ASSETS_DIR.resolve())
            except ValueError:
                self._error(404, "Not found")
                return
            if not candidate.is_file():
                self._error(404, "Not found")
                return
            content_type = MIME.get(candidate.suffix.lower())
            if content_type is None:
                content_type = mimetypes.guess_type(candidate.name)[0] or "application/octet-stream"
            self._send(200, candidate.read_bytes(), content_type)
            return
        self._error(404, "Not found")

    def do_POST(self) -> None:  # noqa: N802
        parsed = urlparse(self.path)
        if not self._check_token():
            self._error(403, "Invalid local session token. Reload the page.")
            return
        try:
            if parsed.path == "/api/image/upload":
                self._handle_upload()
                return
            body = self._read_json()
            if parsed.path == "/api/mode":
                self.engine.set_mode(body)
            elif parsed.path == "/api/probe":
                self.engine.probe(body)
            elif parsed.path == "/api/root":
                self.engine.run_root(body)
            elif parsed.path == "/api/backup":
                self.engine.backup_router(body)
            elif parsed.path == "/api/extras":
                self.engine.save_extras(body)
            elif parsed.path == "/api/setup":
                self.engine.save_setup(body)
            elif parsed.path == "/api/install":
                self.engine.install_router(body)
            elif parsed.path == "/api/restore":
                self.engine.restore_router(body)
            elif parsed.path == "/api/post-install":
                self.engine.post_install(body)
            elif parsed.path == "/api/reset":
                self.engine.reset()
            else:
                self._error(404, "Unknown API endpoint")
                return
            self._json(200, {"ok": True, "state": self.engine.state()})
        except InstallerError as exc:
            self._error(400, str(exc))
        except Exception as exc:  # noqa: BLE001
            traceback.print_exc()
            self._error(500, f"Unexpected error: {type(exc).__name__}: {exc}")

    def _handle_upload(self) -> None:
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            length = 0
        if length <= 0 or length > MAX_UPLOAD:
            self._error(400, "Image upload is empty or too large")
            return
        raw_name = self.headers.get("X-Filename", "sysupgrade.bin")
        safe = "".join(ch for ch in Path(raw_name).name if ch.isalnum() or ch in "._-")
        if not safe:
            safe = "sysupgrade.bin"
        target = self.engine.temp_dir / f"upload-{secrets.token_hex(4)}-{safe}"
        remaining = length
        with open(target, "wb") as handle:
            while remaining:
                chunk = self.rfile.read(min(1024 * 1024, remaining))
                if not chunk:
                    break
                handle.write(chunk)
                remaining -= len(chunk)
        if remaining:
            target.unlink(missing_ok=True)
            self._error(400, "Upload ended before the full file arrived")
            return
        try:
            self.engine.upload_image(target)
        except InstallerError as exc:
            target.unlink(missing_ok=True)
            self._error(400, str(exc))
            return
        self._json(200, {"ok": True, "state": self.engine.state()})
