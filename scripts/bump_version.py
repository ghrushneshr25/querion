#!/usr/bin/env python3
"""Bump the Querion application version across Go and frontend sources.

Usage:
    python3 scripts/bump_version.py [patch|minor|major|X.Y.Z]

Prints the resulting version on stdout. The Docker publish workflow calls this
before building and pushing a release image.
"""

from __future__ import annotations

import json
import re
import sys
from pathlib import Path

SEMVER_RE = re.compile(r"^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$")
GO_VERSION_RE = re.compile(r'((?:var|const)\s+Version\s*=\s*)"(?P<version>[^"]+)"')
TS_VERSION_RE = re.compile(r'(APP_VERSION\s*=\s*)"(?P<version>[^"]+)"')
ROOT = Path(__file__).resolve().parent.parent


def parse_semver(raw: str) -> tuple[int, int, int]:
    value = raw.strip()
    if value.startswith("v"):
        value = value[1:]
    match = SEMVER_RE.match(value)
    if not match:
        raise SystemExit(f"invalid semantic version: {raw!r}")
    return int(match.group(1)), int(match.group(2)), int(match.group(3))


def format_semver(parts: tuple[int, int, int]) -> str:
    return f"{parts[0]}.{parts[1]}.{parts[2]}"


def next_version(current: tuple[int, int, int], kind: str) -> tuple[int, int, int]:
    major, minor, patch = current
    if kind == "patch":
        return major, minor, patch + 1
    if kind == "minor":
        return major, minor + 1, 0
    if kind == "major":
        return major + 1, 0, 0
    raise SystemExit(f"invalid bump kind: {kind!r} (use patch, minor, major, or X.Y.Z)")


def replace_first(path: Path, pattern: re.Pattern[str], version: str, label: str) -> None:
    text = path.read_text()
    updated, count = pattern.subn(lambda m: f'{m.group(1)}"{version}"', text, count=1)
    if count != 1:
        raise SystemExit(f"could not find {label} in {path}")
    path.write_text(updated)


def update_package_json(path: Path, version: str) -> None:
    data = json.loads(path.read_text())
    data["version"] = version
    path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n")


def update_package_lock(path: Path, version: str) -> None:
    data = json.loads(path.read_text())
    data["version"] = version
    root = data.get("packages", {}).get("")
    if isinstance(root, dict):
        root["version"] = version
    path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n")


def main(argv: list[str]) -> int:
    version_go = ROOT / "internal" / "version" / "version.go"
    go_text = version_go.read_text()
    match = GO_VERSION_RE.search(go_text)
    if not match:
        raise SystemExit(f"could not read current version from {version_go}")
    current_raw = match.group("version")
    current = parse_semver(current_raw)

    arg = argv[1].strip() if len(argv) > 1 else "patch"
    if arg in ("patch", "minor", "major"):
        target = format_semver(next_version(current, arg))
    else:
        target = format_semver(parse_semver(arg))

    replace_first(version_go, GO_VERSION_RE, target, "Version")
    replace_first(ROOT / "frontend" / "src" / "version.ts", TS_VERSION_RE, target, "APP_VERSION")
    update_package_json(ROOT / "frontend" / "package.json", target)
    update_package_lock(ROOT / "frontend" / "package-lock.json", target)
    print(target)
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
