// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
	"nimbleterminal.dev/ntactor"
	"nimbleterminal.dev/ntmaps/city"
	"nimbleterminal.dev/ntmaps/geocode"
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

// DefaultZoneSize is the side length in meters of each spatial/LOD zone chunk.
const DefaultZoneSize = 320.0

// CityZone represents a spatial tile of the city used for O(1) spatial queries
// and multi-tier 3D scene LOD / frustum culling.
type CityZone struct {
	Index             int
	Col, Row          int
	Min, Max          ntactor.Vec3
	Center            ntactor.Vec3
	Radius            float64
	RenderBuildings   []BuildingVolume
	ColliderBuildings []BuildingVolume
	RoadSegs          []PathSegment
	ColliderRoads     []PathSegment
	Sidewalks         []PathSegment
	Crosswalks        []PathSegment
}

// CityMap contains the compiled 3D geometry and topological layers of a neighborhood block.
type CityMap struct {
	Name               string
	Attribution        string
	HalfExtent         float64
	Min, Max           ntactor.Vec3
	Scene              city.Scene
	Buildings          []BuildingVolume
	RoadWays           []RoadWay
	RoadSegs           []PathSegment
	Sidewalks          []PathSegment
	Crosswalks         []PathSegment
	VendorSpots        []ntactor.Vec3
	Landmarks          []ntactor.Vec3
	ZoneSize           float64
	ZoneCols, ZoneRows int
	Zones              []CityZone
}

const citysimUserAgent = "ntplaygrounds-citysim/1.0 (+https://nimbleterminal.dev)"

// DefaultGeoURL returns the configured NTCloud geo service root, ending in /v1/geo.
func DefaultGeoURL() string {
	if v := os.Getenv("NTMAPS_GEO_URL"); v != "" {
		return v
	}
	return city.NTCloudBaseURL
}

// GeoToken reads optional native NTCloud credentials (omitted in WASM/browser builds).
func GeoToken() string {
	if runtime.GOOS == "js" {
		return ""
	}
	return os.Getenv("NTCLOUD_TOKEN")
}

// ResolvePlace forward-geocodes a free-form place query using NTCloud geocoding.
func ResolvePlace(ctx context.Context, geoURL, query string) (Coordinate, string, error) {
	if geoURL == "" {
		geoURL = DefaultGeoURL()
	}
	endpoint := os.Getenv("NTMAPS_GEOCODER_URL")
	if endpoint == "" {
		endpoint = strings.TrimRight(geoURL, "/") + "/search"
	}
	gc := &geocode.NTCloud{
		Endpoint:  endpoint,
		Token:     GeoToken(),
		UserAgent: citysimUserAgent,
	}
	res, err := gc.Geocode(ctx, query)
	if err != nil {
		return Coordinate{}, "", err
	}
	return Coordinate{Lat: res.Lat, Lon: res.Lng}, res.Name, nil
}

// LoadLiveNeighborhood downloads a live neighborhood Dataset via NTCloud (for <=1.5km bounds)
// or Overpass (for larger extracts or when useOverpass is true) and compiles a CityMap.
func LoadLiveNeighborhood(ctx context.Context, geoURL string, bounds Bounds, useOverpass bool, label string) (*CityMap, error) {
	if err := bounds.Validate(); err != nil {
		return nil, err
	}
	proj := city.Projection{Origin: bounds.Center()}
	rx, ry := proj.Project(Coordinate{Lat: bounds.North, Lon: bounds.East})
	if rx > 750 || ry > 750 {
		useOverpass = true
	}

	var (
		dataset city.Dataset
		err     error
	)
	if useOverpass {
		endpoints := []string{
			"https://overpass.private.coffee/api/interpreter",
			"https://overpass-api.de/api/interpreter",
			"https://maps.mail.ru/osm/tools/overpass/api/interpreter",
		}
		for _, ep := range endpoints {
			c := city.Client{OverpassEndpoint: ep}
			dataset, err = c.FetchOverpass(ctx, bounds)
			if err == nil {
				break
			}
		}
		if err != nil {
			return nil, err
		}
	} else {
		c := city.NewNTCloudClient(geoURL, GeoToken())
		dataset, err = c.Fetch(ctx, bounds)
		if err != nil {
			return nil, err
		}
	}
	if label != "" {
		dataset.Name = label
	} else if dataset.Name == "" {
		dataset.Name = "OpenStreetMap Neighborhood"
	}
	return BuildCityFromDataset(dataset, 0)
}

