package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	sub := os.Args[1]
	switch sub {
	case "generate":
		if err := runGenerate(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "mapgen generate: %v\n", err)
			os.Exit(1)
		}
	case "compare":
		if err := runCompare(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "mapgen compare: %v\n", err)
			os.Exit(1)
		}
	case "audit":
		if err := runAudit(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "mapgen audit: %v\n", err)
			os.Exit(1)
		}
	case "refine":
		if err := runRefine(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "mapgen refine: %v\n", err)
			os.Exit(1)
		}
	case "import":
		if err := runImport(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "mapgen import: %v\n", err)
			os.Exit(1)
		}
	case "coarsen":
		if err := runCoarsen(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "mapgen coarsen: %v\n", err)
			os.Exit(1)
		}
	case "preview":
		if err := runPreview(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "mapgen preview: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", sub)
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `usage:
  mapgen generate -generator geomorph|classic -preset small|medium|large|huge [-biome abandoned_earth] [-zone-count N] [-water-amount 0.50] [-water-style auto|rivers|lakes|mixed|estuary] [-mountain-amount 0.50] [-mountain-height 0.50] [-erosion 0.50] [-rock-amount 0.50] [-feature-scale 0.50] [-vegetation 0.50] [-city-amount 0.50] [-road-amount 0.50] [-humidity 0.50] [-wreck-amount 0.50] [-economy-richness 0.50] [-powerup-count -1] [-seed 42] -out data/files/maps/name/
  mapgen compare  [-preset medium] [-seed 42] [any generate flags...] -out compare.png [-out-dir dir/]
  mapgen audit    [-map mapdir/|sketch.txt] [-generator geomorph|classic] [-preset ...] [-seeds 4] [-base-seed 1000] [-data-dir data/files] [-workers N] [-json audit.json]
  mapgen refine   sketch.txt [-seed 7] [-name map] -out data/files/maps/name/
  mapgen import   height.png --to sketch|base [-cell 16] [-water 0.12] [-biome abandoned_earth] [-source ...] [-license ...] -out ...
  mapgen coarsen  data/files/maps/name/ [-cell 0] -out sketch.txt
  mapgen preview  mapdir/|sketch.txt [-seed 7] -out preview.png
`)
}

func loadBaseConfig(name string, seed int64) (mapgen.RefineConfig, error) {
	return loadBaseConfigWithDataDir(name, seed, "")
}

func loadBaseConfigWithDataDir(name string, seed int64, dataDir string) (mapgen.RefineConfig, error) {
	var gd *data.GameData
	var err error
	if dataDir != "" {
		gd, err = data.LoadDir(dataDir)
	} else {
		gd, err = data.LoadEmbedded()
	}
	if err != nil {
		return mapgen.RefineConfig{}, err
	}
	return mapgen.RefineConfigFromGameData(name, seed, gd), nil
}

// extractPositional pulls the first non-flag argument out of args so positional inputs work before or after flags.
func extractPositional(args []string, valueFlags map[string]bool) (string, []string) {
	var pos string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") && pos == "" {
			pos = a
			continue
		}
		flagArgs = append(flagArgs, a)
		name := strings.TrimLeft(a, "-")
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			continue
		}
		if valueFlags[name] && i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	return pos, flagArgs
}

func runGenerate(args []string) error {
	fs := flag.NewFlagSet("generate", flag.ContinueOnError)
	params := mapgen.DefaultGenerateParams("medium", "abandoned_earth", 42)
	params.BindFlags(fs, "")
	outDir := fs.String("out", "", "output map package directory")
	outPreview := fs.String("preview", "", "optional path to also render a diagnostic PNG preview")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if *outDir == "" {
		return fmt.Errorf("must specify -out directory")
	}

	mapName := params.Name
	if mapName == "" {
		mapName = filepath.Base(filepath.Clean(*outDir))
	}
	params.Name = mapName

	cfg, err := loadBaseConfig(mapName, params.Seed)
	if err != nil {
		return err
	}
	t0 := time.Now()
	pkg, issues, err := mapgen.GenerateMap(params, cfg)
	if err != nil {
		return err
	}
	elapsed := time.Since(t0)
	if err := mapfmt.WritePackage(*outDir, pkg); err != nil {
		return err
	}
	if *outPreview != "" {
		if err := mapgen.SavePreviewPNG(*outPreview, pkg, issues, cfg); err != nil {
			return err
		}
	}
	fmt.Printf("generated %s in %s (%dx%d, generator=%s, biome=%s, %d zones, %d factories, %d bridges, %d obstacles, %d trees, %d vehicles, %d wrecks, hash=%s)\n",
		*outDir, elapsed.Round(time.Millisecond), pkg.Meta.Width, pkg.Meta.Height, params.Generator, pkg.Meta.Biome,
		len(pkg.Meta.Sectors), len(pkg.Meta.Factories), len(pkg.Meta.Bridges), len(pkg.Meta.Obstacles), len(pkg.Meta.Trees),
		len(pkg.Meta.AbandonedVehicles), len(pkg.Meta.BattleWrecks), pkg.HeightmapHash()[:12])
	if tele, ok := pkg.Meta.Parameters["mapgenTelemetry"].(mapgen.MapgenTelemetry); ok {
		fmt.Println(" ", tele.FormatSummaryLine())
	}
	for _, iss := range issues {
		fmt.Println(" ", iss)
	}
	return nil
}

