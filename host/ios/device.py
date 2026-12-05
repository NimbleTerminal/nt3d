#!/usr/bin/env python3
# Copyright (c) 2026 Neomantra Corp.

"""Install and launch a signed nt3d/host iOS/iPadOS app bundle on a paired device."""

import argparse
import json
import os
import plistlib
import subprocess
import sys
import tempfile
from pathlib import Path


def find_device(requested: str | None = None) -> tuple[str, str]:
    if not requested:
        requested = os.environ.get("IOS_DEVICE")
    with tempfile.NamedTemporaryFile(suffix=".json") as tmp:
        subprocess.run(
            ["xcrun", "devicectl", "--timeout", "5", "list", "devices", "--json-output", tmp.name],
            check=True,
            stdout=subprocess.DEVNULL,
        )
        data = json.load(tmp)
    devices = data.get("result", {}).get("devices", [])
    candidates = []
    req_lower = requested.lower() if requested else ""
    for d in devices:
        hw = d.get("hardwareProperties", {})
        conn = d.get("connectionProperties", {})
        props = d.get("deviceProperties", {})
        udid = hw.get("udid") or d.get("identifier", "")
        name = props.get("name", udid)
        if hw.get("reality") != "physical" or hw.get("platform") not in ("iOS", "iPadOS"):
            continue
        if conn.get("pairingState") != "paired":
            continue
        if requested:
            haystacks = (
                udid,
                d.get("identifier", ""),
                name,
                hw.get("deviceType", ""),
                hw.get("marketingName", ""),
            )
            if requested in haystacks or any(req_lower in h.lower() for h in haystacks if h):
                return udid, name
            continue
        is_ipad = "iPad" in hw.get("deviceType", "") or "iPad" in hw.get("marketingName", "") or "iPad" in name
        candidates.append((is_ipad, conn.get("tunnelState") == "connected", udid, name))
    if not candidates:
        raise SystemExit(
            "No paired physical iOS/iPadOS device found. Unlock the device and check `xcrun devicectl list devices`."
        )
    _, _, udid, name = max(candidates)
    return udid, name


def main() -> None:
    argv = sys.argv[1:]
    launch_args: list[str] = []
    if "--" in argv:
        sep = argv.index("--")
        launch_args = argv[sep + 1 :]
        argv = argv[:sep]

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--app", type=Path, required=True, help="path to signed iOS .app bundle")
    parser.add_argument("--device", help="target paired physical device UDID, name, or model substring (e.g. iPhone)")
    parser.add_argument("--console", action="store_true", help="attach console stdout/stderr until exit")
    parser.add_argument("--no-install", action="store_true", help="launch an already-installed bundle without reinstalling")
    parser.add_argument("--env", action="append", default=[], help="KEY=VALUE environment variable for launch")
    args = parser.parse_args(argv)

    with (args.app / "Info.plist").open("rb") as f:
        bundle_id = plistlib.load(f)["CFBundleIdentifier"]
    udid, name = find_device(args.device)
    if not args.no_install:
        print(f"Installing {args.app} onto {name} ({udid})...", flush=True)
        subprocess.run(["xcrun", "devicectl", "device", "install", "app", "--device", udid, str(args.app)], check=True)
    print(f"Launching {bundle_id} on {name}...", flush=True)
    cmd = ["xcrun", "devicectl", "device", "process", "launch", "--terminate-existing"]
    if args.console:
        cmd.append("--console")
    env_dict = {}
    for kv in args.env:
        if "=" in kv:
            k, v = kv.split("=", 1)
            env_dict[k] = v
    if env_dict:
        cmd.extend(["-e", json.dumps(env_dict)])
    cmd.extend(["--device", udid, bundle_id])
    if launch_args:
        cmd.extend(["--", *launch_args])
    subprocess.run(cmd, check=True)


if __name__ == "__main__":
    main()
