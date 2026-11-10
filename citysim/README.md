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
- `-radius <meters>`: Neighborhood half-extent in meters (default `115`)
- `-cam <orbit|chase|pov>`: Initial camera mode
- `-role <pedestrian|car|motorcycle|vendor>`: Initial tracked actor role
- `-renderer <gpu|software>`: Rendering backend
- `-snapshot <file.png>`: Render a `1280x720` PNG after `-steps` ticks and exit
- `-headless`: Run `-steps` ticks headlessly and print simulation telemetry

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
- `m`: Cycle renderer (`WebGPU` / `Software` / `Wireframe`)
- `space`: Pause / resume (`n` to single-step)
- `q` / `ctrl+c`: Quit

## Data Attribution

`neighborhood.json` is an extract of OpenStreetMap data near Flatiron, Manhattan.
Data © OpenStreetMap contributors, available under the [Open Database License (ODbL)](https://www.openstreetmap.org/copyright).
