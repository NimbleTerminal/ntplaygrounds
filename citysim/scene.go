// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"fmt"
	"hash/fnv"
	"image/color"
	"math"
	"sync/atomic"

	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
	"nimbleterminal.dev/ntactor"
	"nimbleterminal.dev/ntmaps/city"
)

// CameraMode controls how the 3D camera tracks the city or a selected actor.
type CameraMode int

const (
	CamModeOrbit CameraMode = iota
	CamModeChase
	CamModePOV
)

func (m CameraMode) String() string {
	switch m {
	case CamModeChase:
		return "3RD-PERSON CHASE"
	case CamModePOV:
		return "1ST-PERSON POV"
	default:
		return "CITY ORBIT"
	}
}

// LODMode controls how nt3d Scene.SetLOD tiers are applied to spatial city zones.
type LODMode uint8

const (
	LODModeOn LODMode = iota
	LODModeTint
	LODModeOff
)

func (m LODMode) String() string {
	switch m {
	case LODModeTint:
		return "LOD-TINT"
	case LODModeOff:
		return "LOD-OFF"
	default:
		return "LOD-ON"
	}
}

const (
	zoneNearDist = float32(460)
	zoneMidDist  = float32(1050)
)

var (
	buildingPalette = []color.RGBA{
		{232, 198, 164, 255},
		{196, 214, 226, 255},
		{224, 174, 154, 255},
		{188, 204, 176, 255},
		{214, 206, 226, 255},
	}
	lodTintColors = [3]color.RGBA{
		{46, 168, 76, 255},  // Near: Emerald
		{230, 176, 48, 255}, // Mid: Amber
		{214, 88, 72, 255},  // Far: Coral
	}
	carPalette = []color.RGBA{
		{245, 196, 48, 255},  // NYC Taxi Yellow
		{68, 138, 230, 255},  // Cobalt Blue
		{226, 76, 76, 255},   // Crimson
		{220, 226, 234, 255}, // Silver
	}
	motoPalette = []color.RGBA{
		{72, 232, 136, 255}, // Neon Green
		{255, 128, 52, 255}, // Tangerine
		{88, 214, 255, 255}, // Cyan
	}
	vendorCanopyPalette = []color.RGBA{
		{238, 76, 88, 255},
		{56, 188, 148, 255},
		{244, 164, 52, 255},
		{142, 108, 232, 255},
	}

	citySkyColor      = color.RGBA{158, 198, 230, 255}
	cityGroundColor   = color.RGBA{86, 94, 106, 255}
	cityRoadColor     = color.RGBA{54, 60, 70, 255}
	citySidewalkColor = color.RGBA{164, 170, 178, 255}
	cityCrosswalkCol  = color.RGBA{236, 238, 242, 255}
	cityInkColor      = color.RGBA{24, 26, 38, 255}
	cityShadeColor    = color.RGBA{142, 154, 212, 255}

	cityLighting = nt3d.Lighting{
		Ambient: nt3d.Ambient{
			Sky:       color.RGBA{255, 255, 255, 255},
			Ground:    color.RGBA{210, 215, 225, 255},
			Intensity: 0.55,
		},
		Lights: []nt3d.Light{
			{
				Direction: nt3dmath.Vec3{X: 0.72, Y: -0.48, Z: 0.65},
				Intensity: 0.75,
				Shadows:   false,
			},
		},
	}
)

type zoneSceneChunk struct {
	zone       CityZone
	bldgNode   nt3d.NodeID
	streetNode nt3d.NodeID

	bldgNearShared *nt3d.SharedGeometry
	bldgFarShared  *nt3d.SharedGeometry
	bldgTintShared [3]*nt3d.SharedGeometry

	streetNearShared *nt3d.SharedGeometry
	streetMidShared  *nt3d.SharedGeometry
}

// CitySceneAdapter synchronizes the abstract CitySim into an nt3d.Scene.
type CitySceneAdapter struct {
	cityMap       *CityMap
	scene         *nt3d.Scene
	buildingsNode nt3d.NodeID
	streetsNode   nt3d.NodeID
	actorsGroup   nt3d.NodeID
	pathsNode     nt3d.NodeID
	markerNode    nt3d.NodeID
	zoneChunks    []zoneSceneChunk
	lastStats     atomic.Value // holds nt3d.FrameStats

	actorNodes   map[ntactor.ActorID]nt3d.NodeID
	nodeToActor  map[nt3d.NodeID]ntactor.ActorID
	actorVariant map[ntactor.ActorID]string

	vendorShared [4]*nt3d.SharedGeometry
	carShared    [4]*nt3d.SharedGeometry
	motoShared   [3]*nt3d.SharedGeometry
	pedStroll    *nt3d.SharedGeometry
	pedVendor    *nt3d.SharedGeometry
	pedUrgent    *nt3d.SharedGeometry
	beaconShared *nt3d.SharedGeometry
	markerShared *nt3d.SharedGeometry

	LODMode    LODMode
	ToonOn     bool
	OutlinesOn bool
	ShowPaths  bool
}

