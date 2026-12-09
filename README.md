<p align="center">
  <img src="build/appicon.png" width="160" alt="MoLow logo">
</p>

<h1 align="center">MoLow</h1>

## Contents

- [What is this?](#what-is-this)
- [Project state](#project-state)
- [Screenshots](#screenshots)
- [Codec and container support](#codec-and-container-support)
- [Downloads](#downloads)
- [Developing](#developing)
- [Stack](#stack)
- [Acknowledgements](#acknowledgements)
- [License](#license)

## What is this?

MoLow is a feature-rich yet lightweight music player, with support for multiple providers such as Navidrome, YouTube Music, and local files.

MoLow is cross-platform, but currently only focuses on Windows and Linux support.


## Features
- **Multi Library**: You can create multiple libraries for your collection, and each library can also use a remote provider. Libraries can automatically group albums, artists, and playlists.
- **Multi Provider**: Built-in support for Navidrome/Subsonic, YouTube Music, and local folders.
- **Automatic Lyrics**: MoLow can fetch lyrics from multiple providers; they can be word/syllable-synced or line-synced.
- **Video Playback**: MoLow can directly play the video stream from a track like YTM.
- **Semi-keyboard driven**: Shortcuts and arrow keys are functional, but not consistently implemented across all fields.
- **Secure credentials store**: Definitely not a shiny feature, but MoLow encrypts your remote credentials with AES-256-GCM for your own good.
- **Alternative Native UI**: Currently only available on Windows, MoLow has a simple native UI that is much lighter with fewer features. This fits if you want to use your resources for something else.
- **DSP & Effects**: MoLow has extensive support for effects. DSP, Compressor, Limiter, etc. are built in. You can create your own effects with Lua, though it is not currently documented.


## Project state

MoLow is at its earliest stage of development.
Currently on a pre-0.x version, so breaking changes per 0.x version bump are expected.
Please read CHANGELOG.md if you are concerned.

We plan to release 1.0 when the project is stable.

## Screenshots

<p align="center">
  <img src=".github/assets/screenshot-1.webp" width="880" alt="Now playing view with cover art, controls, word-synced lyrics, and the full visualizer">
</p>

<p align="center">
  <img src=".github/assets/screenshot-2.webp" width="880" alt="Now playing view with translated synced lyrics, visualizer, and the queue panel">
</p>

<p align="center">
  <img src=".github/assets/screenshot-3.webp" width="880" alt="Playlist view with sidebar, right-side queue drawer, and the bottom player bar">
</p>

## Codec and container support

| Name | Support | Note |
| --- | :---: | --- |
| MP3 | Yes | MPEG-1/2/2.5 Layer III |
| FLAC | Yes | Lossless, 16 and 24-bit |
| WAV | Yes | Integer PCM 8/16/24/32-bit and IEEE float 32/64-bit |
| Opus (`.opus`, `.ogg`) | Yes | Pure Go; the optional `libopusfile` path seeks faster |
| AAC (`.aac`) | Yes | AAC-LC in ADTS |
| M4A / MP4 | Yes | AAC-LC only |
| Ogg Vorbis | No | Only Ogg Opus is read |
| ALAC | No | Not implemented |
| WebM / Matroska | Yes | Opus audio only |
| AIFF | No | Not implemented |
| WMA | No | Not implemented |
| APE | No | Not implemented |
| DSD (`.dsf`, `.dff`) | No | Not implemented |

Special thanks to [tphakala](https://github.com/tphakala) for providing most of
the codec implementations in pure Go.

Every format is normalized to 48 kHz stereo float32 before it reaches the audio
device, so one output stream serves every track.

## Downloads

You can download nightly builds from the [release page](https://github.com/dlcuy22/molow/releases); for Windows, there is no standalone installer yet. Keep in mind that nightly = unstable.


## Developing

First, make sure the [Wails 3 tooling](https://v3.wails.io/quick-start/installation/)
is installed on your system, and then install [Bun](https://bun.com/docs/installation).

If you are not familiar with Wails 3, I strongly suggest reading its
[beginner tutorial](https://v3.wails.io/tutorials/03-notes-vanilla/) to
understand the basics.

If you don't have time to read any of those, follow these steps:

1. **Install Go:** Download and install from [go.dev/dl](https://go.dev/dl/), or install it through your package manager on Linux.

2. **Install Bun:**

   On Linux / macOS:

   ```sh
   curl -fsSL https://bun.sh/install | bash
   ```

   On Windows (PowerShell):

   ```powershell
   irm bun.sh/install.ps1|iex
   ```

3. **Install the Wails 3 tooling:**

   On Linux, install the required system packages from your package manager first: `gcc`, `pkg-config`, `gtk4-devel`, `webkitgtk6.0-devel`.

   Then install the CLI, run setup, and verify your installation:

   ```sh
   go install github.com/wailsapp/wails/v3/cmd/wails3@latest
   wails3 setup
   wails3 doctor
   ```

Done.

## Stack

- **Backend:** Go with Wails framework
- **Scripting language:** Lua
- **Frontend & Tooling:** TypeScript + Tailwind CSS + Svelte 5 + Vite + Bun

## Acknowledgements

- [ytm-rs](https://github.com/grapedjuice/ytm-rs) (GPL-3.0-only): the animated album-art backdrop shader in `frontend/src/lib/backdrop-gl.ts`, its WebGL2 player host in `frontend/src/lib/components/PlayerBackdrop.svelte`, and the 64x64 blurred cover pipeline in `internal/artwork/backdrop.go` are ported from ytm-rs.
- [Better Lyrics](https://github.com/better-lyrics) (MIT): creators of Kawarp, the animated backdrop effect that ytm-rs's shader is based on.
- [tphakala](https://github.com/tphakala): pure Go audio codec implementations.

## License

Copyright (C) 2026 Asrian Putra.

MoLow is released under the [GNU General Public License v3.0](LICENSE) (`GPL-3.0-only`).

Third-party licenses and notices, including ytm-rs (GPL-3.0-only), Kawarp from Better Lyrics (MIT), `go-aac` (LGPL-2.1-or-later), and `ebitengine/oto` (Apache-2.0), are listed in [NOTICE](NOTICE). 

## ~~~
Now, what does "Made with ❤️" mean?

It means we, or at least [me](https://github.com/Dlcuy22), the core maintainer, use feelings while building it,
though I can't promise any mind-blowing features, perfect code, or a perfect UI.