func runCompare(args []string) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	params := mapgen.DefaultGenerateParams("medium", "abandoned_earth", 42)
	params.BindFlags(fs, "")
	outPNG := fs.String("out", "compare.png", "output side-by-side comparison PNG (left=classic, right=geomorph)")
	outDir := fs.String("out-dir", "", "optional directory to also write classic/ and geomorph/ map packages")

	if err := fs.Parse(args); err != nil {
		return err
	}

	pClassic := params
	pClassic.Generator = "classic"
	pClassic.Name = fmt.Sprintf("classic_%s_%d", pClassic.Preset, pClassic.Seed)

	pGeomorph := params
	pGeomorph.Generator = "geomorph"
	pGeomorph.Name = fmt.Sprintf("geomorph_%s_%d", pGeomorph.Preset, pGeomorph.Seed)

	cfgClassic, err := loadBaseConfig(pClassic.Name, pClassic.Seed)
	if err != nil {
		return err
	}
	cfgGeomorph, err := loadBaseConfig(pGeomorph.Name, pGeomorph.Seed)
	if err != nil {
		return err
	}

	pkgC, issC, err := mapgen.GenerateMap(pClassic, cfgClassic)
	if err != nil {
		return fmt.Errorf("classic: %w", err)
	}
	pkgG, issG, err := mapgen.GenerateMap(pGeomorph, cfgGeomorph)
	if err != nil {
		return fmt.Errorf("geomorph: %w", err)
	}

	if *outDir != "" {
		if err := mapfmt.WritePackage(filepath.Join(*outDir, "classic"), pkgC); err != nil {
			return err
		}
		if err := mapfmt.WritePackage(filepath.Join(*outDir, "geomorph"), pkgG); err != nil {
			return err
		}
	}

	// Render both previews side-by-side (left = classic, right = geomorph) with a 12px dark divider bar.
	imgC := mapgen.RenderPreview(pkgC, issC, cfgClassic)
	imgG := mapgen.RenderPreview(pkgG, issG, cfgGeomorph)
	const gap = 12
	bC, bG := imgC.Bounds(), imgG.Bounds()
	outW := bC.Dx() + gap + bG.Dx()
	outH := bC.Dy()
	if bG.Dy() > outH {
		outH = bG.Dy()
	}
	canvas := image.NewRGBA(image.Rect(0, 0, outW, outH))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{color.RGBA{22, 26, 30, 255}}, image.Point{}, draw.Src)
	draw.Draw(canvas, image.Rect(0, 0, bC.Dx(), bC.Dy()), imgC, bC.Min, draw.Src)
	draw.Draw(canvas, image.Rect(bC.Dx()+gap, 0, bC.Dx()+gap+bG.Dx(), bG.Dy()), imgG, bG.Min, draw.Src)

	if dir := filepath.Dir(*outPNG); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	f, err := os.Create(*outPNG)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, canvas); err != nil {
		return err
	}

	// Print structured telemetry comparison table.
	teleC, _ := pkgC.Meta.Parameters["mapgenTelemetry"].(mapgen.MapgenTelemetry)
	teleG, _ := pkgG.Meta.Parameters["mapgenTelemetry"].(mapgen.MapgenTelemetry)
	fmt.Printf("Saved side-by-side comparison (left=classic, right=geomorph): %s\n", *outPNG)
	fmt.Printf("%-24s | %-20s | %-20s\n", "Metric", "classic", "geomorph")
	fmt.Printf("%-24s-+-%-20s-+-%-20s\n", strings.Repeat("-", 24), strings.Repeat("-", 20), strings.Repeat("-", 20))
	fmt.Printf("%-24s | %8.1f ms          | %8.1f ms\n", "Total time", teleC.Timings.TotalMS, teleG.Timings.TotalMS)
	fmt.Printf("%-24s | %8.3f             | %8.3f\n", "Fairness score", teleC.Fairness.Score, teleG.Fairness.Score)
	fmt.Printf("%-24s | %8.3f             | %8.3f\n", "Factory parity", teleC.Fairness.FactoryParity, teleG.Fairness.FactoryParity)
	fmt.Printf("%-24s | %8.3f             | %8.3f\n", "Power parity", teleC.Fairness.PowerParity, teleG.Fairness.PowerParity)
	fmt.Printf("%-24s | %8.3f             | %8.3f\n", "Flag / Reach parity", teleC.Fairness.FlagParity, teleG.Fairness.FlagParity)
	fmt.Printf("%-24s | %8.3f             | %8.3f\n", "Vehicle parity", teleC.Fairness.VehicleParity, teleG.Fairness.VehicleParity)
	fmt.Printf("%-24s | %7.1f s            | %7.1f s\n", "HQ-to-HQ travel", teleC.Fairness.HQTravelSec, teleG.Fairness.HQTravelSec)
	fmt.Printf("%-24s | B:%d C:%d R:%d          | B:%d C:%d R:%d\n", "Factories (B/C/R)",
		teleC.Fairness.BlueFactories, teleC.Fairness.ContestedFactories, teleC.Fairness.RedFactories,
		teleG.Fairness.BlueFactories, teleG.Fairness.ContestedFactories, teleG.Fairness.RedFactories)
	fmt.Printf("%-24s | B:%.0f C:%.0f R:%.0f       | B:%.0f C:%.0f R:%.0f\n", "Power/s (B/C/R)",
		teleC.Fairness.BluePower, teleC.Fairness.ContestedPower, teleC.Fairness.RedPower,
		teleG.Fairness.BluePower, teleG.Fairness.ContestedPower, teleG.Fairness.RedPower)
	fmt.Printf("%-24s | %8d             | %8d\n", "Validation errors", teleC.Timings.ValidationErrs, teleG.Timings.ValidationErrs)
	fmt.Printf("%-24s | %7.1f%%             | %7.1f%%\n", "Water %", teleC.Landscape.WaterPct, teleG.Landscape.WaterPct)
	fmt.Printf("%-24s | %7.1f%%             | %7.1f%%\n", "Impassable slope %", teleC.Landscape.ImpassablePct, teleG.Landscape.ImpassablePct)
	fmt.Printf("%-24s | %7.1f%%             | %7.1f%%\n", "Scree %", teleC.Landscape.SurfacePct["scree"], teleG.Landscape.SurfacePct["scree"])
	fmt.Printf("%-24s | %7.1f%%             | %7.1f%%\n", "Forest floor %", teleC.Landscape.SurfacePct["forest_floor"], teleG.Landscape.SurfacePct["forest_floor"])
	fmt.Printf("%-24s | %4d (%d ruined)      | %4d (%d ruined)\n", "3D Bridges", teleC.Features.BridgesTotal, teleC.Features.BridgesRuined, teleG.Features.BridgesTotal, teleG.Features.BridgesRuined)
	fmt.Printf("%-24s | %8d             | %8d\n", "Roundabouts", teleC.Features.Roundabouts, teleG.Features.Roundabouts)
	fmt.Printf("%-24s | %d / %d / %d        | %d / %d / %d\n", "Bld (intact/ruin/fnd)",
		teleC.Features.BuildingsIntact, teleC.Features.BuildingsRuined, teleC.Features.Foundations,
		teleG.Features.BuildingsIntact, teleG.Features.BuildingsRuined, teleG.Features.Foundations)
	fmt.Printf("%-24s | %d / %d / %d / %d   | %d / %d / %d / %d\n", "Trees/Bush/Reed/Rock",
		teleC.Features.TreesTotal, teleC.Features.Bushes, teleC.Features.Reeds, teleC.Features.Rocks,
		teleG.Features.TreesTotal, teleG.Features.Bushes, teleG.Features.Reeds, teleG.Features.Rocks)
	fmt.Printf("%-24s | %8d             | %8d\n", "Battle wrecks", teleC.Features.BattleWrecks, teleG.Features.BattleWrecks)
	fmt.Printf("%-24s | %8d             | %8d\n", "Hidden enclaves", teleC.Features.HiddenEnclaves, teleG.Features.HiddenEnclaves)
	return nil
}