// FetchAndCompactOSM downloads OpenStreetMap elements for bounds (using the cached NTCloud
// neighborhood route for <=1.5 km neighborhoods or Overpass QL for larger bounding boxes)
// and compacts them via city.CompactJSON.
func FetchAndCompactOSM(ctx context.Context, geoURL string, bounds Bounds, useOverpass bool) ([]byte, error) {
	if err := bounds.Validate(); err != nil {
		return nil, err
	}
	proj := city.Projection{Origin: bounds.Center()}
	rx, ry := proj.Project(Coordinate{Lat: bounds.North, Lon: bounds.East})
	if rx > 750 || ry > 750 {
		useOverpass = true
	}

	client := &http.Client{Timeout: 90 * time.Second}
	if useOverpass {
		box := fmt.Sprintf("%.7f,%.7f,%.7f,%.7f", bounds.South, bounds.West, bounds.North, bounds.East)
		query := fmt.Sprintf(`[out:json][timeout:60];(way["building"](%[1]s);way["building:part"](%[1]s);way["highway"](%[1]s);relation["building"](%[1]s);relation["building:part"](%[1]s););(._;>;);out body;`, box)
		endpoints := []string{
			"https://overpass.private.coffee/api/interpreter",
			"https://overpass-api.de/api/interpreter",
			"https://maps.mail.ru/osm/tools/overpass/api/interpreter",
		}
		var lastErr error
		for _, ep := range endpoints {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, strings.NewReader(url.Values{"data": {query}}.Encode()))
			if err != nil {
				lastErr = err
				continue
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if runtime.GOOS != "js" {
				req.Header.Set("User-Agent", citysimUserAgent)
			}
			req.Header.Set("Accept", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				lastErr = fmt.Errorf("fetch Overpass (%s): %w", ep, err)
				continue
			}
			if resp.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
				_ = resp.Body.Close()
				lastErr = fmt.Errorf("fetch Overpass (%s): HTTP %d: %s", ep, resp.StatusCode, strings.TrimSpace(string(body)))
				continue
			}
			compact, err := city.CompactJSON(resp.Body, bounds)
			_ = resp.Body.Close()
			if err != nil {
				lastErr = fmt.Errorf("compact Overpass (%s): %w", ep, err)
				continue
			}
			return compact, nil
		}
		return nil, lastErr
	}

	ntClient := city.NewNTCloudClient(geoURL, GeoToken())
	u, err := url.Parse(ntClient.Endpoint)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("bbox", fmt.Sprintf("%.7f,%.7f,%.7f,%.7f", bounds.West, bounds.South, bounds.East, bounds.North))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "js" {
		req.Header.Set("User-Agent", citysimUserAgent)
	}
	if ntClient.Token != "" {
		req.Header.Set("Authorization", "Bearer "+ntClient.Token)
	}
	req.Header.Set("Accept", "application/json")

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

// DecodeCity parses OSM JSON (plain or gzip-compressed) via ntmaps/city and builds
// buildings, driveable roads, sidewalks, crosswalks, and spatial/LOD zones.
func DecodeCity(r io.Reader, fallbackBounds Bounds, halfExtent float64) (*CityMap, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("citysim: gunzip OSM JSON: %w", err)
		}
		uncompressed, err := io.ReadAll(zr)
		_ = zr.Close()
		if err != nil {
			return nil, fmt.Errorf("citysim: gunzip OSM JSON: %w", err)
		}
		raw = uncompressed
	}
	dataset, err := city.Decode(bytes.NewReader(raw))
	if err != nil {
		dataset, err = city.DecodeWithBounds(bytes.NewReader(raw), fallbackBounds)
		if err != nil {
			return nil, fmt.Errorf("citysim: decode OSM JSON: %w", err)
		}
	}
	return BuildCityFromDataset(dataset, halfExtent)
}

