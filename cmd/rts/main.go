package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/whisk/project-aa/ai"
	"github.com/whisk/project-aa/ai/basic"
	"github.com/whisk/project-aa/client"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/phys/chipmunk"
	"github.com/whisk/project-aa/sim/terrain"
)

func main() {
	mapFlag := flag.String("map", "phase1_huge", "built-in map name (phase1_huge, phase1_main, phase1_tiny) or path to map package dir / sketch .txt")
	seedFlag := flag.Int64("seed", 42, "seed (used for simulation and raw sketches)")
	inputFlag := flag.String("input", "auto", "input mode: auto | mouse | trackpad")
	pitchFlag := flag.Float64("pitch", 0, "camera pitch in degrees (default from physics.json, 90 = straight down)")
	screenshotFlag := flag.String("screenshot", "", "render one frame to PNG and exit")
	ticksFlag := flag.Int("ticks", 0, "simulation ticks to step before taking -screenshot")
	cameraFlag := flag.String("camera", "", "optional camera override x,y,zoom")
	widthFlag := flag.Int("width", 1280, "window/screenshot width")
	heightFlag := flag.Int("height", 720, "window/screenshot height")
	sandboxFlag := flag.Bool("sandbox", false, "run interactive physics sandbox mode (1-3 tanks, 4 boulder, X blast)")
	staticFlag := flag.Bool("static", false, "open static map viewer without starting a live simulation world")
	sceneFlag := flag.String("scene", "", "built-in sandbox scene: push | blast | cliff | wrecks | water | suspension | orders | ballistics | path | path_wild | path_city | path_maze | path_huge (implies -sandbox)")
	physFlag := flag.String("phys", "box2d", "physics backend: box2d | chipmunk")
	headlessFlag := flag.Bool("headless", false, "run simulation without opening a window and print winner, tick, and state hash")
	aiVsAIFlag := flag.Bool("ai-vs-ai", false, "attach Basic AI to both Blue (0) and Red (1) players")
	noAIFlag := flag.Bool("no-ai", false, "disable the default Red Basic AI opponent in match mode")
	aiMasteryFlag := flag.String("ai-mastery", "", "AI mastery level: novice | standard | veteran (default: novice vs human, veteran for -ai-vs-ai)")
	aiAggressionFlag := flag.String("ai-aggression", "", "AI aggression level: coward | calm | aggressive (default: calm vs human, aggressive for -ai-vs-ai)")
	flag.Parse()

	gd, err := data.LoadEmbedded()
	if err != nil {
		fmt.Fprintf(os.Stderr, "load data: %v\n", err)
		os.Exit(1)
	}

	factory, err := parsePhysBackend(*physFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(2)
	}

	isSandbox := *sandboxFlag || *sceneFlag != ""

	var view sim.View
	var world *sim.World
	var resetFn func() (*sim.World, error)
	var title string
	var defaultCam sim.SandboxCamHint
	var hasDefaultCam bool

	if *sceneFlag != "" {
		w, hint, err := sim.BuildSandboxScene(*sceneFlag, *seedFlag, gd, factory)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sandbox scene %q: %v\n", *sceneFlag, err)
			os.Exit(1)
		}
		world = w
		view = w
		defaultCam = hint
		hasDefaultCam = true
		title = fmt.Sprintf("rts-demo — sandbox:%s (%s)", *sceneFlag, w.BackendName())
		sceneCopy := *sceneFlag
		seedCopy := *seedFlag
		resetFn = func() (*sim.World, error) {
			nw, _, err := sim.BuildSandboxScene(sceneCopy, seedCopy, gd, factory)
			return nw, err
		}
	} else {
		pkg, err := loadMap(*mapFlag, *seedFlag, gd)
		if err != nil {
			fmt.Fprintf(os.Stderr, "load map %q: %v\n", *mapFlag, err)
			os.Exit(1)
		}
		ter := terrain.New(pkg, gd)
		if *staticFlag && !isSandbox {
			view = sim.NewStaticView(ter, gd)
			title = fmt.Sprintf("rts-demo — %s (%dx%d)", pkg.Meta.Name, pkg.Meta.Width, pkg.Meta.Height)
		} else if isSandbox {
			world = sim.NewWorld(ter, gd, sim.WorldConfig{Seed: *seedFlag, PhysFactory: factory})
			view = world
			title = fmt.Sprintf("rts-demo — sandbox %s (%dx%d, %s)", pkg.Meta.Name, pkg.Meta.Width, pkg.Meta.Height, world.BackendName())
			seedCopy := *seedFlag
			resetFn = func() (*sim.World, error) {
				return sim.NewWorld(ter, gd, sim.WorldConfig{Seed: seedCopy, PhysFactory: factory}), nil
			}
		} else {
			world = sim.NewWorld(ter, gd, sim.WorldConfig{Seed: *seedFlag, PhysFactory: factory})
			world.SpawnStarterSquads()
			view = world
			title = fmt.Sprintf("rts-demo — %s (%dx%d, %s)", pkg.Meta.Name, pkg.Meta.Width, pkg.Meta.Height, world.BackendName())
			if len(ter.Meta.HQs) > 0 {
				defaultCam = sim.SandboxCamHint{X: ter.Meta.HQs[0].Pos.X + 16, Y: ter.Meta.HQs[0].Pos.Y, Zoom: 112}
				hasDefaultCam = true
			}
			seedCopy := *seedFlag
			resetFn = func() (*sim.World, error) {
				nw := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: seedCopy, PhysFactory: factory})
				nw.SpawnStarterSquads()
				return nw, nil
			}
		}
	}
	defer func() {
		if world != nil {
			world.Destroy()
		}
	}()

	var aiPlayers []ai.Player
	if world != nil && !isSandbox && !*staticFlag {
		profile := basic.DefaultMatchProfile
		if *aiVsAIFlag {
			profile = basic.DefaultAIvsAIProfile
		}
		if *aiMasteryFlag != "" {
			m, err := basic.ParseMastery(*aiMasteryFlag)
			if err != nil {
				fmt.Fprintf(os.Stderr, "invalid -ai-mastery: %v\n", err)
				os.Exit(2)
			}
			profile.Mastery = m
		}
		if *aiAggressionFlag != "" {
			ag, err := basic.ParseAggression(*aiAggressionFlag)
			if err != nil {
				fmt.Fprintf(os.Stderr, "invalid -ai-aggression: %v\n", err)
				os.Exit(2)
			}
			profile.Aggression = ag
		}

		if *aiVsAIFlag {
			aiPlayers = []ai.Player{
				basic.NewWithProfile(0, *seedFlag, profile),
				basic.NewWithProfile(1, *seedFlag, profile),
			}
			title += fmt.Sprintf(" [AI vs AI: %s/%s]", profile.Mastery, profile.Aggression)
		} else if !*noAIFlag {
			aiPlayers = []ai.Player{
				basic.NewWithProfile(1, *seedFlag, profile),
			}
			title += fmt.Sprintf(" [vs AI: %s/%s]", profile.Mastery, profile.Aggression)
		}
	}

	if *headlessFlag {
		if world == nil {
			fmt.Fprintln(os.Stderr, "-headless requires a simulation world (cannot be combined with -static)")
			os.Exit(2)
		}
		maxTicks := *ticksFlag
		if maxTicks <= 0 {
			maxTicks = 54000
		}
		runHeadless(world, aiPlayers, maxTicks)
		return
	}

	var onBeforeStep func(w *sim.World) float64
	var onReset func()
	if len(aiPlayers) > 0 {
		onBeforeStep = func(w *sim.World) float64 {
			t0 := time.Now()
			for _, p := range aiPlayers {
				for _, cmd := range p.Step(w) {
					w.Enqueue(cmd)
				}
			}
			return float64(time.Since(t0).Microseconds()) / 1000.0
		}
		seedCopy := *seedFlag
		onReset = func() {
			for _, p := range aiPlayers {
				p.Reset(seedCopy)
			}
		}
	}

	cfg := client.AppConfig{
		Title:           title,
		Width:           int32(*widthFlag),
		Height:          int32(*heightFlag),
		InputMode:       parseInputMode(*inputFlag),
		PitchDeg:        *pitchFlag,
		ScreenshotPath:  *screenshotFlag,
		ScreenshotTicks: *ticksFlag,
		World:           world,
		Sandbox:         isSandbox,
		Spectator:       *aiVsAIFlag,
		StartPaused:     world != nil && !isSandbox && !*aiVsAIFlag && !*staticFlag && *screenshotFlag == "",
		SceneName:       *sceneFlag,
		ResetWorld:      resetFn,
		OnBeforeStep:    onBeforeStep,
		OnReset:         onReset,
	}

	if hasDefaultCam {
		cfg.HasCamOverride = true
		cfg.CamX, cfg.CamY, cfg.CamZoom = defaultCam.X, defaultCam.Y, defaultCam.Zoom
	}
	if *cameraFlag != "" {
		x, y, z, err := parseCamera(*cameraFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid -camera %q: %v\n", *cameraFlag, err)
			os.Exit(2)
		}
		cfg.HasCamOverride = true
		cfg.CamX, cfg.CamY, cfg.CamZoom = x, y, z
	}

	if err := client.Run(view, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "run client: %v\n", err)
		os.Exit(1)
	}
}

