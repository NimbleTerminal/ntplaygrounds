// Copyright (c) 2026 Neomantra Corp.

package main

import (
	"bytes"
	"strings"
	"testing"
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
		code := run([]string{"-headless", "-steps", "20", "-cam", mode, "-role", "car"}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("run(-cam %s) failed with code %d: %s", mode, code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "CitySim") || !strings.Contains(out, "Snapshot") {
			t.Fatalf("unexpected output for mode %s:\n%s", mode, out)
		}
	}
}
