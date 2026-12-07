package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/whisk/project-aa/ai"
	_ "github.com/whisk/project-aa/ai/basic"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/terrain"
)

// GameResult records the outcome and telemetry of one headless AI-vs-AI tournament game.
type GameResult struct {
	GameIndex    int     `json:"gameIndex"`
	Seed         int64   `json:"seed"`
	SwappedSides bool    `json:"swappedSides"`
	P0Spec       string  `json:"p0Spec"`
	P1Spec       string  `json:"p1Spec"`
	WinnerSlot   int     `json:"winnerSlot"`   // -1 timeout, 0 = -p0 spec won, 1 = -p1 spec won, 2 = draw
	RawMapWinner int     `json:"rawMapWinner"` // -1 timeout, 0 = Blue HQ side, 1 = Red HQ side, 2 = draw
	FinalTick    int64   `json:"finalTick"`
	MatchSec     float64 `json:"matchSec"`
	FinalHash    string  `json:"finalHash"`
	AvgSimMS     float64 `json:"avgSimMs"`
	AvgAIMS      float64 `json:"avgAiMs"`
}

// TourneyReport summarizes a multi-game headless tournament run.
type TourneyReport struct {
	MapName       string       `json:"mapName"`
	P0Spec        string       `json:"p0Spec"`
	P1Spec        string       `json:"p1Spec"`
	FrozenBalance bool         `json:"frozenBalance"`
	Games         int          `json:"games"`
	MaxTicks      int          `json:"maxTicks"`
	P0Wins        int          `json:"p0Wins"`
	P1Wins        int          `json:"p1Wins"`
	Draws         int          `json:"draws"`
	Timeouts      int          `json:"timeouts"`
	P0WinRatePct  float64      `json:"p0WinRatePct"`
	AvgMatchSec   float64      `json:"avgMatchSec"`
	AvgSimMS      float64      `json:"avgSimMs"`
	AvgAIMS       float64      `json:"avgAiMs"`
	WallSec       float64      `json:"wallSec"`
	Results       []GameResult `json:"results"`
}

func main() {
	os.Exit(runTourney())
}

