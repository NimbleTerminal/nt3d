#!/usr/bin/env python3
# Copyright (c) 2026 Neomantra Corp.

"""Install and launch an nt3d/host iOS simulator app bundle in an iPad simulator."""

import argparse
import json
import os
import plistlib
import subprocess
import sys
from pathlib import Path


def main() -> None:
    argv = sys.argv[1:]
    launch_args: list[str] = []
    if "--" in argv:
        sep = argv.index("--")
        launch_args = argv[sep + 1 :]
        argv = argv[:sep]

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--app", type=Path, required=True, help="path to simulator .app bundle")
    parser.add_argument("--console", action="store_true", help="attach console stdout/stderr until exit")
    parser.add_argument("--no-open", action="store_true", help="do not bring Simulator or DeviceHub GUI to front")
    parser.add_argument("--env", action="append", default=[], help="KEY=VALUE environment variable for launch")
    args = parser.parse_args(argv)

    with (args.app / "Info.plist").open("rb") as f:
        info = plistlib.load(f)
    minimum = tuple(map(int, info["MinimumOSVersion"].split(".")))

    devices = json.loads(
        subprocess.check_output(["xcrun", "simctl", "list", "devices", "available", "--json"])
    )["devices"]
    requested = os.environ.get("IOS_SIM_UDID")
    candidates = []
    for runtime, entries in devices.items():
        if ".iOS-" not in runtime:
            continue
        version = tuple(int(x) for x in runtime.split(".iOS-")[1].split("-") if x.isdigit())
        if version < minimum:
            continue
        for dev in entries:
            if requested and dev["udid"] != requested and dev["name"] != requested:
                continue
            if not requested and "iPad" not in dev.get("name", ""):
                continue
            candidates.append((dev["state"] == "Booted", version, "Pro" in dev.get("name", ""), dev["udid"], dev["name"]))
    if not candidates:
        raise SystemExit("No matching iPad simulator found. Check `xcrun simctl list devices available`.")

    _, _, _, udid, name = max(candidates)
    print(f"Booting {name} ({udid})...", flush=True)
    subprocess.run(["xcrun", "simctl", "bootstatus", udid, "-b"], check=True)
    subprocess.run(["xcrun", "simctl", "install", udid, str(args.app)], check=True)

    env = os.environ.copy()
    for kv in args.env:
        if "=" in kv:
            k, v = kv.split("=", 1)
            env[f"SIMCTL_CHILD_{k}"] = v
    cmd = ["xcrun", "simctl", "launch", "--terminate-running-process"]
    if args.console:
        cmd.append("--console-pty")
    cmd.extend([udid, info["CFBundleIdentifier"], *launch_args])
    res = subprocess.run(cmd, env=env)
    if res.returncode != 0:
        raise SystemExit(res.returncode)

    if not args.console and not args.no_open:
        developer = Path(subprocess.check_output(["xcode-select", "-p"], text=True).strip())
        hub = developer.parent / "Applications" / "DeviceHub.app"
        sim = developer / "Applications" / "Simulator.app"
        if hub.is_dir():
            subprocess.run(["open", "-a", str(hub)], check=True)
        elif sim.is_dir():
            subprocess.run(["open", "-a", str(sim), "--args", "-CurrentDeviceUDID", udid], check=True)


if __name__ == "__main__":
    main()