func runHeadless(world *sim.World, aiPlayers []ai.Player, maxTicks int) {
	var totalSimNS, totalAINS int64
	ticksRun := 0
	for t := 0; t < maxTicks && world.Winner() < 0; t++ {
		if len(aiPlayers) > 0 {
			tAI := time.Now()
			for _, p := range aiPlayers {
				for _, cmd := range p.Step(world) {
					world.Enqueue(cmd)
				}
			}
			totalAINS += time.Since(tAI).Nanoseconds()
		}
		tSim := time.Now()
		world.Step()
		totalSimNS += time.Since(tSim).Nanoseconds()
		ticksRun++
	}

	winnerStr := "Timeout"
	switch world.Winner() {
	case 0:
		winnerStr = "Blue"
	case 1:
		winnerStr = "Red"
	case 2:
		winnerStr = "Draw"
	}
	tickRate := world.GameData().Physics.TickRate
	if tickRate <= 0 {
		tickRate = 30
	}
	totalSec := int(world.Tick()) / tickRate
	ec0 := world.PlayerEconomy(0)
	ec1 := world.PlayerEconomy(1)
	avgSimMS := 0.0
	avgAIMS := 0.0
	if ticksRun > 0 {
		avgSimMS = float64(totalSimNS) / float64(ticksRun) / 1e6
		avgAIMS = float64(totalAINS) / float64(ticksRun) / 1e6
	}
	living, wrecks := world.UnitCount()
	fmt.Printf("winner=%s tick=%d time=%02d:%02d sectors=%d:%d units=%d wrecks=%d sim_ms=%.3f ai_ms=%.3f hash=%s\n",
		winnerStr, world.Tick(), totalSec/60, totalSec%60,
		ec0.SectorsOwned, ec1.SectorsOwned, living, wrecks, avgSimMS, avgAIMS, world.StateHash())
}

