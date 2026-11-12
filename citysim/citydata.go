// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
	"nimbleterminal.dev/ntactor"
	"nimbleterminal.dev/ntmaps/city"
)

//go:embed neighborhood.json
var bundledNeighborhoodJSON []byte

// Coordinate and Bounds alias the standard geographic types from ntmaps/city.
type (
	Coordinate = city.Coordinate
	Bounds     = city.Bounds
)

// BoundsAround returns a geographic bounding box extending radiusMeters around center.
func BoundsAround(center Coordinate, radiusMeters float64) Bounds {
	if radiusMeters <= 20 {
		radiusMeters = 280
	}
	b, err := city.Around(center, radiusMeters)
	if err != nil {
		b, _ = city.Around(Coordinate{Lat: 40.7415, Lon: -73.9892}, 280)
	}
	return b
}

// DefaultBounds returns the fallback geographic bounds of the Flatiron / Madison Sq extract.
func DefaultBounds() Bounds {
	return BoundsAround(Coordinate{Lat: 40.7415, Lon: -73.9892}, 280)
}

// BuildingVolume holds both the 2D footprint ring (in local meters) and extruded 3D geometry.
type BuildingVolume struct {
	ID                     string
	Name                   string
	Footprint              []ntactor.Vec3
	MinX, MinY, MaxX, MaxY float64
	BaseZ                  float64
	TopZ                   float64
	Geometry               nt3d.Geometry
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
	Scene       city.Scene
	Buildings   []BuildingVolume
	RoadWays    []RoadWay
	RoadSegs    []PathSegment
	Sidewalks   []PathSegment
	Crosswalks  []PathSegment
	VendorSpots []ntactor.Vec3
	Landmarks   []ntactor.Vec3
}