func runRefine(args []string) error {
	fs := flag.NewFlagSet("refine", flag.ContinueOnError)
	seed := fs.Int64("seed", 1, "deterministic RNG seed")
	name := fs.String("name", "", "map name (defaults to output directory name)")
	outDir := fs.String("out", "", "output map package directory")

	sketchPath, flagArgs := extractPositional(args, map[string]bool{
		"seed": true, "name": true, "out": true,
	})
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if sketchPath == "" && fs.NArg() > 0 {
		sketchPath = fs.Arg(0)
	}
	if sketchPath == "" || *outDir == "" {
		return fmt.Errorf("usage: mapgen refine sketch.txt [-seed N] -out dir/")
	}

	f, err := os.Open(sketchPath)
	if err != nil {
		return err
	}
	defer f.Close()
	sk, err := mapfmt.ParseSketch(f)
	if err != nil {
		return fmt.Errorf("parse sketch: %w", err)
	}

	mapName := *name
	if mapName == "" {
		mapName = filepath.Base(filepath.Clean(*outDir))
	}
	cfg, err := loadBaseConfig(mapName, *seed)
	if err != nil {
		return err
	}

	pkg, issues, err := mapgen.Refine(sk, cfg)
	if err != nil {
		return err
	}
	if err := mapfmt.WritePackage(*outDir, pkg); err != nil {
		return err
	}
	fmt.Printf("refined %s -> %s (%dx%d, %d sectors, %d factories, %d obstacles, %d trees, %d vehicles, hash=%s)\n",
		sketchPath, *outDir, pkg.Meta.Width, pkg.Meta.Height, len(pkg.Meta.Sectors), len(pkg.Meta.Factories),
		len(pkg.Meta.Obstacles), len(pkg.Meta.Trees), len(pkg.Meta.AbandonedVehicles), pkg.HeightmapHash()[:12])
	for _, iss := range issues {
		fmt.Println(" ", iss)
	}
	return nil
}