// NewCitySceneAdapter builds the static city geometry and pre-compiles shared actor meshes.
func NewCitySceneAdapter(cm *CityMap) (*CitySceneAdapter, error) {
	scene := nt3d.NewScene()
	scene.SetPickIndexing(true)

	a := &CitySceneAdapter{
		cityMap:      cm,
		scene:        scene,
		actorNodes:   make(map[ntactor.ActorID]nt3d.NodeID),
		nodeToActor:  make(map[nt3d.NodeID]ntactor.ActorID),
		actorVariant: make(map[ntactor.ActorID]string),
		LODMode:      LODModeOn,
		ToonOn:       true,
		OutlinesOn:   true,
		ShowPaths:    true,
	}

	if err := a.buildActorArchetypes(); err != nil {
		return nil, err
	}
	if err := a.buildStaticCity(cm); err != nil {
		return nil, err
	}
	if err := a.ApplyStyle(); err != nil {
		return nil, err
	}
	return a, nil
}

// RecordFrameStats stores the latest frustum-culled and LOD-selected FrameStats from nt3d.
func (a *CitySceneAdapter) RecordFrameStats(st nt3d.FrameStats) {
	a.lastStats.Store(st)
}

// LastFrameStats returns the latest recorded FrameStats (and whether one has been recorded yet).
func (a *CitySceneAdapter) LastFrameStats() (nt3d.FrameStats, bool) {
	v := a.lastStats.Load()
	if v == nil {
		return nt3d.FrameStats{}, false
	}
	return v.(nt3d.FrameStats), true
}

func (a *CitySceneAdapter) buildStaticCity(cm *CityMap) error {
	cityRoot, err := a.scene.Add(nt3d.Root, "city")
	if err != nil {
		return err
	}
	if a.buildingsNode, err = a.scene.Add(cityRoot, "buildings"); err != nil {
		return err
	}
	if a.streetsNode, err = a.scene.Add(cityRoot, "streets"); err != nil {
		return err
	}
	if a.actorsGroup, err = a.scene.Add(nt3d.Root, "actors"); err != nil {
		return err
	}
	if a.pathsNode, err = a.scene.Add(nt3d.Root, "paths"); err != nil {
		return err
	}
	if a.markerNode, err = a.scene.Add(nt3d.Root, "selected-marker"); err != nil {
		return err
	}
	if err := a.scene.SetNodeShared(a.markerNode, a.markerShared); err != nil {
		return err
	}
	_ = a.scene.SetVisible(a.markerNode, false)

	// Ground quad covering the city block.
	groundGeo := buildQuadGeometry(
		float32(cm.Min.X-10), float32(cm.Min.Y-10),
		float32(cm.Max.X+10), float32(cm.Max.Y+10),
		-0.06, cityGroundColor,
	)
	groundID, err := a.scene.Add(a.streetsNode, "ground")
	if err != nil {
		return err
	}
	if err := a.scene.SetNodeGeometry(groundID, groundGeo); err != nil {
		return err
	}

	// Build per-zone shared meshes for nt3d Scene.SetLOD and frustum culling.
	a.zoneChunks = make([]zoneSceneChunk, len(cm.Zones))
	for i, z := range cm.Zones {
		bNode, err := a.scene.Add(a.buildingsNode, fmt.Sprintf("zone-bldgs-%d-%d", z.Col, z.Row))
		if err != nil {
			return err
		}
		sNode, err := a.scene.Add(a.streetsNode, fmt.Sprintf("zone-streets-%d-%d", z.Col, z.Row))
		if err != nil {
			return err
		}

		ch := zoneSceneChunk{
			zone:       z,
			bldgNode:   bNode,
			streetNode: sNode,
		}

		bNear, bFar := buildZoneBuildingLODs(z.RenderBuildings)
		if len(bNear.Vertices) > 0 {
			if ch.bldgNearShared, err = nt3d.NewSharedGeometry(bNear); err != nil {
				return err
			}
			farGeo := bFar
			if len(farGeo.Vertices) == 0 {
				farGeo = bNear
			}
			if ch.bldgFarShared, err = nt3d.NewSharedGeometry(farGeo); err != nil {
				return err
			}
			for t, col := range lodTintColors {
				src := bNear
				if t == 2 {
					src = farGeo
				}
				if ch.bldgTintShared[t], err = nt3d.NewSharedGeometry(tintGeometry(src, col)); err != nil {
					return err
				}
			}
		} else {
			_ = a.scene.SetVisible(bNode, false)
		}

		sMid := buildSegmentRibbons(z.RoadSegs, 0.05, cityRoadColor)
		sNear, err := nt3d.MergeGeometry(
			buildSegmentRibbons(z.Sidewalks, 0.02, citySidewalkColor),
			sMid,
			buildCrosswalkZebras(z.Crosswalks, 0.08, cityCrosswalkCol),
		)
		if err != nil {
			return err
		}
		if len(sNear.Vertices) > 0 {
			if ch.streetNearShared, err = nt3d.NewSharedGeometry(sNear); err != nil {
				return err
			}
			if len(sMid.Vertices) > 0 {
				if ch.streetMidShared, err = nt3d.NewSharedGeometry(sMid); err != nil {
					return err
				}
			} else {
				ch.streetMidShared = ch.streetNearShared
			}
		} else {
			_ = a.scene.SetVisible(sNode, false)
		}

		a.zoneChunks[i] = ch
	}

	return a.applyZoneLODs()
}

