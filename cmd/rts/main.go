package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/whisk/project-aa/client"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
)

func main() {
	mapFlag := flag.String("map", "phase1_main", "built-in map name (phase1_main, phase1_tiny) or path to map package dir / sketch .txt")
	seedFlag := flag.Int64("seed", 42, "seed (used when loading a raw sketch)")
	inputFlag := flag.String("input", "auto", "input mode: auto | mouse | trackpad")
	pitchFlag := flag.Float64("pitch", 0, "camera pitch in degrees (default from physics.json, 90 = straight down)")
	screenshotFlag := flag.String("screenshot", "", "render one frame to PNG and exit")
	cameraFlag := flag.String("camera", "", "optional camera override x,y,zoom")
	widthFlag := flag.Int("width", 1280, "window/screenshot width")
	heightFlag := flag.Int("height", 720, "window/screenshot height")
	flag.Parse()

	gd, err := data.LoadEmbedded()
	if err != nil {
		fmt.Fprintf(os.Stderr, "load data: %v\n", err)
		os.Exit(1)
	}

	pkg, err := loadMap(*mapFlag, *seedFlag, gd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load map %q: %v\n", *mapFlag, err)
		os.Exit(1)
	}

	ter := terrain.New(pkg, gd)
	view := sim.NewStaticView(ter, gd)

	cfg := client.AppConfig{
		Title:          fmt.Sprintf("rts-demo — %s (%dx%d)", pkg.Meta.Name, pkg.Meta.Width, pkg.Meta.Height),
		Width:          int32(*widthFlag),
		Height:         int32(*heightFlag),
		InputMode:      parseInputMode(*inputFlag),
		PitchDeg:       *pitchFlag,
		ScreenshotPath: *screenshotFlag,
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

	// 3. Check embedded built-in maps (phase1_main, phase1_tiny)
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