func runTourney() int {
	mapFlag := flag.String("map", "phase1_main", "built-in map name or map package directory")
	p0Flag := flag.String("p0", "basic:veteran/aggressive", "AI spec for contender A (e.g. basic:veteran/aggressive)")
	p1Flag := flag.String("p1", "basic:standard/calm", "AI spec for contender B (e.g. basic:standard/calm)")
	gamesFlag := flag.Int("games", 4, "number of tournament games to run")
	baseSeedFlag := flag.Int64("seed", 1, "starting seed (incremented per pair/game)")
	swapFlag := flag.Bool("swap-sides", true, "alternate Blue/Red map spawns every second game to cancel map asymmetry")
	maxTicksFlag := flag.Int("max-ticks", 36000, "maximum ticks per game before declaring a timeout")
	workersFlag := flag.Int("workers", runtime.NumCPU(), "concurrent worker goroutines")
	frozenFlag := flag.Bool("frozen-balance", false, "use frozen baseline unit/weapon/economy stats (isolating AI changes from live Balance tweaks)")
	jsonOutFlag := flag.String("json", "", "optional file path to write JSON TourneyReport")
	flag.Parse()

	var gd *data.GameData
	var err error
	if *frozenFlag {
		gd, err = data.LoadFrozenFixture()
		if err == nil {
			if live, lErr := data.LoadEmbedded(); lErr == nil {
				gd.AI = live.AI
			}
		}
	} else {
		gd, err = data.LoadEmbedded()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "load data: %v\n", err)
		return 1
	}

	pkg, err := openTourneyMap(*mapFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load map %q: %v\n", *mapFlag, err)
		return 1
	}
	ter := terrain.New(pkg, gd)

	// Validate both AI specs upfront before spinning up workers
	if _, err := ai.Create(*p0Flag, ai.BuildOptions{Team: 0, Seed: 1, AIvsAI: true}); err != nil {
		fmt.Fprintf(os.Stderr, "invalid -p0 %q: %v\n", *p0Flag, err)
		return 2
	}
	if _, err := ai.Create(*p1Flag, ai.BuildOptions{Team: 1, Seed: 1, AIvsAI: true}); err != nil {
		fmt.Fprintf(os.Stderr, "invalid -p1 %q: %v\n", *p1Flag, err)
		return 2
	}

	numGames := *gamesFlag
	if numGames < 1 {
		numGames = 1
	}
	workers := *workersFlag
	if workers < 1 {
		workers = 1
	}
	if workers > numGames {
		workers = numGames
	}

	tStart := time.Now()
	results := make([]GameResult, numGames)
	jobs := make(chan int, numGames)
	for i := 0; i < numGames; i++ {
		jobs <- i
	}
	close(jobs)

	tickRate := float64(gd.Physics.TickRate)
	if tickRate <= 0 {
		tickRate = 30.0
	}

	var wg sync.WaitGroup
	for wIdx := 0; wIdx < workers; wIdx++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				swapped := *swapFlag && (idx%2 == 1)
				seedOffset := int64(idx)
				if *swapFlag {
					seedOffset = int64(idx / 2)
				}
				seed := *baseSeedFlag + seedOffset

				blueSpec, redSpec := *p0Flag, *p1Flag
				if swapped {
					blueSpec, redSpec = *p1Flag, *p0Flag
				}
				blueAI, _ := ai.Create(blueSpec, ai.BuildOptions{Team: 0, Seed: seed, AIvsAI: true})
				redAI, _ := ai.Create(redSpec, ai.BuildOptions{Team: 1, Seed: seed, AIvsAI: true})

				w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: seed, PhysFactory: box2d.New})
				w.SpawnStarterSquads()

				var simUS, aiUS int64
				for t := 0; t < *maxTicksFlag && w.Winner() < 0; t++ {
					tAI := time.Now()
					c0 := blueAI.Step(w)
					c1 := redAI.Step(w)
					aiUS += time.Since(tAI).Microseconds()
					for _, c := range c0 {
						w.Enqueue(c)
					}
					for _, c := range c1 {
						w.Enqueue(c)
					}
					tSim := time.Now()
					w.Step()
					simUS += time.Since(tSim).Microseconds()
				}

				rawWin := w.Winner()
				winSlot := rawWin
				if swapped && (rawWin == 0 || rawWin == 1) {
					winSlot = 1 - rawWin
				}
				steps := float64(maxInt64(1, w.Tick()))
				results[idx] = GameResult{
					GameIndex:    idx,
					Seed:         seed,
					SwappedSides: swapped,
					P0Spec:       *p0Flag,
					P1Spec:       *p1Flag,
					WinnerSlot:   winSlot,
					RawMapWinner: rawWin,
					FinalTick:    w.Tick(),
					MatchSec:     float64(w.Tick()) / tickRate,
					FinalHash:    w.StateHash(),
					AvgSimMS:     float64(simUS) / 1000.0 / steps,
					AvgAIMS:      float64(aiUS) / 1000.0 / steps,
				}
				w.Destroy()
			}
		}()
	}
	wg.Wait()

	rep := TourneyReport{
		MapName:       pkg.Meta.Name,
		P0Spec:        *p0Flag,
		P1Spec:        *p1Flag,
		FrozenBalance: *frozenFlag,
		Games:         numGames,
		MaxTicks:      *maxTicksFlag,
		WallSec:       time.Since(tStart).Seconds(),
		Results:       results,
	}
	for _, r := range results {
		switch r.WinnerSlot {
		case 0:
			rep.P0Wins++
		case 1:
			rep.P1Wins++
		case 2:
			rep.Draws++
		default:
			rep.Timeouts++
		}
		rep.AvgMatchSec += r.MatchSec
		rep.AvgSimMS += r.AvgSimMS
		rep.AvgAIMS += r.AvgAIMS
	}
	n := float64(numGames)
	rep.P0WinRatePct = float64(rep.P0Wins) * 100.0 / n
	rep.AvgMatchSec /= n
	rep.AvgSimMS /= n
	rep.AvgAIMS /= n

	fmt.Printf("tourney map=%s games=%d (workers=%d wall=%.2fs frozen_balance=%v)\n",
		rep.MapName, rep.Games, workers, rep.WallSec, rep.FrozenBalance)
	fmt.Printf("  P0 (%s): %d wins (%.1f%%)\n", rep.P0Spec, rep.P0Wins, rep.P0WinRatePct)
	fmt.Printf("  P1 (%s): %d wins (%.1f%%)\n", rep.P1Spec, rep.P1Wins, float64(rep.P1Wins)*100.0/n)
	fmt.Printf("  draws=%d timeouts=%d avg_match=%.1fs avg_sim=%.2fms/tick avg_ai=%.3fms/tick\n",
		rep.Draws, rep.Timeouts, rep.AvgMatchSec, rep.AvgSimMS, rep.AvgAIMS)

	if *jsonOutFlag != "" {
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "marshal json: %v\n", err)
			return 1
		}
		if err := os.WriteFile(*jsonOutFlag, raw, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "write %s: %v\n", *jsonOutFlag, err)
			return 1
		}
	}
	return 0
}

func openTourneyMap(spec string) (*mapfmt.MapPackage, error) {
	if info, err := os.Stat(spec); err == nil && info.IsDir() {
		return mapfmt.ReadPackage(spec)
	}
	local := filepath.Join("data", "files", "maps", spec)
	if info, err := os.Stat(local); err == nil && info.IsDir() {
		return mapfmt.ReadPackage(local)
	}
	return mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/"+spec)
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
