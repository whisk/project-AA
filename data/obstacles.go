package data

// ObstacleDef describes an obstacle category.
type ObstacleDef struct {
	Height       float64     `json:"height"`
	Destructible bool        `json:"destructible"`
	HP           float64     `json:"hp"`
	Dynamic      bool        `json:"dynamic"`
	Mass         float64     `json:"mass"`
	BlocksVision bool        `json:"blocksVision"`
	BlocksShells bool        `json:"blocksShells"`
	CrushClasses []SizeClass `json:"crushClasses"`
	PushClasses  []SizeClass `json:"pushClasses"`
}

// ObstaclesConfig holds obstacle definitions by type name.
type ObstaclesConfig struct {
	Obstacles map[string]ObstacleDef `json:"obstacles"`
}
