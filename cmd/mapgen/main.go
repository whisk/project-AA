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
  mapgen generate -preset small|medium|large|huge [-biome temperate] [-symmetry rot180|hybrid|mirror-x|mirror-y|none] [-center 0.30] [-seed 42] [-out-sketch s.txt] [-out data/files/maps/name/]
  mapgen refine   sketch.txt [-seed 7] [-name map] -out data/files/maps/name/
  mapgen import   height.png --to sketch|base [-cell 16] [-water 0.12] [-biome temperate] [-source ...] [-license ...] -out ...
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
	biome := fs.String("biome", "temperate", "biome: temperate, desert, arctic, volcanic, zstyle")
	sym := fs.String("symmetry", "rot180", "symmetry: rot180, hybrid, mirror-x, mirror-y, none")
	centerFrac := fs.Float64("center", 0, "for -symmetry hybrid: central asymmetric prize size 0.10..0.50 (0 = random)")
	centerZones := fs.Int("center-zones", 0, "for -symmetry hybrid: distinct central asymmetric zone count (0 = random 1..50%)")
	seed := fs.Int64("seed", 42, "deterministic RNG seed")
	name := fs.String("name", "", "map name (defaults to output directory name)")
	terraces := fs.Int("terraces", 0, "height terrace count (0 = preset default)")
	sectors := fs.Int("sectors", 0, "total sector count incl. 2 homes (0 = preset default)")
	factories := fs.Int("factories", 0, "total factory count (0 = preset default)")
	vehicles := fs.Int("vehicles", 0, "total abandoned vehicle count (0 = preset default)")
	outSketch := fs.String("out-sketch", "", "optional path to write the generated coarse sketch")
	outDir := fs.String("out", "", "optional output map package directory")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if *outSketch == "" && *outDir == "" {
		return fmt.Errorf("must specify at least one of -out or -out-sketch")
	}

	mapName := *name
	if mapName == "" && *outDir != "" {
		mapName = filepath.Base(filepath.Clean(*outDir))
	}
	params := mapgen.DefaultGenerateParams(*preset, *biome, *seed)
	params.Name = mapName
	params.Symmetry = mapfmt.Symmetry(*sym)
	params.CenterFraction = *centerFrac
	params.CenterZones = *centerZones
	if *terraces > 0 {
		params.Terraces = *terraces
	}
	if *sectors > 0 {
		params.SectorCount = *sectors
	}
	if *factories > 0 {
		params.FactoryCount = *factories
	}
	if *vehicles > 0 {
		params.VehicleCount = *vehicles
	}

	if *outDir == "" {
		sk, err := mapgen.GenerateSketch(params)
		if err != nil {
			return err
		}
		if err := writeSketchFile(*outSketch, sk); err != nil {
			return err
		}
		fmt.Printf("generated sketch %s (%dx%d, cell=%d, biome=%s, symmetry=%s, %d markers)\n",
			*outSketch, sk.Width, sk.Height, sk.CellSize, sk.Biome, sk.Symmetry, len(sk.Markers))
		return nil
	}

	cfg, err := loadBaseConfig(mapName, *seed)
	if err != nil {
		return err
	}
	sk, pkg, issues, err := mapgen.GenerateMap(params, cfg)
	if err != nil {
		return err
	}
	if *outSketch != "" {
		if err := writeSketchFile(*outSketch, sk); err != nil {
			return err
		}
	}
	if err := mapfmt.WritePackage(*outDir, pkg); err != nil {
		return err
	}
	fmt.Printf("generated %s (%dx%d, %d sectors, %d factories, %d obstacles, %d trees, %d vehicles, hash=%s)\n",
		*outDir, pkg.Meta.Width, pkg.Meta.Height, len(pkg.Meta.Sectors), len(pkg.Meta.Factories),
		len(pkg.Meta.Obstacles), len(pkg.Meta.Trees), len(pkg.Meta.AbandonedVehicles), pkg.HeightmapHash()[:12])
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
