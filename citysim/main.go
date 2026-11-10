// Copyright (c) 2026 Neomantra Corp.

// Command citysim populates a 3D OpenStreetMap neighborhood block (Flatiron, NYC)
// with stationary street vendors, pedestrians (using Utility AI + dual-policy
// sidewalk/crosswalk vs jaywalk A* grids), cars, and lane-splitting motorcycles,
// rendered with cel-shaded toon styling and interactive 1st/3rd-person Actor POV.
package main

import (
	"flag"
	"fmt"
	"image/png"
	"io"
	"math"
	"os"
	"runtime"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	zone "github.com/lrstanley/bubblezone/v2"
	booba "nimbleterminal.dev/booba"
	"nimbleterminal.dev/booba/actions"
	"nimbleterminal.dev/booba/actions/bubblehelp"
	"nimbleterminal.dev/nt3d"
	nt3dmath "nimbleterminal.dev/nt3d/math"
	nt3dwidget "nimbleterminal.dev/nt3d/widget"
	"nimbleterminal.dev/ntactor"
	"nimbleterminal.dev/ntpicture"
)

type tickMsg struct{}

func tickCmd() tea.Cmd {
	return tea.Tick(50*time.Millisecond, func(time.Time) tea.Msg {
		return tickMsg{}
	})
}

type helpKeys []key.Binding

func (k helpKeys) ShortHelp() []key.Binding  { return k }
func (k helpKeys) FullHelp() [][]key.Binding { return [][]key.Binding{k} }

func bindKey(label string, keys ...string) key.Binding {
	return key.NewBinding(key.WithKeys(keys...), key.WithHelp(keys[0], label))
}

func runBooba(m *citySimModel) error {
	wrapped, err := bubblehelp.NewModel(m, func(inner tea.Model) bubblehelp.Description {
		d := inner.(*citySimModel)
		return bubblehelp.Description{
			Context: "ntplaygrounds-citysim",
			Keys:    helpKeys(d.Help()),
			Status:  actions.ProgramStatus{App: "citysim", Summary: d.Summary()},
		}
	}, bubblehelp.ModelOptions{
		Adapter: bubblehelp.Options{
			Customize: func(_ key.Binding, a *actions.Action) error {
				first := 0
				a.Preferred = &first
				return nil
			},
		},
	})
	if err != nil {
		return err
	}
	return booba.Run(wrapped)
}

type citySimModel struct {
	seed       uint64
	radius     float64
	cityMap    *CityMap
	cityNav    *CityNav
	sim        *CitySim
	liveDriver *ntactor.LiveDriver
	adapter    *CitySceneAdapter
	view       *nt3dwidget.Model
	zones      *zone.Manager

	camMode      CameraMode
	orbitCam     nt3d.Camera
	selectedID   ntactor.ActorID
	roleFilter   ActorRole
	lookYawDeg   float64
	lookPitchDeg float64
	paused       bool
	closed       bool
	width        int
}

func defaultOrbitCamera() nt3d.Camera {
	cam := nt3d.DefaultCamera()
	cam.Alpha = 44
	cam.Beta = -68
	cam.Distance = 110
	cam.Target = nt3dmath.Vec3{X: -22, Y: 38, Z: 3}
	cam.Projection = nt3d.Perspective
	return cam
}

