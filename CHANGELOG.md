# Changelog

## v0.1.0 — 2027-01-02

### Added

- Try doublespeak, a new terminal playground for speech. In Telephone, type or say a sentence and watch it drift as it is spoken and transcribed again and again, with a word error rate for each round. In Parrot, talk and it repeats what it heard in another voice; with headphones and `--headphones`, talk over it to cut it off. It runs on macOS and Linux with on-device engines (Apple, sherpa-onnx) or cloud ones, and `doublespeak --telephone` runs headless as an end-to-end check. It shows latency as it goes: how fast each round was spoken and transcribed, medians per engine at the end of a run, and how quickly Parrot answered and was heard.

### Changed

- Citysim now uses nt3d v0.17.0, ntmaps v0.10.0, ntactor v0.5.0, ntpicture v0.4.0, booba v0.17.1, and Bubble Tea v2.5.0.

### Fixed

- Citysim no longer freezes the browser tab on machines that take longer than 50 ms to draw a frame.

## v0.0.1 — 2026-12-15

### Added

- Explore a 3D simulation of Manhattan’s Flatiron neighborhood in the terminal or [in your browser](https://nimbleterminal.github.io/ntplaygrounds/?demo=citysim). Press `v` to cycle through orbit, chase, and first-person views.
- Load OpenStreetMap data by place name with `-osm -place "Union Square, NYC"`, or run `task sample-midtown` to download a larger Manhattan map. Citysim also reads compressed `.json.gz` maps.
- Press `g` to cycle through automatic, color-coded, and disabled levels of detail. The status line shows how much of the scene is drawn.

### Changed

- Citysim now uses spatial zones, shared geometry, and three levels of detail to reduce rendering work on large maps.
- Local builds require Go 1.27 or later. Native and WebAssembly builds now use the same published dependencies, including nt3d v0.15.0, booba v0.14.0, and Bubble Tea v2.3.0. The separate WebAssembly workspace and Bubble Tea fork are no longer needed.

### Fixed

- Corrected horizontal orbit controls for keyboard and mouse. Dragging right now pulls the scene to the right.
- The chase camera moves closer to the selected actor when a building blocks the view.