func (a *CitySceneAdapter) applyZoneLODs() error {
	var ink nt3d.OutlineStyle
	if a.OutlinesOn {
		ink = nt3d.OutlineStyle{Width: 2, Color: cityInkColor, Crease: 30}
	}

	for i := range a.zoneChunks {
		ch := &a.zoneChunks[i]
		if ch.bldgNearShared != nil {
			switch a.LODMode {
			case LODModeOn:
				// Near and Mid share the exact same SharedGeometry buffer on the GPU;
				// Near enables crease outlines while Mid omits outlines and Far swaps to AABB massing.
				if err := a.scene.SetLOD(ch.bldgNode, []nt3d.LODLevel{
					{MaxDistance: zoneNearDist, Shared: ch.bldgNearShared, Outline: ink},
					{MaxDistance: zoneMidDist, Shared: ch.bldgNearShared},
					{MaxDistance: 0, Shared: ch.bldgFarShared},
				}); err != nil {
					return err
				}
			case LODModeTint:
				if err := a.scene.SetLOD(ch.bldgNode, []nt3d.LODLevel{
					{MaxDistance: zoneNearDist, Shared: ch.bldgTintShared[0], Outline: ink},
					{MaxDistance: zoneMidDist, Shared: ch.bldgTintShared[1]},
					{MaxDistance: 0, Shared: ch.bldgTintShared[2]},
				}); err != nil {
					return err
				}
			case LODModeOff:
				if err := a.scene.SetNodeShared(ch.bldgNode, ch.bldgNearShared); err != nil {
					return err
				}
				if err := a.scene.SetOutline(ch.bldgNode, ink); err != nil {
					return err
				}
			}
		}

		if ch.streetNearShared != nil {
			if a.LODMode == LODModeOff {
				if err := a.scene.SetNodeShared(ch.streetNode, ch.streetNearShared); err != nil {
					return err
				}
			} else {
				// Final MaxDistance is finite (zoneMidDist), so nt3d automatically hides
				// distant street ribbons beyond 1050m!
				if err := a.scene.SetLOD(ch.streetNode, []nt3d.LODLevel{
					{MaxDistance: zoneNearDist, Shared: ch.streetNearShared},
					{MaxDistance: zoneMidDist, Shared: ch.streetMidShared},
				}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func tintGeometry(g nt3d.Geometry, c color.RGBA) nt3d.Geometry {
	out := g
	out.Vertices = make([]nt3d.Vertex, len(g.Vertices))
	copy(out.Vertices, g.Vertices)
	for i := range out.Vertices {
		out.Vertices[i].Color = c
	}
	return out
}

func buildZoneBuildingLODs(buildings []BuildingVolume) (lod0, lod2 nt3d.Geometry) {
	for _, b := range buildings {
		h := fnv.New32a()
		_, _ = h.Write([]byte(b.ID))
		col := buildingPalette[h.Sum32()%uint32(len(buildingPalette))]

		base0 := uint32(len(lod0.Vertices))
		for _, v := range b.Geometry.Vertices {
			v.Color = col
			lod0.Vertices = append(lod0.Vertices, v)
		}
		for _, idx := range b.Geometry.Indices {
			lod0.Indices = append(lod0.Indices, base0+idx)
		}

		// LOD2: simplified 5-face AABB massing block for structures >= 6.5m tall.
		if b.TopZ-b.BaseZ >= 6.5 {
			appendMassingBox(&lod2, float32(b.MinX), float32(b.MinY), float32(b.MaxX), float32(b.MaxY), float32(b.BaseZ), float32(b.TopZ), col)
		}
	}
	if len(lod0.Vertices) > 0 {
		lod0.Bounds = nt3d.GeometryBounds(lod0)
	}
	if len(lod2.Vertices) > 0 {
		lod2.Bounds = nt3d.GeometryBounds(lod2)
	}
	return lod0, lod2
}

func appendMassingBox(dst *nt3d.Geometry, minX, minY, maxX, maxY, baseZ, topZ float32, c color.RGBA) {
	type face struct {
		n  nt3dmath.Vec3
		p0 nt3dmath.Vec3
		p1 nt3dmath.Vec3
		p2 nt3dmath.Vec3
		p3 nt3dmath.Vec3
	}
	faces := [5]face{
		// Roof (+Z)
		{nt3dmath.Vec3{Z: 1}, nt3dmath.Vec3{X: minX, Y: minY, Z: topZ}, nt3dmath.Vec3{X: maxX, Y: minY, Z: topZ}, nt3dmath.Vec3{X: maxX, Y: maxY, Z: topZ}, nt3dmath.Vec3{X: minX, Y: maxY, Z: topZ}},
		// South (-Y)
		{nt3dmath.Vec3{Y: -1}, nt3dmath.Vec3{X: minX, Y: minY, Z: baseZ}, nt3dmath.Vec3{X: maxX, Y: minY, Z: baseZ}, nt3dmath.Vec3{X: maxX, Y: minY, Z: topZ}, nt3dmath.Vec3{X: minX, Y: minY, Z: topZ}},
		// East (+X)
		{nt3dmath.Vec3{X: 1}, nt3dmath.Vec3{X: maxX, Y: minY, Z: baseZ}, nt3dmath.Vec3{X: maxX, Y: maxY, Z: baseZ}, nt3dmath.Vec3{X: maxX, Y: maxY, Z: topZ}, nt3dmath.Vec3{X: maxX, Y: minY, Z: topZ}},
		// North (+Y)
		{nt3dmath.Vec3{Y: 1}, nt3dmath.Vec3{X: maxX, Y: maxY, Z: baseZ}, nt3dmath.Vec3{X: minX, Y: maxY, Z: baseZ}, nt3dmath.Vec3{X: minX, Y: maxY, Z: topZ}, nt3dmath.Vec3{X: maxX, Y: maxY, Z: topZ}},
		// West (-X)
		{nt3dmath.Vec3{X: -1}, nt3dmath.Vec3{X: minX, Y: maxY, Z: baseZ}, nt3dmath.Vec3{X: minX, Y: minY, Z: baseZ}, nt3dmath.Vec3{X: minX, Y: minY, Z: topZ}, nt3dmath.Vec3{X: minX, Y: maxY, Z: topZ}},
	}
	for _, f := range faces {
		o := uint32(len(dst.Vertices))
		dst.Vertices = append(dst.Vertices,
			nt3d.Vertex{Position: f.p0, Normal: f.n, Color: c},
			nt3d.Vertex{Position: f.p1, Normal: f.n, Color: c},
			nt3d.Vertex{Position: f.p2, Normal: f.n, Color: c},
			nt3d.Vertex{Position: f.p3, Normal: f.n, Color: c},
		)
		dst.Indices = append(dst.Indices, o, o+1, o+2, o, o+2, o+3)
	}
}

func (a *CitySceneAdapter) toonStyle(rim float32) nt3d.ToonStyle {
	if !a.ToonOn {
		return nt3d.ToonStyle{}
	}
	return nt3d.ToonStyle{
		Bands:    3,
		Softness: 0.08,
		Shade:    cityShadeColor,
		Rim:      rim,
	}
}

// ApplyStyle updates the cel-shading (toon), outline/crease styles, and zone LODs on the scene.
func (a *CitySceneAdapter) ApplyStyle() error {
	if err := a.scene.SetToon(nt3d.Root, a.toonStyle(0)); err != nil {
		return err
	}
	if err := a.scene.SetToon(a.actorsGroup, a.toonStyle(0.28)); err != nil {
		return err
	}
	var ink nt3d.OutlineStyle
	if a.OutlinesOn {
		ink = nt3d.OutlineStyle{Width: 2, Color: cityInkColor, Crease: 30}
	}
	if err := a.scene.SetOutline(a.actorsGroup, ink); err != nil {
		return err
	}
	return a.applyZoneLODs()
}

// Sync updates all actor nodes, A* path lines, and selection markers from the simulation world.
func (a *CitySceneAdapter) Sync(sim *CitySim, selectedID ntactor.ActorID, hideMarker bool) {
	w := sim.World
	seen := make(map[ntactor.ActorID]bool, w.Count())
	var pathLines []nt3d.Vertex

	for _, act := range w.Actors() {
		seen[act.ID] = true
		st, _ := act.State.(*ActorBrainState)
		variant := a.variantForActor(act, st)

		node, exists := a.actorNodes[act.ID]
		if !exists {
			sg := a.sharedForVariant(variant, st)
			var err error
			node, err = a.scene.Add(a.actorsGroup, fmt.Sprintf("actor-%d", act.ID))
			if err != nil {
				continue
			}
			_ = a.scene.SetNodeShared(node, sg)
			_ = a.scene.SetToon(node, a.toonStyle(0.28))
			a.actorNodes[act.ID] = node
			a.nodeToActor[node] = act.ID
			a.actorVariant[act.ID] = variant
		} else if a.actorVariant[act.ID] != variant {
			sg := a.sharedForVariant(variant, st)
			_ = a.scene.SetNodeShared(node, sg)
			_ = a.scene.SetToon(node, a.toonStyle(0.28))
			a.actorVariant[act.ID] = variant
		}

		pos := nt3dmath.Vec3{
			X: float32(act.Position.X),
			Y: float32(act.Position.Y),
			Z: float32(act.Position.Z),
		}
		yaw := 0.0
		if st != nil {
			yaw = st.Heading
		}
		if act.Tag == string(RoleBeacon) {
			pos.Z = float32(1.4 + 0.25*math.Sin(w.SimTime()*4.0))
			yaw = w.SimTime() * 2.5
		}
		_ = a.scene.SetTransform(node, nt3dmath.Translation(pos).Mul(nt3dmath.RotationZ(yaw)))

		// Draw active navigation path lines if enabled (or always for the selected actor).
		if st != nil && st.Follow != nil && len(st.Follow.Path) > 0 && (a.ShowPaths || act.ID == selectedID) {
			lineCol := a.pathColorForActor(act, st, act.ID == selectedID)
			zLift := float32(0.18)
			if act.ID == selectedID {
				zLift = 0.28
			}
			prev := nt3dmath.Vec3{X: float32(act.Position.X), Y: float32(act.Position.Y), Z: zLift}
			for i := st.Follow.CurrentIndex; i < len(st.Follow.Path); i++ {
				wp := st.Follow.Path[i]
				next := nt3dmath.Vec3{X: float32(wp.X), Y: float32(wp.Y), Z: zLift}
				pathLines = append(pathLines,
					nt3d.Vertex{Position: prev, Color: lineCol},
					nt3d.Vertex{Position: next, Color: lineCol},
				)
				prev = next
			}
		}
	}

	for id, node := range a.actorNodes {
		if !seen[id] {
			_ = a.scene.Remove(node)
			delete(a.actorNodes, id)
			delete(a.nodeToActor, node)
			delete(a.actorVariant, id)
		}
	}

	if len(pathLines) > 0 {
		_ = a.scene.SetNodeGeometry(a.pathsNode, nt3d.Geometry{
			Lines:     pathLines,
			LineWidth: 2,
		})
		_ = a.scene.SetVisible(a.pathsNode, true)
	} else {
		_ = a.scene.SetVisible(a.pathsNode, false)
	}

	// Update overhead selection ring around the currently tracked actor using SetVisible.
	if sel := w.ActorByID(selectedID); sel != nil && !hideMarker {
		ringPos := nt3dmath.Vec3{
			X: float32(sel.Position.X),
			Y: float32(sel.Position.Y),
			Z: 0.22,
		}
		_ = a.scene.SetTransform(a.markerNode, nt3dmath.Translation(ringPos))
		_ = a.scene.SetVisible(a.markerNode, true)
	} else {
		_ = a.scene.SetVisible(a.markerNode, false)
	}
}

// ActorIDForNode resolves a picked nt3d.NodeID back to its ntactor.ActorID.
func (a *CitySceneAdapter) ActorIDForNode(node nt3d.NodeID) (ntactor.ActorID, bool) {
	id, ok := a.nodeToActor[node]
	return id, ok
}

func (a *CitySceneAdapter) variantForActor(act *ntactor.Actor, st *ActorBrainState) string {
	if st == nil {
		return act.Tag
	}
	switch st.Role {
	case RoleVendor:
		return fmt.Sprintf("vendor:%d", st.ColorIdx%len(a.vendorShared))
	case RoleCar:
		return fmt.Sprintf("car:%d", st.ColorIdx%len(a.carShared))
	case RoleMotorcycle:
		return fmt.Sprintf("moto:%d", st.ColorIdx%len(a.motoShared))
	case RolePedestrian:
		if st.Urgent {
			return "ped:urgent"
		}
		if st.Utility != nil && st.Utility.SelectedName() == "visit_vendor" {
			return "ped:vendor"
		}
		return "ped:stroll"
	default:
		return "beacon"
	}
}

func (a *CitySceneAdapter) sharedForVariant(variant string, st *ActorBrainState) *nt3d.SharedGeometry {
	idx := 0
	if st != nil {
		idx = st.ColorIdx
	}
	switch {
	case variant == "ped:urgent":
		return a.pedUrgent
	case variant == "ped:vendor":
		return a.pedVendor
	case variant == "ped:stroll":
		return a.pedStroll
	case variant == "beacon":
		return a.beaconShared
	case len(variant) >= 7 && variant[:7] == "vendor:":
		return a.vendorShared[idx%len(a.vendorShared)]
	case len(variant) >= 4 && variant[:4] == "car:":
		return a.carShared[idx%len(a.carShared)]
	case len(variant) >= 5 && variant[:5] == "moto:":
		return a.motoShared[idx%len(a.motoShared)]
	default:
		return a.pedStroll
	}
}

func (a *CitySceneAdapter) pathColorForActor(act *ntactor.Actor, st *ActorBrainState, selected bool) color.RGBA {
	if selected {
		return color.RGBA{255, 238, 72, 255}
	}
	switch st.Role {
	case RoleCar:
		return color.RGBA{245, 196, 48, 180}
	case RoleMotorcycle:
		return color.RGBA{72, 232, 136, 200}
	case RolePedestrian:
		if st.Urgent {
			return color.RGBA{255, 96, 72, 220}
		}
		return color.RGBA{96, 204, 250, 190}
	default:
		return color.RGBA{255, 255, 255, 180}
	}
}

// ComputeActorCamera computes the 3rd-person Chase or 1st-person POV camera for act.
func ComputeActorCamera(base nt3d.Camera, cm *CityMap, act *ntactor.Actor, mode CameraMode, yawOffsetDeg, pitchOffsetDeg float64) nt3d.Camera {
	if act == nil || mode == CamModeOrbit {
		return base
	}
	st, _ := act.State.(*ActorBrainState)
	heading := 0.0
	if st != nil {
		heading = st.Heading
	}
	yaw := heading + yawOffsetDeg*math.Pi/180.0
	pitch := pitchOffsetDeg * math.Pi / 180.0

	fwd := nt3dmath.Vec3{
		X: float32(math.Cos(yaw) * math.Cos(pitch)),
		Y: float32(math.Sin(yaw) * math.Cos(pitch)),
		Z: float32(math.Sin(pitch)),
	}.Normalize()

	pos := nt3dmath.Vec3{
		X: float32(act.Position.X),
		Y: float32(act.Position.Y),
		Z: float32(act.Position.Z),
	}

	cam := base
	cam.Projection = nt3d.Perspective

	if mode == CamModeChase {
		chaseDist := float32(13.0)
		chaseHeight := float32(5.2)
		if st != nil && st.Role == RoleCar {
			chaseDist = 15.5
			chaseHeight = 5.8
		}
		horizFwd := nt3dmath.Vec3{X: float32(math.Cos(yaw)), Y: float32(math.Sin(yaw)), Z: 0}
		eye := pos.Sub(horizFwd.Scale(chaseDist)).Add(nt3dmath.Vec3{Z: chaseHeight})
		if cm != nil {
			for step := 1.0; step >= 0.25; step -= 0.15 {
				cand := pos.Sub(horizFwd.Scale(chaseDist * float32(step))).Add(nt3dmath.Vec3{Z: chaseHeight})
				if !cm.InsideAnyBuilding(ntactor.Vec3{X: float64(cand.X), Y: float64(cand.Y), Z: float64(cand.Z)}, 1.2) {
					eye = cand
					break
				}
			}
		}
		target := pos.Add(horizFwd.Scale(8.0)).Add(nt3dmath.Vec3{Z: 1.8})
		cam = cam.LookDirection(eye, target.Sub(eye))
		cam.YFOV = 62 * math.Pi / 180
		cam.Near = 0.8
		cam.Far = 2500
		return cam
	}

	// 1st-Person Street-Level POV: place eye just in front of actor's head/windshield
	// so the actor's own mesh never occludes the camera.
	eyeHeight := float32(2.15)
	forwardClearance := float32(0.75)
	if st != nil {
		switch st.Role {
		case RoleCar:
			eyeHeight = 1.95
			forwardClearance = 2.65
		case RoleMotorcycle:
			eyeHeight = 2.05
			forwardClearance = 1.50
		case RoleVendor:
			eyeHeight = 2.25
			forwardClearance = 1.55
		}
	}
	bodyFwd := nt3dmath.Vec3{X: float32(math.Cos(heading)), Y: float32(math.Sin(heading)), Z: 0}
	eye := pos.Add(bodyFwd.Scale(forwardClearance)).Add(nt3dmath.Vec3{Z: eyeHeight})
	cam = cam.LookDirection(eye, fwd)
	cam.YFOV = 68 * math.Pi / 180
	cam.Near = 0.5
	cam.Far = 2500
	return cam
}

type meshPart struct {
	geo       nt3d.Geometry
	transform nt3dmath.Mat4
}

func mergeParts(drop nt3d.DropShadow, parts ...meshPart) (*nt3d.SharedGeometry, error) {
	transformed := make([]nt3d.Geometry, 0, len(parts))
	for _, p := range parts {
		tg, err := nt3d.TransformGeometry(p.geo, p.transform)
		if err != nil {
			return nil, err
		}
		transformed = append(transformed, tg)
	}
	merged, err := nt3d.MergeGeometry(transformed...)
	if err != nil {
		return nil, err
	}
	merged.DropShadow = drop
	return nt3d.NewSharedGeometry(merged)
}

func (a *CitySceneAdapter) buildActorArchetypes() error {
	actorShadow := nt3d.DropShadow{Strength: 0.35, FixedFloor: true, FloorZ: 0.08}
	var err error
	if a.pedStroll, err = buildPedestrianShared(color.RGBA{82, 194, 242, 255}, actorShadow); err != nil {
		return err
	}
	if a.pedVendor, err = buildPedestrianShared(color.RGBA{250, 198, 68, 255}, actorShadow); err != nil {
		return err
	}
	if a.pedUrgent, err = buildPedestrianShared(color.RGBA{255, 98, 72, 255}, actorShadow); err != nil {
		return err
	}
	for i := range a.vendorShared {
		if a.vendorShared[i], err = buildVendorStallShared(vendorCanopyPalette[i%len(vendorCanopyPalette)], actorShadow); err != nil {
			return err
		}
	}
	for i := range a.carShared {
		if a.carShared[i], err = buildCarShared(carPalette[i%len(carPalette)], actorShadow); err != nil {
			return err
		}
	}
	for i := range a.motoShared {
		if a.motoShared[i], err = buildMotorcycleShared(motoPalette[i%len(motoPalette)], actorShadow); err != nil {
			return err
		}
	}
	beaconGeo, err := nt3d.BuildTorus(nt3d.Torus{
		MajorRadius: 1.2,
		MinorRadius: 0.35,
		Segments:    24,
		Sides:       12,
		Color:       color.RGBA{255, 218, 68, 255},
	})
	if err != nil {
		return err
	}
	beaconGeo.DropShadow = actorShadow
	if a.beaconShared, err = nt3d.NewSharedGeometry(beaconGeo); err != nil {
		return err
	}

	markerGeo, err := nt3d.BuildTorus(nt3d.Torus{
		MajorRadius: 2.2,
		MinorRadius: 0.18,
		Segments:    28,
		Sides:       10,
		Color:       color.RGBA{255, 242, 82, 255},
	})
	if err != nil {
		return err
	}
	if a.markerShared, err = nt3d.NewSharedGeometry(markerGeo); err != nil {
		return err
	}
	return nil
}

func buildPedestrianParts(coatColor color.RGBA) ([]meshPart, error) {
	torso, err := nt3d.BuildCylinder(nt3d.Cylinder{
		BottomRadius: 0.48,
		TopRadius:    0.34,
		Height:       1.55,
		Segments:     14,
		Color:        coatColor,
	})
	if err != nil {
		return nil, err
	}
	head, err := nt3d.BuildSphere(nt3d.Sphere{
		Radius:   0.36,
		Segments: 14,
		Rings:    10,
		Color:    color.RGBA{244, 214, 188, 255},
	})
	if err != nil {
		return nil, err
	}
	return []meshPart{
		{geo: torso, transform: nt3dmath.Translation(nt3dmath.Vec3{Z: 0.80})},
		{geo: head, transform: nt3dmath.Translation(nt3dmath.Vec3{Z: 1.92})},
	}, nil
}

func buildPedestrianShared(coatColor color.RGBA, drop nt3d.DropShadow) (*nt3d.SharedGeometry, error) {
	parts, err := buildPedestrianParts(coatColor)
	if err != nil {
		return nil, err
	}
	return mergeParts(drop, parts...)
}

func buildVendorStallShared(canopyColor color.RGBA, drop nt3d.DropShadow) (*nt3d.SharedGeometry, error) {
	cart, err := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:  nt3dmath.Vec3{X: 2.2, Y: 1.4, Z: 1.15},
		Color: color.RGBA{218, 142, 78, 255},
	})
	if err != nil {
		return nil, err
	}
	counter, err := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:  nt3dmath.Vec3{X: 2.4, Y: 1.6, Z: 0.16},
		Color: color.RGBA{242, 238, 228, 255},
	})
	if err != nil {
		return nil, err
	}
	pole, err := nt3d.BuildCylinder(nt3d.Cylinder{
		BottomRadius: 0.09,
		TopRadius:    0.09,
		Height:       2.6,
		Segments:     10,
		Color:        color.RGBA{180, 186, 196, 255},
	})
	if err != nil {
		return nil, err
	}
	canopy, err := nt3d.BuildCylinder(nt3d.Cylinder{
		BottomRadius: 2.05,
		TopRadius:    0.12,
		Height:       0.95,
		Segments:     16,
		Color:        canopyColor,
	})
	if err != nil {
		return nil, err
	}
	personParts, err := buildPedestrianParts(canopyColor)
	if err != nil {
		return nil, err
	}
	parts := []meshPart{
		{geo: cart, transform: nt3dmath.Translation(nt3dmath.Vec3{Z: 0.58})},
		{geo: counter, transform: nt3dmath.Translation(nt3dmath.Vec3{Z: 1.22})},
		{geo: pole, transform: nt3dmath.Translation(nt3dmath.Vec3{Z: 1.85})},
		{geo: canopy, transform: nt3dmath.Translation(nt3dmath.Vec3{Z: 3.25})},
	}
	for _, pp := range personParts {
		parts = append(parts, meshPart{
			geo:       pp.geo,
			transform: nt3dmath.Translation(nt3dmath.Vec3{X: -1.15, Y: 0, Z: 0}).Mul(pp.transform),
		})
	}
	return mergeParts(drop, parts...)
}

func buildCarShared(bodyColor color.RGBA, drop nt3d.DropShadow) (*nt3d.SharedGeometry, error) {
	chassis, err := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:  nt3dmath.Vec3{X: 4.6, Y: 2.1, Z: 0.92},
		Color: bodyColor,
	})
	if err != nil {
		return nil, err
	}
	cabin, err := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:  nt3dmath.Vec3{X: 2.3, Y: 1.78, Z: 0.78},
		Color: color.RGBA{58, 72, 92, 255},
	})
	if err != nil {
		return nil, err
	}
	bumper, err := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:  nt3dmath.Vec3{X: 0.22, Y: 1.7, Z: 0.34},
		Color: color.RGBA{255, 248, 210, 255},
	})
	if err != nil {
		return nil, err
	}
	wheel, err := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:  nt3dmath.Vec3{X: 0.85, Y: 0.32, Z: 0.72},
		Color: color.RGBA{34, 38, 44, 255},
	})
	if err != nil {
		return nil, err
	}
	return mergeParts(drop,
		meshPart{geo: chassis, transform: nt3dmath.Translation(nt3dmath.Vec3{Z: 0.68})},
		meshPart{geo: cabin, transform: nt3dmath.Translation(nt3dmath.Vec3{X: -0.25, Z: 1.48})},
		meshPart{geo: bumper, transform: nt3dmath.Translation(nt3dmath.Vec3{X: 2.28, Z: 0.68})},
		meshPart{geo: wheel, transform: nt3dmath.Translation(nt3dmath.Vec3{X: 1.35, Y: 1.05, Z: 0.38})},
		meshPart{geo: wheel, transform: nt3dmath.Translation(nt3dmath.Vec3{X: 1.35, Y: -1.05, Z: 0.38})},
		meshPart{geo: wheel, transform: nt3dmath.Translation(nt3dmath.Vec3{X: -1.35, Y: 1.05, Z: 0.38})},
		meshPart{geo: wheel, transform: nt3dmath.Translation(nt3dmath.Vec3{X: -1.35, Y: -1.05, Z: 0.38})},
	)
}

