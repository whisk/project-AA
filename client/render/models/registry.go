package models

import (
	"sort"
	"sync"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

// Category groups models on the -model-sheet visual inspection gallery.
type Category uint8

const (
	CategoryVehicle Category = iota
	CategoryDefence
	CategoryStructure
	CategoryFlag
	CategoryObstacle
	CategoryDebris
)

func (c Category) String() string {
	switch c {
	case CategoryVehicle:
		return "vehicle"
	case CategoryDefence:
		return "defence"
	case CategoryStructure:
		return "structure"
	case CategoryFlag:
		return "flag"
	case CategoryObstacle:
		return "obstacle"
	default:
		return "debris"
	}
}

// Icon2DSpec configures the top-down 2D HUD card silhouette for a vehicle or structure.
type Icon2DSpec struct {
	HullW   float32 // fraction of icon box (e.g. 0.44..0.58)
	HullH   float32 // fraction of icon box (e.g. 0.54..0.70)
	TrackW  float32 // fraction of icon box (0 for wheeled/structure)
	Wheeled bool
	TurretR float32 // fraction of icon box (0 for unarmed/engineer)
	GunLen  float32 // fraction of icon box (default 0.34)
	TwinGun bool
	Bipedal bool // renders humanoid/walker shoulders + head + weapon silhouette
}

// DefaultIcon2D returns a sensible fallback 2D silhouette descriptor.
func DefaultIcon2D() Icon2DSpec {
	return Icon2DSpec{HullW: 0.46, HullH: 0.58, TrackW: 0.14, TurretR: 0.17, GunLen: 0.34}
}

// ModelMeshes holds the uploaded GPU meshes and kinematic mount/dimension metadata for one registered 3D asset.
type ModelMeshes struct {
	// Modular vehicle / turret / bipedal parts
	HullIntact rl.Mesh
	HullWreck  rl.Mesh
	Track      rl.Mesh // left/right running gear (or wheeled pod)
	LegLeft    rl.Mesh // left bipedal leg pivoted at hip (0, 0, 0)
	LegRight   rl.Mesh // right bipedal leg pivoted at hip (0, 0, 0)
	Turret     rl.Mesh
	Gun        rl.Mesh // primary or left barrel
	GunRight   rl.Mesh // optional right barrel for twin cannons

	// Tier-2 breakup chunks (for destructible vehicles/turrets)
	HullFront    rl.Mesh
	HullRear     rl.Mesh
	TurretChunk  rl.Mesh
	TrackSegment rl.Mesh

	// Structure / flag / obstacle specialized sub-meshes
	Radar          rl.Mesh    // rotating radar dish (e.g. HQ)
	RadarOffset    vec.Vec3   // local mount point (X, Y, Z) of Radar
	BayDoor        rl.Mesh    // animated vertical bay door shutter (lifts with DoorOpen 0..1)
	BayDoorLiftY   float64    // vertical lift travel in world units when DoorOpen == 1
	BayExitOffset  vec.Vec2   // local XZ bay threshold offset for rollout choreography
	Banner         rl.Mesh     // waving banner sub-mesh (for sector_flag)
	Variants       [14]rl.Mesh // shape variants (buildings/ruins/foundations [0..12], rocks [0..5], bushes/cargo [0..3], trees [0..5], landmarks [0..1])

	// Physical & kinematic geometry descriptors used by Engine Core pose/recoil solver
	HullLen        float64
	HullW          float64
	TrackW         float64
	TrackOffZ      float64
	TurretOffX     float64
	TurretOffY     float64
	GunOffX        float64
	GunOffY        float64
	GunPitch       float64 // upward barrel elevation angle (radians)
	BarrelLen      float64
	RecoilStroke   float64
	StaticBuilding bool // uses ground-locked BuildingShearFactor instead of track slope fit
	NoTracks       bool
	Bipedal        bool    // uses procedural leg-swing walk cycle around HipOffY / ±HipOffZ
	HipOffY        float64 // vertical hip pivot height above ground (world units)
	HipOffZ        float64 // lateral half-stance spacing of left/right hip joints
	StrideRad      float64 // max forward/back leg swing angle (radians) at WalkBlend == 1
	BobAmp         float64 // vertical stride bob amplitude (world units)
}

// Unload releases all GPU VBOs owned by m, deduplicating any shared rl.Mesh slots so
// reusing one uploaded mesh across two slots in a model Spec can never double-free in C.
func (m *ModelMeshes) Unload() {
	if m == nil {
		return
	}
	seen := make(map[*uint32]struct{}, 16)
	unloadSlot := func(slot *rl.Mesh) {
		if slot == nil || slot.VertexCount <= 0 {
			return
		}
		if slot.VboID != nil {
			if _, dup := seen[slot.VboID]; dup {
				*slot = rl.Mesh{}
				return
			}
			seen[slot.VboID] = struct{}{}
		}
		UnloadMeshSafe(slot)
	}
	unloadSlot(&m.HullIntact)
	unloadSlot(&m.HullWreck)
	unloadSlot(&m.Track)
	unloadSlot(&m.LegLeft)
	unloadSlot(&m.LegRight)
	unloadSlot(&m.Turret)
	unloadSlot(&m.Gun)
	unloadSlot(&m.GunRight)
	unloadSlot(&m.HullFront)
	unloadSlot(&m.HullRear)
	unloadSlot(&m.TurretChunk)
	unloadSlot(&m.TrackSegment)
	unloadSlot(&m.Radar)
	unloadSlot(&m.BayDoor)
	unloadSlot(&m.Banner)
	for i := range m.Variants {
		unloadSlot(&m.Variants[i])
	}
}

// Spec describes one self-contained 3D asset registered by a file in client/render/models/.
type Spec struct {
	Key           string
	Title         string
	Category      Category
	DefaultRadius float64 // reference collision radius for -model-sheet preview & fit ring
	DefaultHeight float64 // reference height for rocks/buildings on -model-sheet
	Icon          Icon2DSpec
	Build         func() ModelMeshes
}

var (
	regMu    sync.RWMutex
	registry = make(map[string]Spec)
)

// Register adds a 3D model Spec to the global catalog (typically called from init() in each model file).
func Register(s Spec) {
	if s.Key == "" || s.Build == nil {
		panic("models.Register: empty Key or nil Build")
	}
	regMu.Lock()
	registry[s.Key] = s
	regMu.Unlock()
}

// Lookup returns the registered Spec for key, if present.
func Lookup(key string) (Spec, bool) {
	regMu.RLock()
	s, ok := registry[key]
	regMu.RUnlock()
	return s, ok
}

// IconFor returns the 2D HUD silhouette spec for key (falling back to DefaultIcon2D).
func IconFor(key string) Icon2DSpec {
	if s, ok := Lookup(key); ok && s.Icon.HullW > 0 {
		return s.Icon
	}
	return DefaultIcon2D()
}

// All returns all registered model Specs in deterministic Category -> Key order.
func All() []Spec {
	regMu.RLock()
	out := make([]Spec, 0, len(registry))
	for _, s := range registry {
		out = append(out, s)
	}
	regMu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].Key < out[j].Key
	})
	return out
}
