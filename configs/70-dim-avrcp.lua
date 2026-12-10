bluez_monitor.properties["bluez5.enable-hw-volume"] = true
bluez_monitor.properties["bluez5.dummy-avrcp-player"] = true
bluez_monitor.properties["bluez5.enable-sbc-xq"] = true

table.insert(bluez_monitor.rules, {
  matches = { { { "device.name", "matches", "bluez_card.*" } } },
  apply_properties = {
    ["bluez5.hw-volume"] = "[ a2dp_sink ]",
  },
})