func runImport(args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	toMode := fs.String("to", "sketch", "import target: sketch or base")
	cell := fs.Int("cell", 16, "sketch cell size (8..64)")
	water := fs.Float64("water", 0.12, "normalized water height threshold [0..1]")
	levels := fs.Int("levels", 6, "quantization height levels (2..10)")
	biome := fs.String("biome", "temperate", "biome name")
	name := fs.String("name", "", "map name")
	source := fs.String("source", "", "source attribution recorded in map.json")
	license := fs.String("license", "", "license string recorded in map.json")
	seed := fs.Int64("seed", 1, "deterministic RNG seed")
	outPath := fs.String("out", "", "output file (sketch.txt for --to sketch) or map directory (for --to base)")

	imgPath, flagArgs := extractPositional(args, map[string]bool{
		"to": true, "cell": true, "water": true, "levels": true,
		"biome": true, "name": true, "source": true, "license": true,
		"seed": true, "out": true,
	})
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if imgPath == "" && fs.NArg() > 0 {
		imgPath = fs.Arg(0)
	}
	if imgPath == "" || *outPath == "" {
		return fmt.Errorf("usage: mapgen import height.png --to sketch|base [-cell 16] [-water 0.12] -out ...")
	}

	f, err := os.Open(imgPath)
	if err != nil {
		return err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return fmt.Errorf("decode image %s: %w", imgPath, err)
	}

	mapName := *name
	if mapName == "" {
		base := filepath.Base(filepath.Clean(*outPath))
		mapName = strings.TrimSuffix(base, filepath.Ext(base))
	}
	cfg, err := loadBaseConfig(mapName, *seed)
	if err != nil {
		return err
	}

	opts := mapgen.ImportOptions{
		Mode:           mapgen.ImportMode(strings.ToLower(*toMode)),
		Name:           mapName,
		Biome:          *biome,
		CellSize:       *cell,
		Levels:         *levels,
		WaterThreshold: *water,
		MaxHeight:      cfg.MaxHeight,
		Source:         *source,
		License:        *license,
		Seed:           *seed,
		RefineConfig:   &cfg,
	}

	sk, pkg, err := mapgen.ImportHeightmap(img, opts)
	if err != nil {
		return err
	}

	if opts.Mode == mapgen.ImportToSketch {
		if err := writeSketchFile(*outPath, sk); err != nil {
			return err
		}
		fmt.Printf("imported %s -> sketch %s (%dx%d, cell=%d, %dx%d cells)\n",
			imgPath, *outPath, sk.Width, sk.Height, sk.CellSize, sk.Cols, sk.Rows)
		return nil
	}

	if err := mapfmt.WritePackage(*outPath, pkg); err != nil {
		return err
	}
	fmt.Printf("imported %s -> base package %s (%dx%d, %d sectors, hash=%s)\n",
		imgPath, *outPath, pkg.Meta.Width, pkg.Meta.Height, len(pkg.Meta.Sectors), pkg.HeightmapHash()[:12])
	return nil
}

