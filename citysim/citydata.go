// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"image/color"
	"io"
	"math"
	"strconv"
	"strings"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
	"nimbleterminal.dev/ntactor"
)

//go:embed neighborhood.json
var bundledNeighborhoodJSON []byte

const earthRadius = 6378137.0

// Coordinate represents a geographic latitude/longitude in degrees.
type Coordinate struct {
	Lat, Lon float64
}

func (c Coordinate) Valid() bool {
	return !math.IsNaN(c.Lat) && !math.IsInf(c.Lat, 0) &&
		!math.IsNaN(c.Lon) && !math.IsInf(c.Lon, 0) &&
		math.Abs(c.Lat) <= 85 && math.Abs(c.Lon) <= 180
}

// Bounds represents a geographic bounding box.
type Bounds struct {
	South, West, North, East float64
}

func (b Bounds) Center() Coordinate {
	return Coordinate{
		Lat: (b.South + b.North) / 2,
		Lon: (b.West + b.East) / 2,
	}
}

// DefaultBounds returns the geographic bounds of the bundled Flatiron OSM extract.
func DefaultBounds() Bounds {
	return Bounds{
		South: 40.7400,
		West:  -73.9910,
		North: 40.7430,
		East:  -73.9870,
	}
}

// Projection projects geographic coordinates into local East (+X) / North (+Y) meters.
type Projection struct {
	Origin Coordinate
}

func (p Projection) Project(c Coordinate) (x, y float64) {
	scale := math.Cos(p.Origin.Lat * math.Pi / 180)
	x = earthRadius * (c.Lon - p.Origin.Lon) * math.Pi / 180 * scale
	merc := func(lat float64) float64 {
		return math.Log(math.Tan(math.Pi/4 + lat*math.Pi/360))
	}
	y = earthRadius * (merc(c.Lat) - merc(p.Origin.Lat)) * scale
	return x, y
}

// BuildingVolume holds both the 2D footprint ring (in local meters) and extruded 3D geometry.
type BuildingVolume struct {
	ID        string
	Name      string
	Footprint []ntactor.Vec3
	BaseZ     float64
	TopZ      float64
	Geometry  nt3d.Geometry
}

// RoadWay represents a driveable street way in local meter coordinates.
type RoadWay struct {
	ID      string
	Name    string
	Highway string
	OneWay  bool
	Width   float64
	NodeIDs []int64
	Points  []ntactor.Vec3
}

// PathSegment represents a 2D line segment in local meter coordinates.
type PathSegment struct {
	A, B  ntactor.Vec3
	Width float64
}

// CityMap contains the compiled 3D geometry and topological layers of a neighborhood block.
type CityMap struct {
	Name        string
	Attribution string
	HalfExtent  float64
	Min, Max    ntactor.Vec3
	Buildings   []BuildingVolume
	RoadWays    []RoadWay
	RoadSegs    []PathSegment
	Sidewalks   []PathSegment
	Crosswalks  []PathSegment
	VendorSpots []ntactor.Vec3
	Landmarks   []ntactor.Vec3
}

type osmElement struct {
	Type    string            `json:"type"`
	ID      int64             `json:"id"`
	Lat     float64           `json:"lat"`
	Lon     float64           `json:"lon"`
	Nodes   []int64           `json:"nodes"`
	Tags    map[string]string `json:"tags"`
	Members []struct {
		Type string `json:"type"`
		Ref  int64  `json:"ref"`
	} `json:"members"`
}

// LoadBundledCity compiles the embedded Flatiron neighborhood cropped to halfExtent meters
// around the center (e.g., 115m for a dense 230m x 230m town block).
func LoadBundledCity(halfExtent float64) (*CityMap, error) {
	if halfExtent <= 20 {
		halfExtent = 115.0
	}
	return DecodeCity(bytes.NewReader(bundledNeighborhoodJSON), DefaultBounds(), halfExtent)
}

