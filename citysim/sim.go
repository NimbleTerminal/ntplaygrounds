// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"fmt"
	"math"

	"nimbleterminal.dev/ntactor"
)

// ActorRole identifies the archetype of an actor in the city simulation.
type ActorRole string

const (
	RoleVendor     ActorRole = "vendor"
	RolePedestrian ActorRole = "pedestrian"
	RoleCar        ActorRole = "car"
	RoleMotorcycle ActorRole = "motorcycle"
	RoleBeacon     ActorRole = "beacon"
)

var vendorNames = []string{
	"Flatiron Hot Dogs",
	"5th Ave Espresso",
	"Broadway Pretzels",
	"Madison Halal Cart",
	"23rd St Tacos",
	"Plaza Gelato",
}

// ActorBrainState holds per-actor simulation metadata, navigation paths, and HUD telemetry.
type ActorBrainState struct {
	Role        ActorRole
	Label       string
	Status      string
	Surface     SurfaceKind
	Urgent      bool
	Craving     float64
	WaitTimer   float64
	Heading     float64 // radians in XY plane
	ColorIdx    int
	ServedCount int

	// Navigation state
	Follow      *ntactor.FollowPathBehavior
	Utility     *ntactor.UtilitySelectorNode
	RoadNode    ntactor.NodeID
	GoalNode    ntactor.NodeID
	GoalPos     ntactor.Vec3
	TargetActor ntactor.ActorID
}

// CitySim wraps the city map, navigation layers, and deterministic ntactor.World.
type CitySim struct {
	Seed  uint64
	Map   *CityMap
	Nav   *CityNav
	World *ntactor.World
}

// NewCitySim constructs a populated city simulation with stationary vendors, pedestrians,
// cars, and motorcycles.
func NewCitySim(seed uint64, cm *CityMap, nav *CityNav) *CitySim {
	w := ntactor.NewWorld(ntactor.Config{
		Seed:        seed,
		Perception:  ntactor.NewGridIndex(6.0),
		LineOfSight: nav.CarefulGrid.HasLineOfSight,
	})
	sim := &CitySim{
		Seed:  seed,
		Map:   cm,
		Nav:   nav,
		World: w,
	}
	sim.registerEvents()
	sim.populateInitialActors()
	return sim
}

func (s *CitySim) registerEvents() {
	s.World.OnEvent("vendor", func(world *ntactor.World, ev ntactor.Event) {
		pos := ev.Vector
		if pos.LenSq() == 0 {
			rng := world.RNG()
			if len(s.Map.Landmarks) > 0 {
				pos = s.Map.Landmarks[rng.Intn(len(s.Map.Landmarks))]
			}
		}
		if snapped, ok := s.Nav.SnapToPassable(pos); ok {
			pos = snapped
		}
		idx := len(world.FindByTag(string(RoleVendor)))
		name := vendorNames[idx%len(vendorNames)]
		s.spawnVendor(pos, name, idx)
	})

	s.World.OnEvent("pedestrian", func(world *ntactor.World, _ ntactor.Event) {
		idx := len(world.FindByTag(string(RolePedestrian)))
		s.spawnPedestrian(idx)
	})

	s.World.OnEvent("car", func(world *ntactor.World, _ ntactor.Event) {
		idx := len(world.FindByTag(string(RoleCar)))
		s.spawnVehicle(RoleCar, idx)
	})

	s.World.OnEvent("motorcycle", func(world *ntactor.World, _ ntactor.Event) {
		idx := len(world.FindByTag(string(RoleMotorcycle)))
		s.spawnVehicle(RoleMotorcycle, idx)
	})

	s.World.OnEvent("beacon", func(world *ntactor.World, ev ntactor.Event) {
		// Remove existing beacons so there is one active street attraction at a time.
		for _, old := range world.FindByTag(string(RoleBeacon)) {
			world.Destroy(old.ID)
		}
		pos := ev.Vector
		if pos.LenSq() == 0 && len(s.Map.Landmarks) > 0 {
			pos = s.Map.Landmarks[world.RNG().Intn(len(s.Map.Landmarks))]
		}
		if snapped, ok := s.Nav.SnapToPassable(pos); ok {
			pos = snapped
		}
		pos.Z = 0.8
		world.Spawn(ntactor.Actor{
			Tag:      string(RoleBeacon),
			Position: pos,
			Radius:   1.0,
			Behavior: ntactor.BehaviorFunc(func(dt float64, self *ntactor.Actor, w *ntactor.World) {
				st := self.State.(*ActorBrainState)
				st.WaitTimer -= dt
				if st.WaitTimer <= 0 {
					w.Destroy(self.ID)
				}
			}),
			State: &ActorBrainState{
				Role:      RoleBeacon,
				Label:     "Street Event",
				Status:    "ACTIVE",
				WaitTimer: 18.0,
			},
		})
	})
}

