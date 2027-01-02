# ntplaygrounds

<p>
    <a href="https://github.com/NimbleTerminal/ntplaygrounds/actions/workflows/ci.yml"><img src="https://github.com/NimbleTerminal/ntplaygrounds/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
    <a href="https://github.com/NimbleTerminal/ntplaygrounds/blob/main/LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License: MIT"></a>
</p>

Standalone cross-library demos and interactive playgrounds built on the [NimbleTerminal](https://github.com/NimbleTerminal) platform (`nt3d`, `ntactor`, `ntmaps`, `ntspeech`, `ntaudio`, `ntpicture`, `ntcanvas`, `booba`).

[**Try out the live WASM playgrounds in your browser.**](https://nimbleterminal.github.io/ntplaygrounds)

See the [changelog](CHANGELOG.md) for release notes.

## Playgrounds

| Playground | Description | Libraries |
| :--- | :--- | :--- |
| [`citysim`](./citysim) ([Live WASM](https://nimbleterminal.github.io/ntplaygrounds/?demo=citysim)) | 3D neighborhood simulation (Flatiron, NYC) with stationary street vendors, Utility AI pedestrians (sidewalk/crosswalk vs. jaywalk routing), cars, lane-splitting motorcycles, and 1st/3rd-person Actor POV cameras. | `ntactor`, `nt3d`, `ntmaps` (OSM data), `ntpicture`, `booba` |
| [`doublespeak`](./doublespeak) (native only) | Speech round trips with no language model: Telephone passes a sentence through repeated speaking and transcribing and shows how it drifts; Parrot says back what it heard you say. | `ntspeech`, `ntaudio`, `booba` |

## Quickstart

Local builds require Go 1.27 or later.

```sh
cd citysim
go run .
```

Or run `doublespeak` natively (see [`doublespeak/README.md`](./doublespeak/README.md) for on-device Apple / `sherpa-onnx` and cloud engine options):

```sh
NTSPEECH_MODELS_DIR=/path/to/sherpa-models task run-doublespeak
task build-doublespeak-apple && bin/doublespeak    # macOS: Apple speech as well
```

Or build and serve the interactive browser WASM gallery locally:

```sh
task serve-wasm-site
# Open http://localhost:8000/web/
```

To sample and compact a new OpenStreetMap neighborhood extract into [`citysim/neighborhood.json`](./citysim/neighborhood.json):

```sh
task sample-osm
# or customize center coordinates and half-extent radius (in meters):
go -C citysim run . -fetch-osm neighborhood.json -lat 40.7415 -lon -73.9892 -radius 280
```

## License

Code in this repository is released under the [MIT License](./LICENSE) — Copyright (c) 2026 Neomantra Corp.

Bundled OpenStreetMap neighborhood data in [`citysim/neighborhood.json`](./citysim/neighborhood.json) is © OpenStreetMap contributors, available under the [Open Database License (ODbL)](https://www.openstreetmap.org/copyright).
