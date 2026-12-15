package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/whisk/project-aa/ai"
	_ "github.com/whisk/project-aa/ai/basic"
	"github.com/whisk/project-aa/client"
	"github.com/whisk/project-aa/client/render"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/phys/chipmunk"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/telemetry"
)

func main() {
	os.Exit(run())
}

func run() (exitCode int) {
	mapFlag := flag.String("map", "phase2_main", "built-in map name (phase2_main, phase2_flagship, phase1_huge, phase1_main, phase1_tiny), 'random' (or 'random:preset[:biome[:generator]][?k=v]'), or path to map package dir / sketch .txt")
	mapgenFlag := flag.String("mapgen", "", "shortcut for -map-generator (geomorph | classic); implies random map when -map is omitted")
	presetFlag := flag.String("preset", "", "deprecated alias for -map-preset (small | medium | large | huge)")
	biomeFlag := flag.String("biome", "", "deprecated alias for -map-biome (abandoned_earth | temperate | desert | arctic | volcanic)")
	symmetryFlag := flag.String("symmetry", "", "deprecated (graph-balanced procedural generation is now always used)")
	seedFlag := flag.Int64("seed", 42, "seed (used for simulation, raw sketches, and random maps; auto-randomized for random maps if omitted)")
	mapParams := mapgen.DefaultGenerateParams("medium", "abandoned_earth", 42)
	mapParams.BindFlags(flag.CommandLine, "map-")
	inputFlag := flag.String("input", "auto", "input mode: auto | mouse | trackpad")
	pitchFlag := flag.Float64("pitch", 0, "camera pitch in degrees (default from physics.json, 90 = straight down)")
	isolinesFlag := flag.String("isolines", "1x", "terrain isoline density: 1x (rare, default) | 2x (dense) | off (none)")
	uiScaleFlag := flag.Float64("ui-scale", 0, "UI scale multiplier 0.75..2.0 (0 = use saved setting or 1.0)")
	screenFlag := flag.String("screen", "", "optional initial/screenshot screen: start | setup | settings | results | match")
	quickStartFlag := flag.Bool("quickstart", false, "skip Start Screen and launch straight into a match")
	screenshotFlag := flag.String("screenshot", "", "render one frame to PNG and exit")
	ticksFlag := flag.Int("ticks", 0, "simulation ticks to step before taking -screenshot or stopping -headless")
	cameraFlag := flag.String("camera", "", "optional camera override x,y,zoom")
	widthFlag := flag.Int("width", 1280, "window/screenshot width")
	heightFlag := flag.Int("height", 720, "window/screenshot height")
	sandboxFlag := flag.Bool("sandbox", false, "run interactive physics sandbox mode (1-3 tanks, 4 boulder, 5-8 artillery/turrets, X blast)")
	staticFlag := flag.Bool("static", false, "open static map viewer without starting a live simulation world")
	sceneFlag := flag.String("scene", "", "built-in sandbox scene: push | blast | cliff | wrecks | water | suspension | orders | ballistics | factory | trees | ruins | traps | artillery | robots | path | path_wild | path_city | path_maze | path_huge (implies -sandbox)")
	physFlag := flag.String("phys", "box2d", "physics backend: box2d | chipmunk")
	headlessFlag := flag.Bool("headless", false, "run simulation without opening a window and print winner, tick, and state hash")
	aiVsAIFlag := flag.Bool("ai-vs-ai", false, "attach Basic AI to both Blue (0) and Red (1) players")
	noAIFlag := flag.Bool("no-ai", false, "disable the default Red Basic AI opponent in match mode")
	aiFlag := flag.String("ai", "basic", "AI implementation spec from registry (e.g. basic or basic:veteran/aggressive)")
	aiMasteryFlag := flag.String("ai-mastery", "", "AI mastery level: novice | standard | veteran (default: novice vs human, veteran for -ai-vs-ai)")
	aiAggressionFlag := flag.String("ai-aggression", "", "AI aggression level: coward | calm | aggressive (default: calm vs human, aggressive for -ai-vs-ai)")
	modelSheetFlag := flag.String("model-sheet", "", "render headless contact sheet PNG of all registered 3D models and exit")
	modelFilterFlag := flag.String("model-filter", "", "optional substring filter for -model-sheet (e.g. tank, hq, factory)")
	logDirFlag := flag.String("log-dir", ".rts-logs", "directory for session telemetry dumps (latest.json & F9 snapshots)")
	noLogFlag := flag.Bool("no-log", false, "disable default telemetry/debug log dumping")
	replayFlag := flag.String("replay", "", "replay a saved telemetry dump (.rts-logs/latest.json or snapshot-*.json)")
	statsIntervalFlag := flag.Int("stats-interval", 0, "in -headless mode, print periodic match stats every N ticks (e.g. 1800 = 60s)")
	flag.Parse()

	visited := make(map[string]bool)
	anyMapGenFlag := false
	flag.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
		if f.Name == "mapgen" || strings.HasPrefix(f.Name, "map-") {
			anyMapGenFlag = true
		}
	})
	seedExplicit := visited["seed"]
	mapSeedExplicit := visited["map-seed"]
	if *mapgenFlag != "" {
		mapParams.Generator = *mapgenFlag
	}
	if visited["preset"] && !visited["map-preset"] {
		mapParams.Preset = *presetFlag
	}
	if visited["biome"] && !visited["map-biome"] {
		mapParams.Biome = *biomeFlag
	}
	// Passing -mapgen or any -map-* flag without an explicit -map implies random map generation!
	if !visited["map"] && anyMapGenFlag && *replayFlag == "" {
		*mapFlag = "random"
	}

	var replayDump *telemetry.SessionDump
	if *replayFlag != "" {
		d, err := telemetry.LoadDump(*replayFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "load -replay: %v\n", err)
			return 2
		}
		replayDump = d
		if replayDump.Meta.MapName != "" {
			*mapFlag = replayDump.Meta.MapName
		}
		*seedFlag = replayDump.Meta.Seed
		if replayDump.Meta.PhysBackend != "" && replayDump.Meta.PhysBackend != "none" {
			*physFlag = replayDump.Meta.PhysBackend
		}
	}

	gd, err := data.LoadEmbedded()
	if err != nil {
		fmt.Fprintf(os.Stderr, "load data: %v\n", err)
		return 1
	}

	if *modelSheetFlag != "" {
		if err := client.RunModelSheet(*modelSheetFlag, *modelFilterFlag, int32(*widthFlag), int32(*heightFlag), gd); err != nil {
			fmt.Fprintf(os.Stderr, "model-sheet: %v\n", err)
			return 1
		}
		return 0
	}

	factory, err := parsePhysBackend(*physFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 2
	}

	isSandbox := (*sandboxFlag || *sceneFlag != "") && replayDump == nil

	var view sim.View
	var world *sim.World
	var resetFn func() (*sim.World, error)
	var title string
	var mapName string
	var mapHash string
	var defaultCam sim.SandboxCamHint
	var hasDefaultCam bool

	if *sceneFlag != "" && replayDump == nil {
		w, hint, err := sim.BuildSandboxScene(*sceneFlag, *seedFlag, gd, factory)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sandbox scene %q: %v\n", *sceneFlag, err)
			return 1
		}
		world = w
		view = w
		mapName = "scene:" + *sceneFlag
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
		if isRandomMapSpec(*mapFlag) && replayDump == nil {
			if mapSeedExplicit {
				if !seedExplicit {
					*seedFlag = mapParams.Seed
				}
			} else if seedExplicit {
				mapParams.Seed = *seedFlag
			} else {
				// Pick a fresh positive seed so repeated `./rts -map random` runs give new maps every time.
				s := time.Now().UnixNano() % 1_000_000_000
				if s <= 0 {
					s = 1
				}
				*seedFlag = s
				mapParams.Seed = s
			}
		} else if replayDump != nil {
			mapParams.Seed = *seedFlag
		}
		pkg, err := loadMap(*mapFlag, *seedFlag, mapParams, *symmetryFlag, gd)
		if err != nil {
			fmt.Fprintf(os.Stderr, "load map %q: %v\n", *mapFlag, err)
			return 1
		}
		mapHash = pkg.HeightmapHash()
		if isRandomMapSpec(*mapFlag) && replayDump == nil {
			fmt.Printf("generated random map: %s (%dx%d, generator=%v, biome=%s, sectors=%d, factories=%d [B:%v C:%v R:%v], bridges=%d, trees=%d, wrecks=%d, fairness=%v, seed=%d, hash=%s)\n",
				pkg.Meta.Name, pkg.Meta.Width, pkg.Meta.Height, pkg.Meta.Parameters["generator"], pkg.Meta.Biome,
				len(pkg.Meta.Sectors), len(pkg.Meta.Factories),
				pkg.Meta.Parameters["blueFactories"], pkg.Meta.Parameters["contestedFactories"], pkg.Meta.Parameters["redFactories"],
				len(pkg.Meta.Bridges), len(pkg.Meta.Trees), len(pkg.Meta.BattleWrecks), pkg.Meta.Parameters["fairnessScore"], mapParams.Seed, mapHash[:12])
			if tele, ok := pkg.Meta.Parameters["mapgenTelemetry"].(mapgen.MapgenTelemetry); ok {
				fmt.Println(tele.FormatSummaryLine())
			}
			fmt.Printf("replay this exact map with: ./rts -map '%s' -seed %d\n", pkg.Meta.Name, mapParams.Seed)
		}
		ter := terrain.New(pkg, gd)
		mapName = pkg.Meta.Name
		if *staticFlag && !isSandbox && replayDump == nil {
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
			if pos, ok := client.DefaultHQCameraPos(ter, 0); ok {
				defaultCam = sim.SandboxCamHint{X: pos.X, Y: pos.Y, Zoom: 112}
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
	var aiProfileNames []string
	modeLabel := "match"
	if replayDump != nil {
		modeLabel = "replay"
		aiPlayers = buildReplayPlayers(replayDump.Commands)
		aiProfileNames = []string{"replay"}
		title += " [REPLAY]"
	} else if isSandbox {
		modeLabel = "sandbox"
	} else if *staticFlag {
		modeLabel = "static"
	} else if world != nil {
		if *aiVsAIFlag {
			modeLabel = "ai-vs-ai"
			p0, err := ai.Create(*aiFlag, ai.BuildOptions{
				Team:       0,
				Seed:       *seedFlag,
				Mastery:    *aiMasteryFlag,
				Aggression: *aiAggressionFlag,
				AIvsAI:     true,
			})
			if err != nil {
				fmt.Fprintf(os.Stderr, "create AI P0: %v\n", err)
				return 2
			}
			p1, err := ai.Create(*aiFlag, ai.BuildOptions{
				Team:       1,
				Seed:       *seedFlag,
				Mastery:    *aiMasteryFlag,
				Aggression: *aiAggressionFlag,
				AIvsAI:     true,
			})
			if err != nil {
				fmt.Fprintf(os.Stderr, "create AI P1: %v\n", err)
				return 2
			}
			aiPlayers = []ai.Player{p0, p1}
			aiProfileNames = []string{"P0:" + p0.Name(), "P1:" + p1.Name()}
			title += fmt.Sprintf(" [AI vs AI: %s]", p0.Name())
		} else if !*noAIFlag {
			p1, err := ai.Create(*aiFlag, ai.BuildOptions{
				Team:       1,
				Seed:       *seedFlag,
				Mastery:    *aiMasteryFlag,
				Aggression: *aiAggressionFlag,
				AIvsAI:     false,
			})
			if err != nil {
				fmt.Fprintf(os.Stderr, "create AI P1: %v\n", err)
				return 2
			}
			aiPlayers = []ai.Player{p1}
			aiProfileNames = []string{"P1:" + p1.Name()}
			title += fmt.Sprintf(" [vs AI: %s]", p1.Name())
		}
	}
	if *headlessFlag && modeLabel != "replay" {
		modeLabel = "headless:" + modeLabel
	}

	// Default always-on telemetry session (in-memory ring buffers + periodic atomic disk dumps + exit/signal/panic dump).
	// Disabled only when -no-log or -screenshot is set.
	var sess *telemetry.Session
	clientOwnsFinalState := false
	if !*noLogFlag && *screenshotFlag == "" && view != nil {
		ter := view.Terrain()
		mapSummary := buildTelemetryMapSummary(ter, mapHash)
		sess = telemetry.NewSession(telemetry.SessionConfig{
			Enabled:       true,
			Dir:           *logDirFlag,
			LatestFile:    "latest.json",
			FlushInterval: 15 * time.Second,
			MapName:       mapName,
			MapWidth:      ter.Width,
			MapHeight:     ter.Height,
			Map:           mapSummary,
			Seed:          *seedFlag,
			Mode:          modeLabel,
			PhysBackend:   view.BackendName(),
			AIProfiles:    aiProfileNames,
		})

		// Dump synchronously on normal exit OR panic (capturing full stack trace!)
		defer func() {
			if r := recover(); r != nil {
				stack := string(debug.Stack())
				if !clientOwnsFinalState && world != nil {
					sess.SetFinalState(world)
				}
				if p, err := sess.FlushSync(fmt.Sprintf("panic: %v", r), stack); err == nil {
					fmt.Fprintf(os.Stderr, "[telemetry] panic dump written to %s\n", p)
				}
				panic(r)
			}
			if !clientOwnsFinalState && world != nil {
				sess.SetFinalState(world)
			}
			_, _ = sess.FlushSync("normal_exit", "")
		}()

		// Dump synchronously on Ctrl-C / SIGTERM abort
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		go func() {
			sig, ok := <-sigCh
			if !ok {
				return
			}
			if p, err := sess.FlushSync("signal:"+sig.String(), ""); err == nil {
				fmt.Fprintf(os.Stderr, "\n[telemetry] abort dump written to %s\n", p)
			}
			os.Exit(130)
		}()
		defer signal.Stop(sigCh)
	}

	if *headlessFlag {
		if world == nil {
			fmt.Fprintln(os.Stderr, "-headless requires a simulation world (cannot be combined with -static)")
			return 2
		}
		maxTicks := *ticksFlag
		if maxTicks <= 0 {
			if replayDump != nil && replayDump.Meta.FinalTick > 0 {
				maxTicks = int(replayDump.Meta.FinalTick)
			} else {
				maxTicks = 54000
			}
		}
		runHeadless(world, aiPlayers, sess, maxTicks, *statsIntervalFlag, replayDump)
		return 0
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

	var debugProviders []ai.DebugProvider
	for _, p := range aiPlayers {
		if dp, ok := p.(ai.DebugProvider); ok {
			debugProviders = append(debugProviders, dp)
		}
	}

	spectator := *aiVsAIFlag || replayDump != nil
	initialScreen := strings.ToLower(strings.TrimSpace(*screenFlag))
	directLaunch := *quickStartFlag || *sandboxFlag || *sceneFlag != "" || *staticFlag || *replayFlag != "" ||
		*screenshotFlag != "" || *aiVsAIFlag || *noAIFlag || visited["map"] || anyMapGenFlag || visited["preset"] || visited["biome"]
	if initialScreen == "" && !directLaunch {
		initialScreen = "start"
	}

	buildRefineCfg := func(name string, seed int64) mapgen.RefineConfig {
		rcfg := mapgen.DefaultRefineConfig(name, seed)
		rcfg.LevelHeight = gd.Physics.HeightLevelUnits
		rcfg.WaterLevel = gd.Physics.WaterLevel
		rcfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
		rcfg.MaxSlope = gd.Physics.MaxSlope
		rcfg.HomeSectorIncome = gd.Economy.HomeSectorIncome
		rcfg.SectorIncome = gd.Economy.SectorIncome
		if rock, ok := gd.Obstacles.Obstacles["rock"]; ok && rock.Height > 0 {
			rcfg.RockHeight = rock.Height
		}
		return rcfg
	}

	loadPreviewFn := func(req client.MatchLaunchRequest) client.MapPreviewResult {
		var pkg *mapfmt.MapPackage
		var issues []mapgen.ValidationIssue
		var err error
		seed := req.Seed
		if seed <= 0 {
			seed = req.Params.Seed
		}
		if seed <= 0 {
			seed = 42
		}
		switch req.Source {
		case client.MapSourceProcedural:
			p := req.Params
			if p.Preset == "" {
				p.Preset = "medium"
			}
			if p.Biome == "" {
				p.Biome = "abandoned_earth"
			}
			if p.Generator == "" {
				p.Generator = "geomorph"
			}
			if p.Seed <= 0 {
				p.Seed = seed
			}
			p.CandidateBudget = 1
			name := p.CanonicalSpec()
			p.Name = name
			rcfg := buildRefineCfg(name, p.Seed)
			pkg, issues, err = mapgen.GenerateMap(p, rcfg)
			if err == nil && pkg != nil {
				pkg.Meta.Name = name
			}
		case client.MapSourceBuiltin, client.MapSourcePath:
			pkg, err = loadMap(req.MapName, seed, mapParams, "", gd)
		default:
			pkg, err = loadMap("phase2_main", seed, mapParams, "", gd)
		}
		if err != nil || pkg == nil {
			if err == nil {
				err = fmt.Errorf("map package is empty")
			}
			return client.MapPreviewResult{Err: err}
		}
		rcfg := buildRefineCfg(pkg.Meta.Name, seed)
		img := mapgen.RenderPreview(pkg, issues, rcfg)
		fairness := ""
		if v, ok := pkg.Meta.Parameters["fairnessScore"]; ok {
			fairness = fmt.Sprintf("%v", v)
		}
		return client.MapPreviewResult{
			Pkg:      pkg,
			Image:    img,
			Issues:   issues,
			MapName:  pkg.Meta.Name,
			Fairness: fairness,
		}
	}

	startMatchFn := func(req client.MatchLaunchRequest) (*client.MatchSession, error) {
		seed := req.Seed
		if seed <= 0 {
			seed = req.Params.Seed
		}
		if seed <= 0 {
			seed = 42
		}
		pkg := req.PrebuiltPkg
		if pkg == nil {
			pr := loadPreviewFn(req)
			if pr.Err != nil {
				return nil, pr.Err
			}
			pkg = pr.Pkg
		}
		ter := terrain.New(pkg, gd)
		w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: seed, PhysFactory: factory})
		w.SpawnStarterSquads()

		var players []ai.Player
		isReplay := len(req.ReplayCommands) > 0
		isSpec := req.PlayerSide < 0 || isReplay
		pTeam := req.PlayerSide
		if pTeam != 0 && pTeam != 1 {
			pTeam = 0
		}
		if isReplay {
			players = buildReplayPlayers(req.ReplayCommands)
		} else {
			mastery, aggr := client.DifficultyToAI(req.Difficulty, req.Mastery, req.Aggression)
			if isSpec {
				p0, err := ai.Create(*aiFlag, ai.BuildOptions{Team: 0, Seed: seed, Mastery: mastery, Aggression: aggr, AIvsAI: true})
				if err != nil {
					w.Destroy()
					return nil, err
				}
				p1, err := ai.Create(*aiFlag, ai.BuildOptions{Team: 1, Seed: seed, Mastery: mastery, Aggression: aggr, AIvsAI: true})
				if err != nil {
					w.Destroy()
					return nil, err
				}
				players = []ai.Player{p0, p1}
			} else {
				aiTeam := 1 - pTeam
				opp, err := ai.Create(*aiFlag, ai.BuildOptions{Team: aiTeam, Seed: seed, Mastery: mastery, Aggression: aggr, AIvsAI: false})
				if err != nil {
					w.Destroy()
					return nil, err
				}
				players = []ai.Player{opp}
			}
		}

		var dbg []ai.DebugProvider
		for _, p := range players {
			if dp, ok := p.(ai.DebugProvider); ok {
				dbg = append(dbg, dp)
			}
		}

		var beforeStep func(*sim.World) float64
		var resetAI func()
		if len(players) > 0 {
			beforeStep = func(sw *sim.World) float64 {
				t0 := time.Now()
				for _, p := range players {
					for _, cmd := range p.Step(sw) {
						sw.Enqueue(cmd)
					}
				}
				return float64(time.Since(t0).Microseconds()) / 1000.0
			}
			resetAI = func() {
				for _, p := range players {
					p.Reset(seed)
				}
			}
		}

		resetWorld := func() (*sim.World, error) {
			ter2 := terrain.New(pkg, gd)
			nw := sim.NewWorld(ter2, gd, sim.WorldConfig{Seed: seed, PhysFactory: factory})
			nw.SpawnStarterSquads()
			return nw, nil
		}

		if sess != nil {
			matchMode := "match"
			if isReplay {
				matchMode = "replay"
			} else if isSpec {
				matchMode = "ai_vs_ai"
			}
			var matchAI []string
			for _, p := range players {
				matchAI = append(matchAI, fmt.Sprintf("P%d:%s", p.Team(), p.Name()))
			}
			sess.UpdateMatchMeta(
				pkg.Meta.Name,
				ter.Width,
				ter.Height,
				buildTelemetryMapSummary(ter, pkg.HeightmapHash()),
				seed,
				matchMode,
				matchAI,
			)
		}

		return &client.MatchSession{
			World:            w,
			MapName:          pkg.Meta.Name,
			MapHash:          pkg.HeightmapHash(),
			Seed:             seed,
			PlayerTeam:       pTeam,
			Spectator:        isSpec,
			IsReplay:         isReplay,
			ResetWorld:       resetWorld,
			OnBeforeStep:     beforeStep,
			OnReset:          resetAI,
			AIDebugProviders: dbg,
		}, nil
	}

	cfg := client.AppConfig{
		Title:              title,
		Width:              int32(*widthFlag),
		Height:             int32(*heightFlag),
		InputMode:          parseInputMode(*inputFlag),
		PitchDeg:           *pitchFlag,
		InitialContourMode: parseContourMode(*isolinesFlag),
		UIScale:            float32(*uiScaleFlag),
		InitialScreen:      initialScreen,
		ScreenshotPath:     *screenshotFlag,
		ScreenshotTicks:    *ticksFlag,
		World:              world,
		PlayerTeam:         0,
		MapName:            mapName,
		Seed:               *seedFlag,
		Sandbox:            isSandbox,
		Spectator:          spectator,
		StartPaused:        world != nil && !isSandbox && !spectator && !*staticFlag && *screenshotFlag == "",
		SceneName:          *sceneFlag,
		ResetWorld:         resetFn,
		OnBeforeStep:       onBeforeStep,
		OnReset:            onReset,
		Telemetry:          sess,
		AIDebugProviders:   debugProviders,
		BuiltinMaps:        data.ListEmbeddedMaps(),
		InitialParams:      mapParams,
		StartMatchFn:       startMatchFn,
		LoadPreviewFn:      loadPreviewFn,
	}

	if hasDefaultCam {
		cfg.HasCamOverride = true
		cfg.CamX, cfg.CamY, cfg.CamZoom = defaultCam.X, defaultCam.Y, defaultCam.Zoom
	}
	if *cameraFlag != "" {
		x, y, z, err := parseCamera(*cameraFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid -camera %q: %v\n", *cameraFlag, err)
			return 2
		}
		cfg.HasCamOverride = true
		cfg.CamX, cfg.CamY, cfg.CamZoom = x, y, z
	}

	clientOwnsFinalState = true
	if err := client.Run(view, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "run client: %v\n", err)
		return 1
	}
	return 0
}

