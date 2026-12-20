"""Image manifest loading and sysupgrade tar validation."""
from __future__ import annotations

import hashlib
import json
import os
import stat
import tarfile
from pathlib import Path

INSTALLER_DIR = Path(__file__).resolve().parents[1]
MANIFEST_PATH = INSTALLER_DIR / "images" / "manifest.json"


def load_manifest(path: Path | None = None) -> dict:
    with open(path or MANIFEST_PATH, encoding="utf-8") as handle:
        return json.load(handle)


def sha256_file(path: Path | str, chunk_size: int = 1024 * 1024) -> str:
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        while True:
            chunk = handle.read(chunk_size)
            if not chunk:
                break
            digest.update(chunk)
    return digest.hexdigest()


def _member_info(tf: tarfile.TarFile, expected: dict) -> tuple[tarfile.TarInfo, str]:
    try:
        member = tf.getmember(expected["name"])
    except KeyError as exc:
        raise ValueError(f"Image is missing member {expected['name']}") from exc
    if not member.isfile():
        raise ValueError(f"Image member is not a regular file: {expected['name']}")
    if member.size != expected["size"]:
        raise ValueError(
            f"Unexpected size for {expected['name']}: {member.size}, expected {expected['size']}"
        )
    extracted = tf.extractfile(member)
    if extracted is None:
        raise ValueError(f"Cannot read image member {expected['name']}")
    digest = hashlib.sha256()
    remaining = member.size
    while remaining:
        chunk = extracted.read(min(1024 * 1024, remaining))
        if not chunk:
            raise ValueError(f"Unexpected end of image member {expected['name']}")
        digest.update(chunk)
        remaining -= len(chunk)
    actual = digest.hexdigest()
    if actual != expected["sha256"]:
        raise ValueError(
            f"Hash mismatch for {expected['name']}: {actual}, expected {expected['sha256']}"
        )
    return member, actual


def verify_image(path: Path | str, manifest: dict) -> dict:
    """Verify the full sysupgrade archive and its kernel/root members."""
    image = Path(path)
    if not image.is_file():
        raise ValueError(f"Image file not found: {image}")
    release = manifest["release"]
    size = image.stat().st_size
    if size != release["size"]:
        raise ValueError(f"Unexpected image size: {size}, expected {release['size']}")
    digest = sha256_file(image)
    if digest != release["sha256"]:
        raise ValueError(
            f"Image SHA-256 mismatch: {digest}, expected {release['sha256']}"
        )
    members = {}
    with tarfile.open(image, mode="r:") as tf:
        for key in ("kernel", "root"):
            _member, member_hash = _member_info(tf, release["members"][key])
            members[key] = {
                "name": release["members"][key]["name"],
                "size": release["members"][key]["size"],
                "sha256": member_hash,
            }
    return {
        "ready": True,
        "filename": image.name,
        "path": str(image),
        "sha256": digest,
        "size": size,
        "members": members,
        "release": {
            "name": release["name"],
            "version": release["version"],
            "kernel": release["kernel"],
            "notes": release["notes"],
        },
    }


def extract_members(path: Path | str, manifest: dict, out_dir: Path | str) -> dict:
    """Verify the image, then write safe fixed-name kernel and root files."""
    info = verify_image(path, manifest)
    out = Path(out_dir)
    out.mkdir(parents=True, exist_ok=True)
    release = manifest["release"]
    targets = {
        "kernel": (release["members"]["kernel"]["name"], out / "ow_kernel.itb"),
        "root": (release["members"]["root"]["name"], out / "ow_root.sqfs"),
    }
    with tarfile.open(path, mode="r:") as tf:
        for key, (member_name, target) in targets.items():
            member = tf.getmember(member_name)
            extracted = tf.extractfile(member)
            if extracted is None:
                raise ValueError(f"Cannot read image member {member_name}")
            digest = hashlib.sha256()
            with open(target, "wb") as handle:
                remaining = member.size
                while remaining:
                    chunk = extracted.read(min(1024 * 1024, remaining))
                    if not chunk:
                        raise ValueError(f"Unexpected end of image member {member_name}")
                    handle.write(chunk)
                    digest.update(chunk)
                    remaining -= len(chunk)
            if digest.hexdigest() != release["members"][key]["sha256"]:
                raise ValueError(f"Extracted {key} hash mismatch")
            try:
                os.chmod(target, stat.S_IRUSR | stat.S_IWUSR)
            except OSError:
                pass
    return info


def find_default_image(manifest: dict, explicit: str | None = None) -> Path | None:
    if explicit:
        candidate = Path(explicit)
        if candidate.is_file():
            return candidate
    candidate = INSTALLER_DIR / "images" / manifest["release"]["asset"]
    if candidate.is_file():
        return candidate
    return None