func buildMotorcycleShared(bikeColor color.RGBA, drop nt3d.DropShadow) (*nt3d.SharedGeometry, error) {
	frameGeo, err := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:  nt3dmath.Vec3{X: 2.35, Y: 0.58, Z: 0.72},
		Color: bikeColor,
	})
	if err != nil {
		return nil, err
	}
	wheelGeo, err := nt3d.BuildCuboid(nt3d.Cuboid{
		Size:  nt3dmath.Vec3{X: 0.72, Y: 0.28, Z: 0.72},
		Color: color.RGBA{32, 36, 42, 255},
	})
	if err != nil {
		return nil, err
	}
	riderTorso, err := nt3d.BuildCylinder(nt3d.Cylinder{
		BottomRadius: 0.30,
		TopRadius:    0.24,
		Height:       0.95,
		Segments:     12,
		Color:        color.RGBA{48, 56, 72, 255},
	})
	if err != nil {
		return nil, err
	}
	helmet, err := nt3d.BuildSphere(nt3d.Sphere{
		Radius:   0.30,
		Segments: 12,
		Rings:    10,
		Color:    bikeColor,
	})
	if err != nil {
		return nil, err
	}
	return mergeParts(drop,
		meshPart{geo: frameGeo, transform: nt3dmath.Translation(nt3dmath.Vec3{Z: 0.58})},
		meshPart{geo: wheelGeo, transform: nt3dmath.Translation(nt3dmath.Vec3{X: 0.88, Z: 0.38})},
		meshPart{geo: wheelGeo, transform: nt3dmath.Translation(nt3dmath.Vec3{X: -0.88, Z: 0.38})},
		meshPart{geo: riderTorso, transform: nt3dmath.Translation(nt3dmath.Vec3{X: -0.1, Z: 1.28})},
		meshPart{geo: helmet, transform: nt3dmath.Translation(nt3dmath.Vec3{X: 0.05, Z: 1.90})},
	)
}