// FetchAndCompactOSM downloads OpenStreetMap elements for bounds (using the OSM Map API v0.6
// for <=1.5 km neighborhoods or Overpass QL for larger bounding boxes or when useOverpass is true)
// and compacts them via city.CompactJSON.
func FetchAndCompactOSM(ctx context.Context, bounds Bounds, useOverpass bool) ([]byte, error) {
	if err := bounds.Validate(); err != nil {
		return nil, err
	}
	proj := city.Projection{Origin: bounds.Center()}
	rx, ry := proj.Project(Coordinate{Lat: bounds.North, Lon: bounds.East})
	if rx > 750 || ry > 750 {
		useOverpass = true
	}

	var req *http.Request
	var err error
	if useOverpass {
		box := fmt.Sprintf("%.7f,%.7f,%.7f,%.7f", bounds.South, bounds.West, bounds.North, bounds.East)
		query := fmt.Sprintf(`[out:json][timeout:60];(way["building"](%[1]s);way["building:part"](%[1]s);way["highway"](%[1]s);relation["building"](%[1]s);relation["building:part"](%[1]s););(._;>;);out body;`, box)
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, "https://overpass-api.de/api/interpreter", strings.NewReader(url.Values{"data": {query}}.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		u := fmt.Sprintf("https://api.openstreetmap.org/api/0.6/map.json?bbox=%.7f,%.7f,%.7f,%.7f",
			bounds.West, bounds.South, bounds.East, bounds.North)
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
	}
	req.Header.Set("User-Agent", "ntplaygrounds-citysim/1.0 (+https://nimbleterminal.dev)")
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: 90 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch OSM data: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("fetch OSM data: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	return city.CompactJSON(resp.Body, bounds)
}

// LoadBundledCity compiles the embedded neighborhood. When halfExtent > 0, the map is
// cropped to [-halfExtent, +halfExtent] meters; when halfExtent <= 0, the full embedded
// bounds from neighborhood.json are used.
func LoadBundledCity(halfExtent float64) (*CityMap, error) {
	return DecodeCity(bytes.NewReader(bundledNeighborhoodJSON), DefaultBounds(), halfExtent)
}

// DecodeCity parses OSM JSON via ntmaps/city and builds buildings, driveable roads,
// sidewalks, and crosswalks.
func DecodeCity(r io.Reader, fallbackBounds Bounds, halfExtent float64) (*CityMap, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	dataset, err := city.Decode(bytes.NewReader(raw))
	if err != nil {
		dataset, err = city.DecodeWithBounds(bytes.NewReader(raw), fallbackBounds)
		if err != nil {
			return nil, fmt.Errorf("citysim: decode OSM JSON: %w", err)
		}
	}

	if halfExtent > 0 {
		if cropped, err := city.Around(dataset.Bounds.Center(), halfExtent); err == nil {
			dataset.Bounds = Bounds{
				South: math.Max(dataset.Bounds.South, cropped.South),
				West:  math.Max(dataset.Bounds.West, cropped.West),
				North: math.Min(dataset.Bounds.North, cropped.North),
				East:  math.Min(dataset.Bounds.East, cropped.East),
			}
			var kept []city.Building
			for _, b := range dataset.Buildings {
				if footprintTouchesBounds(b.Footprint, dataset.Bounds) {
					kept = append(kept, b)
				}
			}
			dataset.Buildings = kept
		}
	}

	policy := city.HeightPolicy{
		MetersPerLevel: 3.2,
		DefaultHeight:  12.0,
	}
	opts := city.BuildOptions{
		MaxBuildings:        15000,
		MaxRoads:            25000,
		MaxTriangles:        1500000,
		MaxHeight:           52.0,
		SynthesizeSidewalks: true,
	}
	scene, err := city.BuildWithOptions(dataset, policy, opts)
	if err != nil {
		return nil, fmt.Errorf("citysim: build city scene: %w", err)
	}

	west, south := scene.Ground[0].X, scene.Ground[0].Y
	east, north := scene.Ground[2].X, scene.Ground[2].Y

	cm := &CityMap{
		Name:        "Flatiron District, NYC",
		Attribution: dataset.Attribution,
		HalfExtent:  math.Max((east-west)/2, (north-south)/2),
		Min:         ntactor.Vec3{X: west, Y: south, Z: 0},
		Max:         ntactor.Vec3{X: east, Y: north, Z: scene.Max.Z},
		Scene:       scene,
	}
	if dataset.Name != "" {
		cm.Name = dataset.Name
	}

	for _, vol := range scene.Buildings {
		ring := make([]ntactor.Vec3, len(vol.Footprint))
		for i, p := range vol.Footprint {
			ring[i] = ntactor.Vec3{X: p.X, Y: p.Y, Z: p.Z}
		}
		cm.Buildings = append(cm.Buildings, BuildingVolume{
			ID:        vol.ID,
			Name:      vol.Name,
			Footprint: ring,
			MinX:      vol.Min.X,
			MinY:      vol.Min.Y,
			MaxX:      vol.Max.X,
			MaxY:      vol.Max.Y,
			BaseZ:     vol.Height.Base,
			TopZ:      vol.Height.Top,
			Geometry:  cityMeshToNT3D(vol.Mesh),
		})
	}

	for _, w := range scene.Driveable {
		if len(w.Points) < 2 {
			continue
		}
		width := w.Width
		if width <= 0 {
			width = roadWidthForHighway(w.Highway)
		}
		pts := make([]ntactor.Vec3, len(w.Points))
		for i, p := range w.Points {
			pts[i] = ntactor.Vec3{X: p.X, Y: p.Y, Z: p.Z}
		}
		cm.RoadWays = append(cm.RoadWays, RoadWay{
			ID:      w.ID,
			Name:    w.Name,
			Highway: w.Highway,
			OneWay:  w.OneWay,
			Width:   width,
			NodeIDs: w.NodeIDs,
			Points:  pts,
		})
		for i := 1; i < len(pts); i++ {
			cm.RoadSegs = append(cm.RoadSegs, PathSegment{
				A:     pts[i-1],
				B:     pts[i],
				Width: width,
			})
		}
	}

	appendWaysAsSegments := func(dst *[]PathSegment, ways []city.Way, fallbackWidth float64) {
		for _, w := range ways {
			width := w.Width
			if width <= 0 {
				width = fallbackWidth
			}
			for i := 1; i < len(w.Points); i++ {
				a := w.Points[i-1]
				b := w.Points[i]
				*dst = append(*dst, PathSegment{
					A:     ntactor.Vec3{X: a.X, Y: a.Y, Z: a.Z},
					B:     ntactor.Vec3{X: b.X, Y: b.Y, Z: b.Z},
					Width: width,
				})
			}
		}
	}

	appendWaysAsSegments(&cm.Sidewalks, scene.Sidewalks, 2.2)
	appendWaysAsSegments(&cm.Sidewalks, scene.Footways, 2.6)
	appendWaysAsSegments(&cm.Sidewalks, scene.Plazas, 4.2)
	appendWaysAsSegments(&cm.Crosswalks, scene.Crosswalks, 3.0)

	cm.discoverVendorSpotsAndLandmarks()
	return cm, nil
}

// InsideAnyBuilding reports whether point p lies inside or within margin meters of any building.
func (cm *CityMap) InsideAnyBuilding(p ntactor.Vec3, margin float64) bool {
	return cm.Scene.InsideBuilding(city.Vec3{X: p.X, Y: p.Y, Z: p.Z}, margin)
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
		if math.Abs(mid.X) > cm.HalfExtent-14 || math.Abs(mid.Y) > cm.HalfExtent-14 {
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

	// Select well-spaced vendor locations across the central avenues and cross-streets.
	const desiredVendors = 5
	minVendorSpacing := math.Max(36.0, cm.HalfExtent*0.28)
	maxVendorRadius := math.Max(75.0, cm.HalfExtent*0.65)
	for _, cand := range candidates {
		if len(cm.VendorSpots) >= desiredVendors {
			break
		}
		if math.Hypot(cand.X, cand.Y) > maxVendorRadius {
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
	minLandmarkSpacing := math.Max(18.0, cm.HalfExtent*0.09)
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

func footprintTouchesBounds(ring []Coordinate, b Bounds) bool {
	for _, c := range ring {
		if c.Lat >= b.South && c.Lat <= b.North && c.Lon >= b.West && c.Lon <= b.East {
			return true
		}
	}
	return false
}

func cityMeshToNT3D(m city.Mesh) nt3d.Geometry {
	g := nt3d.Geometry{
		Vertices: make([]nt3d.Vertex, len(m.Vertices)),
		Indices:  m.Indices,
	}
	for i, v := range m.Vertices {
		g.Vertices[i] = nt3d.Vertex{
			Position: nt3dmath.Vec3{X: float32(v.Position.X), Y: float32(v.Position.Y), Z: float32(v.Position.Z)},
			Normal:   nt3dmath.Vec3{X: float32(v.Normal.X), Y: float32(v.Normal.Y), Z: float32(v.Normal.Z)},
			Color:    v.Color,
		}
	}
	if len(g.Vertices) > 0 {
		g.Bounds = nt3d.GeometryBounds(g)
	}
	return g
}
