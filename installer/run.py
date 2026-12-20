#!/usr/bin/env python3
"""Start the AlienWRT Installer UI on 127.0.0.1."""
from __future__ import annotations

import argparse
import signal
import sys
import threading
import webbrowser

from alien_installer.engine import InstallerEngine
from alien_installer.manifest import load_manifest
from alien_installer.server import InstallerServer


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=0, help="local port (default: random free port)")
    parser.add_argument("--demo", action="store_true", help="simulate every step; never contact a router")
    parser.add_argument("--image", help="path to the verified sysupgrade image")
    parser.add_argument("--no-open", action="store_true", help="do not open the browser")
    args = parser.parse_args()

    manifest = load_manifest()
    engine = InstallerEngine(manifest, demo=args.demo, image_path=args.image)
    server = InstallerServer(("127.0.0.1", args.port), engine)
    host, port = server.server_address
    url = f"http://{host}:{port}/"

    def on_signal(_signum: int, _frame: object) -> None:
        threading.Thread(target=server.shutdown, daemon=True).start()

    signal.signal(signal.SIGINT, on_signal)
    if hasattr(signal, "SIGTERM"):
        signal.signal(signal.SIGTERM, on_signal)

    print(f"AlienWRT Installer preview: {url}")
    print("Press Ctrl+C to stop.")
    if args.demo:
        print("Demo mode: no router will be contacted.")
    if not args.no_open:
        threading.Timer(0.5, lambda: webbrowser.open(url)).start()
    try:
        server.serve_forever(poll_interval=0.25)
    finally:
        server.server_close()
        engine.cleanup()
    return 0


if __name__ == "__main__":
    sys.exit(main())
