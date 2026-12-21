"""Real encrypted ESPHome commands to a scripted panel. No hardware, no audio."""

import asyncio
import base64
import json
import os
from pathlib import Path

from aioesphomeapi import (
    APIClient,
    MediaPlayerCommand as Cmd,
    MediaPlayerState as State,
)
from websockets.asyncio.server import serve


async def main():
    assert Path("/.dockerenv").exists() and not Path("/dev/snd").exists()
    assert not any(x.startswith("eth") for x in os.listdir("/sys/class/net"))
    secret = os.urandom(32)
    Path("/tmp/bench.psk").write_bytes(secret)
    snapshot = {
        "command": "panel_state",
        "data": {
            "v": 1,
            "mock": True,
            "session": "A",
            "rev": 1,
            "mic": "muted",
            "source": "none",
            "playback": "idle",
            "levels": {"master": 35, "airplay": None, "tts": 40, "alarm": 50},
            "controls": [],
            "volume_target": "master",
            "ducked": False,
        },
    }
    data = snapshot["data"]
    data.update(
        mic="ready",
        source="airplay",
        playback="playing",
        controls=["volume", "pause", "stop"],
        volume_target="airplay",
    )
    data["levels"]["airplay"] = 60
    requests = asyncio.Queue()
    ready = asyncio.Future()

    async def panel(ws):
        await ws.send(json.dumps(snapshot))
        async for raw in ws:
            msg = json.loads(raw)
            if not ready.done():
                ready.set_result(ws)
            if msg["event"] == "panel_request":
                requests.put_nowait(msg["data"])

    async def ack(op, target, value=None, status="ok"):
        request = await asyncio.wait_for(requests.get(), 1)
        assert (request["op"], request["target"], request.get("value")) == (
            op,
            target,
            value,
        ), request
        assert request["rev"] == data["rev"] and request["session"] == data["session"]
        result = dict(
            session=data["session"], id=request["id"], rev=data["rev"], status=status
        )
        await ws.send(json.dumps(dict(command="panel_result", data=result)))
        await ws.send(json.dumps(snapshot))
        await asyncio.sleep(0.08)

    async def update(**values):
        data.update(rev=data["rev"] + 1, **values)
        await ws.send(json.dumps(snapshot))
        await asyncio.sleep(0.08)

    async with serve(panel, "127.0.0.1", 16055):
        p = await asyncio.create_subprocess_exec(
            ".build/out/check-api", "--test-api", stdin=-1, stdout=-3
        )
        try:
            ws = await asyncio.wait_for(ready, 3)
            c = APIClient(
                "127.0.0.1", 16053, "", noise_psk=base64.b64encode(secret).decode()
            )
            await c.connect(login=True)
            await c.device_info()
            entities, services = await c.list_entities_services()
            m, s, sw, mic = entities
            assert m.feature_flags == 21509 and services[0].name == "show_temperature"
            states = {}
            c.subscribe_states(lambda r: states.update({r.key: r}))
            await asyncio.sleep(0.12)
            assert (
                states[m.key].state == State.PLAYING
                and states[s.key].state == "airplay"
            ), states
            assert sw.name=="Astra learning" and mic.name=="Microphone ready"
            assert not states[sw.key].state and not states[mic.key].state
            c.switch_command(sw.key,True)
            await asyncio.sleep(.08)
            assert states[sw.key].state
            c.switch_command(sw.key,False)
            await asyncio.sleep(.08)
            assert not states[sw.key].state
            print("PASS independent collection switch and microphone state")
            c.media_player_command(m.key, command=Cmd.PAUSE)
            await ack("pause", "airplay")
            assert states[m.key].state == State.PLAYING
            await update(playback="paused", controls=["resume", "volume", "stop"])
            assert states[m.key].state == State.PAUSED
            c.media_player_command(m.key, command=Cmd.PLAY)
            await ack("resume", "airplay")
            await update(playback="playing", controls=["pause", "volume", "stop"])
            c.media_player_command(m.key, command=Cmd.STOP)
            await ack("stop", "airplay", status="error")
            assert states[m.key].state == State.PLAYING
            print("PASS AP2 pause/resume/stop, no optimistic confirmations")
            c.media_player_command(m.key, command=Cmd.VOLUME_DOWN)
            await ack("set_level", "airplay", 55)
            c.media_player_command(m.key, volume=0.35)
            await ack("set_level", "airplay", 35)
            await update(controls=[])
            c.media_player_command(m.key, command=Cmd.PAUSE)
            c.media_player_command(m.key, volume=0.30)
            await asyncio.sleep(0.1)
            assert requests.empty()
            await update(
                playback="idle", source="none", volume_target="master", mic="muted"
            )
            assert states[m.key].state == State.IDLE
            c.media_player_command(m.key, command=Cmd.VOLUME_UP)
            await ack("set_level", "master", 50)
            print("PASS no fallback to master on blocked AirPlay, independent mute")
            await update(mic="ready")
            for v in (-9, 0, 2, 60):
                await c.execute_service(services[0], {"degrees": v})
                await ack("show_temperature", "outdoor", v)
            await c.execute_service(services[0], {"degrees": 61})
            await asyncio.sleep(0.1)
            assert requests.empty()
            print("PASS signed outdoor temperature including zero and range limit")
            await c.disconnect()
            await ws.close()
        finally:
            if p.returncode is None:
                p.terminate()
            await p.wait()


asyncio.run(main())