func buildQuadGeometry(minX, minY, maxX, maxY, z float32, c color.RGBA) nt3d.Geometry {
	up := nt3dmath.Vec3{Z: 1}
	g := nt3d.Geometry{
		Vertices: []nt3d.Vertex{
			{Position: nt3dmath.Vec3{X: minX, Y: minY, Z: z}, Normal: up, Color: c},
			{Position: nt3dmath.Vec3{X: maxX, Y: minY, Z: z}, Normal: up, Color: c},
			{Position: nt3dmath.Vec3{X: maxX, Y: maxY, Z: z}, Normal: up, Color: c},
			{Position: nt3dmath.Vec3{X: minX, Y: maxY, Z: z}, Normal: up, Color: c},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	g.Bounds = nt3d.GeometryBounds(g)
	return g
}

func buildSegmentRibbons(segs []PathSegment, z float32, c color.RGBA) nt3d.Geometry {
	var merged city.Mesh
	byWidth := make(map[float64][][]city.Vec3)
	var widths []float64
	for _, seg := range segs {
		w := seg.Width
		if w <= 0 {
			w = 3.0
		}
		dx := seg.B.X - seg.A.X
		dy := seg.B.Y - seg.A.Y
		l := math.Hypot(dx, dy)
		if l <= 1e-4 {
			continue
		}
		// Extend endpoints slightly by w*0.5 so road/sidewalk corners overlap cleanly.
		extX := dx * (w * 0.5) / l
		extY := dy * (w * 0.5) / l
		if _, ok := byWidth[w]; !ok {
			widths = append(widths, w)
		}
		byWidth[w] = append(byWidth[w], []city.Vec3{
			{X: seg.A.X - extX, Y: seg.A.Y - extY, Z: 0},
			{X: seg.B.X + extX, Y: seg.B.Y + extY, Z: 0},
		})
	}
	for _, w := range widths {
		m := city.BuildRibbonMesh(byWidth[w], w, float64(z), c)
		base := uint32(len(merged.Vertices))
		merged.Vertices = append(merged.Vertices, m.Vertices...)
		for _, idx := range m.Indices {
			merged.Indices = append(merged.Indices, base+idx)
		}
	}
	return cityMeshToNT3D(merged)
}

func buildCrosswalkZebras(segs []PathSegment, z float32, c color.RGBA) nt3d.Geometry {
	return buildSegmentRibbons(segs, z, c)
}
