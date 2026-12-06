#!/usr/bin/env python3
# Copyright (c) 2026 Neomantra Corp.

"""choose_device prefers a connected phone over a paired iPad whose tunnel is down."""

import importlib.util
import unittest
from pathlib import Path


def load():
    path = Path(__file__).with_name("device.py")
    spec = importlib.util.spec_from_file_location("nt3d_ios_device", path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


device = load()


def dev(name, udid, kind, tunnel):
    platform = "iPadOS" if "iPad" in kind else "iOS"
    return {
        "identifier": udid,
        "hardwareProperties": {
            "udid": udid,
            "reality": "physical",
            "platform": platform,
            "deviceType": kind,
            "marketingName": kind,
        },
        "connectionProperties": {"pairingState": "paired", "tunnelState": tunnel},
        "deviceProperties": {"name": name},
    }


class ChooseDevice(unittest.TestCase):
    def test_connected_phone_beats_disconnected_ipad(self):
        devices = [
            dev("Office iPad", "pad", "iPad", "disconnected"),
            dev("Pocket", "phone", "iPhone", "connected"),
        ]
        self.assertEqual(device.choose_device(devices, None), ("phone", "Pocket"))

    def test_connected_ipad_still_preferred(self):
        devices = [
            dev("Pocket", "phone", "iPhone", "connected"),
            dev("Office iPad", "pad", "iPad", "connected"),
        ]
        self.assertEqual(device.choose_device(devices, None), ("pad", "Office iPad"))

    def test_named_device_prefers_the_connected_match(self):
        devices = [
            dev("Old iPhone", "old", "iPhone", "disconnected"),
            dev("New iPhone", "new", "iPhone", "connected"),
        ]
        self.assertEqual(device.choose_device(devices, "iPhone"), ("new", "New iPhone"))

    def test_named_device_refuses_a_disconnected_match(self):
        devices = [
            dev("Old iPhone", "old", "iPhone", "disconnected"),
            dev("Office iPad", "pad", "iPad", "connected"),
        ]
        with self.assertRaises(SystemExit):
            device.choose_device(devices, "iPhone")


if __name__ == "__main__":
    unittest.main()