func parsePhysBackend(name string) (phys.Factory, error) {
	switch strings.ToLower(name) {
	case "", "box2d":
		return box2d.New, nil
	case "chipmunk":
		return chipmunk.New, nil
	default:
		return nil, fmt.Errorf("unknown -phys backend %q (expected box2d or chipmunk)", name)
	}
}

func loadMap(spec string, seed int64, gd *data.GameData) (*mapfmt.MapPackage, error) {
	// 1. Check disk path first (directory = map package, file = sketch .txt)
	if info, err := os.Stat(spec); err == nil {
		if info.IsDir() {
			return mapfmt.ReadPackage(spec)
		}
		return loadSketchFile(spec, seed, gd)
	}

	// 2. Check built-in map package in data/files/maps/<spec> on disk
	localPkg := filepath.Join("data", "files", "maps", spec)
	if info, err := os.Stat(localPkg); err == nil && info.IsDir() {
		return mapfmt.ReadPackage(localPkg)
	}

	// 3. Check embedded built-in maps (phase1_main, phase1_tiny, phase1_huge)
	if pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/"+spec); err == nil {
		return pkg, nil
	}

	return nil, fmt.Errorf("map not found on disk or in embedded maps")
}

func loadSketchFile(path string, seed int64, gd *data.GameData) (*mapfmt.MapPackage, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sk, err := mapfmt.ParseSketch(f)
	if err != nil {
		return nil, err
	}
	cfg := mapgen.DefaultRefineConfig(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), seed)
	cfg.LevelHeight = gd.Physics.HeightLevelUnits
	cfg.WaterLevel = gd.Physics.WaterLevel
	cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
	cfg.MaxSlope = gd.Physics.MaxSlope
	cfg.HomeSectorIncome = gd.Economy.HomeSectorIncome
	cfg.SectorIncome = gd.Economy.SectorIncome
	pkg, _, err := mapgen.Refine(sk, cfg)
	return pkg, err
}

func parseInputMode(s string) client.InputMode {
	switch strings.ToLower(s) {
	case "mouse":
		return client.InputMouse
	case "trackpad":
		return client.InputTrackpad
	default:
		return client.InputAuto
	}
}

func parseCamera(s string) (float64, float64, float64, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 3 {
		return 0, 0, 0, fmt.Errorf("expected x,y,zoom")
	}
	x, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	y, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	z, err3 := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, fmt.Errorf("invalid numbers in %q", s)
	}
	return x, y, z, nil
}