func (s *CitySim) populateInitialActors() {
	for i, spot := range s.Map.VendorSpots {
		name := vendorNames[i%len(vendorNames)]
		s.spawnVendor(spot, name, i)
	}
	for i := 0; i < 24; i++ {
		s.spawnPedestrian(i)
	}
	for i := 0; i < 10; i++ {
		s.spawnVehicle(RoleCar, i)
	}
	for i := 0; i < 6; i++ {
		s.spawnVehicle(RoleMotorcycle, i)
	}
}

func (s *CitySim) spawnVendor(pos ntactor.Vec3, name string, idx int) {
	pos.Z = 0
	heading := float64(idx)*1.1 - 0.8
	st := &ActorBrainState{
		Role:     RoleVendor,
		Label:    name,
		Status:   "OPEN",
		Surface:  s.Nav.SurfaceAt(pos),
		Heading:  heading,
		ColorIdx: idx,
	}
	s.World.Spawn(ntactor.Actor{
		Tag:      string(RoleVendor),
		Position: pos,
		Radius:   1.5,
		Behavior: ntactor.BehaviorFunc(func(dt float64, self *ntactor.Actor, w *ntactor.World) {
			// Count nearby customers queuing or browsing at the stall.
			nearby := w.Neighbors(self.ID, 4.0)
			customers := 0
			for _, nb := range nearby {
				if nb.Tag == string(RolePedestrian) {
					customers++
				}
			}
			if customers > 0 {
				st.Status = fmt.Sprintf("SERVING (%d)", customers)
			} else {
				st.Status = "OPEN"
			}
		}),
		State: st,
	})
}

