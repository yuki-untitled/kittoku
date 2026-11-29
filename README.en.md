# kittoku

[日本語](README.md) | English

kittoku cuts Japanese digital TV recordings (TS / M2TS) and camcorder AVCHD footage (.MTS / .M2TS) on your PC **without re-encoding, so picture and sound quality stay exactly the same**.

I made it because other cutting tools could not open my files, produced files that would not play after cutting, or were too old to run on current operating systems.

- Every stream is kept as is, including subtitles, data broadcasting and secondary audio
- Cut points snap to video keyframes (cutting anywhere else leaves no picture until the next keyframe)
- Runs on Windows 10/11. A macOS version is in development
- The interface is available in Japanese and English (switch it under "言語 / Language")

## Sibling tool
| | What it does |
|---|---|
| **kittoku** (this repository) | Lossless cutting of AVCHD, TS and M2TS on your PC |
| **[tottoku](https://github.com/yuki-untitled/tottoku)** | A library server for your recordings, with cutting built in (planned) |

The names are Japanese wordplay: *kittoku* means "cut it now", and *tottoku* means "keep it for later". tottoku uses kittoku's core (`core/`) for cutting.

## How to use
1. Start kittoku.exe and drag a file onto the window (or click "Open File…")
2. Move between keyframes by clicking or dragging on the timeline, with the ← / → keys, or with the mouse wheel
3. Set the range with "Set Start (I)" and "Set End (O)". To cut several segments, click "Add Segment (A)" for each one
4. Choose the output format (Same as source / TS .ts / M2TS .m2ts / MTS·AVCHD .mts)
5. Click "Export" (one file per segment, or join them into one file)

**Export to MP4**: choose "MP4 (convert, smaller)" as the output format to re-encode with H.264 / H.265 / AV1 and save space (interlacing is removed automatically and the picture is shown at 16:9). H.264/H.265 video (such as AVCHD) can use "MP4 (remux, lossless)" to switch to MP4 without any quality loss. Subtitles and data broadcasting are not kept in MP4. Requires ffmpeg.

**Smart cut** (MPEG-2 TV recordings): turn on "Smart cut" to the right of the position display, then ← / → move one frame at a time and cuts become frame-accurate (Ctrl + ← / → jumps between keyframes). Only a few frames around each cut are re-encoded; everything else stays lossless. Requires ffmpeg.

**Subtitles** (Japanese TV recordings): the subtitle at the current position is shown over the preview (toggle it in the "View" menu). The "Subtitles" tab above the segment list lists and searches all subtitles; pick one to jump there. When you export to MP4, subtitles are included as a track you can turn on or off.

If it is easier to pick the parts you do not want, such as commercials, switch the segment list to "Remove". Everything except the added segments is joined into one file.

| Key | Action |
|---|---|
| ← / → | Previous / next keyframe |
| Shift + ← / → | 10 keyframes back / forward |
| Home / End | Start / end of the file |
| I / O | Set start / end |
| A | Add segment |
| Ctrl+O | Open a file |
| Ctrl+S / Ctrl+Shift+S | Save project / Save project as |

You can save your segments and settings as a project (`.ktk`) from the "File" menu. Open the project later (or drop it onto the window) to pick up where you left off, with the same source file, segments and settings. Projects are JSON, so you can read them in a text editor.

## Supported files
- Extensions: .ts .mts .m2ts .m2t .trp .tp (kittoku looks at the content and tells 188-byte TS from 192-byte M2TS/AVCHD automatically)
- Video: MPEG-2 / H.264 / HEVC
- Scrambled (encrypted) video is not supported

## Converting between output formats
- TS (188 bytes) and M2TS/MTS (192 bytes) can be converted either way. Only the packets are rewrapped, so video and audio are not degraded
- .m2ts and .mts are the same format with different extensions

## Notes
- If you cut a file from inside an AVCHD BDMV folder, the output is a standalone .MTS/.M2TS file. Playlists (.MPL) and similar files are not updated, so the result is not a disc structure that cameras or recorders can play

## Preview and ffmpeg
The download includes ffmpeg, which kittoku uses for still-image previews. Lossless cutting itself does not use ffmpeg, so cutting and exporting work even without it.

## Building from source
Requires Go 1.24 or later. There are no external dependencies.

```sh
# Windows version (can be cross-compiled from any OS)
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w" -o kittoku.exe ./cmd/kittoku
```

## Command-line tool (kittoku-cli)
kittoku-cli cuts files without the window, for batch jobs and automation. It runs on Windows, macOS and Linux.

```sh
go build -o kittoku-cli ./cmd/kittoku-cli

kittoku-cli info recording.ts
kittoku-cli cut recording.ts -o program.ts --remove --range 0:12:30-0:14:00 --range 0:27:00-0:28:30
kittoku-cli cut --project recording.ktk -o program.ts
kittoku-cli cut recording.ts -o program.ts --smart --remove --range 0:12:30.400-0:14:00.133 --join   # frame-accurate
kittoku-cli convert recording.ts -o recording.mp4 --codec h264 --quality standard   # convert to MP4
kittoku-cli captions recording.ts -o recording.srt   # export subtitles as SRT
kittoku-cli --help
```

- `--range START-END` can be repeated. Add `--remove` to treat the ranges as parts to remove
- `--json` prints results as JSON. Exit codes: 0 (success), 1 (error), 2 (invalid arguments), 130 (cancelled with Ctrl+C)

## Layout
| Path | Contents |
|---|---|
| `core/` | TS parsing and lossless cutting (shared across operating systems) |
| `i18n/` | Japanese and English text (shared by the Windows and Mac versions) |
| `cmd/kittoku/` | Windows GUI |
| `cmd/kittoku-cli/` | Command-line tool |
| `tools/mksyso.py` | Generates the Windows manifest (.syso) |
| `docs/spec/` | Specifications (in Japanese) |

## License
[MIT](LICENSE). The bundled ffmpeg is under its own license.
