# MyGo 1.0 runtime on ThinkSmart

This build pins MyGo `v1.0.0-beta.4`. The Linux backend requires GTK 4.14 or newer. On Ubuntu Noble, install `libgtk-4-1` before replacing the binary. Keep `MYGO_GPU=0` for the Adreno 506. MyGo draws the scene on the CPU because Turnip rejects this GPU. GTK and Weston can still use OpenGL ES through Freedreno.

## Accelerated display on the ThinkSmart View

The base units use Weston Pixman and GTK Cairo. On the tested device, `eglinfo -B` reported FD506 on GBM and llvmpipe on Wayland with Pixman. Enable both drop-ins together so GTK can submit frames to the hardware through Weston. Run these commands as the kiosk user from the repository root.

```sh
sudo install -Dm644 deploy/systemd/drop-ins/dim-weston-gl.conf /etc/systemd/system/dim-weston.service.d/50-gl.conf
install -Dm644 deploy/systemd/drop-ins/thinksmart-hub-gl.conf ~/.config/systemd/user/thinksmart-hub.service.d/50-gl.conf
sudo systemctl daemon-reload
systemctl --user daemon-reload
systemctl --user stop thinksmart-hub
sudo systemctl restart dim-weston
systemctl --user start thinksmart-hub
WAYLAND_DISPLAY=dim-display eglinfo -B
```

Check for FD506 in the Wayland section and verify touch mapping in both orientations. Keep the DSI-1 transform at `rotate-90`. A full-screen repaint can include the album photo. The album worker prepares a centered preview at the painter's pixel size and limits it to two million pixels.

To return to Pixman and Cairo, remove the two `50-gl.conf` files installed above and repeat the reload and stop/restart/start commands.
