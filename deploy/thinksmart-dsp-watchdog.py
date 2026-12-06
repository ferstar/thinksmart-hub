#!/usr/bin/env python3
import collections
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time
import math

BOOT_GRACE = 120
COOLDOWN = 900
FAILURES = 4
WINDOW = 90
PATTERN = re.compile(r"q6asm_open_write.*failed|DSP returned error", re.I)
BOOT_ID = Path("/proc/sys/kernel/random/boot_id")
STATE = Path("/var/lib/thinksmart-dsp-watchdog/reboot.json")


def authorize(now, uptime, boot_id, state):
    if uptime < BOOT_GRACE:
        return False
    if state is None:
        return True
    if not isinstance(state, dict) or not isinstance(state.get("boot"), str):
        raise ValueError("bad reboot record")
    recorded = state["time"]
    if not isinstance(recorded, (int,float)) or not math.isfinite(recorded) or recorded <= 0:
        raise ValueError("bad reboot timestamp")
    if state["boot"] == boot_id or now - recorded < COOLDOWN:
        return False
    return uptime >= COOLDOWN


def record(path, now, boot_id):
    with tempfile.NamedTemporaryFile(mode="w", dir=path.parent, delete=False) as handle:
        temporary = Path(handle.name)
        try:
            json.dump({"time": now, "boot": boot_id}, handle)
            handle.flush()
            os.fsync(handle.fileno())
            os.replace(temporary, path)
            fd = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY)
            try:
                os.fsync(fd)
            finally:
                os.close(fd)
        finally:
            temporary.unlink(missing_ok=True)


def monitor():
    boot_id = BOOT_ID.read_text().strip()
    events = collections.deque(maxlen=FAILURES)
    blocked_until = 0
    with subprocess.Popen(
        ["/usr/bin/journalctl", "-k", "-b", "-f", "-n", "0", "-o", "cat", "--no-pager"],
        stdout=subprocess.PIPE, text=True, errors="replace",
    ) as journal:
        for line in journal.stdout:
            if not PATTERN.search(line):
                continue
            uptime = float(Path("/proc/uptime").read_text().split()[0])
            if uptime < BOOT_GRACE or uptime < blocked_until:
                continue
            events.append(uptime)
            if len(events) < FAILURES or events[-1] - events[0] > WINDOW:
                continue
            events.clear()
            now = time.time()
            try:
                try:
                    state = json.loads(STATE.read_text())
                except FileNotFoundError:
                    state = None
                if not authorize(now, uptime, boot_id, state):
                    print("DSP reset suppressed by reboot guard", flush=True)
                    blocked_until = uptime + COOLDOWN
                    continue
                record(STATE, now, boot_id)
            except (OSError, ValueError, KeyError, TypeError) as error:
                print(f"DSP reset blocked: could not validate or persist guard: {error}", flush=True)
                blocked_until = uptime + COOLDOWN
                continue
            print("Repeated DSP failures; requesting guarded reboot", flush=True)
            subprocess.run(["/usr/bin/systemctl", "--no-block", "reboot"], check=True, timeout=10)
            return
        raise RuntimeError(f"kernel journal stream ended: {journal.wait()}")


if __name__ == "__main__":
    monitor()
