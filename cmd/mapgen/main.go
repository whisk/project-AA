package main

import (
	"flag"
	"fmt"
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
	case "refine":
		if err := runRefine(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "mapgen refine: %v\n", err)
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
  mapgen refine  sketch.txt [-seed 7] [-name map] -out data/files/maps/name/
  mapgen preview mapdir/|sketch.txt [-seed 7] -out preview.png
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

func runRefine(args []string) error {
	fs := flag.NewFlagSet("refine", flag.ContinueOnError)
	seed := fs.Int64("seed", 1, "deterministic RNG seed")
	name := fs.String("name", "", "map name (defaults to output directory name)")
	outDir := fs.String("out", "", "output map package directory")

	// Allow positional sketch.txt before or after flags.
	var sketchPath string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") && sketchPath == "" {
			sketchPath = a
		} else {
			flagArgs = append(flagArgs, a)
			if (a == "-seed" || a == "-name" || a == "-out") && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		}
	}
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
	fmt.Printf("refined %s -> %s (%dx%d, %d sectors, %d obstacles, hash=%s)\n",
		sketchPath, *outDir, pkg.Meta.Width, pkg.Meta.Height, len(pkg.Meta.Sectors), len(pkg.Meta.Obstacles), pkg.HeightmapHash()[:12])
	for _, iss := range issues {
		fmt.Println(" ", iss)
	}
	return nil
}

func runPreview(args []string) error {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	seed := fs.Int64("seed", 1, "seed when previewing a sketch")
	outPath := fs.String("out", "preview.png", "output preview PNG path")

	var inputPath string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") && inputPath == "" {
			inputPath = a
		} else {
			flagArgs = append(flagArgs, a)
			if (a == "-seed" || a == "-out") && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		}
	}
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