func buildReplayPlayers(cmds []sim.Command) []ai.Player {
	var p0, p1 []sim.Command
	for _, c := range cmds {
		if c.Player == 1 {
			p1 = append(p1, c)
		} else {
			p0 = append(p0, c)
		}
	}
	return []ai.Player{
		ai.NewScriptPlayer("replay-blue", 0, p0),
		ai.NewScriptPlayer("replay-red", 1, p1),
	}
}

func runHeadless(
	world *sim.World,
	aiPlayers []ai.Player,
	sess *telemetry.Session,
	maxTicks int,
	statsInterval int,
	replayDump *telemetry.SessionDump,
) {
	var totalSimNS, totalAINS int64
	ticksRun := 0
	stopOnWinner := replayDump == nil
	for t := 0; t < maxTicks && (!stopOnWinner || world.Winner() < 0); t++ {
		var aiMS float64
		if len(aiPlayers) > 0 {
			tAI := time.Now()
			for _, p := range aiPlayers {
				for _, cmd := range p.Step(world) {
					world.Enqueue(cmd)
				}
			}
			aiNS := time.Since(tAI).Nanoseconds()
			totalAINS += aiNS
			aiMS = float64(aiNS) / 1e6
		}
		tSim := time.Now()
		world.Step()
		totalSimNS += time.Since(tSim).Nanoseconds()
		ticksRun++

		if sess != nil {
			sess.RecordSimTick(world, aiMS)
		}
		if statsInterval > 0 && ticksRun%statsInterval == 0 {
			tickRate := world.GameData().Physics.TickRate
			if tickRate <= 0 {
				tickRate = 30
			}
			sec := int(world.Tick()) / tickRate
			ec0 := world.PlayerEconomy(0)
			ec1 := world.PlayerEconomy(1)
			living, wrecks := world.UnitCount()
			if sess != nil {
				sum := sess.LiveSummary()
				fmt.Printf("  [t=%6d %02d:%02d] sec=%d:%d units=%d wrecks=%d sim_avg=%.2fms p95=%.2fms max=%.1fms(%s) anom=%d\n",
					world.Tick(), sec/60, sec%60, ec0.SectorsOwned, ec1.SectorsOwned, living, wrecks,
					sum.SimAvgMS, sum.SimP95MS, sum.SimMaxMS, sum.SimMaxCulprit, sum.AnomalyCount)
			} else {
				fmt.Printf("  [t=%6d %02d:%02d] sec=%d:%d units=%d wrecks=%d\n",
					world.Tick(), sec/60, sec%60, ec0.SectorsOwned, ec1.SectorsOwned, living, wrecks)
			}
		}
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
	finalHash := world.StateHash()
	extra := ""
	if sess != nil {
		sum := sess.LiveSummary()
		extra = fmt.Sprintf(" p95_ms=%.2f max_ms=%.2f anom=%d", sum.SimP95MS, sum.SimMaxMS, sum.AnomalyCount)
	}
	if replayDump != nil && replayDump.Meta.FinalHash != "" && int(world.Tick()) == int(replayDump.Meta.FinalTick) {
		if finalHash == replayDump.Meta.FinalHash {
			extra += " replay_hash=MATCH"
		} else {
			extra += fmt.Sprintf(" replay_hash=MISMATCH(want=%s)", replayDump.Meta.FinalHash)
		}
	}
	fmt.Printf("winner=%s tick=%d time=%02d:%02d sectors=%d:%d units=%d wrecks=%d sim_ms=%.3f ai_ms=%.3f%s hash=%s\n",
		winnerStr, world.Tick(), totalSec/60, totalSec%60,
		ec0.SectorsOwned, ec1.SectorsOwned, living, wrecks, avgSimMS, avgAIMS, extra, finalHash)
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

func isRandomMapSpec(spec string) bool {
	low := strings.ToLower(strings.TrimSpace(spec))
	return low == "random" || strings.HasPrefix(low, "random:") || strings.HasPrefix(low, "random?")
}

func generateRandomMap(spec string, baseParams mapgen.GenerateParams, gd *data.GameData) (*mapfmt.MapPackage, error) {
	params := baseParams

	// Allow compact spec syntax `random[:preset[:biome[:generator]]][?k=v&...]` (also used by -replay).
	trimmed := strings.TrimSpace(spec)
	query := ""
	if qIdx := strings.IndexByte(trimmed, '?'); qIdx >= 0 {
		query = trimmed[qIdx+1:]
		trimmed = trimmed[:qIdx]
	}
	low := strings.ToLower(trimmed)
	if strings.HasPrefix(low, "random:") {
		parts := strings.Split(low[len("random:"):], ":")
		if len(parts) >= 1 && parts[0] != "" {
			params.Preset = parts[0]
		}
		if len(parts) >= 2 && parts[1] != "" {
			params.Biome = parts[1]
		}
		if len(parts) >= 3 && parts[2] != "" {
			params.Generator = parts[2]
		}
	}
	if query != "" {
		if err := params.ApplySpecQuery(query); err != nil {
			return nil, err
		}
	}
	if params.Preset == "" {
		params.Preset = "medium"
	}
	if params.Biome == "" {
		params.Biome = "abandoned_earth"
	}
	if params.Generator == "" {
		params.Generator = "geomorph"
	}

	canonicalName := params.CanonicalSpec()
	params.Name = canonicalName
	cfg := mapgen.DefaultRefineConfig(canonicalName, params.Seed)
	cfg.LevelHeight = gd.Physics.HeightLevelUnits
	cfg.WaterLevel = gd.Physics.WaterLevel
	cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
	cfg.MaxSlope = gd.Physics.MaxSlope
	cfg.HomeSectorIncome = gd.Economy.HomeSectorIncome
	cfg.SectorIncome = gd.Economy.SectorIncome
	if rock, ok := gd.Obstacles.Obstacles["rock"]; ok && rock.Height > 0 {
		cfg.RockHeight = rock.Height
	}
	pkg, _, err := mapgen.GenerateMap(params, cfg)
	if err != nil {
		return nil, err
	}
	pkg.Meta.Name = canonicalName
	return pkg, nil
}

func loadMap(spec string, seed int64, mapParams mapgen.GenerateParams, _ string, gd *data.GameData) (*mapfmt.MapPackage, error) {
	// 0. Procedural on-the-fly random map generation
	if isRandomMapSpec(spec) {
		return generateRandomMap(spec, mapParams, gd)
	}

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

	// 3. Check auto-discovered embedded built-in maps
	if pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/"+spec); err == nil {
		return pkg, nil
	}

	// 4. Check auto-discovered embedded built-in sketches (maps/sketches/<spec>.txt)
	if f, err := data.EmbeddedFS().Open("maps/sketches/" + strings.TrimSuffix(spec, ".txt") + ".txt"); err == nil {
		defer f.Close()
		sk, err := mapfmt.ParseSketch(f)
		if err != nil {
			return nil, err
		}
		cfg := mapgen.DefaultRefineConfig(strings.TrimSuffix(spec, ".txt"), seed)
		cfg.LevelHeight = gd.Physics.HeightLevelUnits
		cfg.WaterLevel = gd.Physics.WaterLevel
		cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
		cfg.MaxSlope = gd.Physics.MaxSlope
		cfg.HomeSectorIncome = gd.Economy.HomeSectorIncome
		cfg.SectorIncome = gd.Economy.SectorIncome
		pkg, _, err := mapgen.Refine(sk, cfg)
		return pkg, err
	}

	return nil, fmt.Errorf("map %q not found on disk or in embedded maps (%s)", spec, strings.Join(data.ListEmbeddedMaps(), ", "))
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

func parseContourMode(s string) render.ContourMode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "2x", "dense", "high":
		return render.ContourDense
	case "off", "none", "0", "false":
		return render.ContourNone
	default:
		return render.ContourRare
	}
}

