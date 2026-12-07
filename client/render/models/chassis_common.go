package models

import rl "github.com/gen2brain/raylib-go/raylib"

// TankSpecParams holds parametric dimensions for standard modular tracked/wheeled vehicles so
// individual model files can either customize every triangle or compose clean hull/turret/gun parts.
type TankSpecParams struct {
	HullLen      float64
	HullW        float64
	HullH        float64
	TrackW       float64
	TurretR      float64
	BarrelLen    float64
	BarrelW      float64
	RecoilStroke float64
	TwinBarrels  bool
	TwinSpreadZ  float64
	Wheeled      bool
}

// BuildStandardTankMeshes builds the 5 core modular parts (hull, wreck hull, track/wheel assembly,
// turret, gun(s)) plus Tier-2 breakup chunks from p. Individual model files can post-customize or
// replace any mesh field on the returned ModelMeshes.
func BuildStandardTankMeshes(p TankSpecParams) ModelMeshes {
	trackCol := rl.NewColor(44, 47, 52, 0)
	trackTreadCol := rl.NewColor(34, 36, 40, 0)
	barrelCol := rl.NewColor(48, 52, 58, 0)
	charredCol := rl.NewColor(32, 30, 28, 0)
	hullCol := TeamPrimaryColor(255)
	deckCol := TeamAccentColor(232)
	turretCol := TeamAccentColor(255)
	mantletCol := TeamPrimaryColor(215)

	var m ModelMeshes
	m.HullLen = p.HullLen
	m.HullW = p.HullW
	m.TrackW = p.TrackW
	m.TrackOffZ = p.HullW*0.5 + p.TrackW*0.50
	m.BarrelLen = p.BarrelLen
	m.RecoilStroke = p.RecoilStroke

	hullBot := p.HullH * 0.16
	hullTop := p.HullH * 0.96
	deckH := p.HullH * 0.18
	deckTop := hullTop + deckH
	m.TurretOffY = deckTop

	// 1. Intact Hull
	var hb MeshBuilder
	hb.AddBox(0, (hullBot+hullTop)*0.5, 0, p.HullLen, hullTop-hullBot, p.HullW, hullCol)
	hb.AddBox(-p.HullLen*0.10, hullTop+deckH*0.5, 0, p.HullLen*0.64, deckH, p.HullW*0.74, deckCol)
	m.HullIntact = hb.Upload()

	// 1b. Wreck Hull
	var wb MeshBuilder
	wb.AddBox(0, (hullBot+hullTop)*0.5, 0, p.HullLen, hullTop-hullBot, p.HullW, hullCol)
	wb.AddBox(-p.HullLen*0.10, hullTop+deckH*0.5, 0, p.HullLen*0.64, deckH, p.HullW*0.74, deckCol)
	wb.AddBox(0, deckTop+0.08, 0, p.TurretR*1.12, 0.16, p.TurretR*1.12, charredCol)
	m.HullWreck = wb.Upload()

	// 2. Running Gear (tracks or twin wheeled pods)
	trackH := p.HullH * 0.72
	var trb MeshBuilder
	if p.Wheeled {
		wheelR := trackH * 0.52
		trb.AddBox(p.HullLen*0.30, wheelR, 0, wheelR*1.85, wheelR*1.85, p.TrackW, trackCol)
		trb.AddBox(-p.HullLen*0.30, wheelR, 0, wheelR*1.85, wheelR*1.85, p.TrackW, trackCol)
		trb.AddBox(0, trackH*0.76, 0, p.HullLen*0.86, 0.12, p.TrackW*0.80, trackTreadCol)
	} else {
		trb.AddBox(0, trackH*0.5, 0, p.HullLen*1.04, trackH, p.TrackW, trackCol)
		trb.AddBox(0, trackH+0.05, 0, p.HullLen*0.88, 0.10, p.TrackW*0.82, trackTreadCol)
	}
	m.Track = trb.Upload()

	// 3. Turret + Mantlet
	turH := p.HullH * 0.56
	turLen := p.TurretR * 1.72
	turW := p.TurretR * 1.54
	mantLen := p.TurretR * 0.24
	if p.TurretR > 0 {
		var tub MeshBuilder
		tub.AddBox(0, turH*0.5, 0, turLen, turH, turW, turretCol)
		if p.BarrelLen > 0 {
			tub.AddBox(turLen*0.5+mantLen*0.5, turH*0.50, 0, mantLen, turH*0.64, turW*0.62, mantletCol)
		}
		m.Turret = tub.Upload()
	}

	// 4. Gun Barrel(s)
	m.GunOffX = turLen*0.5 + mantLen + p.BarrelLen*0.5
	m.GunOffY = turH * 0.52
	if p.BarrelLen > 0 {
		if p.TwinBarrels {
			sp := p.TwinSpreadZ
			if sp <= 0 {
				sp = 0.38
			}
			var gbL MeshBuilder
			gbL.AddBox(0, 0, -sp, p.BarrelLen, p.BarrelW, p.BarrelW, barrelCol)
			gbL.AddBox(p.BarrelLen*0.44, 0, -sp, p.BarrelLen*0.12, p.BarrelW*1.28, p.BarrelW*1.28, charredCol)
			m.Gun = gbL.Upload()

			var gbR MeshBuilder
			gbR.AddBox(0, 0, +sp, p.BarrelLen, p.BarrelW, p.BarrelW, barrelCol)
			gbR.AddBox(p.BarrelLen*0.44, 0, +sp, p.BarrelLen*0.12, p.BarrelW*1.28, p.BarrelW*1.28, charredCol)
			m.GunRight = gbR.Upload()
		} else {
			var gb MeshBuilder
			gb.AddBox(0, 0, 0, p.BarrelLen, p.BarrelW, p.BarrelW, barrelCol)
			gb.AddBox(p.BarrelLen*0.44, 0, 0, p.BarrelLen*0.14, p.BarrelW*1.35, p.BarrelW*1.35, charredCol)
			m.Gun = gb.Upload()
		}
	}

	// 5. Tier-2 Breakup Chunks
	var hf MeshBuilder
	hf.AddBox(0, p.HullH*0.36, 0, p.HullLen*0.46, p.HullH*0.64, p.HullW*0.88, hullCol)
	hf.AddBox(-p.HullLen*0.12, p.HullH*0.72, 0, p.HullLen*0.22, p.HullH*0.16, p.HullW*0.60, charredCol)
	m.HullFront = hf.Upload()

	var hr MeshBuilder
	hr.AddBox(0, p.HullH*0.38, 0, p.HullLen*0.48, p.HullH*0.68, p.HullW*0.84, deckCol)
	hr.AddBox(p.HullLen*0.08, p.HullH*0.76, 0, p.HullLen*0.30, p.HullH*0.16, p.HullW*0.58, charredCol)
	m.HullRear = hr.Upload()

	if turLen > 0 {
		var tc MeshBuilder
		tc.AddBox(0, turH*0.42, 0, turLen*0.58, turH*0.78, turW*0.54, turretCol)
		tc.AddBox(turLen*0.16, turH*0.36, 0, turLen*0.20, turH*0.52, turW*0.42, charredCol)
		m.TurretChunk = tc.Upload()
	}

	var ts MeshBuilder
	ts.AddBox(0, trackH*0.36, 0, p.HullLen*0.46, trackH*0.65, p.TrackW*0.95, trackCol)
	ts.AddBox(0, trackH*0.70, 0, p.HullLen*0.36, 0.08, p.TrackW*0.75, charredCol)
	m.TrackSegment = ts.Upload()

	return m
}
