// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"math"

	"nimbleterminal.dev/ntactor"
)

// SurfaceKind describes the ground surface of a navigation grid cell.
type SurfaceKind uint8

const (
	SurfacePlaza SurfaceKind = iota
	SurfaceSidewalk
	SurfaceCrosswalk
	SurfaceRoad
	SurfaceBuilding
)

func (s SurfaceKind) String() string {
	switch s {
	case SurfaceSidewalk:
		return "SIDEWALK"
	case SurfaceCrosswalk:
		return "CROSSWALK"
	case SurfaceRoad:
		return "ROAD"
	case SurfaceBuilding:
		return "BUILDING"
	default:
		return "PLAZA"
	}
}

// CityNav holds both the road waypoint graph for vehicles and the dual-policy
// weighted cost grids for pedestrians.
type CityNav struct {
	RoadGraph           *ntactor.WaypointGraph
	RoadNodes           []ntactor.NodeID
	EntryNodes          []ntactor.NodeID
	PerimeterEntryNodes []ntactor.NodeID
	OutNeighbors        map[ntactor.NodeID][]ntactor.NodeID
	CarefulGrid         *ntactor.GridMap
	UrgentGrid          *ntactor.GridMap
	surfaces            []SurfaceKind
}

type boundedSeg struct {
	seg                    PathSegment
	minX, minY, maxX, maxY float64
}

func makeBoundedSegs(segs []PathSegment, scale float64) []boundedSeg {
	out := make([]boundedSeg, len(segs))
	for i, s := range segs {
		r := s.Width*scale + 0.1
		out[i] = boundedSeg{
			seg:  s,
			minX: math.Min(s.A.X, s.B.X) - r,
			minY: math.Min(s.A.Y, s.B.Y) - r,
			maxX: math.Max(s.A.X, s.B.X) + r,
			maxY: math.Max(s.A.Y, s.B.Y) + r,
		}
	}
	return out
}

// BuildCityNav constructs the vehicle road graph and pedestrian navigation grids from cm.
func BuildCityNav(cm *CityMap) *CityNav {
	cellSize := 1.25
	if cm.HalfExtent > 160 {
		cellSize = 1.6
	}
	width := int(math.Ceil((cm.Max.X - cm.Min.X) / cellSize))
	height := int(math.Ceil((cm.Max.Y - cm.Min.Y) / cellSize))
	origin := ntactor.Vec3{X: cm.Min.X, Y: cm.Min.Y, Z: 0}

	careful := ntactor.NewGridMap(width, height, cellSize, origin)
	urgent := ntactor.NewGridMap(width, height, cellSize, origin)
	surfaces := make([]SurfaceKind, width*height)

	cwBounds := makeBoundedSegs(cm.Crosswalks, 0.65)
	rdBounds := makeBoundedSegs(cm.RoadSegs, 0.50)
	swBounds := makeBoundedSegs(cm.Sidewalks, 0.60)

	for cy := 0; cy < height; cy++ {
		for cx := 0; cx < width; cx++ {
			pos := careful.CellToWorld(cx, cy)
			idx := cy*width + cx

			if cm.InsideAnyBuilding(pos, 0.55) {
				surfaces[idx] = SurfaceBuilding
				careful.SetWall(cx, cy, true)
				urgent.SetWall(cx, cy, true)
				continue
			}

			// Determine surface priority: Crosswalk > Sidewalk (if outside road core) > Road > Plaza
			onCrosswalk := false
			for _, b := range cwBounds {
				if pos.X < b.minX || pos.X > b.maxX || pos.Y < b.minY || pos.Y > b.maxY {
					continue
				}
				if pointToSegmentDist(pos, b.seg.A, b.seg.B) <= b.seg.Width*0.65 {
					onCrosswalk = true
					break
				}
			}

			onRoad := false
			if !onCrosswalk {
				for _, b := range rdBounds {
					if pos.X < b.minX || pos.X > b.maxX || pos.Y < b.minY || pos.Y > b.maxY {
						continue
					}
					if pointToSegmentDist(pos, b.seg.A, b.seg.B) <= b.seg.Width*0.50 {
						onRoad = true
						break
					}
				}
			}

			onSidewalk := false
			if !onCrosswalk && !onRoad {
				for _, b := range swBounds {
					if pos.X < b.minX || pos.X > b.maxX || pos.Y < b.minY || pos.Y > b.maxY {
						continue
					}
					if pointToSegmentDist(pos, b.seg.A, b.seg.B) <= b.seg.Width*0.60 {
						onSidewalk = true
						break
					}
				}
			}

			switch {
			case onCrosswalk:
				surfaces[idx] = SurfaceCrosswalk
				careful.SetCost(cx, cy, 1.25)
				urgent.SetCost(cx, cy, 1.15)
			case onRoad:
				surfaces[idx] = SurfaceRoad
				// Careful pedestrians strongly avoid stepping into roadbeds unless at a crosswalk;
				// urgent pedestrians treat roads as a viable shortcut (jaywalking).
				careful.SetCost(cx, cy, 9.5)
				urgent.SetCost(cx, cy, 1.65)
			case onSidewalk:
				surfaces[idx] = SurfaceSidewalk
				careful.SetCost(cx, cy, 1.0)
				urgent.SetCost(cx, cy, 1.0)
			default:
				surfaces[idx] = SurfacePlaza
				careful.SetCost(cx, cy, 2.2)
				urgent.SetCost(cx, cy, 1.4)
			}
		}
	}

	roadGraph, roadNodes, entryNodes, perimEntries, outNeighbors := buildRoadWaypointGraph(cm, careful)
	return &CityNav{
		RoadGraph:           roadGraph,
		RoadNodes:           roadNodes,
		EntryNodes:          entryNodes,
		PerimeterEntryNodes: perimEntries,
		OutNeighbors:        outNeighbors,
		CarefulGrid:         careful,
		UrgentGrid:          urgent,
		surfaces:            surfaces,
	}
}

