# citysim — 3D City Actor & Traffic Simulation

`citysim` populates an OpenStreetMap neighborhood block (Flatiron District, Manhattan) with autonomous [`ntactor`](https://github.com/NimbleTerminal/ntactor) agents rendered in a cel-shaded [`nt3d`](https://github.com/NimbleTerminal/nt3d) scene:

- **Stationary Vendors (`vendor`):** Street-corner and plaza carts that attract and serve nearby pedestrians.
- **Pedestrians (`pedestrian`):** Driven by `ntactor.UtilitySelector` weighing strolling, visiting vendors (based on rising craving and distance), and street events. Normal pedestrians route along sidewalks and crosswalks (`CarefulGrid`), while high-urgency pedestrians cut across streets (`UrgentGrid` jaywalking) after checking for oncoming traffic at the curb.
- **Cars (`car`) & Motorcycles (`motorcycle`):** Route along a directed `ntactor.WaypointGraph` built from OSM driveable ways (respecting `oneway` tags), offset into right-hand lanes. Cars queue in traffic and yield to crossing pedestrians; motorcycles weave/lane-split around slower cars using `ntactor.SteerAvoidActors`.
- **Interactive Camera & Actor POV:** Switch between overhead **City Orbit**, **3rd-Person GTA Chase Cam**, and **1st-Person Street-Level POV** from any actor.

## Run

```sh
go run .
```

### Flags

- `-seed <uint>`: Deterministic simulation seed (default `42`)
- `-map <file.json[.gz]>`: Optional path to an OpenStreetMap JSON / `.json.gz` file (defaults to embedded `neighborhood.json`)
- `-osm`: Load a live neighborhood from NTCloud (`/v1/geo/neighborhood`) or Overpass instead of the embedded map
- `-place "<query>"`: Forward-geocode a place name via NTCloud (`geocode.NTCloud`) and load its live neighborhood (or center `-fetch-osm`)
- `-geo-url <url>`: NTCloud geo service root ending in `/v1/geo` (defaults to `$NTMAPS_GEO_URL` or `https://geo.nimbleterminal.com/v1/geo`; honors optional `$NTCLOUD_TOKEN`)
- `-radius <meters>`: Optional city crop or live sample half-extent in meters (`0` uses full map bounds or `280m` live default)
- `-fetch-osm <file.json[.gz]>`: Fetch & compact OpenStreetMap JSON via `ntmaps/city` and exit
- `-overpass`: Use Overpass QL instead of the NTCloud `/neighborhood` route (auto-enabled when bounds exceed 1.5 km)
- `-lat <deg>` / `-lon <deg>`: Center coordinates for `-osm` or `-fetch-osm` when using `-radius`
- `-south <deg>` / `-west <deg>` / `-north <deg>` / `-east <deg>`: Explicit WGS84 bounding box for `-osm` or `-fetch-osm`
- `-cam <orbit|chase|pov>`: Initial camera mode
- `-lod <on|tint|off>`: Initial spatial-zone LOD mode (`nt3d.Scene.SetLOD`)
- `-role <pedestrian|car|motorcycle|vendor>`: Initial tracked actor role
- `-renderer <gpu|software>`: Rendering backend
- `-snapshot <file.png>`: Render a `1280x720` PNG after `-steps` ticks and exit
- `-headless`: Run `-steps` ticks headlessly and print simulation + `nt3d.FrameStats` telemetry

### Live Neighborhoods & Sampling Districts

Jump directly into any real-world neighborhood via NTCloud geocoding + `/v1/geo/neighborhood`:

```sh
go run . -place "Union Square, NYC"
go run . -osm -lat 40.7308 -lon -73.9973 -radius 320
```

Or save a compacted neighborhood/district extract offline via `ntmaps/city` (cached NTCloud `/neighborhood` up to 750m radius, or Overpass QL for multi-kilometer districts):

```sh
go run . -fetch-osm neighborhood.json -place "Flatiron Building, NYC" -radius 280
go run . -fetch-osm midtown.json.gz -overpass -south 40.7350 -west -74.0000 -north 40.7650 -east -73.9700
go run . -map midtown.json.gz
```

### Controls

- `v`: Cycle camera mode (`CITY ORBIT` -> `3RD-PERSON CHASE` -> `1ST-PERSON POV`)
- `[` / `]` or Left-click actor: Cycle / select tracked actor
- `1` / `2` / `3` / `4` / `5`: Select next `Pedestrian` / `Car` / `Motorcycle` / `Vendor` / `All`
- Arrows / `hjkl`: Look around (head-look offset in POV/Chase, orbit in Orbit mode)
- `0`: Reset to default City Orbit camera
- Left-click ground / `b`: Drop a Street Event Beacon
- `e`: Spawn a new stationary Vendor Stall
- `p`: Toggle A* path line overlay
- `t`: Toggle cel-shaded Toon style & outlines
- `g`: Cycle spatial-zone LOD mode (`LOD-ON` -> `LOD-TINT` emerald/amber/coral debug -> `LOD-OFF`)
- `m`: Cycle renderer (`WebGPU` / `Software` / `Wireframe`)
- `space`: Pause / resume (`n` to single-step)
- `q` / `ctrl+c`: Quit

## Data Attribution

`neighborhood.json` is an extract of OpenStreetMap data near Flatiron, Manhattan.
Data © OpenStreetMap contributors, available under the [Open Database License (ODbL)](https://www.openstreetmap.org/copyright).
