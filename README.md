# ntplaygrounds

Standalone cross-library demos and experiments built on the [NimbleTerminal](https://github.com/NimbleTerminal) platform (`nt3d`, `ntactor`, `ntmaps`, `ntpicture`, `ntcanvas`).

## Demos

| Demo | Description | Libraries |
| :--- | :--- | :--- |
| [`citysim`](./citysim) | 3D neighborhood simulation (Flatiron, NYC) with stationary street vendors, Utility AI pedestrians (sidewalk/crosswalk vs. jaywalk routing), cars, lane-splitting motorcycles, and 1st/3rd-person Actor POV cameras. | `ntactor`, `nt3d`, `ntmaps` (OSM data), `ntpicture` |

## Quickstart

```sh
cd citysim
go run .
```

## License

Code in this repository is released under the [MIT License](./LICENSE) — Copyright (c) 2026 Neomantra Corp.

Bundled OpenStreetMap neighborhood data in [`citysim/neighborhood.json`](./citysim/neighborhood.json) is © OpenStreetMap contributors, available under the [Open Database License (ODbL)](https://www.openstreetmap.org/copyright).
