#!/usr/bin/env python3
"""Windows用のリソース（マニフェストとアプリアイコン）を COFF .syso として生成する。go build が自動で exe に埋め込む。
consoleAllocationPolicy=detached: kittoku.exe は CLI のためにコンソールのアプリとして作るが、Windows 11 24H2 以降では、
エクスプローラーから起動したときにコンソールの窓を作らない（それより前の Windows では、起動してすぐ閉じる）。
使い方: cd windows && python3 ../tools/mksyso.py
アイコンは assets/icon/kittoku.ico（tools/mkicons.sh で作る）。アイコンのリソース番号は 1（LoadIcon で使う）。
仕様: docs/spec/release.md#アプリアイコン"""
import os, struct, sys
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
    <consoleAllocationPolicy xmlns="http://schemas.microsoft.com/SMI/2024/WindowsSettings">detached</consoleAllocationPolicy>
  </windowsSettings></application>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges>
    <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
  </requestedPrivileges></security></trustInfo>
</assembly>
'''
RT_ICON, RT_GROUP_ICON, RT_MANIFEST = 3, 14, 24
LANG = 0x409


def icon_resources(path):
    """.ico を、RT_ICON（1 つの大きさごと）と RT_GROUP_ICON（その一覧）に分ける。"""
    d = open(path, 'rb').read()
    _, typ, n = struct.unpack_from('<HHH', d, 0)
    assert typ == 1, 'not an icon file'
    icons, group = [], struct.pack('<HHH', 0, 1, n)
    for i in range(n):
        w, h, cc, r, planes, bits, size, off = struct.unpack_from('<BBBBHHII', d, 6 + 16 * i)
        icons.append((i + 1, d[off:off + size]))
        group += struct.pack('<BBBBHHIH', w, h, cc, r, planes, bits, size, i + 1)
    return icons, group


def build(machine, resources):
    """resources: {型: [(番号, データ), ...]} から .rsrc セクションを作る（型・番号は昇順に並べる）。"""
    types = sorted(resources)
    # 1. ディレクトリ（ルート → 型ごと → 番号ごとの言語）の大きさを数えて、置く場所を決める
    def dir_size(k): return 16 + 8 * k
    pos = dir_size(len(types))
    name_dirs = {}
    for t in types:
        name_dirs[t] = pos
        pos += dir_size(len(resources[t]))
    lang_dirs = {}
    for t in types:
        for ident, _ in resources[t]:
            lang_dirs[(t, ident)] = pos
            pos += dir_size(1)
    entries = {}
    for t in types:
        for ident, _ in resources[t]:
            entries[(t, ident)] = pos
            pos += 16
    datas = {}
    for t in types:
        for ident, data in resources[t]:
            pos += (-pos) % 8
            datas[(t, ident)] = pos
            pos += len(data)
    # 2. 書く
    sec = bytearray(pos + (-pos) % 4)
    def rdir(at, ents):
        struct.pack_into('<IIHHHH', sec, at, 0, 0, 0, 0, 0, len(ents))
        for i, (ident, off) in enumerate(ents):
            struct.pack_into('<II', sec, at + 16 + 8 * i, ident, off)
    rdir(0, [(t, name_dirs[t] | 0x80000000) for t in types])
    relocs = []
    for t in types:
        rdir(name_dirs[t], [(ident, lang_dirs[(t, ident)] | 0x80000000) for ident, _ in resources[t]])
        for ident, data in resources[t]:
            rdir(lang_dirs[(t, ident)], [(LANG, entries[(t, ident)])])
            e = entries[(t, ident)]
            struct.pack_into('<IIII', sec, e, datas[(t, ident)], len(data), 0, 0)  # OffsetToData は再配置で RVA 化
            relocs.append(e)
            sec[datas[(t, ident)]:datas[(t, ident)] + len(data)] = data
    sec = bytes(sec)
    reloc_ptr = 20 + 40 + len(sec)
    sym_ptr = reloc_ptr + 10 * len(relocs)
    hdr = struct.pack('<HHIIIHH', machine, 1, 0, sym_ptr, 1, 0, 0)
    reltype = {0x8664: 3, 0x14c: 7, 0xAA64: 2}[machine]  # IMAGE_REL_*_ADDR32NB
    shdr = struct.pack('<8sIIIIIIHHI', b'.rsrc', 0, 0, len(sec), 60, reloc_ptr, 0, len(relocs), 0, 0xC0000040)
    rel = b''.join(struct.pack('<IIH', off, 0, reltype) for off in relocs)
    sym = struct.pack('<8sIhHBB', b'.rsrc', 0, 1, 0, 3, 0)
    return hdr + shdr + sec + rel + sym + struct.pack('<I', 4)


if __name__ == '__main__':
    root = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..')
    icons, group = icon_resources(os.path.join(root, 'assets', 'icon', 'kittoku.ico'))
    res = {RT_ICON: icons, RT_GROUP_ICON: [(1, group)], RT_MANIFEST: [(1, MANIFEST)]}
    open('rsrc_windows_amd64.syso', 'wb').write(build(0x8664, res))
    open('rsrc_windows_386.syso', 'wb').write(build(0x14c, res))
    open('rsrc_windows_arm64.syso', 'wb').write(build(0xAA64, res))
    print('ok')
