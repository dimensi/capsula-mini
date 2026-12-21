import asyncio,os,struct
from pathlib import Path
from cryptography.hazmat.primitives.ciphers.aead import AESGCM

async def main():
    key=os.urandom(32)
    Path('/tmp/lab-test.key').write_bytes(key)
    found=[]
    async def handle(reader,writer):
        c=os.urandom(16)
        writer.write(c[:8])
        await asyncio.sleep(.01)
        writer.write(c[8:])
        n,iv=struct.unpack('!I12s',await reader.readexactly(16))
        b=AESGCM(key).decrypt(iv,await reader.readexactly(n+16),c)
        found.append((b[0],b[1],n-2))
        if b[0]==4:assert b[2:]==struct.pack('<5920h',*range(5920))
        writer.write(b'\1')
        await writer.drain()
        writer.close()
    async with await asyncio.start_server(handle,"127.0.0.1",45674):
        p=await asyncio.create_subprocess_exec('.build/out/check-lab','--test')
        assert await asyncio.wait_for(p.wait(),8)==0
        await asyncio.sleep(.1)
        assert found==[(4,100,11840),(1,152,64000),(3,100,64000),(2,128,64000)],found
        print("PASS encrypted event upload, trigger promotion, cooldown, mute and learning off")
asyncio.run(main())