func newCitySimModel(seed uint64, radius float64) (*citySimModel, error) {
	cm, err := LoadBundledCity(radius)
	if err != nil {
		return nil, err
	}
	nav := BuildCityNav(cm)
	sim := NewCitySim(seed, cm, nav)
	live := ntactor.NewLiveDriver(ntactor.LiveConfig{
		Seed:      seed,
		DefaultDT: 0.05,
		Record:    true,
	})
	adapter, err := NewCitySceneAdapter(cm)
	if err != nil {
		return nil, err
	}

	var firstID ntactor.ActorID
	if peds := sim.World.FindByTag(string(RolePedestrian)); len(peds) > 0 {
		firstID = peds[0].ID
	} else if actors := sim.World.Actors(); len(actors) > 0 {
		firstID = actors[0].ID
	}
	adapter.Sync(sim, firstID, false)

	zones := zone.New()
	orbitCam := defaultOrbitCamera()
	transport := ntpicture.KittyMediumDirect
	if runtime.GOOS == "js" {
		transport = ntpicture.KittyMediumSharedMemory
	}

	view := nt3dwidget.New(
		adapter.scene,
		96,
		26,
		nt3dwidget.WithCamera(orbitCam),
		nt3dwidget.WithBackground(citySkyColor),
		nt3dwidget.WithGPUFailure(nt3dwidget.FallBackOnGPUFailure),
		nt3dwidget.WithKittyMedium(transport),
		nt3dwidget.WithZoneManager(zones),
		nt3dwidget.WithFrameDecorator(func(f *nt3d.Frame) {
			f.Lighting = cityLighting
			f.Background = citySkyColor
		}),
	)

	return &citySimModel{
		seed:       seed,
		radius:     radius,
		cityMap:    cm,
		cityNav:    nav,
		sim:        sim,
		liveDriver: live,
		adapter:    adapter,
		view:       view,
		zones:      zones,
		camMode:    CamModeOrbit,
		orbitCam:   orbitCam,
		selectedID: firstID,
		width:      96,
	}, nil
}

func (m *citySimModel) Help() []key.Binding {
	return []key.Binding{
		bindKey("Camera", "v"),
		bindKey("Next actor", "]"),
		bindKey("Event", "b"),
		bindKey("+Vendor", "e"),
		bindKey("Paths", "p"),
		bindKey("Toon", "t"),
		bindKey("Renderer", "m"),
		bindKey("Pause", "space", " "),
		bindKey("Quit", "q", "ctrl+c"),
	}
}

func (m *citySimModel) Summary() string {
	return m.SummaryLine()
}

func (m *citySimModel) close() {
	if m.view != nil {
		_ = m.view.Close()
	}
	if m.zones != nil {
		m.zones.Close()
	}
}

func (m *citySimModel) stepOnce() {
	dt, evs := m.liveDriver.Step()
	m.sim.World.Tick(dt, evs)
	if m.sim.World.ActorByID(m.selectedID) == nil {
		m.cycleActor(1)
	}
	m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
	m.syncCameraToSelected()
}

func (m *citySimModel) syncCameraToSelected() tea.Cmd {
	if m.camMode == CamModeOrbit {
		return nil
	}
	act := m.sim.World.ActorByID(m.selectedID)
	if act == nil {
		return nil
	}
	cam := ComputeActorCamera(m.view.Camera(), act, m.camMode, m.lookYawDeg, m.lookPitchDeg)
	return m.view.SetCamera(cam)
}

func (m *citySimModel) cycleActor(delta int) {
	actors := m.sim.World.Actors()
	var candidates []*ntactor.Actor
	for _, a := range actors {
		if a.Tag == string(RoleBeacon) {
			continue
		}
		if m.roleFilter != "" && a.Tag != string(m.roleFilter) {
			continue
		}
		candidates = append(candidates, a)
	}
	if len(candidates) == 0 {
		return
	}
	curIdx := 0
	for i, a := range candidates {
		if a.ID == m.selectedID {
			curIdx = i
			break
		}
	}
	nextIdx := (curIdx + delta + len(candidates)) % len(candidates)
	m.selectedID = candidates[nextIdx].ID
	m.lookYawDeg = 0
	m.lookPitchDeg = 0
}

func (m *citySimModel) selectRole(role ActorRole) {
	m.roleFilter = role
	list := m.sim.World.FindByTag(string(role))
	if len(list) == 0 {
		return
	}
	for i, a := range list {
		if a.ID == m.selectedID {
			m.selectedID = list[(i+1)%len(list)].ID
			m.lookYawDeg = 0
			m.lookPitchDeg = 0
			return
		}
	}
	m.selectedID = list[0].ID
	m.lookYawDeg = 0
	m.lookPitchDeg = 0
}

