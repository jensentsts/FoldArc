"""Compile the product mark from assets/mark.svg using resvg-py."""
from pathlib import Path
import struct
import resvg_py

text=Path('assets/mark.svg').read_text(encoding="utf-8")
svg=text.strip()
sizes=(16,32,48,64,128,256,512,1024)
images={n:resvg_py.svg_to_bytes(svg_string=svg,width=n,height=n,skip_system_fonts=True) for n in sizes}
ico=struct.pack("<HHH",0,1,6)
offset=len(ico)+6*16
for n in sizes[:6]:
    ico+=struct.pack("<BBBBHHII",n%256,n%256,0,0,1,32,len(images[n]),offset)
    offset+=len(images[n])
Path('assets/foldarc.ico').write_bytes(ico+b''.join(images[n] for n in sizes[:6]))
data=b''
for tag,n in [('icp4',16),('icp5',32),('icp6',64),('ic07',128),('ic08',256),('ic09',512),('ic10',1024)]:
    data+=tag.encode()+struct.pack(">I",len(images[n])+8)+images[n]
Path('assets/foldarc.icns').write_bytes(b'icns'+struct.pack(">I",len(data)+8)+data)
Path('assets/foldarc.png').write_bytes(images[256])
