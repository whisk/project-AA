package client

import (
	"math"
	"strings"
	"testing"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
)

func TestFormatBuildCountdown(t *testing.T) {
	cases := []struct {
		sec  float64
		want string
	}{
		{-2.5, "0:00"},
		{0, "0:00"},
		{0.01, "0:01"},
		{0.9, "0:01"},
		{1.0, "0:01"},
		{33.1, "0:34"},
		{34.0, "0:34"},
		{59.2, "1:00"},
		{60.0, "1:00"},
		{71.2, "1:12"},
		{125.0, "2:05"},
	}
	for _, tc := range cases {
		if got := formatBuildCountdown(tc.sec); got != tc.want {
			t.Errorf("formatBuildCountdown(%.3f) = %q, want %q", tc.sec, got, tc.want)
		}
	}
}

func TestShouldShowBuildTimerForEveryPartyAndIndestructibleFactories(t *testing.T) {
	cases := []struct {
		name string
		snap sim.UnitSnapshot
		want bool
	}{
		{
			name: "blue HQ building",
			snap: sim.UnitSnapshot{Kind: sim.EntityStructure, Team: 0, IsFactory: true, IsHQ: true, Indestructible: false, BuildQueue: []string{"light_tank"}, BuildTimeLeftSec: 12.4},
			want: true,
		},
		{
			name: "red HQ building",
			snap: sim.UnitSnapshot{Kind: sim.EntityStructure, Team: 1, IsFactory: true, IsHQ: true, Indestructible: false, BuildQueue: []string{"medium_tank"}, BuildTimeLeftSec: 25.0},
			want: true,
		},
		{
			name: "blue indestructible sector factory building",
			snap: sim.UnitSnapshot{Kind: sim.EntityStructure, Team: 0, IsFactory: true, Indestructible: true, BuildQueue: []string{"scout_buggy"}, BuildTimeLeftSec: 8.1},
			want: true,
		},
		{
			name: "red indestructible sector factory building",
			snap: sim.UnitSnapshot{Kind: sim.EntityStructure, Team: 1, IsFactory: true, Indestructible: true, BuildQueue: []string{"artillery"}, BuildTimeLeftSec: 42.0},
			want: true,
		},
		{
			name: "idle factory with empty queue",
			snap: sim.UnitSnapshot{Kind: sim.EntityStructure, Team: 0, IsFactory: true, Indestructible: true, BuildQueue: nil, BuildTimeLeftSec: 0},
			want: false,
		},
		{
			name: "queued factory with zero time left",
			snap: sim.UnitSnapshot{Kind: sim.EntityStructure, Team: 0, IsFactory: true, BuildQueue: []string{"light_tank"}, BuildTimeLeftSec: 0},
			want: false,
		},
		{
			name: "dead wreck factory",
			snap: sim.UnitSnapshot{Kind: sim.EntityWreck, Team: 0, IsFactory: true, BuildQueue: []string{"light_tank"}, BuildTimeLeftSec: 10},
			want: false,
		},
		{
			name: "non-factory vehicle",
			snap: sim.UnitSnapshot{Kind: sim.EntityVehicle, Team: 0, IsFactory: false, BuildQueue: []string{"light_tank"}, BuildTimeLeftSec: 10},
			want: false,
		},
	}
	for _, tc := range cases {
		if got := shouldShowBuildTimer(&tc.snap); got != tc.want {
			t.Errorf("%s: shouldShowBuildTimer = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestBuildUnitGroupLabels(t *testing.T) {
	var empty [10][]uint32
	if got := buildUnitGroupLabels(empty); got != nil {
		t.Fatalf("expected nil map for empty groups, got %v", got)
	}

	var groups [10][]uint32
	groups[0] = []uint32{10, 20}
	groups[1] = []uint32{10, 30, 10} // duplicate 10 should not repeat
	groups[3] = []uint32{20, 40}
	groups[9] = []uint32{10}

	labels := buildUnitGroupLabels(groups)
	// Order must be 1..9, then 0
	want := map[uint32]string{
		10: "1,9,0",
		20: "3,0",
		30: "1",
		40: "3",
	}
	if len(labels) != len(want) {
		t.Fatalf("got %d entries (%v), want %d (%v)", len(labels), labels, len(want), want)
	}
	for id, w := range want {
		if labels[id] != w {
			t.Errorf("unit %d label = %q, want %q", id, labels[id], w)
		}
	}
}

func TestShouldShowRechargeBarAndFraction(t *testing.T) {
	cases := []struct {
		name string
		snap sim.UnitSnapshot
		want bool
	}{
		{
			name: "fast reload under 2.0s hidden",
			snap: sim.UnitSnapshot{Kind: sim.EntityVehicle, ReloadTotal: 1.95, ReloadRemaining: 1.2},
			want: false,
		},
		{
			name: "threshold 2.0s actively reloading shown",
			snap: sim.UnitSnapshot{Kind: sim.EntityVehicle, ReloadTotal: 2.0, ReloadRemaining: 1.5},
			want: true,
		},
		{
			name: "slow artillery 4.5s actively reloading shown",
			snap: sim.UnitSnapshot{Kind: sim.EntityVehicle, ReloadTotal: 4.5, ReloadRemaining: 3.1},
			want: true,
		},
		{
			name: "nearly ready at <=0.02s hidden",
			snap: sim.UnitSnapshot{Kind: sim.EntityVehicle, ReloadTotal: 4.5, ReloadRemaining: 0.02},
			want: false,
		},
		{
			name: "ready at 0s hidden",
			snap: sim.UnitSnapshot{Kind: sim.EntityVehicle, ReloadTotal: 4.5, ReloadRemaining: 0},
			want: false,
		},
		{
			name: "dead wreck hidden",
			snap: sim.UnitSnapshot{Kind: sim.EntityWreck, ReloadTotal: 4.5, ReloadRemaining: 2.0},
			want: false,
		},
	}
	for _, tc := range cases {
		if got := shouldShowRechargeBar(&tc.snap); got != tc.want {
			t.Errorf("%s: shouldShowRechargeBar = %v, want %v", tc.name, got, tc.want)
		}
	}

	if got := rechargeBarFraction(4.0, 4.0); math.Abs(float64(got-0.0)) > 1e-6 {
		t.Errorf("start of reload fraction = %v, want 0", got)
	}
	if got := rechargeBarFraction(1.0, 4.0); math.Abs(float64(got-0.75)) > 1e-6 {
		t.Errorf("75%% reload fraction = %v, want 0.75", got)
	}
	if got := rechargeBarFraction(0.0, 4.0); math.Abs(float64(got-1.0)) > 1e-6 {
		t.Errorf("complete reload fraction = %v, want 1", got)
	}
	if got := rechargeBarFraction(1.0, 0.0); got != 0 {
		t.Errorf("zero total reload fraction = %v, want 0", got)
	}
}

func TestFactoryPopupAndIdleFactories(t *testing.T) {
	if got := factoryPopupRowCount(0); got != 1 {
		t.Errorf("factoryPopupRowCount(0) = %d, want 1", got)
	}
	if got := factoryPopupRowCount(4); got != 2 {
		t.Errorf("factoryPopupRowCount(4) = %d, want 2", got)
	}
	if got := factoryPopupRowCount(5); got != 3 {
		t.Errorf("factoryPopupRowCount(5) = %d, want 3", got)
	}
	if got := factoryPopupRowCount(7); got != 4 {
		t.Errorf("factoryPopupRowCount(7) = %d, want 4", got)
	}

	wantLabels := map[string][2]string{
		"scout_buggy":          {"Buggy", "BG"},
		"light_tank":           {"Light", "LT"},
		"medium_tank":          {"Battle", "BT"},
		"heavy_tank":           {"Assault", "AT"},
		"artillery":            {"Artillery", "ART"},
		"long_range_artillery": {"Long Art", "LRA"},
		"missile_launcher":     {"MLRS", "MLRS"},
		"howitzer_turret":      {"Howitzer", "HOW"},
	}
	for key, pair := range wantLabels {
		if got := shortUnitLabel(key, "fallback"); got != pair[0] {
			t.Errorf("shortUnitLabel(%q) = %q, want %q", key, got, pair[0])
		}
		if got := queueAbbrev(key); got != pair[1] {
			t.Errorf("queueAbbrev(%q) = %q, want %q", key, got, pair[1])
		}
	}

	snaps := []sim.UnitSnapshot{
		{ID: 1, Kind: sim.EntityStructure, Team: 0, IsFactory: true, BuildQueue: nil},
		{ID: 2, Kind: sim.EntityStructure, Team: 0, IsFactory: true, BuildQueue: []string{"scout_buggy"}},
		{ID: 3, Kind: sim.EntityStructure, Team: 1, IsFactory: true, BuildQueue: nil},
		{ID: 4, Kind: sim.EntityVehicle, Team: 0, Order: sim.Order{Kind: sim.OrderNone}},
		{ID: 5, Kind: sim.EntityStructure, Team: 0, IsFactory: true, Indestructible: true, BuildQueue: nil},
	}
	idleFacs := collectIdleFactories(snaps, 0)
	if len(idleFacs) != 2 || idleFacs[0].ID != 1 || idleFacs[1].ID != 5 {
		t.Fatalf("collectIdleFactories returned %v, want IDs [1 5]", idleFacs)
	}
}

func TestBuildUnitTooltipInfoAndSelectionSummary(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	buggy := &sim.UnitSnapshot{ID: 1, Kind: sim.EntityVehicle, TypeKey: "scout_buggy", Team: 0, HP: 85, MaxHP: 85}
	infoB := buildUnitTooltipInfo(buggy, gd, 0)
	if infoB.Title != "Scout buggy" || infoB.Badge != "BLUE" || !infoB.ShowHP {
		t.Fatalf("unexpected buggy tooltip: %+v", infoB)
	}
	if !strings.Contains(infoB.Line2, "MG") || !strings.Contains(infoB.Line2, "anti-soft") {
		t.Fatalf("expected buggy MG anti-soft line, got %q", infoB.Line2)
	}

	enemyFac := &sim.UnitSnapshot{
		ID: 2, Kind: sim.EntityStructure, TypeKey: "factory", Team: 1,
		IsFactory: true, Indestructible: true,
		BuildQueue: []string{"heavy_tank"}, BuildTimeLeftSec: 44.2,
	}
	infoEF := buildUnitTooltipInfo(enemyFac, gd, 0)
	if infoEF.Title != "Vehicle factory" || infoEF.Badge != "RED" {
		t.Fatalf("unexpected enemy factory tooltip: %+v", infoEF)
	}
	if strings.Contains(infoEF.Line1, "Assault") || !strings.Contains(infoEF.Line1, "0:45") {
		t.Fatalf("enemy factory tooltip should show countdown without leaking unit type, got %q", infoEF.Line1)
	}

	ownFac := &sim.UnitSnapshot{
		ID: 3, Kind: sim.EntityStructure, TypeKey: "factory", Team: 0,
		IsFactory: true, Indestructible: true,
		BuildQueue: []string{"medium_tank"}, BuildTimeLeftSec: 29.1,
	}
	infoOF := buildUnitTooltipInfo(ownFac, gd, 0)
	if !strings.Contains(infoOF.Line1, "Battle tank") || !strings.Contains(infoOF.Line1, "0:30") {
		t.Fatalf("own factory tooltip should show unit name + countdown, got %q", infoOF.Line1)
	}

	title, summary := buildSelectionSummaryLines([]*sim.UnitSnapshot{
		{TypeKey: "light_tank"}, {TypeKey: "scout_buggy"}, {TypeKey: "scout_buggy"},
	}, gd)
	if title != "Selected (3)" || summary != "2x Scout buggy, 1x Light tank" {
		t.Fatalf("unexpected selection summary: (%q, %q)", title, summary)
	}
}

func TestNextStanceCycling(t *testing.T) {
	fireCases := []struct {
		in   sim.FireStance
		want sim.FireStance
	}{
		{sim.FireAtWill, sim.HoldFire},
		{sim.HoldFire, sim.FireAtWill},
		{sim.FireStance(99), sim.FireAtWill},
	}
	for _, tc := range fireCases {
		if got := nextFireStance(tc.in); got != tc.want {
			t.Errorf("nextFireStance(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}

	moveCases := []struct {
		in   sim.MoveStance
		want sim.MoveStance
	}{
		{sim.MoveManeuver, sim.MoveRoam},
		{sim.MoveRoam, sim.MoveHold},
		{sim.MoveHold, sim.MoveManeuver},
		{sim.MoveStance(99), sim.MoveManeuver},
	}
	for _, tc := range moveCases {
		if got := nextMoveStance(tc.in); got != tc.want {
			t.Errorf("nextMoveStance(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestStancePillFormattingAndSelectionSummary(t *testing.T) {
	moveCases := []struct {
		stance sim.MoveStance
		mixed  bool
		label  string
		accent rl.Color
	}{
		{sim.MoveManeuver, false, "[J] Maneuver", rl.NewColor(84, 198, 232, 255)},
		{sim.MoveManeuver, true, "[J] Mixed", mixedStanceColor},
		{sim.MoveHold, false, "[J] Hold", rl.NewColor(246, 186, 68, 255)},
		{sim.MoveHold, true, "[J] Mixed", mixedStanceColor},
		{sim.MoveRoam, false, "[J] Roam", rl.NewColor(242, 118, 74, 255)},
		{sim.MoveRoam, true, "[J] Mixed", mixedStanceColor},
	}
	for _, tc := range moveCases {
		lbl, col := moveStancePill(tc.stance, tc.mixed)
		if lbl != tc.label || col != tc.accent {
			t.Errorf("moveStancePill(%v, %v) = (%q, %+v), want (%q, %+v)", tc.stance, tc.mixed, lbl, col, tc.label, tc.accent)
		}
	}

	fireCases := []struct {
		stance sim.FireStance
		mixed  bool
		label  string
		accent rl.Color
	}{
		{sim.FireAtWill, false, "[F] Fire at Will", rl.NewColor(88, 224, 118, 255)},
		{sim.FireAtWill, true, "[F] Mixed", mixedStanceColor},
		{sim.HoldFire, false, "[F] Hold Fire", rl.NewColor(218, 96, 92, 255)},
		{sim.HoldFire, true, "[F] Mixed", mixedStanceColor},
	}
	for _, tc := range fireCases {
		lbl, col := fireStancePill(tc.stance, tc.mixed)
		if lbl != tc.label || col != tc.accent {
			t.Errorf("fireStancePill(%v, %v) = (%q, %+v), want (%q, %+v)", tc.stance, tc.mixed, lbl, col, tc.label, tc.accent)
		}
	}

	// Uniform owned vehicles mixed with a friendly factory and enemy tank
	selected := []*sim.UnitSnapshot{
		{ID: 1, Kind: sim.EntityStructure, Team: 0, IsFactory: true},
		{ID: 2, Kind: sim.EntityVehicle, Team: 1, FireStance: sim.HoldFire, MoveStance: sim.MoveRoam},
		{ID: 3, Kind: sim.EntityVehicle, Team: 0, FireStance: sim.HoldFire, MoveStance: sim.MoveHold},
		{ID: 4, Kind: sim.EntityVehicle, Team: 0, FireStance: sim.HoldFire, MoveStance: sim.MoveHold},
	}
	sum := summarizeSelectionStances(selected, 0)
	if len(sum.vehicleIDs) != 2 || sum.vehicleIDs[0] != 3 || sum.vehicleIDs[1] != 4 {
		t.Fatalf("expected owned vehicle IDs [3 4], got %v", sum.vehicleIDs)
	}
	if sum.fireStance != sim.HoldFire || sum.fireMixed {
		t.Fatalf("expected uniform HoldFire, got (%v, mixed=%v)", sum.fireStance, sum.fireMixed)
	}
	if sum.moveStance != sim.MoveHold || sum.moveMixed {
		t.Fatalf("expected uniform MoveHold, got (%v, mixed=%v)", sum.moveStance, sum.moveMixed)
	}

	// Mixed stances across owned vehicles
	selected[3].FireStance = sim.FireAtWill
	selected[3].MoveStance = sim.MoveRoam
	mixedSum := summarizeSelectionStances(selected, 0)
	if !mixedSum.fireMixed {
		t.Fatalf("expected fireMixed=true, got (%v, mixed=%v)", mixedSum.fireStance, mixedSum.fireMixed)
	}
	if !mixedSum.moveMixed {
		t.Fatalf("expected moveMixed=true, got (%v, mixed=%v)", mixedSum.moveStance, mixedSum.moveMixed)
	}
	if got := nextFireStanceForSelection(mixedSum); got != sim.FireAtWill {
		t.Fatalf("expected cycling mixed fire stance to unify onto FireAtWill, got %v", got)
	}
	if got := nextMoveStanceForSelection(mixedSum); got != sim.MoveManeuver {
		t.Fatalf("expected cycling mixed move stance to unify onto MoveManeuver, got %v", got)
	}

	// Sandbox mode (playerTeam < 0) includes vehicles from both teams
	sandboxSum := summarizeSelectionStances(selected, -1)
	if len(sandboxSum.vehicleIDs) != 3 || sandboxSum.vehicleIDs[0] != 2 {
		t.Fatalf("expected 3 vehicles in sandbox mode, got %v", sandboxSum.vehicleIDs)
	}
}

func TestDeployBarDominationBannerAndDefenceToggle(t *testing.T) {
	// 1. Deploy bar visibility helper
	deployCases := []struct {
		name string
		snap sim.UnitSnapshot
		want bool
	}{
		{"instant weapon hidden", sim.UnitSnapshot{Kind: sim.EntityVehicle, DeployTotal: 0, DeployProgress: 1}, false},
		{"mlrs deploying shown", sim.UnitSnapshot{Kind: sim.EntityVehicle, DeployTotal: 3.0, DeployProgress: 0.64}, true},
		{"mlrs deployed hidden", sim.UnitSnapshot{Kind: sim.EntityVehicle, DeployTotal: 3.0, DeployProgress: 1.0}, false},
		{"dead wreck hidden", sim.UnitSnapshot{Kind: sim.EntityWreck, DeployTotal: 3.0, DeployProgress: 0.25}, false},
	}
	for _, tc := range deployCases {
		if got := shouldShowDeployBar(&tc.snap); got != tc.want {
			t.Errorf("%s: shouldShowDeployBar = %v, want %v", tc.name, got, tc.want)
		}
	}

	// 2. Domination banner text & progress
	if _, _, active := dominationBannerState(sim.DominationStatus{Active: false, Team: -1}); active {
		t.Fatalf("expected inactive domination status to be hidden")
	}
	lblBlue, progBlue, activeBlue := dominationBannerState(sim.DominationStatus{Active: true, Team: 0, RemainingSec: 42.0, TotalSec: 60.0})
	if !activeBlue || lblBlue != "BLUE DOMINATION — 0:42" || math.Abs(float64(progBlue-0.3)) > 1e-4 {
		t.Fatalf("unexpected blue domination banner: active=%v lbl=%q prog=%.3f", activeBlue, lblBlue, progBlue)
	}
	lblRed, progRed, activeRed := dominationBannerState(sim.DominationStatus{Active: true, Team: 1, RemainingSec: 15.0, TotalSec: 60.0})
	if !activeRed || lblRed != "RED DOMINATION — 0:15" || math.Abs(float64(progRed-0.75)) > 1e-4 {
		t.Fatalf("unexpected red domination banner: active=%v lbl=%q prog=%.3f", activeRed, lblRed, progRed)
	}

	// 3. Defence placement toggle switches cleanly between gun_turret and howitzer_turret
	var hud hudState
	sel := newSelectionState()
	sel.attackMoveArmed = true
	hud.toggleDefence("gun_turret", sel)
	if hud.armedDefenceKey != "gun_turret" || sel.attackMoveArmed {
		t.Fatalf("expected gun_turret armed and attackMove cleared, got key=%q attackMove=%v", hud.armedDefenceKey, sel.attackMoveArmed)
	}
	hud.toggleDefence("howitzer_turret", sel)
	if hud.armedDefenceKey != "howitzer_turret" {
		t.Fatalf("expected switch to howitzer_turret, got %q", hud.armedDefenceKey)
	}
	hud.toggleDefence("howitzer_turret", sel)
	if hud.armedDefenceKey != "" {
		t.Fatalf("expected second toggle to disarm, got %q", hud.armedDefenceKey)
	}

	// 4. MLRS inspector tooltip (Wheeled + Rockets + Deploying % vs Setup)
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	mlrsDeploying := &sim.UnitSnapshot{
		ID: 10, Kind: sim.EntityVehicle, TypeKey: "missile_launcher", Team: 0,
		HP: 155, MaxHP: 155, DeployTotal: 3.0, DeployProgress: 0.64,
	}
	infoDep := buildUnitTooltipInfo(mlrsDeploying, gd, 0)
	if strings.Contains(infoDep.Line1, "Wheeled") {
		t.Fatalf("expected tracked MLRS Line1 not to note Wheeled, got %q", infoDep.Line1)
	}
	buggySnap := &sim.UnitSnapshot{
		ID: 12, Kind: sim.EntityVehicle, TypeKey: "scout_buggy", Team: 0, HP: 85, MaxHP: 85,
	}
	if buggyInfo := buildUnitTooltipInfo(buggySnap, gd, 0); !strings.Contains(buggyInfo.Line1, "Wheeled") {
		t.Fatalf("expected scout_buggy Line1 to note Wheeled, got %q", buggyInfo.Line1)
	}
	if !strings.Contains(infoDep.Line2, "Rockets 4x") || !strings.Contains(infoDep.Line2, "Deploying 64%") {
		t.Fatalf("expected MLRS deploying Line2, got %q", infoDep.Line2)
	}
	mlrsReady := &sim.UnitSnapshot{
		ID: 11, Kind: sim.EntityVehicle, TypeKey: "missile_launcher", Team: 0,
		HP: 155, MaxHP: 155, DeployTotal: 3.0, DeployProgress: 1.0,
	}
	infoReady := buildUnitTooltipInfo(mlrsReady, gd, 0)
	if !strings.Contains(infoReady.Line2, "Setup: 3.0s") {
		t.Fatalf("expected ready MLRS Line2 to show Setup: 3.0s, got %q", infoReady.Line2)
	}
}

func TestFacilityComplexUIHelpers(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	if got := shortUnitLabel("engineer", "fallback"); got != "Engineer" {
		t.Errorf("shortUnitLabel(engineer) = %q, want Engineer", got)
	}
	if got := queueAbbrev("engineer"); got != "ENG" {
		t.Errorf("queueAbbrev(engineer) = %q, want ENG", got)
	}

	// 1. collectIdleFactories deduplicates 3 sibling halls into 1 logical idle factory and excludes offline 0/2 complexes.
	snaps := []sim.UnitSnapshot{
		{ID: 10, Kind: sim.EntityStructure, Team: 0, TypeKey: "factory", IsFactory: true, FacilityID: 7, FacilityAlive: 2, FacilityTotal: 3},
		{ID: 11, Kind: sim.EntityStructure, Team: 0, TypeKey: "factory", IsFactory: true, FacilityID: 7, FacilityAlive: 2, FacilityTotal: 3},
		{ID: 12, Kind: sim.EntityStructure, Team: 0, TypeKey: "factory", IsFactory: true, FacilityID: 7, FacilityAlive: 2, FacilityTotal: 3, Collapsed: true},
		{ID: 20, Kind: sim.EntityStructure, Team: 0, TypeKey: "robot_factory", IsFactory: true, FacilityID: 8, FacilityAlive: 0, FacilityTotal: 2, Collapsed: true},
		{ID: 21, Kind: sim.EntityStructure, Team: 0, TypeKey: "robot_factory", IsFactory: true, FacilityID: 8, FacilityAlive: 0, FacilityTotal: 2, Collapsed: true},
	}
	idleFacs := collectIdleFactories(snaps, 0)
	if len(idleFacs) != 1 || idleFacs[0].ID != 10 {
		t.Fatalf("collectIdleFactories = %+v, want single representative ID 10", idleFacs)
	}

	// 2. cycleIdleFactory selects the individual representative factory building cleanly.
	var hud hudState
	sel := newSelectionState()
	hud.cycleIdleFactory(idleFacs, snaps, sel, nil)
	if !sel.selected[10] || len(sel.selected) != 1 {
		t.Fatalf("cycleIdleFactory should select individual factory ID 10, got %v", sel.selected)
	}

	// 3. Unified complex inspector card summarizes intact + collapsed/rebuilding modules.
	powerSel := []*sim.UnitSnapshot{
		{ID: 30, Kind: sim.EntityStructure, Team: 0, TypeKey: "power_generator", HP: 400, MaxHP: 400, FacilityID: 3, FacilityAlive: 2, FacilityTotal: 3, FacilityEfficiency: 0.67},
		{ID: 31, Kind: sim.EntityStructure, Team: 0, TypeKey: "power_generator", HP: 200, MaxHP: 400, FacilityID: 3, FacilityAlive: 2, FacilityTotal: 3, FacilityEfficiency: 0.67},
		{ID: 32, Kind: sim.EntityStructure, Team: 0, TypeKey: "power_cooling_tower", HP: 180, MaxHP: 450, Collapsed: true, FacilityID: 3, FacilityAlive: 2, FacilityTotal: 3, FacilityEfficiency: 0.67},
	}
	cInfo, ok := buildFacilityComplexTooltipInfo(powerSel, nil, gd, 0)
	if !ok {
		t.Fatalf("expected buildFacilityComplexTooltipInfo to recognize single complex")
	}
	if !strings.Contains(cInfo.Line2, "Turbine 100%") || !strings.Contains(cInfo.Line2, "Turbine 50%") || !strings.Contains(cInfo.Line2, "Cooling REBUILD 40%") {
		t.Fatalf("unexpected complex module breakdown Line2: %q", cInfo.Line2)
	}
}
