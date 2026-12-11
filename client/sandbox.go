package client

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/vec"
)

// sandboxState manages interactive physics-sandbox controls (team toggle, spawning, blasts,
// hard-braking, clearing, and world resets) separately from standard match input.
type sandboxState struct {
	spawnTeam int // 0 = blue, 1 = red
}

// handleInput processes sandbox hotkeys and cursor commands for the current frame.
// If R triggers a world reset via cfg.ResetWorld, the newly constructed *sim.World is returned.
func (sb *sandboxState) handleInput(
	world *sim.World,
	act FrameActions,
	hoverPos vec.Vec3,
	hoverOK bool,
	hasSelection bool,
	cfg AppConfig,
) *sim.World {
	if rl.IsKeyPressed(rl.KeyT) {
		sb.spawnTeam = 1 - sb.spawnTeam
	}
	if rl.IsKeyPressed(rl.KeyC) {
		world.Enqueue(sim.Command{Kind: sim.CmdSandboxClear})
	}
	if rl.IsKeyPressed(rl.KeyR) && cfg.ResetWorld != nil {
		if nw, err := cfg.ResetWorld(); err == nil && nw != nil {
			return nw
		}
	}
	if rl.IsKeyPressed(rl.KeyB) {
		// Hard brake all living vehicles to test sudden-stop nose-dive & rebound
		world.Enqueue(sim.Command{Kind: sim.CmdStop, Player: -1})
	}

	if !hoverOK {
		return nil
	}

	shiftDown := act.ShiftDown
	team := sb.spawnTeam
	if shiftDown {
		team = 1 - team
	}
	if act.OrderClick && !hasSelection {
		movePlayer := sb.spawnTeam
		if shiftDown {
			movePlayer = -1
		}
		world.Enqueue(sim.Command{
			Kind:   sim.CmdMove,
			Player: movePlayer,
			Target: hoverPos.XY(),
			Queue:  shiftDown,
		})
	}

	heading := 0.0
	if team == 1 {
		heading = math.Pi
	}
	target := hoverPos.XY()

	if rl.IsKeyPressed(rl.KeyOne) {
		world.Enqueue(sim.Command{
			Kind:   sim.CmdSandboxSpawn,
			Player: team,
			Target: target,
			Arg:    "light_tank",
			Value:  heading,
		})
	}
	if rl.IsKeyPressed(rl.KeyTwo) {
		world.Enqueue(sim.Command{
			Kind:   sim.CmdSandboxSpawn,
			Player: team,
			Target: target,
			Arg:    "medium_tank",
			Value:  heading,
		})
	}
	if rl.IsKeyPressed(rl.KeyThree) {
		world.Enqueue(sim.Command{
			Kind:   sim.CmdSandboxSpawn,
			Player: team,
			Target: target,
			Arg:    "heavy_tank",
			Value:  heading,
		})
	}
	if rl.IsKeyPressed(rl.KeyFour) {
		world.Enqueue(sim.Command{
			Kind:   sim.CmdSandboxSpawn,
			Player: -1,
			Target: target,
			Arg:    "boulder",
		})
	}
	if rl.IsKeyPressed(rl.KeyFive) {
		world.Enqueue(sim.Command{
			Kind:   sim.CmdSandboxSpawn,
			Player: team,
			Target: target,
			Arg:    "artillery",
			Value:  heading,
		})
	}
	if rl.IsKeyPressed(rl.KeySix) {
		world.Enqueue(sim.Command{
			Kind:   sim.CmdSandboxSpawn,
			Player: team,
			Target: target,
			Arg:    "grunt_robot",
			Value:  heading,
		})
	}
	if rl.IsKeyPressed(rl.KeySeven) {
		world.Enqueue(sim.Command{
			Kind:   sim.CmdSandboxSpawn,
			Player: team,
			Target: target,
			Arg:    "rocket_robot",
			Value:  heading,
		})
	}
	if rl.IsKeyPressed(rl.KeyEight) {
		world.Enqueue(sim.Command{
			Kind:   sim.CmdSandboxSpawn,
			Player: team,
			Target: target,
			Arg:    "sniper_robot",
			Value:  heading,
		})
	}
	if rl.IsKeyPressed(rl.KeyX) {
		world.Enqueue(sim.Command{
			Kind:   sim.CmdSandboxBlast,
			Player: team,
			Target: target,
			Value:  1.0,
		})
	}
	return nil
}

func (sb *sandboxState) teamLabel() string {
	if sb.spawnTeam == 1 {
		return "RED"
	}
	return "BLUE"
}