func (m *citySimModel) Init() tea.Cmd {
	return tea.Batch(m.view.Init(), tickCmd())
}

func (m *citySimModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		if m.closed {
			return m, nil
		}
		if !m.paused {
			m.stepOnce()
			if !m.view.Busy() {
				return m, tea.Batch(m.view.Refresh(), tickCmd())
			}
		}
		return m, tickCmd()

	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, m.view.SetSize(msg.Width, max(4, msg.Height-4))

	case nt3dwidget.PickMsg:
		// If the user clicked directly on an actor mesh, select that actor!
		if msg.Hit != nil {
			if actID, ok := m.adapter.ActorIDForNode(msg.Hit.Node); ok {
				m.selectedID = actID
				m.lookYawDeg = 0
				m.lookPitchDeg = 0
				m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
				return m, tea.Batch(m.syncCameraToSelected(), m.view.Refresh())
			}
		}
		// Otherwise ray-cast onto Z=0 ground to drop a street event beacon.
		if math.Abs(float64(msg.Ray.Direction.Z)) > 1e-4 {
			t := -msg.Ray.Origin.Z / msg.Ray.Direction.Z
			if t > 0 {
				hit := msg.Ray.Origin.Add(msg.Ray.Direction.Scale(t))
				if math.Abs(float64(hit.X)) <= m.cityMap.HalfExtent && math.Abs(float64(hit.Y)) <= m.cityMap.HalfExtent {
					m.liveDriver.PushEvent(ntactor.Event{
						Kind:   "beacon",
						Vector: ntactor.Vec3{X: float64(hit.X), Y: float64(hit.Y), Z: 0},
					})
					m.stepOnce()
					return m, m.view.Refresh()
				}
			}
		}

	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			m.closed = true
			return m, tea.Sequence(m.view.Dispose(), tea.Quit)
		case "space", " ":
			m.paused = !m.paused
			return m, nil
		case "n":
			m.stepOnce()
			return m, m.view.Refresh()
		case "v":
			if m.camMode == CamModeOrbit {
				m.orbitCam = m.view.Camera()
			}
			m.camMode = (m.camMode + 1) % 3
			m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
			if m.camMode == CamModeOrbit {
				return m, tea.Batch(m.view.SetCamera(m.orbitCam), m.view.Refresh())
			}
			return m, tea.Batch(m.syncCameraToSelected(), m.view.Refresh())
		case "0":
			m.camMode = CamModeOrbit
			m.orbitCam = defaultOrbitCamera()
			m.adapter.Sync(m.sim, m.selectedID, false)
			return m, tea.Batch(m.view.SetCamera(m.orbitCam), m.view.Refresh())
		case "]":
			m.cycleActor(1)
			m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
			return m, tea.Batch(m.syncCameraToSelected(), m.view.Refresh())
		case "[":
			m.cycleActor(-1)
			m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
			return m, tea.Batch(m.syncCameraToSelected(), m.view.Refresh())
		case "1":
			m.selectRole(RolePedestrian)
			m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
			return m, tea.Batch(m.syncCameraToSelected(), m.view.Refresh())
		case "2":
			m.selectRole(RoleCar)
			m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
			return m, tea.Batch(m.syncCameraToSelected(), m.view.Refresh())
		case "3":
			m.selectRole(RoleMotorcycle)
			m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
			return m, tea.Batch(m.syncCameraToSelected(), m.view.Refresh())
		case "4":
			m.selectRole(RoleVendor)
			m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
			return m, tea.Batch(m.syncCameraToSelected(), m.view.Refresh())
		case "5":
			m.roleFilter = ""
			m.cycleActor(1)
			m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
			return m, tea.Batch(m.syncCameraToSelected(), m.view.Refresh())
		case "left", "h":
			if m.camMode != CamModeOrbit {
				m.lookYawDeg += 8
				return m, m.syncCameraToSelected()
			}
			return m, m.view.SetCamera(m.view.Camera().Orbit(8, 0))
		case "right", "l":
			if m.camMode != CamModeOrbit {
				m.lookYawDeg -= 8
				return m, m.syncCameraToSelected()
			}
			return m, m.view.SetCamera(m.view.Camera().Orbit(-8, 0))
		case "up", "k":
			if m.camMode != CamModeOrbit {
				m.lookPitchDeg = math.Min(45, m.lookPitchDeg+5)
				return m, m.syncCameraToSelected()
			}
			return m, m.view.SetCamera(m.view.Camera().Orbit(0, 5))
		case "down", "j":
			if m.camMode != CamModeOrbit {
				m.lookPitchDeg = math.Max(-45, m.lookPitchDeg-5)
				return m, m.syncCameraToSelected()
			}
			return m, m.view.SetCamera(m.view.Camera().Orbit(0, -5))
		case "p":
			m.adapter.ShowPaths = !m.adapter.ShowPaths
			m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
			return m, m.view.Refresh()
		case "t":
			m.adapter.ToonOn = !m.adapter.ToonOn
			m.adapter.OutlinesOn = m.adapter.ToonOn
			_ = m.adapter.ApplyStyle()
			return m, m.view.Refresh()
		case "b":
			m.liveDriver.PushEvent(ntactor.Event{Kind: "beacon"})
			m.stepOnce()
			return m, m.view.Refresh()
		case "e":
			m.liveDriver.PushEvent(ntactor.Event{Kind: "vendor"})
			m.stepOnce()
			return m, m.view.Refresh()
		case "m":
			next := (m.view.RequestedRenderMode() + 1) % 3
			return m, m.view.SetRenderMode(next)
		}
	}

	// In Orbit mode, forward mouse drag/wheel events to nt3dwidget.
	if m.camMode == CamModeOrbit {
		_, cmd := m.view.Update(msg)
		m.orbitCam = m.view.Camera()
		return m, cmd
	}
	// In Chase/POV mode, still process non-mouse-orbit widget messages (render completions, clicks).
	if _, isMotion := msg.(tea.MouseMotionMsg); !isMotion {
		_, cmd := m.view.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *citySimModel) SummaryLine() string {
	w := m.sim.World
	peds := w.FindByTag(string(RolePedestrian))
	jaywalkers := 0
	for _, p := range peds {
		if st, ok := p.State.(*ActorBrainState); ok && st.Urgent && st.Surface == SurfaceRoad {
			jaywalkers++
		}
	}
	state := "LIVE"
	if m.paused {
		state = "PAUSED"
	}
	return fmt.Sprintf("CitySim [%s · %s] · tick=%d · bldgs=%d · peds=%d (jaywalking=%d) · cars=%d · motos=%d · vendors=%d · renderer=%s",
		state,
		m.camMode,
		w.TickCount(),
		len(m.cityMap.Buildings),
		len(peds),
		jaywalkers,
		len(w.FindByTag(string(RoleCar))),
		len(w.FindByTag(string(RoleMotorcycle))),
		len(w.FindByTag(string(RoleVendor))),
		m.view.RenderMode(),
	)
}