// SurfaceAt returns the surface classification at world position pos.
func (n *CityNav) SurfaceAt(pos ntactor.Vec3) SurfaceKind {
	cx, cy, ok := n.CarefulGrid.WorldToCell(pos)
	if !ok {
		return SurfacePlaza
	}
	return n.surfaces[cy*n.CarefulGrid.Width()+cx]
}

// SnapToPassable finds the nearest non-building cell center to pos.
func (n *CityNav) SnapToPassable(pos ntactor.Vec3) (ntactor.Vec3, bool) {
	cx, cy, ok := n.CarefulGrid.WorldToCell(pos)
	if !ok {
		cx = max(0, min(n.CarefulGrid.Width()-1, cx))
		cy = max(0, min(n.CarefulGrid.Height()-1, cy))
	}
	if !n.CarefulGrid.IsWall(cx, cy) {
		return n.CarefulGrid.CellToWorld(cx, cy), true
	}
	for radius := 1; radius <= 12; radius++ {
		for dy := -radius; dy <= radius; dy++ {
			for dx := -radius; dx <= radius; dx++ {
				nx, ny := cx+dx, cy+dy
				if n.CarefulGrid.InBounds(nx, ny) && !n.CarefulGrid.IsWall(nx, ny) {
					idx := ny*n.CarefulGrid.Width() + nx
					if n.surfaces[idx] == SurfaceSidewalk || n.surfaces[idx] == SurfacePlaza {
						return n.CarefulGrid.CellToWorld(nx, ny), true
					}
				}
			}
		}
	}
	return pos, false
}

// PlanPedestrianPath plans a world-space path for a pedestrian. When urgent is false,
// it plans on CarefulGrid (preferring sidewalks and crosswalks). When urgent is true,
// it plans on UrgentGrid (allowing jaywalking across streets when shorter).
func (n *CityNav) PlanPedestrianPath(from, to ntactor.Vec3, urgent bool) ([]ntactor.Vec3, bool) {
	start, okS := n.SnapToPassable(from)
	goal, okG := n.SnapToPassable(to)
	if !okS || !okG {
		return nil, false
	}
	grid := n.CarefulGrid
	// Notice: we disable post-A* line-of-sight string-pulling on CarefulGrid because
	// HasLineOfSight only checks walls (buildings), not weighted road costs, and would
	// otherwise string-pull sidewalk paths diagonally across roads!
	smooth := urgent
	if urgent {
		grid = n.UrgentGrid
	}
	path, ok := grid.FindWorldPath(start, goal, smooth)
	if !ok || len(path) == 0 {
		return nil, false
	}
	// Lightly decimate collinear sidewalk steps while keeping corners intact.
	if !urgent && len(path) > 3 {
		path = simplifySidewalkPath(path, n)
	}
	return path, true
}