func (s *CitySim) spawnPedestrian(idx int) {
	if len(s.Map.Landmarks) == 0 {
		return
	}
	rng := s.World.RNG()
	start := s.Map.Landmarks[rng.Intn(len(s.Map.Landmarks))]
	start.X += rng.FloatRange(-1.2, 1.2)
	start.Y += rng.FloatRange(-1.2, 1.2)
	if snapped, ok := s.Nav.SnapToPassable(start); ok {
		start = snapped
	}

	follow := &ntactor.FollowPathBehavior{
		Speed:         3.2,
		MaxForce:      14.0,
		ArrivalRadius: 1.4,
	}
	st := &ActorBrainState{
		Role:     RolePedestrian,
		Label:    fmt.Sprintf("Ped #%d", idx+1),
		Status:   "STROLLING",
		Surface:  s.Nav.SurfaceAt(start),
		Craving:  rng.FloatRange(0.15, 0.85),
		Heading:  rng.FloatRange(-math.Pi, math.Pi),
		ColorIdx: idx,
		Follow:   follow,
	}

	util := ntactor.UtilitySelector(
		// Option 1: Rush to a user-dropped street event beacon if one is nearby.
		ntactor.UtilityOption{
			Name:   "watch_event",
			Weight: 1.25,
			Considerations: []ntactor.Consideration{
				{
					Name: "event_proximity",
					Min:  0,
					Max:  95,
					Curve: ntactor.ResponseCurve{
						Kind:   ntactor.CurveLinear,
						Invert: true,
					},
					Input: func(self *ntactor.Actor, w *ntactor.World) float64 {
						beacons := w.FindByTag(string(RoleBeacon))
						if len(beacons) == 0 {
							return 999
						}
						return self.Position.Dist(beacons[0].Position)
					},
				},
			},
			Node: ntactor.Action(func(dt float64, self *ntactor.Actor, w *ntactor.World) ntactor.NodeStatus {
				beacons := w.FindByTag(string(RoleBeacon))
				if len(beacons) == 0 {
					return ntactor.StatusFailure
				}
				b := beacons[0]
				st.Urgent = true
				if self.Position.Dist(b.Position) <= 3.5 {
					st.Status = "WATCHING EVENT"
					self.Velocity = ntactor.Vec3{}
					toBeacon := b.Position.Sub(self.Position)
					if toBeacon.LenSq() > 1e-4 {
						st.Heading = math.Atan2(toBeacon.Y, toBeacon.X)
					}
					return ntactor.StatusRunning
				}
				if st.TargetActor != b.ID || follow.Completed() || len(follow.Path) == 0 {
					path, ok := s.Nav.PlanPedestrianPath(self.Position, b.Position, true)
					if !ok {
						return ntactor.StatusFailure
					}
					follow.SetPath(path)
					st.TargetActor = b.ID
					st.GoalPos = b.Position
				}
				s.stepPedestrianAlongPath(dt, self, st, 4.2)
				return ntactor.StatusRunning
			}),
		},

		// Option 2: Visit a stationary street vendor when craving rises and one is reasonably close.
		ntactor.UtilityOption{
			Name:   "visit_vendor",
			Weight: 1.1,
			Considerations: []ntactor.Consideration{
				{
					Name:  "craving",
					Min:   0.0,
					Max:   1.0,
					Curve: ntactor.ResponseCurve{Kind: ntactor.CurveQuadratic, Exponent: 1.6},
					Input: func(_ *ntactor.Actor, _ *ntactor.World) float64 {
						return st.Craving
					},
				},
				{
					Name:  "vendor_distance",
					Min:   0.0,
					Max:   110.0,
					Curve: ntactor.ResponseCurve{Kind: ntactor.CurveSqrt, Invert: true},
					Input: func(self *ntactor.Actor, w *ntactor.World) float64 {
						v := nearestActorByTag(self.Position, w.FindByTag(string(RoleVendor)))
						if v == nil {
							return 999
						}
						return self.Position.Dist(v.Position)
					},
				},
			},
			Node: ntactor.Action(func(dt float64, self *ntactor.Actor, w *ntactor.World) ntactor.NodeStatus {
				v := nearestActorByTag(self.Position, w.FindByTag(string(RoleVendor)))
				if v == nil {
					return ntactor.StatusFailure
				}
				if st.WaitTimer > 0 {
					st.WaitTimer -= dt
					st.Status = "BUYING @ " + v.State.(*ActorBrainState).Label
					self.Velocity = ntactor.Vec3{}
					toVendor := v.Position.Sub(self.Position)
					if toVendor.LenSq() > 1e-4 {
						st.Heading = math.Atan2(toVendor.Y, toVendor.X)
					}
					if st.WaitTimer <= 0 {
						st.Craving = 0.05
						st.TargetActor = 0
						follow.SetPath(nil)
						v.State.(*ActorBrainState).ServedCount++
					}
					return ntactor.StatusRunning
				}
				if self.Position.Dist(v.Position) <= 2.6 {
					st.WaitTimer = 2.4
					self.Velocity = ntactor.Vec3{}
					return ntactor.StatusRunning
				}
				// High craving triggers urgent jaywalk-capable routing!
				wantUrgent := st.Craving >= 0.70
				if st.TargetActor != v.ID || st.Urgent != wantUrgent || follow.Completed() || len(follow.Path) == 0 {
					st.Urgent = wantUrgent
					path, ok := s.Nav.PlanPedestrianPath(self.Position, v.Position, st.Urgent)
					if !ok {
						return ntactor.StatusFailure
					}
					follow.SetPath(path)
					st.TargetActor = v.ID
					st.GoalPos = v.Position
				}
				speed := 3.4
				if st.Urgent {
					speed = 4.1
				}
				s.stepPedestrianAlongPath(dt, self, st, speed)
				return ntactor.StatusRunning
			}),
		},

		// Option 3: Stroll / commute between neighborhood sidewalk landmarks.
		ntactor.UtilityOption{
			Name:   "stroll",
			Weight: 0.55,
			Considerations: []ntactor.Consideration{
				{
					Name:  "baseline",
					Min:   0,
					Max:   1,
					Curve: ntactor.ResponseCurve{Kind: ntactor.CurveLinear},
					Input: func(_ *ntactor.Actor, _ *ntactor.World) float64 { return 0.8 },
				},
			},
			Node: ntactor.Action(func(dt float64, self *ntactor.Actor, w *ntactor.World) ntactor.NodeStatus {
				st.TargetActor = 0
				st.Urgent = false
				if follow.Completed() || len(follow.Path) == 0 {
					arng := w.ActorRNG(self.ID)
					for tries := 0; tries < 8; tries++ {
						goal := s.Map.Landmarks[arng.Intn(len(s.Map.Landmarks))]
						if goal.Dist(self.Position) < 18.0 {
							continue
						}
						if path, ok := s.Nav.PlanPedestrianPath(self.Position, goal, false); ok {
							follow.SetPath(path)
							st.GoalPos = goal
							break
						}
					}
				}
				s.stepPedestrianAlongPath(dt, self, st, 3.1)
				return ntactor.StatusRunning
			}),
		},
	)

	st.Utility = util
	s.World.Spawn(ntactor.Actor{
		Tag:      string(RolePedestrian),
		Position: start,
		Radius:   0.65,
		Behavior: ntactor.BehaviorFunc(func(dt float64, self *ntactor.Actor, w *ntactor.World) {
			st.Craving = math.Min(1.0, st.Craving+dt*0.022)
			util.Tick(dt, self, w)
			st.Surface = s.Nav.SurfaceAt(self.Position)
			self.Position.Z = 0
		}),
		State: st,
	})
}

