# kittoku

[日本語](README.md) | English

kittoku cuts Japanese digital TV recordings (TS / M2TS) and camcorder AVCHD footage (.MTS / .M2TS) on your PC **without re-encoding, so picture and sound quality stay exactly the same**.

I made it because other cutting tools could not open my files, produced files that would not play after cutting, or were too old to run on current operating systems.

- Every stream is kept as is, including subtitles, data broadcasting and secondary audio
- Cut points snap to video keyframes (cutting anywhere else leaves no picture until the next keyframe)
- Runs on Windows 10/11 (x64 and ARM) and macOS 14 Sonoma or later (Apple Silicon and Intel)
- The interface is available in Japanese and English (on Windows, switch it under "言語 / Language"; on the Mac, in Settings)

## Sibling tool
| | What it does |
|---|---|
| **kittoku** (this repository) | Lossless cutting of AVCHD, TS and M2TS on your PC |
| **[tottoku](https://github.com/yuki-untitled/tottoku)** | A library server for your recordings, with cutting built in (planned) |

The names are Japanese wordplay: *kittoku* means "cut it now", and *tottoku* means "keep it for later". tottoku uses kittoku's core (`core/`) for cutting.

## Download
Download the file for your computer from [Releases](https://github.com/yuki-untitled/kittoku/releases). ffmpeg is included, so there is nothing else to install.

| Computer | File |
|---|---|
| Windows (most PCs) | `kittoku-<version>-windows-x64.zip` |
| Windows on ARM (Snapdragon and similar) | `kittoku-<version>-windows-arm64.zip` |
| Mac (Apple Silicon or Intel) | `kittoku-<version>-macos.dmg` |

To check that a download is intact, compare it with the value in `kittoku-<version>-SHA256SUMS.txt` on the same page.

### Windows
1. Right-click the zip, choose "Extract All", and start `kittoku.exe` in the extracted folder. No installation is needed. `kittoku.exe` also contains ffmpeg and the command-line tool (ffmpeg is written to `%LOCALAPPDATA%\kittoku` the first time it is needed). On Windows versions older than Windows 11 24H2, a black window flashes briefly at startup because kittoku.exe also works from the command line; this is harmless
2. The first time, Windows may say "Windows protected your PC", because kittoku is not signed. Click "More info", then "Run anyway" (you will not be asked again)

### Mac
1. Open the dmg and, in the window that appears, drag `kittoku.app` onto the "Applications" folder
2. The first time, macOS says the app cannot be opened or that the developer cannot be verified, because kittoku is not signed or notarized. Allow it once in one of these ways:
   - macOS 15 or later: close the message with "Done", open System Settings → Privacy & Security, find the message about "kittoku" near the bottom, click "Open Anyway", and enter your password
   - macOS 14: in Finder, right-click (or Control-click) `kittoku.app`, choose "Open", then click "Open" in the dialog
3. The command-line tool `kittoku-cli` is inside `kittoku.app` (`/Applications/kittoku.app/Contents/MacOS/kittoku-cli`; see "Command-line tool" below)

## How to use
1. Start kittoku and drag a file onto the window (or click "Open File…")
2. Go to where you want to cut: click or drag on the timeline, use the ← / → keys or the buttons below it, or turn the mouse wheel over the thumbnail strip or the timeline (on a trackpad, swipe sideways) to move between keyframes
3. Press the play button (or the space bar) to play video and sound from that position. Where you stop becomes the current position
4. Set the range with "Set Start (I)" and "Set End (O)". To cut several segments, click "Add Segment (A)" for each one (the segment list is to the left of the video)
5. Choose the output format (Same as source / TS .ts / M2TS .m2ts / MTS·AVCHD .mts / MP4) and click "Export" (one file per segment, or join them into one file)

**Export to MP4**: choose "MP4 (convert, smaller)" as the output format to re-encode with H.264 / H.265 / AV1 and save space (interlacing is removed automatically and the picture is shown at 16:9). kittoku shows the estimated size and time before it starts. H.264/H.265 video (such as AVCHD) can use "MP4 (remux, lossless)" to switch to MP4 without any quality loss. Subtitles are kept as a track you can turn on or off. Data broadcasting is not kept in MP4.

**Smart cut** (MPEG-2 TV recordings, and H.264 such as AVCHD): turn on "Smart cut" to the right of the position display, then ← / → move one frame at a time and cuts become frame-accurate (Ctrl + ← / → on Windows, ⌘ + ← / → on the Mac jumps between keyframes). Only a few frames around each cut are re-encoded; everything else stays lossless.

**Subtitles** (Japanese TV recordings): the subtitle at the current position is shown over the preview, looking the same as on a TV (toggle it in the "View" menu). The subtitle panel to the right of the video lists and searches all subtitles; pick one to jump there.

If it is easier to pick the parts you do not want, such as commercials, switch the segment list to "Remove". Everything except the added segments is joined into one file.

| Key | Action |
|---|---|
| ← / → | Previous / next keyframe |
| Shift + ← / → | 10 keyframes back / forward |
| Home / End (fn + ← / → on the Mac) | Start / end of the file |
| Space | Play / stop |
| ↑ / ↓ | Previous / next subtitle |
| I / O | Set start / end |
| A | Add segment |
| Delete (delete on the Mac) | Remove the selected segment |
| Ctrl+O / Ctrl+Shift+O (⌘ on the Mac) | Open a file / Open project |
| Ctrl+S / Ctrl+Shift+S (⌘ on the Mac) | Save project / Save project as |
| Ctrl+E (⌘E on the Mac) | Export |
| Ctrl+F (⌘F on the Mac) | Find subtitle (Esc to leave) |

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
The download includes ffmpeg (inside `kittoku.exe` on Windows and inside `kittoku.app` on the Mac), which kittoku uses for previews, thumbnails, playback, smart cut and MP4 export. Lossless cutting itself does not use ffmpeg, so cutting and exporting work even without it.

## Building from source
Requires Go 1.24 or later. There are no external Go dependencies.

```sh
# Windows version (can be cross-compiled from any OS)
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o kittoku.exe ./windows   # tools/package.sh embeds ffmpeg

# Mac version (requires macOS and Xcode; creates mac/build/kittoku.app)
mac/build.sh

# Command-line tool (macOS / Linux)
go build -o kittoku-cli ./cmd/kittoku-cli

# Release packages (downloads and bundles ffmpeg; written to dist/)
tools/package.sh 0.1.0 windows-amd64   # also windows-arm64 / macos
```

## Command-line tool (kittoku-cli)
kittoku-cli cuts files without the window, for batch jobs and automation. It runs on Windows, macOS and Linux.

- **Windows**: run `kittoku.exe` with a command (for example `kittoku.exe info recording.ts`). Read `kittoku-cli` in the examples below as `kittoku.exe`
- **Mac**: `/Applications/kittoku.app/Contents/MacOS/kittoku-cli`. Create a link such as `ln -s /Applications/kittoku.app/Contents/MacOS/kittoku-cli /usr/local/bin/kittoku-cli` to run it as `kittoku-cli`
- **Linux**: build it from source (install ffmpeg separately)

```sh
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
| `core/` | TS parsing and lossless cutting (shared across operating systems), plus the TS building blocks used by the packages below |
| `core/captions/` | Japanese TV subtitle (ARIB STD-B24) decoding and layout, SRT |
| `core/smartcut/` | Smart cut (frame-accurate cutting of MPEG-2 and H.264) |
| `core/convert/` | MP4 remux and conversion |
| `core/project/` | Project files (.ktk) |
| `internal/editor/` | Editing state (shared by the Windows and Mac versions) |
| `internal/testts/`, `internal/sampletest/` | Synthesized test TS files and the harness for tests with real recordings |
| `i18n/` | Japanese and English text (shared by the Windows and Mac versions) |
| `windows/` | Windows version (Win32 GUI, also includes the command-line tool and ffmpeg) |
| `mac/` | Mac GUI (SwiftUI; `Sources/Kittoku/` is split into `App/`, `Model/` and `Views/`; `mac/bridge/` connects it to the Go core) |
| `cmd/kittoku-cli/`, `internal/cli/` | Command-line tool (built into `kittoku.exe` on Windows) |
| `assets/icon/` | App icon (drawn by `icon.swift`, converted for each OS by `tools/mkicons.sh`) |
| `tools/` | Release packaging (`package.sh`; the Mac dmg window is in `dmg/`), fetching the bundled ffmpeg (`fetch-ffmpeg.sh`, `ffmpeg.json`), and the Windows resources (manifest and icon, `mksyso.py`) |
| `docs/spec/` | Specifications (in Japanese) |

## License
kittoku is under the [MIT License](LICENSE). The bundled ffmpeg is a separate program under the GNU GPL version 3. Where to get the ffmpeg source, how it was built, and the license of libaribcaption (used for subtitle decoding) are in [THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES).
