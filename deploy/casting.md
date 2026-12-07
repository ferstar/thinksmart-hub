# ThinkSmart LAN casting

Install Ubuntu's `uxplay`, `gmediarender`, `avahi-utils`, `gstreamer1.0-plugins-bad`, `gstreamer1.0-libav` and `gstreamer1.0-pulseaudio`. Install `dim-cast.target`, `dim-airplay.service` and `dim-dlna.service` in the display user's systemd user directory and reload the user manager.

Avahi must run and permit service publishing on the trusted LAN. Keep the vendor configuration's `wlan0` interface restriction and wide-area publishing disabled. Keep the packaged system GMediaRender service stopped. Both user receivers use the Weston socket `dim-display`. AirPlay uses a buffered stereo stream to the hardware speaker. DLNA and the voice assistant use `dim_aec_sink`.

Use the panel's 投屏 control to enable or disable both receivers. iPhone Screen Mirroring lists ThinkSmart AirPlay. Android apps with DLNA/UPnP MediaRenderer support list ThinkSmart DLNA. YouTube's native Google Cast button uses a different protocol, and app support or DRM can restrict playback.

Receivers accept requests from the LAN while enabled. Enable only on a trusted network. Do not forward the listening ports.