func (s *CitySim) stepPedestrianAlongPath(dt float64, self *ntactor.Actor, st *ActorBrainState, baseSpeed float64) {
	follow := st.Follow
	if follow == nil || len(follow.Path) == 0 || follow.CurrentIndex >= len(follow.Path) {
		self.Velocity = ntactor.Vec3{}
		return
	}

	curSurface := s.Nav.SurfaceAt(self.Position)
	target := follow.Path[follow.CurrentIndex]
	toTarget := target.Sub(self.Position)
	stepCheck := self.Position.Add(toTarget.Normalize().Scale(1.6))
	nextSurface := s.Nav.SurfaceAt(stepCheck)

	// Curb check: if about to step from sidewalk/plaza into a road, check for oncoming vehicles.
	if curSurface != SurfaceRoad && (nextSurface == SurfaceRoad || nextSurface == SurfaceCrosswalk) {
		neighbors := s.World.Neighbors(self.ID, 10.5)
		for _, nb := range neighbors {
			if nb.Tag != string(RoleCar) && nb.Tag != string(RoleMotorcycle) {
				continue
			}
			if nb.Velocity.LenSq() < 0.25 {
				continue
			}
			toPed := self.Position.Sub(nb.Position)
			// Vehicle is approaching this pedestrian's crossing spot.
			if toPed.Dot(nb.Velocity.Normalize()) > 0.2 && toPed.Len() < 9.5 {
				self.Velocity = self.Velocity.Scale(0.2)
				st.Status = "YIELDING @ CURB"
				return
			}
		}
	}

	follow.Speed = baseSpeed
	follow.Tick(dt, self, s.World)

	// Blend reciprocal pedestrian separation so crowds on sidewalks don't overlap.
	neighbors := s.World.Neighbors(self.ID, 2.4)
	avoid := ntactor.SteerAvoidActors(self, neighbors, 1.2, baseSpeed)
	if avoid.LenSq() > 0 {
		cand := self.Position.Add(avoid.Normalize().Scale(0.8))
		if cx, cy, ok := s.Nav.CarefulGrid.WorldToCell(cand); ok && !s.Nav.CarefulGrid.IsWall(cx, cy) {
			self.Velocity = self.Velocity.Add(avoid.Scale(0.35)).ClampLen(baseSpeed)
		}
	}

	if self.Velocity.LenSq() > 0.04 {
		st.Heading = math.Atan2(self.Velocity.Y, self.Velocity.X)
	}

	surf := s.Nav.SurfaceAt(self.Position)
	switch {
	case surf == SurfaceRoad && st.Urgent:
		st.Status = "JAYWALKING"
	case surf == SurfaceCrosswalk || surf == SurfaceRoad:
		st.Status = "CROSSING STREET"
	case st.Utility != nil && st.Utility.SelectedName() == "visit_vendor":
		if st.Urgent {
			st.Status = "RUSHING TO VENDOR"
		} else {
			st.Status = "WALKING TO VENDOR"
		}
	case st.Utility != nil && st.Utility.SelectedName() == "watch_event":
		st.Status = "RUSHING TO EVENT"
	default:
		st.Status = "ON SIDEWALK"
	}
}

