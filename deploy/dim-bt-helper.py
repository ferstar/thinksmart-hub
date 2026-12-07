#!/usr/bin/python3
import sys
import dbus

sys.path.insert(0, "/opt/thinksmart/client/current/thinksmart_client")
from bt_helper import A2DP_SOURCE, DEVICE, PLAYER, TRANSPORT, Helper, out

LOCAL_SINK = "0000110b-0000-1000-8000-00805f9b34fb"


class SpeakerHelper(Helper):
    def setup(self):
        registered = self.registered
        super().setup()
        if self.registered and not registered:
            print("[bt-speaker] BlueZ default agent ready (NoInputNoOutput)", file=sys.stderr, flush=True)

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
        objects = self.objects()
        for device in state["devices"]:
            if device["connected"]:
                path = next((path for path, interfaces in objects.items()
                             if interfaces.get(DEVICE, {}).get("Address") == device["address"]), None)
                if not path:
                    continue
                device["audio_source"] = A2DP_SOURCE in objects[path][DEVICE].get("UUIDs", [])
                for name, interfaces in objects.items():
                    transport = interfaces.get(TRANSPORT)
                    if not transport or transport.get("UUID") != LOCAL_SINK or transport.get("Device") != path:
                        continue
                    device["transport"] = str(name)
                    device["volume"] = int(transport["Volume"]) if "Volume" in transport else None
                    device["streaming"] = transport.get("State") in ("active", "pending")
                    break
                for name, interfaces in objects.items():
                    player = interfaces.get(PLAYER)
                    if player and str(name).startswith(str(path) + "/") and player.get("Status") in ("paused", "stopped"):
                        device["streaming"] = False
        return state

    def command(self, message):
        if message.get("cmd") != "volume":
            return super().command(message)
        try:
            transport = message["transport"]
            volume = int(message["volume"])
            props = self.props(transport, TRANSPORT)
            if props.get("UUID") == LOCAL_SINK and "Volume" in props and 0 <= volume <= 127:
                self.set_prop(transport, TRANSPORT, "Volume", dbus.UInt16(volume))
        except (KeyError, ValueError, dbus.DBusException) as error:
            out({"error": f"AVRCP volume: {error}"})
        self.report()


helper = SpeakerHelper()
try:
    helper.run()
finally:
    if helper.adapter:
        helper.close_window()