func (m *citySimModel) SelectedActorLine() string {
	act := m.sim.World.ActorByID(m.selectedID)
	if act == nil {
		return "Selected: none (press [ / ] or click an actor)"
	}
	st, _ := act.State.(*ActorBrainState)
	if st == nil {
		return fmt.Sprintf("Selected: Actor #%d (%s)", act.ID, act.Tag)
	}
	extra := fmt.Sprintf("surface=%s", st.Surface)
	switch st.Role {
	case RolePedestrian:
		choice := "stroll"
		score := 0.0
		if st.Utility != nil {
			choice = st.Utility.SelectedName()
			score = st.Utility.SelectedScore()
		}
		rule := "sidewalk+crosswalk"
		if st.Urgent {
			rule = "jaywalk-allowed"
		}
		extra = fmt.Sprintf("goal=%s(%.2f) · craving=%.0f%% · nav=%s · surface=%s",
			choice, score, st.Craving*100, rule, st.Surface)
	case RoleVendor:
		extra = fmt.Sprintf("served=%d customers · surface=%s", st.ServedCount, st.Surface)
	case RoleCar, RoleMotorcycle:
		extra = fmt.Sprintf("speed=%.1fm/s · rule=road-only", act.Velocity.Len())
	}
	return fmt.Sprintf("Tracking [%s]: %s (id=%d) · status=%s · pos=(%.0f, %.0f) · %s",
		st.Role, st.Label, act.ID, st.Status, act.Position.X, act.Position.Y, extra)
}