func runCoarsen(args []string) error {
	fs := flag.NewFlagSet("coarsen", flag.ContinueOnError)
	cell := fs.Int("cell", 0, "sketch cell size (0 = infer from map metadata)")
	outPath := fs.String("out", "", "output sketch.txt path")

	mapDir, flagArgs := extractPositional(args, map[string]bool{
		"cell": true, "out": true,
	})
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if mapDir == "" && fs.NArg() > 0 {
		mapDir = fs.Arg(0)
	}
	if mapDir == "" || *outPath == "" {
		return fmt.Errorf("usage: mapgen coarsen data/files/maps/name/ [-cell N] -out sketch.txt")
	}

	pkg, err := mapfmt.ReadPackage(mapDir)
	if err != nil {
		return err
	}
	sk, err := mapgen.CoarsenMap(pkg, *cell)
	if err != nil {
		return err
	}
	if err := writeSketchFile(*outPath, sk); err != nil {
		return err
	}
	fmt.Printf("coarsened %s -> %s (%dx%d, cell=%d, %d markers)\n",
		mapDir, *outPath, sk.Width, sk.Height, sk.CellSize, len(sk.Markers))
	return nil
}

func runPreview(args []string) error {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	seed := fs.Int64("seed", 1, "seed when previewing a sketch")
	outPath := fs.String("out", "preview.png", "output preview PNG path")

	inputPath, flagArgs := extractPositional(args, map[string]bool{
		"seed": true, "out": true,
	})
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if inputPath == "" && fs.NArg() > 0 {
		inputPath = fs.Arg(0)
	}
	if inputPath == "" {
		return fmt.Errorf("usage: mapgen preview mapdir/|sketch.txt -out preview.png")
	}

	info, err := os.Stat(inputPath)
	if err != nil {
		return err
	}
	cfg, err := loadBaseConfig(filepath.Base(inputPath), *seed)
	if err != nil {
		return err
	}

	var pkg *mapfmt.MapPackage
	var issues []mapgen.ValidationIssue
	if info.IsDir() {
		pkg, err = mapfmt.ReadPackage(inputPath)
		if err != nil {
			return err
		}
		issues = mapgen.Validate(pkg, nil, cfg)
	} else {
		f, err := os.Open(inputPath)
		if err != nil {
			return err
		}
		defer f.Close()
		sk, err := mapfmt.ParseSketch(f)
		if err != nil {
			return err
		}
		pkg, issues, err = mapgen.Refine(sk, cfg)
		if err != nil {
			return err
		}
	}
	if err := mapgen.SavePreviewPNG(*outPath, pkg, issues, cfg); err != nil {
		return err
	}
	fmt.Printf("wrote preview %s (%dx%d, %d validation issues)\n", *outPath, pkg.Meta.Width, pkg.Meta.Height, len(issues))
	for _, iss := range issues {
		fmt.Println(" ", iss)
	}
	return nil
}

func writeSketchFile(path string, sk *mapfmt.Sketch) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return sk.Write(f)
}

