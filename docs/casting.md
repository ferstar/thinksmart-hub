# ThinkSmart LAN casting

Install Ubuntu's `uxplay`, `gmediarender`, `avahi-utils`, `gstreamer1.0-plugins-bad`, `gstreamer1.0-libav` and `gstreamer1.0-pulseaudio`. Install the units from [deploy/systemd/user/](../deploy/systemd/user/). Use `dim-cast.target`, `dim-airplay.service` and `dim-dlna.service` in the display user's systemd user directory and reload the user manager.

Install the ARM64 build of UxPlay v1.73.7 at `/usr/local/bin/uxplay` before starting the user unit. Keep Ubuntu's `/usr/bin/uxplay` as the fallback. UxPlay v1.73.7 interprets `-reset 36` as 36 seconds of client silence. When switching the unit back to Ubuntu's 1.68 binary, use `-reset 12` for the same timeout.

To build the ThinkSmart UxPlay receiver, check out the upstream `v1.73.7` tag
(`df67c212a433cf6dda3676dd40c097900d24e645`), apply
[`uxplay-system-volume.patch`](../deploy/patches/uxplay-system-volume.patch), and configure with `-DPULSE_SINK_VOLUME=ON
-DNO_X11_DEPS=ON -DNO_MARCH_NATIVE=ON`. Install `libpulse-dev` in the build
container alongside the normal UxPlay build dependencies.

The user unit opts into hardware speaker volume sync via
`UXPLAY_SYSTEM_VOLUME_SINK`. RAOP `-30..0 dB` maps to `0..100%` and `-144 dB`
mutes the sink without discarding its level. The listener coalesces pending
requests at 100 ms intervals and leaves GStreamer at unity gain. Keep the
original v1.73.7 binary at `/usr/local/bin/uxplay-1.73.7-stock` for rollback.

Install the ARM64 build of gmrender-resurrect v0.3.1 at `/usr/local/bin/gmediarender` and its two renderer icons under `/usr/local/share/gmediarender/` before starting the DLNA unit. Keep Ubuntu's `/usr/bin/gmediarender` as the fallback.

## Video decoding on ThinkSmart View

Install `gstreamer1.0-plugins-good` for the V4L2 elements. The display user needs access to the Qualcomm Venus decoder and the Weston `dim-display` socket. Enable the [Weston GL and GTK drop-ins](mygo-runtime.md#accelerated-display-on-the-thinksmart-view) for the tested FD506 setup. Check `/sys/class/video4linux/video*/name` for `qcom-venus-decoder` and run `gst-inspect-1.0` for each of `v4l2h264dec`, `v4l2h265dec` and `waylandsink` as the display user.

- UxPlay uses `decodebin` and `-srgb no`. The default sRGB conversion copied the decoded NV12 video into RGB shared memory on this build. With that conversion disabled, `v4l2h264dec` passed the same DMA-BUF to `waylandsink`. Keep both refresh and frame rate at 30 for 1280×800 mirroring. The 60 fps replay dropped frames.
- GMediaRender uses `avdec_h264` and `avdec_h265` through a service-local `GST_PLUGIN_FEATURE_RANK`. On the tested MSM8953 kernel and GStreamer 1.24.2, Venus decoded both formats and passed NV12 DMA-BUFs to Weston, but AVTransport stayed in `PLAYING` at the end of a 20-second file. The decoder logged `Waiting for decoder stop`. Software decoding lets the receiver return to `STOPPED` automatically.
- Leave `--gstout-videopipe=waylandsink` without a fullscreen property. The kiosk shell fills the display. Setting `fullscreen=true` before the Wayland window exists triggered a `gst_wl_window_ensure_fullscreen` assertion on GStreamer 1.24.2.

While playing a known clip, check that the receiver holds the Venus device open. For a short diagnostic run, set `GST_DEBUG=2,v4l2*:5,waylandsink:6` and `WAYLAND_DEBUG=client` in a temporary user unit drop-in for that receiver. Restart the receiver and check the user journal for the selected V4L2 decoder, NV12 plane offsets and strides, successful `zwp_linux_buffer_params_v1.created` events and subsequent surface attachments of those buffers. Check the displayed image for correct orientation and colors. Weston can still composite into a separate scanout buffer. Remove the diagnostic drop-in, reload the user manager and restart the receiver after testing.

To restore software decoding for AirPlay, replace `-srgb no` with `-avdec`. To retest DLNA hardware decoding after a driver update, temporarily set `UnsetEnvironment=GST_PLUGIN_FEATURE_RANK` under `[Service]` in a DLNA drop-in. Play both formats to the end and verify automatic stop and subsequent playback. Remove the drop-in to restore the DLNA software path. Keep the audio settings intact. After each change run `systemctl --user daemon-reload` and restart the affected receiver.

## Discovery and playback

Avahi must run and permit service publishing on the trusted LAN. Keep the vendor configuration's `wlan0` interface restriction and wide-area publishing disabled. Keep the packaged system GMediaRender service stopped. Both user receivers use the Weston socket `dim-display`. AirPlay uses a buffered stereo stream to the hardware speaker. DLNA and the voice assistant use `dim_aec_sink`.

Use the panel's 投屏 control to enable or disable both receivers. iPhone Screen Mirroring lists ThinkSmart AirPlay. Android apps with DLNA/UPnP MediaRenderer support list ThinkSmart DLNA. YouTube's native Google Cast button uses a different protocol, and app support or DRM can restrict playback.

Receivers accept requests from the LAN while enabled. Enable only on a trusted network. Do not forward the listening ports.
