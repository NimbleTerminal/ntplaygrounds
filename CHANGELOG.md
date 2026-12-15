# Changelog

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
