#!/usr/bin/python3
import sys

sys.path.insert(0, "/opt/thinksmart/client/current/thinksmart_client")
from bt_helper import A2DP_SOURCE, DEVICE, Helper


class SpeakerHelper(Helper):
    def open_window(self, seconds):
        if not self.registered:
            self.setup()
        if not self.registered:
            raise RuntimeError("BlueZ pairing agent unavailable")
        try:
            super().open_window(seconds)
        except Exception:
            self.close_window()
            raise

    def state(self):
        state = super().state()
        for device in state["devices"]:
            if device["connected"]:
                path = self.device_path(device["address"])
                device["audio_source"] = bool(path and A2DP_SOURCE in self.props(path, DEVICE).get("UUIDs", []))
        return state


helper = SpeakerHelper()
try:
    helper.run()
finally:
    if helper.adapter:
        helper.close_window()
