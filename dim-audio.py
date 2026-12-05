#!/usr/bin/env python3
import signal
import subprocess
import sys
import time

stopping = False


def stop(*args):
    global stopping
    stopping = True


def pactl(*args):
    return subprocess.check_output(["pactl", *args], text=True, timeout=4)


def names(kind):
    return {row.split("\t")[1] for row in pactl("list", "short", kind).splitlines()}


def owned():
    for line in pactl("list", "short", "modules").splitlines():
        fields = line.split("\t")
        if len(fields) >= 3 and fields[1] == "module-echo-cancel" and {"source_name=dim_aec_mic", "sink_name=dim_aec_sink"}.issubset(fields[2].split()):
            return fields[0]
    return None


def main():
    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)
    physical = "alsa_output.platform-c051000.sound-card.HiFi__Speaker__sink"
    clock = None
    while not stopping:
        try:
            if "thinksmart_mic" in names("sources") and physical in names("sinks"):
                if not owned():
                    pactl("load-module", "module-echo-cancel", "source_master=thinksmart_mic", "sink_master="+physical,
                          "source_name=dim_aec_mic", "sink_name=dim_aec_sink", "aec_method=webrtc", "rate=48000", "channels=1",
                          "source_properties=priority.session=1", "sink_properties=priority.session=1")
                if "dim_aec_mic" in names("sources") and "dim_aec_sink" in names("sinks"):
                    with open('/dev/zero', 'rb') as silence:
                        clock = subprocess.Popen([
                            'pw-play', '--target=dim_aec_sink', '--rate=48000', '--channels=1',
                            '--format=s16', '--latency=10ms', '--properties',
                            '{ node.name = dim-aec-clock node.force-quantum = 480 }', '-'
                        ], stdin=silence)
                    subprocess.run(["systemd-notify", "--ready"], check=True)
                    break
        except (OSError, subprocess.SubprocessError) as error:
            print(error, file=sys.stderr)
        time.sleep(1)
    try:
        while not stopping:
            time.sleep(2)
            if clock.poll() is not None or not owned():
                return 1
    finally:
        if clock is not None:
            clock.terminate()
            clock.wait()
        module = owned()
        if module: pactl("unload-module", module)
    return 0


if __name__ == "__main__":
    sys.exit(main())