// DecodeCity parses OSM JSON and builds buildings, driveable roads, sidewalks, and crosswalks.
func DecodeCity(r io.Reader, bounds Bounds, halfExtent float64) (*CityMap, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Elements []osmElement `json:"elements"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("citysim: decode OSM JSON: %w", err)
	}

	proj := Projection{Origin: bounds.Center()}
	west, south := proj.Project(Coordinate{Lat: bounds.South, Lon: bounds.West})
	east, north := proj.Project(Coordinate{Lat: bounds.North, Lon: bounds.East})
	if halfExtent > 0 {
		west = math.Max(west, -halfExtent)
		east = math.Min(east, halfExtent)
		south = math.Max(south, -halfExtent)
		north = math.Min(north, halfExtent)
	}

	cm := &CityMap{
		Name:        "Flatiron District, NYC",
		Attribution: "© OpenStreetMap contributors (ODbL)",
		HalfExtent:  math.Max((east-west)/2, (north-south)/2),
		Min:         ntactor.Vec3{X: west, Y: south, Z: 0},
		Max:         ntactor.Vec3{X: east, Y: north, Z: 0},
	}

	nodes := make(map[int64]ntactor.Vec3, len(doc.Elements))
	excludedWays := make(map[int64]bool)
	for _, e := range doc.Elements {
		switch e.Type {
		case "node":
			c := Coordinate{Lat: e.Lat, Lon: e.Lon}
			if c.Valid() {
				x, y := proj.Project(c)
				nodes[e.ID] = ntactor.Vec3{X: x, Y: y, Z: 0}
			}
		case "relation":
			if isBuildingTag(e.Tags["building"]) || isBuildingTag(e.Tags["building:part"]) {
				for _, m := range e.Members {
					if m.Type == "way" {
						excludedWays[m.Ref] = true
					}
				}
			}
		}
	}

	type rawBuilding struct {
		id   string
		name string
		tags map[string]string
		part bool
		ring []ntactor.Vec3
	}
	var rawBuildings []rawBuilding

	for _, e := range doc.Elements {
		if e.Type != "way" || len(e.Nodes) < 2 {
			continue
		}
		pts := make([]ntactor.Vec3, 0, len(e.Nodes))
		ids := make([]int64, 0, len(e.Nodes))
		valid := true
		for _, nid := range e.Nodes {
			p, ok := nodes[nid]
			if !ok {
				valid = false
				break
			}
			pts = append(pts, p)
			ids = append(ids, nid)
		}
		if !valid {
			continue
		}

		part := isBuildingTag(e.Tags["building:part"])
		building := isBuildingTag(e.Tags["building"]) || part
		if building {
			if excludedWays[e.ID] || len(pts) < 4 || ids[0] != ids[len(ids)-1] {
				continue
			}
			ring, ok := cleanFootprint(pts)
			if !ok || !ringTouchesBox(ring, west, south, east, north) {
				continue
			}
			rawBuildings = append(rawBuildings, rawBuilding{
				id:   "way/" + strconv.FormatInt(e.ID, 10),
				name: e.Tags["name"],
				tags: e.Tags,
				part: part,
				ring: ring,
			})
			continue
		}

		hw := e.Tags["highway"]
		if hw == "" {
			continue
		}

		switch {
		case isDriveableHighway(hw):
			w := roadWidthForHighway(hw)
			oneWay := isOneWayTag(e.Tags["oneway"])
			// Split into clipped sub-runs strictly inside the bounding box while preserving node IDs.
			var curPts []ntactor.Vec3
			var curIDs []int64
			for i, p := range pts {
				inBox := p.X >= west+4 && p.X <= east-4 && p.Y >= south+4 && p.Y <= north-4
				if inBox {
					curPts = append(curPts, p)
					curIDs = append(curIDs, ids[i])
				} else {
					if len(curPts) >= 2 {
						cm.RoadWays = append(cm.RoadWays, RoadWay{
							ID:      fmt.Sprintf("way/%d", e.ID),
							Name:    e.Tags["name"],
							Highway: hw,
							OneWay:  oneWay,
							Width:   w,
							NodeIDs: curIDs,
							Points:  curPts,
						})
					}
					curPts = nil
					curIDs = nil
				}
			}
			if len(curPts) >= 2 {
				cm.RoadWays = append(cm.RoadWays, RoadWay{
					ID:      fmt.Sprintf("way/%d", e.ID),
					Name:    e.Tags["name"],
					Highway: hw,
					OneWay:  oneWay,
					Width:   w,
					NodeIDs: curIDs,
					Points:  curPts,
				})
			}
			for i := 1; i < len(pts); i++ {
				if a, b, ok := clipSegment(pts[i-1], pts[i], west, south, east, north); ok {
					cm.RoadSegs = append(cm.RoadSegs, PathSegment{A: a, B: b, Width: w})
				}
			}

		case hw == "footway" && e.Tags["footway"] == "crossing":
			for i := 1; i < len(pts); i++ {
				if a, b, ok := clipSegment(pts[i-1], pts[i], west, south, east, north); ok {
					cm.Crosswalks = append(cm.Crosswalks, PathSegment{A: a, B: b, Width: 3.0})
				}
			}

		case hw == "footway" || hw == "pedestrian" || hw == "living_street":
			swWidth := 2.6
			if hw == "pedestrian" {
				swWidth = 4.2
			}
			for i := 1; i < len(pts); i++ {
				if a, b, ok := clipSegment(pts[i-1], pts[i], west, south, east, north); ok {
					cm.Sidewalks = append(cm.Sidewalks, PathSegment{A: a, B: b, Width: swWidth})
				}
			}
		}
	}

	// Build 3D extruded building volumes, superseding outer shells that contain building:parts.
	for i, rb := range rawBuildings {
		if !rb.part {
			superseded := false
			for j, other := range rawBuildings {
				if i == j || !other.part {
					continue
				}
				allIn := true
				for _, p := range other.ring {
					if !PolygonContains(rb.ring, p) {
						allIn = false
						break
					}
				}
				if allIn {
					superseded = true
					break
				}
			}
			if superseded {
				continue
			}
		}
		indices, ok := triangulateRing(rb.ring)
		if !ok {
			continue
		}
		baseZ, topZ := resolveBuildingHeight(rb.tags)
		geo := extrudeBuildingGeometry(rb.ring, indices, baseZ, topZ)
		if topZ > cm.Max.Z {
			cm.Max.Z = topZ
		}
		cm.Buildings = append(cm.Buildings, BuildingVolume{
			ID:        rb.id,
			Name:      rb.name,
			Footprint: rb.ring,
			BaseZ:     baseZ,
			TopZ:      topZ,
			Geometry:  geo,
		})
	}

	// Also synthesize parallel sidewalk corridors alongside driveable roads so every street
	// has continuous walkable curbs on both sides.
	for _, seg := range cm.RoadSegs {
		dx := seg.B.X - seg.A.X
		dy := seg.B.Y - seg.A.Y
		l := math.Hypot(dx, dy)
		if l < 1.0 {
			continue
		}
		nx, ny := -dy/l, dx/l
		offset := seg.Width*0.5 + 1.6
		for _, sign := range []float64{-1, 1} {
			shift := ntactor.Vec3{X: nx * offset * sign, Y: ny * offset * sign}
			sa := seg.A.Add(shift)
			sb := seg.B.Add(shift)
			if a, b, ok := clipSegment(sa, sb, west, south, east, north); ok {
				cm.Sidewalks = append(cm.Sidewalks, PathSegment{A: a, B: b, Width: 2.2})
			}
		}
	}

	cm.discoverVendorSpotsAndLandmarks()
	return cm, nil
}

func (cm *CityMap) InsideAnyBuilding(p ntactor.Vec3, margin float64) bool {
	for _, b := range cm.Buildings {
		if PolygonContains(b.Footprint, p) {
			return true
		}
		if margin > 0 && distanceToRing(b.Footprint, p) < margin {
			return true
		}
	}
	return false
}

func (cm *CityMap) DistanceToRoad(p ntactor.Vec3) float64 {
	best := math.Inf(1)
	for _, seg := range cm.RoadSegs {
		d := pointToSegmentDist(p, seg.A, seg.B) - seg.Width*0.5
		if d < best {
			best = d
		}
	}
	return best
}

func (cm *CityMap) discoverVendorSpotsAndLandmarks() {
	// Collect candidate sidewalk points that are clear of buildings and roadbeds.
	var candidates []ntactor.Vec3
	for _, sw := range cm.Sidewalks {
		mid := sw.A.Add(sw.B).Scale(0.5)
		if math.Abs(mid.X) > cm.HalfExtent-12 || math.Abs(mid.Y) > cm.HalfExtent-12 {
			continue
		}
		if cm.InsideAnyBuilding(mid, 2.2) {
			continue
		}
		roadClearance := cm.DistanceToRoad(mid)
		if roadClearance < 0.8 || roadClearance > 8.0 {
			continue
		}
		candidates = append(candidates, mid)
	}

	// Select well-spaced vendor locations near the central plaza and street corners.
	const desiredVendors = 5
	minVendorSpacing := 32.0
	for _, cand := range candidates {
		if len(cm.VendorSpots) >= desiredVendors {
			break
		}
		// Prefer spots within 75m of the center so vendors are in the lively heart of town.
		if math.Hypot(cand.X, cand.Y) > 75 {
			continue
		}
		tooClose := false
		for _, existing := range cm.VendorSpots {
			if existing.Dist(cand) < minVendorSpacing {
				tooClose = true
				break
			}
		}
		if !tooClose {
			cm.VendorSpots = append(cm.VendorSpots, cand)
		}
	}

	// Select well-spaced pedestrian landmarks across all blocks.
	minLandmarkSpacing := 16.0
	for _, cand := range candidates {
		tooClose := false
		for _, existing := range cm.Landmarks {
			if existing.Dist(cand) < minLandmarkSpacing {
				tooClose = true
				break
			}
		}
		if !tooClose {
			cm.Landmarks = append(cm.Landmarks, cand)
		}
	}
}

func isBuildingTag(s string) bool { return s != "" && s != "no" }

func isDriveableHighway(hw string) bool {
	switch hw {
	case "primary", "secondary", "tertiary", "secondary_link", "residential", "living_street", "unclassified", "service":
		return true
	default:
		return false
	}
}

func roadWidthForHighway(hw string) float64 {
	switch hw {
	case "primary", "secondary":
		return 8.0
	case "secondary_link", "tertiary":
		return 6.8
	case "residential", "living_street":
		return 6.0
	default:
		return 5.0
	}
}

func isOneWayTag(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "yes", "true", "1":
		return true
	default:
		return false
	}
}

func resolveBuildingHeight(tags map[string]string) (baseZ, topZ float64) {
	topZ = 12.0
	if v, ok := parseMeters(tags["height"]); ok && v > 0 {
		// Clamp towering skyscrapers mildly so street-level + overview cameras frame cleanly.
		topZ = math.Min(v, 52.0)
	} else if lv, err := strconv.ParseFloat(strings.TrimSpace(tags["building:levels"]), 64); err == nil && lv > 0 {
		topZ = math.Min(lv*3.2, 52.0)
	}
	if b, ok := parseMeters(tags["min_height"]); ok && b >= 0 && b < topZ {
		baseZ = b
	}
	return baseZ, topZ
}

func parseMeters(s string) (float64, bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, false
	}
	factor := 1.0
	for _, u := range []string{"meters", "metres", "meter", "metre", "m", "feet", "foot", "ft", "'"} {
		if strings.HasSuffix(s, u) {
			if u == "feet" || u == "foot" || u == "ft" || u == "'" {
				factor = 0.3048
			}
			s = strings.TrimSpace(strings.TrimSuffix(s, u))
			break
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 500 {
		return 0, false
	}
	return v * factor, true
}

func cross2D(a, b, c ntactor.Vec3) float64 {
	return (b.X-a.X)*(c.Y-a.Y) - (b.Y-a.Y)*(c.X-a.X)
}

func onSegment2D(a, b, p ntactor.Vec3) bool {
	return math.Abs(cross2D(a, b, p)) < 1e-7 &&
		p.X >= math.Min(a.X, b.X)-1e-7 && p.X <= math.Max(a.X, b.X)+1e-7 &&
		p.Y >= math.Min(a.Y, b.Y)-1e-7 && p.Y <= math.Max(a.Y, b.Y)+1e-7
}

// PolygonContains reports whether point p lies inside or on the boundary of polygon r.
func PolygonContains(r []ntactor.Vec3, p ntactor.Vec3) bool {
	in := false
	for i, a := range r {
		b := r[(i+1)%len(r)]
		if onSegment2D(a, b, p) {
			return true
		}
		if (a.Y > p.Y) != (b.Y > p.Y) && p.X < (b.X-a.X)*(p.Y-a.Y)/(b.Y-a.Y)+a.X {
			in = !in
		}
	}
	return in
}

func pointToSegmentDist(p, a, b ntactor.Vec3) float64 {
	dx := b.X - a.X
	dy := b.Y - a.Y
	lSq := dx*dx + dy*dy
	if lSq <= 1e-12 {
		return math.Hypot(p.X-a.X, p.Y-a.Y)
	}
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / lSq
	t = math.Max(0, math.Min(1, t))
	projX := a.X + t*dx
	projY := a.Y + t*dy
	return math.Hypot(p.X-projX, p.Y-projY)
}

func distanceToRing(r []ntactor.Vec3, p ntactor.Vec3) float64 {
	best := math.Inf(1)
	for i, a := range r {
		b := r[(i+1)%len(r)]
		if d := pointToSegmentDist(p, a, b); d < best {
			best = d
		}
	}
	return best
}

func ringTouchesBox(r []ntactor.Vec3, west, south, east, north float64) bool {
	for _, p := range r {
		if p.X >= west && p.X <= east && p.Y >= south && p.Y <= north {
			return true
		}
	}
	return false
}

func cleanFootprint(pts []ntactor.Vec3) ([]ntactor.Vec3, bool) {
	if len(pts) < 4 {
		return nil, false
	}
	r := make([]ntactor.Vec3, 0, len(pts)-1)
	for _, p := range pts[:len(pts)-1] {
		if len(r) == 0 || r[len(r)-1].DistSq(p) > 1e-6 {
			r = append(r, p)
		}
	}
	if len(r) > 1 && r[0].DistSq(r[len(r)-1]) <= 1e-6 {
		r = r[:len(r)-1]
	}
	for changed := true; changed && len(r) > 3; {
		changed = false
		for i := range r {
			a := r[(i+len(r)-1)%len(r)]
			b := r[i]
			c := r[(i+1)%len(r)]
			if onSegment2D(a, c, b) {
				r = append(r[:i], r[i+1:]...)
				changed = true
				break
			}
		}
	}
	if len(r) < 3 {
		return nil, false
	}
	area := 0.0
	for i, a := range r {
		b := r[(i+1)%len(r)]
		area += a.X*b.Y - a.Y*b.X
	}
	if math.Abs(area) < 0.05 {
		return nil, false
	}
	if area < 0 {
		for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
			r[i], r[j] = r[j], r[i]
		}
	}
	return r, true
}

func triangulateRing(r []ntactor.Vec3) ([]uint32, bool) {
	rem := make([]int, len(r))
	for i := range rem {
		rem[i] = i
	}
	out := make([]uint32, 0, 3*(len(r)-2))
	for len(rem) > 3 {
		found := false
		for i, b := range rem {
			a := rem[(i+len(rem)-1)%len(rem)]
			c := rem[(i+1)%len(rem)]
			if cross2D(r[a], r[b], r[c]) <= 1e-8 {
				continue
			}
			blocked := false
			for _, j := range rem {
				if j == a || j == b || j == c {
					continue
				}
				if cross2D(r[a], r[b], r[j]) >= -1e-8 &&
					cross2D(r[b], r[c], r[j]) >= -1e-8 &&
					cross2D(r[c], r[a], r[j]) >= -1e-8 {
					blocked = true
					break
				}
			}
			if blocked {
				continue
			}
			out = append(out, uint32(a), uint32(b), uint32(c))
			rem = append(rem[:i], rem[i+1:]...)
			found = true
			break
		}
		if !found {
			return nil, false
		}
	}
	return append(out, uint32(rem[0]), uint32(rem[1]), uint32(rem[2])), true
}

func extrudeBuildingGeometry(r []ntactor.Vec3, roof []uint32, baseZ, topZ float64) nt3d.Geometry {
	var g nt3d.Geometry
	col := color.RGBA{200, 200, 200, 255}
	for _, z := range []float64{topZ, baseZ} {
		n := nt3dmath.Vec3{Z: 1}
		if z == baseZ {
			n.Z = -1
		}
		for _, p := range r {
			g.Vertices = append(g.Vertices, nt3d.Vertex{
				Position: nt3dmath.Vec3{X: float32(p.X), Y: float32(p.Y), Z: float32(z)},
				Normal:   n,
				Color:    col,
			})
		}
	}
	g.Indices = append(g.Indices, roof...)
	n := uint32(len(r))
	for i := 0; i < len(roof); i += 3 {
		g.Indices = append(g.Indices, roof[i+2]+n, roof[i+1]+n, roof[i]+n)
	}
	for i, a := range r {
		b := r[(i+1)%len(r)]
		dx, dy := b.X-a.X, b.Y-a.Y
		l := math.Hypot(dx, dy)
		if l <= 1e-6 {
			continue
		}
		norm := nt3dmath.Vec3{X: float32(dy / l), Y: float32(-dx / l), Z: 0}
		o := uint32(len(g.Vertices))
		for _, p := range []nt3dmath.Vec3{
			{X: float32(a.X), Y: float32(a.Y), Z: float32(baseZ)},
			{X: float32(b.X), Y: float32(b.Y), Z: float32(baseZ)},
			{X: float32(b.X), Y: float32(b.Y), Z: float32(topZ)},
			{X: float32(a.X), Y: float32(a.Y), Z: float32(topZ)},
		} {
			g.Vertices = append(g.Vertices, nt3d.Vertex{
				Position: p,
				Normal:   norm,
				Color:    col,
			})
		}
		g.Indices = append(g.Indices, o, o+1, o+2, o, o+2, o+3)
	}
	g.Bounds = nt3d.GeometryBounds(g)
	return g
}

func clipSegment(a, b ntactor.Vec3, w, s, e, n float64) (ntactor.Vec3, ntactor.Vec3, bool) {
	dx, dy := b.X-a.X, b.Y-a.Y
	t0, t1 := 0.0, 1.0
	for _, v := range [][2]float64{{-dx, a.X - w}, {dx, e - a.X}, {-dy, a.Y - s}, {dy, n - a.Y}} {
		p, q := v[0], v[1]
		if p == 0 {
			if q < 0 {
				return a, b, false
			}
			continue
		}
		t := q / p
		if p < 0 {
			t0 = math.Max(t0, t)
		} else {
			t1 = math.Min(t1, t)
		}
	}
	if t0 > t1 {
		return a, b, false
	}
	return ntactor.Vec3{X: a.X + t0*dx, Y: a.Y + t0*dy}, ntactor.Vec3{X: a.X + t1*dx, Y: a.Y + t1*dy}, true
}
