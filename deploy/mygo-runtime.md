# MyGo 1.0 runtime on ThinkSmart

This build pins MyGo `v1.0.0-beta.4`. The Linux backend requires GTK 4.14 or newer. On Ubuntu Noble, install `libgtk-4-1` before replacing the binary. The ThinkSmart Weston pixman session uses `MYGO_GPU=0` and `GSK_RENDERER=cairo`. Wayland EGL on this device reports llvmpipe, and Turnip rejects the Adreno 506.
