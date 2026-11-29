#!/usr/bin/env python3
"""Windows用 manifest を COFF .syso(RT_MANIFEST)として生成する。go build が自動でexeに埋め込む。"""
import struct, sys
MANIFEST = b'''<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="kittoku" version="1.0.0.0" processorArchitecture="*"/>
  <description>kittoku</description>
  <dependency><dependentAssembly>
    <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0"
      processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
  </dependentAssembly></dependency>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1"><application>
    <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
  </application></compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings>
    <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
    <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2,PerMonitor</dpiAwareness>
    <longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware>
  </windowsSettings></application>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges>
    <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
  </requestedPrivileges></security></trustInfo>
</assembly>
'''
def build(machine):
    d = MANIFEST
    # resource tree: root(1 entry:type 24) -> dir(id 1) -> dir(lang 0x409) -> data entry -> data
    def rdir(nid, entries):
        out = struct.pack('<IIHHHH', 0, 0, 0, 0, 0, nid)
        for ident, off in entries: out += struct.pack('<II', ident, off)
        return out
    sec  = rdir(1, [(24, 24 | 0x80000000)])        # 0..24
    sec += rdir(1, [(1, 48 | 0x80000000)])         # 24..48
    sec += rdir(1, [(0x409, 72)])                  # 48..72
    sec += struct.pack('<IIII', 88, len(d), 0, 0)  # 72..88 (OffsetToData は再配置で RVA 化)
    sec += d
    sec += b'\0' * ((-len(sec)) % 4)
    nreloc = 1
    reloc_ptr = 20 + 40 + len(sec)
    sym_ptr = reloc_ptr + 10 * nreloc
    hdr = struct.pack('<HHIIIHH', machine, 1, 0, sym_ptr, 1, 0, 0)
    reltype = {0x8664: 3, 0x14c: 7, 0xAA64: 2}[machine]  # IMAGE_REL_*_ADDR32NB
    shdr = struct.pack('<8sIIIIIIHHI', b'.rsrc', 0, 0, len(sec), 60, reloc_ptr, 0, nreloc, 0, 0xC0000040)
    rel = struct.pack('<IIH', 72, 0, reltype)
    sym = struct.pack('<8sIhHBB', b'.rsrc', 0, 1, 0, 3, 0)
    return hdr + shdr + sec + rel + sym + struct.pack('<I', 4)
if __name__ == '__main__':
    open('rsrc_windows_amd64.syso', 'wb').write(build(0x8664))
    open('rsrc_windows_386.syso', 'wb').write(build(0x14c))
    open('rsrc_windows_arm64.syso', 'wb').write(build(0xAA64))
    print('ok')
