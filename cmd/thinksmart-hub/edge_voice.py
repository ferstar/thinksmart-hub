"""One Edge client process per reply. Publish only complete MP3 files."""

import asyncio
import json
import sys

import edge_tts


async def synthesize():
    for line in sys.stdin:
        path, voice, text = json.loads(line)
        await edge_tts.Communicate(text, voice).save(path)
        print("ready", flush=True)


if __name__ == "__main__":
    asyncio.run(synthesize())