func (m *citySimModel) View() tea.View {
	v := m.view.View()
	lines := []string{
		m.SummaryLine(),
		m.SelectedActorLine(),
		"v: camera (Orbit/Chase/POV) · [/]: prev/next actor · 1:ped 2:car 3:moto 4:vendor · click/b: street event · e: +vendor · p: paths · t: toon · m: renderer · space: pause · q: quit",
	}
	v.Content = m.zones.Scan(v.Content + "\n" + strings.Join(lines, "\n"))
	v.AltScreen = true
	return v
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("citysim", flag.ContinueOnError)
	fs.SetOutput(stderr)
	seed := fs.Uint64("seed", 42, "deterministic simulation seed")
	radius := fs.Float64("radius", 115, "city block half-extent in meters")
	snapshot := fs.String("snapshot", "", "save a 1280x720 PNG snapshot and exit")
	headless := fs.Bool("headless", false, "run headlessly for -steps ticks and print summary")
	steps := fs.Int("steps", 60, "ticks to advance in -snapshot or -headless mode")
	camFlag := fs.String("cam", "orbit", "initial camera mode: orbit, chase, or pov")
	roleFlag := fs.String("role", "", "select initial actor role: pedestrian, car, motorcycle, or vendor")
	rendererFlag := fs.String("renderer", "gpu", "renderer: gpu or software")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	m, err := newCitySimModel(*seed, *radius)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer m.close()

	if *rendererFlag == "software" {
		_ = m.view.SetRenderMode(nt3d.Software)
	}
	if *roleFlag != "" {
		m.selectRole(ActorRole(*roleFlag))
	}
	switch strings.ToLower(*camFlag) {
	case "chase":
		m.camMode = CamModeChase
	case "pov":
		m.camMode = CamModePOV
	default:
		m.camMode = CamModeOrbit
	}
	m.adapter.Sync(m.sim, m.selectedID, m.camMode == CamModePOV)
	m.syncCameraToSelected()

	if *snapshot != "" || *headless {
		if *headless && *snapshot == "" {
			_ = m.view.SetRenderMode(nt3d.Software)
		}
		for i := 0; i < *steps; i++ {
			m.stepOnce()
		}
		w, h := 1280, 720
		if *headless && *snapshot == "" {
			w, h = 480, 270
		}
		img, usedMode, err := m.view.Snapshot(w, h)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *snapshot != "" {
			f, err := os.Create(*snapshot)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			encErr := png.Encode(f, img)
			closeErr := f.Close()
			if encErr != nil {
				fmt.Fprintln(stderr, encErr)
				return 1
			}
			if closeErr != nil {
				fmt.Fprintln(stderr, closeErr)
				return 1
			}
		}
		fmt.Fprintf(stdout, "%s\n%s\nSnapshot (%dx%d via %s) | worldHash=0x%016x\n",
			m.SummaryLine(), m.SelectedActorLine(), img.Bounds().Dx(), img.Bounds().Dy(), usedMode, m.sim.World.Hash())
		return 0
	}

	if err := runBooba(m); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
