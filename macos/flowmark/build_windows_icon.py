#!/usr/bin/env python3
"""Build the icon-only AMD64 COFF resource used by TwinFlow's Go linker."""
from pathlib import Path
from struct import pack, pack_into, unpack_from
import sys

def build(ico, output):
    blob = ico.read_bytes()
    reserved, kind, count = unpack_from("<HHH", blob)
    if reserved or kind != 1 or not 1 <= count <= 32 or 6 + 16*count > len(blob):
        raise ValueError("invalid ICO directory")
    images = []
    group = bytearray(pack("<HHH",0,1,count))
    for n in range(count):
        at = 6+16*n
        size,start = unpack_from("<II",blob,at+8)
        if not size or start < 6+16*count or start+size > len(blob):
            raise ValueError("invalid ICO image")
        group.extend(blob[at:at+12]+pack("<H",n+1))
        images.append(blob[start:start+size])
    images.append(group)

    raw = bytearray()
    offsets = {}
    fixups = []
    def directory(name, entries):
        offsets[name]=len(raw)
        raw.extend(pack("<IIHHHH",0,0,0,0,0,len(entries)))
        for ident,target,subtree in entries:
            fixups.append((len(raw)+4,target,subtree))
            raw.extend(pack("<II",ident,0))
    directory("root",[(3,"icons",True),(14,"group",True)])
    directory("icons",[(i+1,f"lang{i}",True) for i in range(count)])
    directory("group",[(1,f"lang{count}",True)])
    for i in range(count+1):
        directory(f"lang{i}",[(0,f"data{i}",False)])
    for i in range(count+1):
        offsets[f"data{i}"]=len(raw)
        raw.extend(bytes(16))
    for p,name,subtree in fixups:
        pack_into("<I",raw,p,offsets[name] | (0x80000000 if subtree else 0))
    reloc = bytearray()
    for i,image in enumerate(images):
        raw.extend(bytes((-len(raw))%4))
        p=offsets[f"data{i}"]
        pack_into("<IIII",raw,p,len(raw),len(image),0,0)
        # IMAGE_REL_AMD64_ADDR32NB: add the .rsrc section RVA to the stored offset.
        reloc.extend(pack("<IIH",p,0,3))
        raw.extend(image)
    raw.extend(bytes((-len(raw))%4))
    name=b".rsrc\0\0\0"
    header=pack("<HHIIIHH",0x8664,1,0,60+len(raw)+len(reloc),2,0,0)
    section=pack("<8sIIIIIIHHI",name,0,0,len(raw),60,60+len(raw),0,len(images),0,0x40300040)
    symbol=pack("<8sIhHBB",name,0,1,0,3,1)
    aux=pack("<IHHIhBBH",len(raw),len(images),0,0,1,0,0,0)
    output.write_bytes(header+section+raw+reloc+symbol+aux+pack("<I",4))

if __name__ == "__main__":
    build(Path(sys.argv[1]),Path(sys.argv[2]))