func simplifySidewalkPath(path []ntactor.Vec3, nav *CityNav) []ntactor.Vec3 {
	if len(path) <= 2 {
		return path
	}
	out := make([]ntactor.Vec3, 0, len(path))
	anchor := 0
	out = append(out, path[anchor])
	for anchor < len(path)-1 {
		furthest := anchor + 1
		maxProbe := min(len(path)-1, anchor+6)
		for probe := maxProbe; probe > anchor+1; probe-- {
			if canStraightStepCareful(path[anchor], path[probe], nav) {
				furthest = probe
				break
			}
		}
		out = append(out, path[furthest])
		anchor = furthest
	}
	return out
}

func canStraightStepCareful(a, b ntactor.Vec3, nav *CityNav) bool {
	if !nav.CarefulGrid.HasLineOfSight(a, b) {
		return false
	}
	startRoad := nav.SurfaceAt(a) == SurfaceRoad
	endRoad := nav.SurfaceAt(b) == SurfaceRoad
	dist := a.Dist(b)
	steps := int(math.Ceil(dist/0.8)) + 1
	for i := 1; i < steps; i++ {
		t := float64(i) / float64(steps)
		p := a.Lerp(b, t)
		s := nav.SurfaceAt(p)
		if s == SurfaceBuilding {
			return false
		}
		if s == SurfaceRoad && !startRoad && !endRoad {
			return false
		}
	}
	return true
}

func buildRoadWaypointGraph(cm *CityMap, grid *ntactor.GridMap) (
	*ntactor.WaypointGraph,
	[]ntactor.NodeID,
	[]ntactor.NodeID,
	[]ntactor.NodeID,
	map[ntactor.NodeID][]ntactor.NodeID,
) {
	g := ntactor.NewWaypointGraph()
	osmToGraph := make(map[int64]ntactor.NodeID)
	var allNodes []ntactor.NodeID

	addOrGetNode := func(osmID int64, pos ntactor.Vec3) (ntactor.NodeID, bool) {
		if osmID != 0 {
			if id, ok := osmToGraph[osmID]; ok {
				return id, true
			}
		}
		if pos.X < cm.Min.X+4 || pos.X > cm.Max.X-4 || pos.Y < cm.Min.Y+4 || pos.Y > cm.Max.Y-4 {
			return ntactor.InvalidNodeID, false
		}
		cx, cy, ok := grid.WorldToCell(pos)
		if !ok || grid.IsWall(cx, cy) {
			return ntactor.InvalidNodeID, false
		}
		// Merge with existing graph node if within 2.5m (intersection weld).
		for _, existing := range allNodes {
			if g.Position(existing).Dist(pos) <= 2.5 {
				if osmID != 0 {
					osmToGraph[osmID] = existing
				}
				return existing, true
			}
		}
		id := g.AddNode(ntactor.Vec3{X: pos.X, Y: pos.Y, Z: 0.1})
		if osmID != 0 {
			osmToGraph[osmID] = id
		}
		allNodes = append(allNodes, id)
		return id, true
	}

	outNeighbors := make(map[ntactor.NodeID][]ntactor.NodeID)
	inDegree := make(map[ntactor.NodeID]int)
	addDirected := func(u, v ntactor.NodeID, costMult float64) {
		for _, nb := range outNeighbors[u] {
			if nb == v {
				return
			}
		}
		g.AddEdge(u, v, costMult)
		outNeighbors[u] = append(outNeighbors[u], v)
		inDegree[v]++
	}

	for _, way := range cm.RoadWays {
		if len(way.Points) < 2 {
			continue
		}
		var wayNodes []ntactor.NodeID
		for i, pt := range way.Points {
			if id, ok := addOrGetNode(way.NodeIDs[i], pt); ok {
				wayNodes = append(wayNodes, id)
			}
		}
		for i := 1; i < len(wayNodes); i++ {
			u, v := wayNodes[i-1], wayNodes[i]
			if u == v || !grid.HasLineOfSight(g.Position(u), g.Position(v)) {
				continue
			}
			if way.OneWay {
				addDirected(u, v, 1.0)
			} else {
				addDirected(u, v, 1.0)
				addDirected(v, u, 1.0)
			}
		}
	}

	var entryNodes []ntactor.NodeID
	var perimEntries []ntactor.NodeID
	perimThresh := cm.HalfExtent * 0.62
	for _, n := range allNodes {
		if len(outNeighbors[n]) == 0 {
			continue
		}
		entryNodes = append(entryNodes, n)
		p := g.Position(n)
		if inDegree[n] == 0 || math.Abs(p.X) >= perimThresh || math.Abs(p.Y) >= perimThresh {
			perimEntries = append(perimEntries, n)
		}
	}
	if len(perimEntries) == 0 {
		perimEntries = entryNodes
	}

	return g, allNodes, entryNodes, perimEntries, outNeighbors
}
