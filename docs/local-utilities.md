# Local utilities

`thinksmart-hub reminder` uses the same user’s Unix socket. The scheduler stores pending one-shot events in `$XDG_STATE_HOME/dim/reminders.json` or `~/.local/state/dim/reminders.json` and reads them at startup.

- `thinksmart-hub reminder add timer 5m "计时结束"`
- `thinksmart-hub reminder add alarm 07:30 "起床"`
- `thinksmart-hub reminder add reminder 2026-12-06T20:00 "喝水"`
- `thinksmart-hub reminder list`
- `thinksmart-hub reminder delete ID`

Clock times use the device timezone. Due reminders wait for the voice channel to become available.

The administration page is disabled unless `DIM_ADMIN_ADDR` is set. Set it to the device’s LAN IPv4 address and port, for example `192.0.2.10:8090`. In the Dim configuration directory, install `admin.crt` and `admin.key` for that address, and write a random password of at least 24 characters to `admin-password`. Restrict the key and password files to the service user. Use HTTPS with username `dim`. For a self-signed certificate, verify its fingerprint over SSH before trusting it on another device. Do not forward the port to the internet.

Remote speech volume scales the announcement stream and leaves the device’s output level unchanged. The weather line uses modeled current conditions from Open-Meteo.
