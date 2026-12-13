package main

import (
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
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
  mapgen generate -preset small|medium|large|huge [-biome abandoned_earth] [-zones N] [-water 0.50] [-water-style auto|rivers|lakes|mixed] [-mountains 0.50] [-mountain-height 0.50] [-scale 0.50] [-trees 0.50] [-cities 0.50] [-roads 0.50] [-humidity 0.50] [-wrecks 0.50] [-richness 0.50] [-seed 42] -out data/files/maps/name/
  mapgen refine   sketch.txt [-seed 7] [-name map] -out data/files/maps/name/
  mapgen import   height.png --to sketch|base [-cell 16] [-water 0.12] [-biome abandoned_earth] [-source ...] [-license ...] -out ...
  mapgen coarsen  data/files/maps/name/ [-cell 0] -out sketch.txt
  mapgen preview  mapdir/|sketch.txt [-seed 7] -out preview.png
`)
}

func loadBaseConfig(name string, seed int64) (mapgen.RefineConfig, error) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		return mapgen.RefineConfig{}, err
	}
	cfg := mapgen.DefaultRefineConfig(name, seed)
	cfg.LevelHeight = gd.Physics.HeightLevelUnits
	cfg.WaterLevel = gd.Physics.WaterLevel
	cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
	cfg.MaxSlope = gd.Physics.MaxSlope
	cfg.HomeSectorIncome = gd.Economy.HomeSectorIncome
	cfg.SectorIncome = gd.Economy.SectorIncome
	if rock, ok := gd.Obstacles.Obstacles["rock"]; ok {
		cfg.RockHeight = rock.Height
	}
	return cfg, nil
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
	preset := fs.String("preset", "medium", "preset: small, medium, large, huge")
	biome := fs.String("biome", "abandoned_earth", "biome: abandoned_earth (default), temperate, desert, arctic, volcanic")
	seed := fs.Int64("seed", 42, "deterministic RNG seed")
	name := fs.String("name", "", "map name (defaults to output directory name)")
	width := fs.Int("width", 0, "optional width override in world units (256..2048)")
	height := fs.Int("height", 0, "optional height override in world units (256..2048)")
	zones := fs.Int("zones", 0, "total zone count 3..25 incl. 2 flagless HQ homes (0 = preset default)")
	water := fs.Float64("water", 0.50, "water coverage 0..1 (0 = dry land)")
	waterStyle := fs.String("water-style", "auto", "water style: auto, rivers, lakes, mixed")
	mountains := fs.Float64("mountains", 0.50, "mountain/hill coverage 0..1")
	mtnHeight := fs.Float64("mountain-height", 0.50, "mountain vertical height & steepness 0..1 (>=0.45 yields impassable peaks)")
	scale := fs.Float64("scale", 0.50, "feature patch scale 0..1 (0 = scattered, 1 = broad contiguous)")
	trees := fs.Float64("trees", 0.50, "tree, bush & overgrowth amount 0..1")
	cities := fs.Float64("cities", 0.50, "ruined city & building compound amount 0..1")
	roads := fs.Float64("roads", 0.50, "road network density & quality 0..1")
	humidity := fs.Float64("humidity", 0.50, "humidity 0..1 (0 = sand, 0.5 = green grass, 1 = marshes)")
	wrecks := fs.Float64("wrecks", 0.50, "historical battle scar, wreck & ruin degradation amount 0..1")
	richness := fs.Float64("richness", 0.50, "economy richness 0..1 (scales factories, claimable vehicles & artifact slots)")
	factories := fs.Int("factories", 0, "explicit neutral factory count override (0 = auto)")
	vehicles := fs.Int("vehicles", -1, "explicit capturable vehicle count override (-1 = auto)")
	artifacts := fs.Int("artifacts", -1, "explicit artifact POI spot count override (-1 = auto)")
	candidates := fs.Int("candidates", 0, "parallel candidate budget (0 = auto tournament, 1 = single fast)")
	outDir := fs.String("out", "", "output map package directory")
	outPreview := fs.String("preview", "", "optional path to also render a diagnostic PNG preview")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if *outDir == "" {
		return fmt.Errorf("must specify -out directory")
	}

	mapName := *name
	if mapName == "" {
		mapName = filepath.Base(filepath.Clean(*outDir))
	}
	params := mapgen.DefaultGenerateParams(*preset, *biome, *seed)
	params.Name = mapName
	params.Width = *width
	params.Height = *height
	params.ZoneCount = *zones
	params.WaterAmount = *water
	params.WaterStyle = *waterStyle
	params.MountainAmount = *mountains
	params.MountainHeight = *mtnHeight
	params.FeatureScale = *scale
	params.TreeAmount = *trees
	params.CityAmount = *cities
	params.RoadAmount = *roads
	params.Humidity = *humidity
	params.WreckAmount = *wrecks
	params.EconomyRichness = *richness
	params.FactoryCount = *factories
	params.CapturableVehicles = *vehicles
	params.ArtifactCount = *artifacts
	params.CandidateBudget = *candidates

	cfg, err := loadBaseConfig(mapName, *seed)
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
	fmt.Printf("generated %s in %s (%dx%d, biome=%s, %d zones, %d factories, %d obstacles, %d trees, %d vehicles, %d wrecks, hash=%s)\n",
		*outDir, elapsed.Round(time.Millisecond), pkg.Meta.Width, pkg.Meta.Height, pkg.Meta.Biome,
		len(pkg.Meta.Sectors), len(pkg.Meta.Factories), len(pkg.Meta.Obstacles), len(pkg.Meta.Trees),
		len(pkg.Meta.AbandonedVehicles), len(pkg.Meta.BattleWrecks), pkg.HeightmapHash()[:12])
	for _, iss := range issues {
		fmt.Println(" ", iss)
	}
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
