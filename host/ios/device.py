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


def _paired_ios(d: dict) -> dict | None:
    """One paired physical iPhone or iPad, or None when d is not one."""
    hw = d.get("hardwareProperties") or {}
    conn = d.get("connectionProperties") or {}
    props = d.get("deviceProperties") or {}
    if hw.get("reality") != "physical" or hw.get("platform") not in ("iOS", "iPadOS"):
        return None
    if conn.get("pairingState") != "paired":
        return None
    udid = hw.get("udid") or d.get("identifier", "")
    name = props.get("name", udid)
    device_type = hw.get("deviceType", "")
    marketing = hw.get("marketingName", "")
    return {
        "udid": udid,
        "name": name,
        "ipad": "iPad" in device_type or "iPad" in marketing or "iPad" in name,
        "connected": conn.get("tunnelState") == "connected",
        "haystacks": (udid, d.get("identifier", ""), name, device_type, marketing),
    }


def choose_device(devices: list, requested: str | None = None) -> tuple[str, str]:
    """Pick a device to install on.

    A connected device outranks a paired one whose tunnel is down, so a
    disconnected iPad does not take the place of a connected iPhone. Among
    connected devices an iPad is still preferred. --device matches UDID, name,
    or model, and refuses a match that is not connected.
    """
    rows = [row for d in devices if (row := _paired_ios(d))]
    if requested:
        req_lower = requested.lower()
        matches = [
            row
            for row in rows
            if requested in row["haystacks"] or any(req_lower in h.lower() for h in row["haystacks"] if h)
        ]
        if not matches:
            raise SystemExit(
                f"No paired physical iOS/iPadOS device matches {requested!r}. "
                "Unlock the device and check `xcrun devicectl list devices`."
            )
        connected = [row for row in matches if row["connected"]]
        if not connected:
            raise SystemExit(
                f"No connected device matches {requested!r}. "
                "Unlock it and check `xcrun devicectl list devices`."
            )
        row = connected[0]
        return row["udid"], row["name"]
    pool = [row for row in rows if row["connected"]] or rows
    if not pool:
        raise SystemExit(
            "No paired physical iOS/iPadOS device found. Unlock the device and check `xcrun devicectl list devices`."
        )
    row = max(pool, key=lambda row: (row["ipad"], row["udid"], row["name"]))
    return row["udid"], row["name"]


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
    return choose_device(devices, requested)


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