// BuildCityFromDataset compiles a decoded city.Dataset into extruded 3D geometry,
// topological street/sidewalk/crosswalk layers, and spatial/LOD zones.
func BuildCityFromDataset(dataset city.Dataset, halfExtent float64) (*CityMap, error) {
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
		if w.Highway == "service" || w.Tags["tunnel"] != "" || w.Tags["indoor"] == "yes" {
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

	cm.buildZones(DefaultZoneSize)
	cm.discoverVendorSpotsAndLandmarks()
	return cm, nil
}

func (cm *CityMap) buildZones(zoneSize float64) {
	if zoneSize <= 40 {
		zoneSize = DefaultZoneSize
	}
	cm.ZoneSize = zoneSize
	spanX := math.Max(1.0, cm.Max.X-cm.Min.X)
	spanY := math.Max(1.0, cm.Max.Y-cm.Min.Y)
	cm.ZoneCols = max(1, int(math.Ceil(spanX/zoneSize)))
	cm.ZoneRows = max(1, int(math.Ceil(spanY/zoneSize)))
	cm.Zones = make([]CityZone, cm.ZoneCols*cm.ZoneRows)

	for row := 0; row < cm.ZoneRows; row++ {
		for col := 0; col < cm.ZoneCols; col++ {
			idx := row*cm.ZoneCols + col
			minX := cm.Min.X + float64(col)*zoneSize
			minY := cm.Min.Y + float64(row)*zoneSize
			maxX := math.Min(cm.Max.X, minX+zoneSize)
			maxY := math.Min(cm.Max.Y, minY+zoneSize)
			cx := (minX + maxX) * 0.5
			cy := (minY + maxY) * 0.5
			rad := math.Hypot(maxX-cx, maxY-cy)
			cm.Zones[idx] = CityZone{
				Index:  idx,
				Col:    col,
				Row:    row,
				Min:    ntactor.Vec3{X: minX, Y: minY, Z: 0},
				Max:    ntactor.Vec3{X: maxX, Y: maxY, Z: cm.Max.Z},
				Center: ntactor.Vec3{X: cx, Y: cy, Z: 0},
				Radius: rad,
			}
		}
	}

	zoneCoords := func(x, y float64) (col, row int) {
		col = int(math.Floor((x - cm.Min.X) / zoneSize))
		row = int(math.Floor((y - cm.Min.Y) / zoneSize))
		col = max(0, min(cm.ZoneCols-1, col))
		row = max(0, min(cm.ZoneRows-1, row))
		return col, row
	}

	const colliderPad = 6.0
	for _, b := range cm.Buildings {
		cx := (b.MinX + b.MaxX) * 0.5
		cy := (b.MinY + b.MaxY) * 0.5
		col, row := zoneCoords(cx, cy)
		zIdx := row*cm.ZoneCols + col
		cm.Zones[zIdx].RenderBuildings = append(cm.Zones[zIdx].RenderBuildings, b)

		c0, r0 := zoneCoords(b.MinX-colliderPad, b.MinY-colliderPad)
		c1, r1 := zoneCoords(b.MaxX+colliderPad, b.MaxY+colliderPad)
		for r := r0; r <= r1; r++ {
			for c := c0; c <= c1; c++ {
				idx := r*cm.ZoneCols + c
				cm.Zones[idx].ColliderBuildings = append(cm.Zones[idx].ColliderBuildings, b)
			}
		}
	}

	const roadPad = 14.0
	for _, seg := range cm.RoadSegs {
		mid := seg.A.Add(seg.B).Scale(0.5)
		col, row := zoneCoords(mid.X, mid.Y)
		cm.Zones[row*cm.ZoneCols+col].RoadSegs = append(cm.Zones[row*cm.ZoneCols+col].RoadSegs, seg)

		c0, r0 := zoneCoords(math.Min(seg.A.X, seg.B.X)-roadPad, math.Min(seg.A.Y, seg.B.Y)-roadPad)
		c1, r1 := zoneCoords(math.Max(seg.A.X, seg.B.X)+roadPad, math.Max(seg.A.Y, seg.B.Y)+roadPad)
		for r := r0; r <= r1; r++ {
			for c := c0; c <= c1; c++ {
				idx := r*cm.ZoneCols + c
				cm.Zones[idx].ColliderRoads = append(cm.Zones[idx].ColliderRoads, seg)
			}
		}
	}

	for _, seg := range cm.Sidewalks {
		mid := seg.A.Add(seg.B).Scale(0.5)
		col, row := zoneCoords(mid.X, mid.Y)
		cm.Zones[row*cm.ZoneCols+col].Sidewalks = append(cm.Zones[row*cm.ZoneCols+col].Sidewalks, seg)
	}

	for _, seg := range cm.Crosswalks {
		mid := seg.A.Add(seg.B).Scale(0.5)
		col, row := zoneCoords(mid.X, mid.Y)
		cm.Zones[row*cm.ZoneCols+col].Crosswalks = append(cm.Zones[row*cm.ZoneCols+col].Crosswalks, seg)
	}
}

// ZoneAt returns the spatial zone containing world position (x, y).
func (cm *CityMap) ZoneAt(x, y float64) *CityZone {
	if len(cm.Zones) == 0 || cm.ZoneSize <= 0 {
		return nil
	}
	col := int(math.Floor((x - cm.Min.X) / cm.ZoneSize))
	row := int(math.Floor((y - cm.Min.Y) / cm.ZoneSize))
	if col < 0 || col >= cm.ZoneCols || row < 0 || row >= cm.ZoneRows {
		return nil
	}
	return &cm.Zones[row*cm.ZoneCols+col]
}

// InsideAnyBuilding reports whether point p lies inside or within margin meters of any building.
// Uses the O(1) spatial zone index when margin <= 6m.
func (cm *CityMap) InsideAnyBuilding(p ntactor.Vec3, margin float64) bool {
	margin = math.Max(0, margin)
	if margin <= 6.0 {
		z := cm.ZoneAt(p.X, p.Y)
		if z == nil {
			return false
		}
		cp := city.Vec3{X: p.X, Y: p.Y, Z: p.Z}
		for _, b := range z.ColliderBuildings {
			if p.X < b.MinX-margin || p.X > b.MaxX+margin || p.Y < b.MinY-margin || p.Y > b.MaxY+margin {
				continue
			}
			if buildingContainsWithMargin(b, cp, margin) {
				return true
			}
		}
		return false
	}
	return cm.Scene.InsideBuilding(city.Vec3{X: p.X, Y: p.Y, Z: p.Z}, margin)
}

func buildingContainsWithMargin(b BuildingVolume, p city.Vec3, margin float64) bool {
	in := false
	ring := b.Footprint
	for i, a := range ring {
		c := ring[(i+1)%len(ring)]
		if (a.Y > p.Y) != (c.Y > p.Y) && p.X < (c.X-a.X)*(p.Y-a.Y)/(c.Y-a.Y)+a.X {
			in = !in
		}
		if margin > 0 {
			dx, dy := c.X-a.X, c.Y-a.Y
			t := 0.0
			if l := dx*dx + dy*dy; l > 0 {
				t = max(0, min(1, ((p.X-a.X)*dx+(p.Y-a.Y)*dy)/l))
			}
			if math.Hypot(p.X-a.X-t*dx, p.Y-a.Y-t*dy) <= margin {
				return true
			}
		}
	}
	return in
}

func (cm *CityMap) DistanceToRoad(p ntactor.Vec3) float64 {
	best := math.Inf(1)
	if z := cm.ZoneAt(p.X, p.Y); z != nil && len(z.ColliderRoads) > 0 {
		for _, seg := range z.ColliderRoads {
			d := pointToSegmentDist(p, seg.A, seg.B) - seg.Width*0.5
			if d < best {
				best = d
			}
		}
		if best <= 12.0 {
			return best
		}
	}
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
	stride := max(1, len(cm.Sidewalks)/1600)
	for i := 0; i < len(cm.Sidewalks); i += stride {
		sw := cm.Sidewalks[i]
		mid := sw.A.Add(sw.B).Scale(0.5)
		if mid.X < cm.Min.X+14 || mid.X > cm.Max.X-14 || mid.Y < cm.Min.Y+14 || mid.Y > cm.Max.Y-14 {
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
	desiredVendors := 5
	if cm.HalfExtent > 500 {
		desiredVendors = 10
	}
	minVendorSpacing := math.Min(180.0, math.Max(36.0, cm.HalfExtent*0.28))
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
	minLandmarkSpacing := math.Min(42.0, math.Max(18.0, cm.HalfExtent*0.09))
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
