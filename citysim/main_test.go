// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestCityMapAndNavRules(t *testing.T) {
	cm, err := LoadBundledCity(0)
	if err != nil {
		t.Fatalf("LoadBundledCity failed: %v", err)
	}
	if len(cm.Buildings) < 100 {
		t.Fatalf("expected >=100 extruded buildings in bundled city, got %d", len(cm.Buildings))
	}
	if len(cm.RoadWays) == 0 || len(cm.RoadSegs) == 0 {
		t.Fatal("expected driveable roads in bundled city")
	}
	if len(cm.Sidewalks) == 0 || len(cm.Crosswalks) == 0 {
		t.Fatal("expected sidewalks and crosswalks in bundled city")
	}
	if len(cm.VendorSpots) == 0 {
		t.Fatal("expected discovered vendor spots")
	}
	if len(cm.Zones) < 4 {
		t.Fatalf("expected >=4 spatial zones in bundled city, got %d", len(cm.Zones))
	}
	if cm.ZoneAt(0, 0) == nil {
		t.Fatal("expected ZoneAt(0,0) to resolve center zone")
	}

	nav := BuildCityNav(cm)
	if nav.RoadGraph.NodeCount() < 50 {
		t.Fatalf("expected >=50 road graph nodes, got %d", nav.RoadGraph.NodeCount())
	}

	sim := NewCitySim(42, cm, nav)
	for tick := 0; tick < 200; tick++ {
		sim.World.Tick(0.05, nil)
	}

	// Verify no actors clip inside building walls or get permanently stuck.
	for _, act := range sim.World.Actors() {
		cx, cy, ok := nav.CarefulGrid.WorldToCell(act.Position)
		if !ok {
			t.Errorf("actor %d (%s) moved out of grid bounds: %+v", act.ID, act.Tag, act.Position)
			continue
		}
		if nav.CarefulGrid.IsWall(cx, cy) {
			t.Errorf("actor %d (%s) entered building wall cell (%d,%d)", act.ID, act.Tag, cx, cy)
		}
		if st, ok := act.State.(*ActorBrainState); ok && st.StuckTimer > 4.5 {
			t.Errorf("actor %d (%s) stuck for %.2fs at %+v", act.ID, act.Tag, st.StuckTimer, act.Position)
		}
	}
}

func TestHeadlessAndCameraModes(t *testing.T) {
	for _, mode := range []string{"orbit", "chase", "pov"} {
		var stdout, stderr bytes.Buffer
		code := run([]string{"-headless", "-steps", "20", "-cam", mode, "-lod", "tint", "-role", "car"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("run(-cam %s) failed with code %d: %s", mode, code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "CitySim") || !strings.Contains(out, "Snapshot") || !strings.Contains(out, "LOD-TINT · drawn=") {
			t.Fatalf("unexpected output for mode %s:\n%s", mode, out)
		}
	}
}

func TestNTCloudGeocodeAndLiveNeighborhood(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/geo/search", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") == "" {
			http.Error(w, "missing q", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"lat":40.7415,"lon":-73.9892,"label":"Flatiron District, Manhattan, NYC","name":"Flatiron"}]}`))
	})
	mux.HandleFunc("/v1/geo/neighborhood", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("bbox") == "" {
			http.Error(w, "missing bbox", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(bundledNeighborhoodJSON)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	code := run([]string{
		"-headless",
		"-steps", "10",
		"-place", "Flatiron, NYC",
		"-geo-url", srv.URL + "/v1/geo",
		"-lod", "off",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run(-place) failed with code %d: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "LOD-OFF · drawn=") {
		t.Fatalf("expected LOD-OFF FrameStats in output, got:\n%s", out)
	}
}

func TestOrbitXDirection(t *testing.T) {
	cm, err := LoadBundledCity(0)
	if err != nil {
		t.Fatalf("LoadBundledCity: %v", err)
	}
	m, err := newCitySimModel(42, cm, 0)
	if err != nil {
		t.Fatalf("newCitySimModel: %v", err)
	}
	defer m.close()

	// Bubblezone processes bounds asynchronously. Wait for the marker
	// after the viewport before sending mouse events.
	m.zones.Scan(m.view.View().Content + "\n" + m.zones.Mark("ready", "x"))
	for deadline := time.Now().Add(time.Second); m.zones.Get("ready") == nil; {
		if time.Now().After(deadline) {
			t.Fatal("viewport bounds were not registered")
		}
		time.Sleep(time.Millisecond)
	}

	b0 := m.view.Camera().Azimuth
	m.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	bLeft := m.view.Camera().Azimuth
	if d := math.Remainder(bLeft-b0, 360); math.Abs(d - -8) > 1e-6 {
		t.Fatalf("expected 'h'/left to orbit azimuth by -8°, got delta %.2f (%.2f -> %.2f)", d, b0, bLeft)
	}

	m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	bRight := m.view.Camera().Azimuth
	if d := math.Remainder(bRight-bLeft, 360); math.Abs(d-8) > 1e-6 {
		t.Fatalf("expected 'l'/right to orbit azimuth by +8°, got delta %.2f (%.2f -> %.2f)", d, bLeft, bRight)
	}

	// Dragging the mouse right (+5 cells) should decrease azimuth (-10°) so the city follows the cursor right.
	bBeforeDrag := m.view.Camera().Azimuth
	m.Update(tea.MouseClickMsg{X: 10, Y: 10, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 15, Y: 10, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 15, Y: 10, Button: tea.MouseLeft})
	bAfterDrag := m.view.Camera().Azimuth
	if d := math.Remainder(bAfterDrag-bBeforeDrag, 360); math.Abs(d - -10) > 1e-6 {
		t.Fatalf("expected dragging right (+5 cells) to orbit azimuth by -10°, got delta %.2f (%.2f -> %.2f)", d, bBeforeDrag, bAfterDrag)
	}
}
