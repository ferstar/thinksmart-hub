import importlib.util
from pathlib import Path
import tempfile

script = Path(__file__).with_name("thinksmart-dsp-watchdog.py")
spec = importlib.util.spec_from_file_location("dsp_watchdog", script)
watchdog = importlib.util.module_from_spec(spec)
spec.loader.exec_module(watchdog)

assert not watchdog.authorize(10000, 119, "new", None)
assert watchdog.authorize(10000, 120, "new", None)
assert not watchdog.authorize(10000, 9999, "same", {"time": 1, "boot": "same"})
assert not watchdog.authorize(10000, 1000, "new", {"time": 9500, "boot": "old"})
assert not watchdog.authorize(10000, 899, "new", {"time": 1000, "boot": "old"})
assert watchdog.authorize(10000, 900, "new", {"time": 1000, "boot": "old"})
assert not watchdog.authorize(10000, 9999, "new", {"time": 10100, "boot": "old"})
for invalid in ({}, {"boot": "old", "time": float("nan")}, []):
    try:
        watchdog.authorize(10000, 1000, "new", invalid)
    except (ValueError, KeyError):
        pass
    else:
        raise AssertionError(invalid)
with tempfile.TemporaryDirectory() as directory:
    state = Path(directory) / "reboot.json"
    watchdog.record(state, 2000, "first")
    assert state.read_text() == '{"time": 2000, "boot": "first"}'
    assert state.stat().st_mode & 0o777 == 0o600
assert watchdog.PATTERN.search("q6asm_open_write failed")
assert watchdog.PATTERN.search("DSP returned error")
assert not watchdog.PATTERN.search("q6asm_open_write successful")
print("DSP watchdog: grace period, cooldown, boot ID, clock rollback, persistence and patterns passed")