func buildTelemetryMapSummary(ter *terrain.Terrain, mapHash string) *telemetry.MapSummary {
	if ter == nil {
		return nil
	}
	ms := &telemetry.MapSummary{
		Biome:                 ter.Meta.Biome,
		GeneratorVersion:      ter.Meta.GeneratorVersion,
		HeightmapHash:         mapHash,
		Parameters:            ter.Meta.Parameters,
		SectorCount:           len(ter.Meta.Sectors),
		TreeCount:             len(ter.Meta.Trees),
		ObstacleCount:         len(ter.Meta.Obstacles),
		BattleWreckCount:      len(ter.Meta.BattleWrecks),
		AbandonedVehicleCount: len(ter.Meta.AbandonedVehicles),
		Mapgen:                ter.Meta.Parameters["mapgenTelemetry"],
	}
	hqs := append([]mapfmt.HQSpec(nil), ter.Meta.HQs...)
	sort.Slice(hqs, func(i, j int) bool { return hqs[i].Player < hqs[j].Player })
	for _, hq := range hqs {
		ms.HQs = append(ms.HQs, hq.Pos)
	}
	for _, f := range ter.Meta.Factories {
		ms.Factories = append(ms.Factories, telemetry.MapFactoryInfo{
			ID:       f.ID,
			Kind:     f.Kind,
			SectorID: f.SectorID,
			Pos:      f.Pos,
		})
	}
	return ms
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