func (s *CitySim) spawnVehicle(role ActorRole, idx int) {
	if len(s.Nav.RoadNodes) < 2 {
		return
	}
	rng := s.World.RNG()
	startNode := s.Nav.RoadNodes[ (idx*3+rng.Intn(len(s.Nav.RoadNodes)))%len(s.Nav.RoadNodes) ]
	startPos := s.Nav.RoadGraph.Position(startNode)

	maxSpeed := 9.2
	maxForce := 18.0
	arriveRad := 2.4
	radius := 1.5
	labelPrefix := "Car"
	if role == RoleMotorcycle {
		maxSpeed = 13.5
		maxForce = 28.0
		arriveRad = 1.9
		radius = 0.9
		labelPrefix = "Moto"
	}

	follow := &ntactor.FollowPathBehavior{
		Speed:         maxSpeed,
		MaxForce:      maxForce,
		ArrivalRadius: arriveRad,
	}
	st := &ActorBrainState{
		Role:     role,
		Label:    fmt.Sprintf("%s #%d", labelPrefix, idx+1),
		Status:   "CRUISING",
		Surface:  SurfaceRoad,
		ColorIdx: idx,
		Follow:   follow,
		RoadNode: startNode,
		GoalNode: ntactor.InvalidNodeID,
	}

	s.World.Spawn(ntactor.Actor{
		Tag:      string(role),
		Position: startPos,
		Radius:   radius,
		Behavior: ntactor.BehaviorFunc(func(dt float64, self *ntactor.Actor, w *ntactor.World) {
			s.tickVehicle(dt, self, st, w, maxSpeed, maxForce)
		}),
		State: st,
	})
}