func runAudit(args []string) error {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	mapPath := fs.String("map", "", "optional existing map package directory or sketch.txt to audit (omit to run multi-regime generator benchmark)")
	genFlag := fs.String("generator", "geomorph", "procedural generator to benchmark: geomorph or classic")
	presetFlag := fs.String("preset", "", "optional preset override across benchmark regimes (small|medium|large|huge)")
	seedsFlag := fs.Int("seeds", 4, "seeds per regime for generator benchmark")
	baseSeedFlag := fs.Int64("base-seed", 1000, "starting seed for generator benchmark")
	budgetFlag := fs.Int("candidate-budget", 0, "optional candidate tournament budget override (0 = generator default)")
	workersFlag := fs.Int("workers", runtime.GOMAXPROCS(0), "parallel benchmark workers")
	dataDirFlag := fs.String("data-dir", "", "optional custom data/files directory containing units.json, surfaces.json, physics.json, economy.json, etc.")
	jsonOutFlag := fs.String("json", "", "optional path to write JSON fairness report")

	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := loadBaseConfigWithDataDir("audit", *baseSeedFlag, *dataDirFlag)
	if err != nil {
		return fmt.Errorf("load game data: %w", err)
	}

	if *mapPath != "" {
		info, err := os.Stat(*mapPath)
		if err != nil {
			return err
		}
		var pkg *mapfmt.MapPackage
		var issues []mapgen.ValidationIssue
		if info.IsDir() {
			pkg, err = mapfmt.ReadPackage(*mapPath)
			if err != nil {
				return err
			}
			issues = mapgen.Validate(pkg, nil, cfg)
		} else {
			f, err := os.Open(*mapPath)
			if err != nil {
				return err
			}
			defer f.Close()
			sk, err := mapfmt.ParseSketch(f)
			if err != nil {
				return err
			}
			pkg, issues, err = mapgen.Refine(sk, cfg)
			if err != nil {
				return err
			}
		}
		rep := mapgen.EvaluateFairness(pkg, cfg)
		errCnt := 0
		for _, iss := range issues {
			if iss.Severity == "error" {
				errCnt++
			}
		}
		fmt.Printf("Map Fairness Audit: %s (%dx%d, sectors=%d, factories=%d, facilities=%d, vehicles=%d, valErrors=%d)\n",
			pkg.Meta.Name, pkg.Meta.Width, pkg.Meta.Height, len(pkg.Meta.Sectors), len(pkg.Meta.Factories),
			len(pkg.Meta.ResolvedFacilities()), len(pkg.Meta.AbandonedVehicles), errCnt)
		fmt.Printf("  Composite Score:  %.3f  (HQ travel: %.1fs, horizon: %.1fs)\n", rep.Score, rep.HQTravelSec, rep.HorizonSec)
		fmt.Printf("  Factory Parity:   %.3f  [Blue:%d Contested:%d Red:%d] halfMis=%d kindMis=%d maxRelDiff=%.1f%%\n",
			rep.FactoryParity, rep.BlueFactories, rep.ContestedFactories, rep.RedFactories, rep.HalfMismatch, rep.KindMismatch, rep.MaxFacRelDiff*100)
		fmt.Printf("  Power Parity:     %.3f  [Blue:%.1f/s Contested:%.1f/s Red:%.1f/s]\n",
			rep.PowerParity, rep.BluePower, rep.ContestedPower, rep.RedPower)
		fmt.Printf("  Reach / Flag:     reach=%.3f  flag=%.3f  support=%.3f  vehicles=%.3f  hqSym=%.3f\n",
			rep.ReachParity, rep.FlagParity, rep.SupportParity, rep.VehicleParity, rep.HQSymmetry)
		for _, iss := range issues {
			fmt.Println(" ", iss)
		}
		if *jsonOutFlag != "" {
			raw, err := json.MarshalIndent(rep, "", "  ")
			if err != nil {
				return err
			}
			if err := os.WriteFile(*jsonOutFlag, append(raw, '\n'), 0o644); err != nil {
				return err
			}
		}
		return nil
	}

	summary, err := mapgen.RunFairnessBenchmark(mapgen.FairnessSuiteConfig{
		Generator:       *genFlag,
		PresetOverride:  *presetFlag,
		SeedsPerRegime:  *seedsFlag,
		BaseSeed:        *baseSeedFlag,
		CandidateBudget: *budgetFlag,
		Workers:         *workersFlag,
		GameData:        cfg.GameData,
	})
	if err != nil {
		return err
	}
	fmt.Print(summary.FormatTable())

	if *jsonOutFlag != "" {
		raw, err := json.MarshalIndent(summary, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*jsonOutFlag, append(raw, '\n'), 0o644); err != nil {
			return err
		}
	}
	return nil
}
