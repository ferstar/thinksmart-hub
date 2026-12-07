# ThinkSmart LAN casting

Install Ubuntu's `uxplay`, `gmediarender`, `avahi-utils`, `gstreamer1.0-plugins-bad`, `gstreamer1.0-libav` and `gstreamer1.0-pulseaudio`. Install `dim-cast.target`, `dim-airplay.service` and `dim-dlna.service` in the display user's systemd user directory and reload the user manager.

Install the ARM64 build of UxPlay v1.73.7 at `/usr/local/bin/uxplay` before starting the user unit. Keep Ubuntu's `/usr/bin/uxplay` as the fallback. UxPlay v1.73.7 interprets `-reset 36` as 36 seconds of client silence. When switching the unit back to Ubuntu's 1.68 binary, use `-reset 12` for the same timeout.

Install the ARM64 build of gmrender-resurrect v0.3.1 at `/usr/local/bin/gmediarender` and its two renderer icons under `/usr/local/share/gmediarender/` before starting the DLNA unit. Keep Ubuntu's `/usr/bin/gmediarender` as the fallback.

Avahi must run and permit service publishing on the trusted LAN. Keep the vendor configuration's `wlan0` interface restriction and wide-area publishing disabled. Keep the packaged system GMediaRender service stopped. Both user receivers use the Weston socket `dim-display`. AirPlay uses a buffered stereo stream to the hardware speaker. DLNA and the voice assistant use `dim_aec_sink`.

Use the panel's 投屏 control to enable or disable both receivers. iPhone Screen Mirroring lists ThinkSmart AirPlay. Android apps with DLNA/UPnP MediaRenderer support list ThinkSmart DLNA. YouTube's native Google Cast button uses a different protocol, and app support or DRM can restrict playback.

Receivers accept requests from the LAN while enabled. Enable only on a trusted network. Do not forward the listening ports.