func (s *CitySim) tickVehicle(dt float64, self *ntactor.Actor, st *ActorBrainState, w *ntactor.World, maxSpeed, maxForce float64) {
	g := s.Nav.RoadGraph
	follow := st.Follow

	if follow.Completed() || len(follow.Path) == 0 {
		arng := w.ActorRNG(self.ID)
		curNode := g.NearestNode(self.Position)
		for tries := 0; tries < 10; tries++ {
			candGoal := s.Nav.RoadNodes[arng.Intn(len(s.Nav.RoadNodes))]
			if candGoal == curNode || g.Position(candGoal).Dist(g.Position(curNode)) < 25.0 {
				continue
			}
			rawPath, ok := ntactor.FindPath(g, curNode, candGoal, 0)
			if !ok || len(rawPath) < 2 {
				continue
			}
			laneOffset := 1.45
			if st.Role == RoleMotorcycle {
				laneOffset = 0.95
			}
			follow.SetPath(s.offsetRightHandLane(rawPath, laneOffset))
			st.RoadNode = curNode
			st.GoalNode = candGoal
			st.GoalPos = rawPath[len(rawPath)-1]
			break
		}
	}

	if len(follow.Path) == 0 || follow.CurrentIndex >= len(follow.Path) {
		return
	}

	// Forward corridor perception for pedestrians in the road/crosswalk and vehicles ahead.
	fwd := ntactor.Vec3{X: math.Cos(st.Heading), Y: math.Sin(st.Heading)}
	if self.Velocity.LenSq() > 0.05 {
		fwd = self.Velocity.Normalize()
	}

	neighbors := w.Neighbors(self.ID, 12.0)
	yieldToPed := false
	carAheadDist := math.Inf(1)
	var carAhead *ntactor.Actor

	for _, nb := range neighbors {
		rel := nb.Position.Sub(self.Position)
		ahead := rel.Dot(fwd)
		if ahead <= 0 {
			continue
		}
		lateral := math.Abs(rel.X*fwd.Y - rel.Y*fwd.X)

		if nb.Tag == string(RolePedestrian) {
			nbSurf := s.Nav.SurfaceAt(nb.Position)
			if (nbSurf == SurfaceRoad || nbSurf == SurfaceCrosswalk) && ahead < 9.5 && lateral < 3.0 {
				yieldToPed = true
				break
			}
		} else if nb.Tag == string(RoleCar) || nb.Tag == string(RoleMotorcycle) {
			sameDir := nb.Velocity.Dot(fwd) > -0.2
			if sameDir && ahead < 8.5 && lateral < 2.1 && ahead < carAheadDist {
				carAheadDist = ahead
				carAhead = nb
			}
		}
	}

	if yieldToPed {
		// Brake smoothly for crossing pedestrians.
		ntactor.ApplySteering(self, ntactor.Vec3{}, maxForce*1.8, maxSpeed, dt)
		self.Position.Z = 0
		st.Status = "YIELDING TO PED"
		return
	}

	targetSpeed := maxSpeed
	st.Status = "CRUISING"

	if carAhead != nil {
		if st.Role == RoleCar {
			// Cars queue behind the vehicle ahead in their lane.
			if carAheadDist < 4.8 {
				ntactor.ApplySteering(self, ntactor.Vec3{}, maxForce*1.6, maxSpeed, dt)
				self.Position.Z = 0
				st.Status = "QUEUED IN TRAFFIC"
				return
			}
			targetSpeed = math.Min(maxSpeed, math.Max(1.5, carAhead.Velocity.Len()*0.85))
			st.Status = "FOLLOWING TRAFFIC"
		} else {
			// Motorcycles weave laterally around slower cars while staying on the road!
			st.Status = "LANE SPLITTING"
		}
	}

	follow.Speed = targetSpeed
	follow.Tick(dt, self, w)

	if st.Role == RoleMotorcycle && carAhead != nil {
		// Apply right/left pass deflection while ensuring the motorcycle stays on a road cell.
		avoid := ntactor.SteerAvoidActors(self, []*ntactor.Actor{carAhead}, 1.8, targetSpeed)
		if avoid.LenSq() > 0 {
			cand := self.Position.Add(avoid.Normalize().Scale(1.5))
			if s.Nav.SurfaceAt(cand) == SurfaceRoad || s.Nav.SurfaceAt(cand) == SurfaceCrosswalk {
				self.Velocity = self.Velocity.Add(avoid.Scale(0.55)).ClampLen(targetSpeed)
			}
		}
	}

	// Guard against overshooting into a building wall or outside the grid on sharp turns.
	if cx, cy, ok := s.Nav.CarefulGrid.WorldToCell(self.Position); !ok || s.Nav.CarefulGrid.IsWall(cx, cy) {
		if snapped, okSnap := s.Nav.SnapToPassable(self.Position); okSnap {
			self.Position = snapped
			self.Velocity = self.Velocity.Scale(0.3)
		}
	}

	self.Position.Z = 0
	if self.Velocity.LenSq() > 0.05 {
		st.Heading = slerpAngle(st.Heading, math.Atan2(self.Velocity.Y, self.Velocity.X), math.Min(1.0, dt*8.0))
	}
}

func (s *CitySim) offsetRightHandLane(path []ntactor.Vec3, rightOffset float64) []ntactor.Vec3 {
	if len(path) < 2 {
		return path
	}
	out := make([]ntactor.Vec3, len(path))
	for i := range path {
		var dir ntactor.Vec3
		if i+1 < len(path) {
			dir = path[i+1].Sub(path[i]).Normalize()
		} else {
			dir = path[i].Sub(path[i-1]).Normalize()
		}
		// Right-hand perpendicular in +X East / +Y North is (+dir.Y, -dir.X).
		right := ntactor.Vec3{X: dir.Y * rightOffset, Y: -dir.X * rightOffset, Z: 0}
		cand := path[i].Add(right)
		if cx, cy, ok := s.Nav.CarefulGrid.WorldToCell(cand); ok && !s.Nav.CarefulGrid.IsWall(cx, cy) {
			out[i] = cand
		} else {
			out[i] = path[i]
		}
	}
	return out
}

func nearestActorByTag(pos ntactor.Vec3, list []*ntactor.Actor) *ntactor.Actor {
	if len(list) == 0 {
		return nil
	}
	best := list[0]
	bestDist := pos.DistSq(best.Position)
	for _, a := range list[1:] {
		if d := pos.DistSq(a.Position); d < bestDist {
			bestDist = d
			best = a
		}
	}
	return best
}

func slerpAngle(from, to, t float64) float64 {
	diff := math.Mod(to-from+math.Pi, 2*math.Pi)
	if diff < 0 {
		diff += 2 * math.Pi
	}
	diff -= math.Pi
	return from + diff*t
}
