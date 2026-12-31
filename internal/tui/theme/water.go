package theme

import (
	"math"
	"sort"

	"github.com/lotekrelay/matrix/graphics"
	"github.com/lotekrelay/matrix/style"
)

var brailleBit = [4][2]rune{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

// 4x4 Bayer ordered dithering threshold matrix normalized to [0..1) for smooth tonal gradients.
var bayer4 = [4][4]float64{
	{0.0 / 16.0, 8.0 / 16.0, 2.0 / 16.0, 10.0 / 16.0},
	{12.0 / 16.0, 4.0 / 16.0, 14.0 / 16.0, 6.0 / 16.0},
	{3.0 / 16.0, 11.0 / 16.0, 1.0 / 16.0, 9.0 / 16.0},
	{15.0 / 16.0, 7.0 / 16.0, 13.0 / 16.0, 5.0 / 16.0},
}

type vec3 struct{ x, y, z float64 }
type vec2 struct{ x, y float64 }

func (v vec3) sub(o vec3) vec3  { return vec3{v.x - o.x, v.y - o.y, v.z - o.z} }
func (v vec3) dot(o vec3) float64 { return v.x*o.x + v.y*o.y + v.z*o.z }
func (v vec3) norm() vec3 {
	l := math.Sqrt(v.x*v.x + v.y*v.y + v.z*v.z)
	if l < 1e-9 {
		return vec3{}
	}
	return vec3{v.x / l, v.y / l, v.z / l}
}

// 8 corners of a unit cube [-1..1]^3 (screen-aligned Y-down, +Z toward viewer).
var unitCubeVerts = [8]vec3{
	{-1, -1, -1}, // 0 back-top-left
	{+1, -1, -1}, // 1 back-top-right
	{+1, +1, -1}, // 2 back-bottom-right
	{-1, +1, -1}, // 3 back-bottom-left
	{-1, -1, +1}, // 4 front-top-left
	{+1, -1, +1}, // 5 front-top-right
	{+1, +1, +1}, // 6 front-bottom-right
	{-1, +1, +1}, // 7 front-bottom-left
}

var unitCubeFaces = [6][4]int{
	{0, 4, 5, 1}, // top
	{3, 2, 6, 7}, // bottom
	{4, 7, 6, 5}, // front
	{1, 5, 6, 2}, // right
	{0, 3, 7, 4}, // left
	{0, 1, 2, 3}, // back
}

// iceCubeSpec defines a buoyant 3D ice cube bobbing, pitching, and turning in the water.
// Classic 3/4 yaw (~0.42..0.52 rad) + elevated buoyancy draft keeps both vertical walls + sleek flat top clearly cubic!
type iceCubeSpec struct {
	u        float64 // horizontal anchor [0..1]
	drift    float64 // horizontal slosh travel
	sizeFrac float64 // half-extent relative to subpixel height
	baseYaw  float64 // 3/4 yaw so broad front face + crisp depth side face read unmistakably as a cube
	yawAmp   float64 // slow lazy rotational sway
	phase    float64 // buoyancy phase offset
	draft    float64 // vertical center offset relative to waterline (negative = rides higher above surface)
	backRow  bool    // true = smaller cube floating on distant rear swell
	depthZ   float64 // Z layer ordering
}

var bathCubes = []iceCubeSpec{
	// 1 smaller distant 3D cube riding the rear swell for atmospheric parallax depth
	{u: 0.63, drift: 0.014, sizeFrac: 0.130, baseYaw: -0.46, yawAmp: 0.10, phase: 4.4, draft: -0.14, backRow: true, depthZ: -1.0},
	// 3 sculptural foreground 3D ice cubes riding the rolling primary swells
	{u: 0.20, drift: 0.020, sizeFrac: 0.175, baseYaw: 0.44, yawAmp: 0.12, phase: 0.5, draft: -0.22, backRow: false, depthZ: 0.8},
	{u: 0.46, drift: 0.022, sizeFrac: 0.205, baseYaw: -0.42, yawAmp: 0.11, phase: 2.3, draft: -0.24, backRow: false, depthZ: 1.6},
	{u: 0.79, drift: 0.018, sizeFrac: 0.170, baseYaw: 0.48, yawAmp: 0.12, phase: 3.8, draft: -0.20, backRow: false, depthZ: 1.1},
}

// frontWaveY computes lush rolling primary ocean/bathtub swells in normalized Y [0..1].
func frontWaveY(u, t float64) float64 {
	swell1 := 0.110 * math.Sin(u*5.2-t*1.05)
	swell2 := 0.048 * math.Sin(u*9.2+t*0.72+0.9)
	slosh := 0.038 * math.Cos(u*math.Pi) * math.Sin(t*0.58)
	chop := 0.012 * math.Sin(u*18.0-t*1.5)
	return 0.60 + swell1 + swell2 + slosh + chop
}

// backWaveY computes a rolling secondary horizon swell behind the foreground wave.
func backWaveY(u, t float64) float64 {
	swell := 0.075 * math.Sin(u*4.4+t*0.62+2.0)
	sec := 0.028 * math.Cos(u*8.5-t*0.92)
	return 0.49 + swell + sec
}

// waveSlope computes local tangent pitch angle in square subpixel space so cubes rock naturally with swells.
func waveSlope(u, t, subW, subH float64, back bool) float64 {
	const du = 0.010
	var dy float64
	if back {
		dy = (backWaveY(u+du, t) - backWaveY(u-du, t)) * subH
	} else {
		dy = (frontWaveY(u+du, t) - frontWaveY(u-du, t)) * subH
	}
	dx := (2 * du) * subW
	return math.Atan2(dy, dx)
}

func rotate3D(p vec3, yaw, pitch, roll float64) vec3 {
	cy, sy := math.Cos(yaw), math.Sin(yaw)
	x1 := p.x*cy + p.z*sy
	y1 := p.y
	z1 := -p.x*sy + p.z*cy

	cp, sp := math.Cos(pitch), math.Sin(pitch)
	x2 := x1
	y2 := y1*cp - z1*sp
	z2 := y1*sp + z1*cp

	cr, sr := math.Cos(roll), math.Sin(roll)
	return vec3{
		x: x2*cr - y2*sr,
		y: x2*sr + y2*cr,
		z: z2,
	}
}

type projectedFace struct {
	pts      [4]vec2
	avgZ     float64
	shade    float64
	isTop    bool
	backRow  bool
	cubeCx   float64
	cubeSurf float64
}

type projectedCube struct {
	cx, cy, surfY, radius float64
	backRow               bool
	faces                 []projectedFace
	innerHull             []vec2  // outer silhouette inset by cornerRad for subtly rounded ice cube corners
	cornerRad             float64 // tiny melted-ice corner bevel radius in subpixels
}

// Crisp upper-left glacial key light in Y-down coordinates (-Y is up) for bold left-vs-right face contrast.
var keyLight = vec3{-0.68, -0.64, 0.35}.norm()

func buildProjectedCubes(subW, subH, phase float64) []projectedCube {
	out := make([]projectedCube, 0, len(bathCubes))
	for _, spec := range bathCubes {
		u := spec.u + spec.drift*math.Sin(phase*0.55+spec.phase)
		cx := u * subW
		var surfY float64
		if spec.backRow {
			surfY = backWaveY(u, phase) * subH
		} else {
			surfY = frontWaveY(u, phase) * subH
		}
		r := spec.sizeFrac * subH
		bob := 0.038 * subH * math.Sin(phase*1.15+spec.phase*1.15)
		cy := surfY + spec.draft*r + bob

		yaw := spec.baseYaw + spec.yawAmp*math.Sin(phase*0.42+spec.phase)
		// Sleek ~19° downward camera pitch: flat foreshortened frosted top plane + tall crisp vertical cube walls!
		pitch := 0.33 + 0.05*math.Cos(phase*0.82+spec.phase*0.8)
		// Gentle buoyant wave roll clamped cleanly so cubes rock with swells without tipping into triangles
		slope := waveSlope(u, phase, subW, subH, spec.backRow)
		roll := math.Max(-0.24, math.Min(0.24, slope*0.85+0.05*math.Sin(phase*0.95+spec.phase)))

		var world [8]vec3
		var proj [8]vec2
		for i, uv := range unitCubeVerts {
			v := rotate3D(vec3{uv.x * r, uv.y * r, uv.z * r}, yaw, pitch, roll)
			persp := 1.0 / (1.0 - v.z/(r*9.0))
			world[i] = vec3{x: cx + v.x*persp, y: cy + v.y*persp, z: v.z + spec.depthZ*r*2.4}
			proj[i] = vec2{x: world[i].x, y: world[i].y}
		}

		faces := projectVisibleFaces(world, proj, cx, surfY, spec.backRow)
		hull := convexHull2D(proj[:])
		cr := r * 0.38
		innerHull, effCR := insetConvexPoly(hull, cr)
		out = append(out, projectedCube{
			cx:        cx,
			cy:        cy,
			surfY:     surfY,
			radius:    r,
			backRow:   spec.backRow,
			faces:     faces,
			innerHull: innerHull,
			cornerRad: effCR,
		})
	}
	return out
}

func projectVisibleFaces(world [8]vec3, proj [8]vec2, cx, surfY float64, backRow bool) []projectedFace {
	var center vec3
	for _, w := range world {
		center.x += w.x
		center.y += w.y
		center.z += w.z
	}
	center.x /= 8
	center.y /= 8
	center.z /= 8

	var faces []projectedFace
	for _, f := range unitCubeFaces {
		var fc vec3
		for _, vi := range f {
			fc.x += world[vi].x
			fc.y += world[vi].y
			fc.z += world[vi].z
		}
		fc.x /= 4
		fc.y /= 4
		fc.z /= 4
		outN := fc.sub(center).norm()
		if outN.z <= 0.05 {
			continue
		}

		pts := [4]vec2{proj[f[0]], proj[f[1]], proj[f[2]], proj[f[3]]}
		if quadSignedArea2D(pts) < 0 {
			pts[1], pts[3] = pts[3], pts[1]
		}

		shade := 0.5 + 0.5*outN.dot(keyLight)
		faces = append(faces, projectedFace{
			pts:      pts,
			avgZ:     fc.z,
			shade:    math.Max(0, math.Min(1, shade)),
			isTop:    outN.y < -0.50,
			backRow:  backRow,
			cubeCx:   cx,
			cubeSurf: surfY,
		})
	}
	return faces
}

func quadSignedArea2D(p [4]vec2) float64 {
	var a float64
	for i := 0; i < 4; i++ {
		j := (i + 1) & 3
		a += p[i].x*p[j].y - p[j].x*p[i].y
	}
	return 0.5 * a
}

// convexHull2D computes the 2D convex hull (positive signed area in Y-down coordinates) of pts.
func convexHull2D(pts []vec2) []vec2 {
	if len(pts) < 3 {
		return nil
	}
	sorted := append([]vec2(nil), pts...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].x != sorted[j].x {
			return sorted[i].x < sorted[j].x
		}
		return sorted[i].y < sorted[j].y
	})
	cross := func(o, a, b vec2) float64 {
		return (a.x-o.x)*(b.y-o.y) - (a.y-o.y)*(b.x-o.x)
	}
	var lower []vec2
	for _, p := range sorted {
		for len(lower) >= 2 && cross(lower[len(lower)-2], lower[len(lower)-1], p) <= 0 {
			lower = lower[:len(lower)-1]
		}
		lower = append(lower, p)
	}
	var upper []vec2
	for i := len(sorted) - 1; i >= 0; i-- {
		p := sorted[i]
		for len(upper) >= 2 && cross(upper[len(upper)-2], upper[len(upper)-1], p) <= 0 {
			upper = upper[:len(upper)-1]
		}
		upper = append(upper, p)
	}
	return append(lower[:len(lower)-1], upper[:len(upper)-1]...)
}

// insetConvexPoly shrinks a positive-area convex polygon inward by cr so the Minkowski sum
// innerHull ⊕ disk(cr) yields exact C1-smooth circularly rounded corners of radius cr.
func insetConvexPoly(hull []vec2, cr float64) ([]vec2, float64) {
	n := len(hull)
	if n < 3 || cr <= 0.05 {
		return nil, 0
	}
	// Compute centroid and clamp cr to a safe fraction of minimum centroid-to-edge distance.
	var cx, cy float64
	for _, p := range hull {
		cx += p.x
		cy += p.y
	}
	cx /= float64(n)
	cy /= float64(n)

	type halfPlane struct {
		nx, ny, c float64 // inward normal (nx, ny) and offset nx*x + ny*y = c
	}
	planes := make([]halfPlane, 0, n)
	minCenterD := 1e9
	for i := 0; i < n; i++ {
		a := hull[i]
		b := hull[(i+1)%n]
		ex, ey := b.x-a.x, b.y-a.y
		elen := math.Hypot(ex, ey)
		if elen < 1e-4 {
			continue
		}
		nx, ny := -ey/elen, ex/elen
		dCenter := nx*(cx-a.x) + ny*(cy-a.y)
		if dCenter < minCenterD {
			minCenterD = dCenter
		}
		planes = append(planes, halfPlane{nx: nx, ny: ny, c: nx*a.x + ny*a.y})
	}
	if len(planes) < 3 || minCenterD <= 0.2 {
		return nil, 0
	}
	if cr > minCenterD*0.48 {
		cr = minCenterD * 0.48
	}

	m := len(planes)
	inner := make([]vec2, 0, m)
	for i := 0; i < m; i++ {
		p1 := planes[i]
		p2 := planes[(i+1)%m]
		c1 := p1.c + cr
		c2 := p2.c + cr
		det := p1.nx*p2.ny - p1.ny*p2.nx
		if math.Abs(det) < 1e-5 {
			continue
		}
		ix := (c1*p2.ny - p1.ny*c2) / det
		iy := (p1.nx*c2 - c1*p2.nx) / det
		inner = append(inner, vec2{x: ix, y: iy})
	}
	if len(inner) < 3 {
		return nil, 0
	}
	return inner, cr
}

// roundedSilhouetteDist returns (inside, distToRoundedBoundary) for a point against innerHull ⊕ disk(cr).
func roundedSilhouetteDist(px, py float64, inner []vec2, cr float64) (bool, float64) {
	n := len(inner)
	if n < 3 || cr <= 0 {
		return true, 1e9
	}
	insideInner := true
	minSegDistSq := 1e18
	for i := 0; i < n; i++ {
		a := inner[i]
		b := inner[(i+1)%n]
		ex, ey := b.x-a.x, b.y-a.y
		if ex*(py-a.y)-ey*(px-a.x) < 0 {
			insideInner = false
		}
		elenSq := ex*ex + ey*ey
		var t float64
		if elenSq > 1e-9 {
			t = ((px-a.x)*ex + (py-a.y)*ey) / elenSq
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
		}
		dx := px - (a.x + t*ex)
		dy := py - (a.y + t*ey)
		dSq := dx*dx + dy*dy
		if dSq < minSegDistSq {
			minSegDistSq = dSq
		}
	}
	if insideInner {
		return true, cr + math.Sqrt(minSegDistSq)
	}
	d := math.Sqrt(minSegDistSq)
	if d > cr+0.08 {
		return false, 0
	}
	return true, math.Max(0, cr-d)
}

// pointInConvexQuad returns (inside, minEdgeDist) in square subpixel units for a CCW convex quad.
func pointInConvexQuad(px, py float64, pts [4]vec2) (bool, float64) {
	minDist := 1e9
	for i := 0; i < 4; i++ {
		a := pts[i]
		b := pts[(i+1)&3]
		ex, ey := b.x-a.x, b.y-a.y
		elen := math.Hypot(ex, ey)
		if elen < 1e-6 {
			return false, 0
		}
		cross := ex*(py-a.y) - ey*(px-a.x)
		if cross < -0.12 {
			return false, 0
		}
		d := cross / elen
		if d < minDist {
			minDist = d
		}
	}
	return true, minDist
}

// DrawIceBathBraille renders sculptural 3D rotating & bobbing translucent ice cubes floating in lush
// multi-layer rolling ocean/bathtub waves using 1:1 square 2x4 Unicode Braille subpixels (transparent BG).
func DrawIceBathBraille(b *graphics.Buffer, t style.Theme, phase float64) {
	w, h := b.W, b.H
	if w <= 0 || h <= 0 {
		return
	}
	subW := w * 2
	subH := h * 4
	fW, fH := float64(subW), float64(subH)

	cubes := buildProjectedCubes(fW, fH, phase)

	// Precompute foreground & background wave surfaces plus local meniscus wakes around each foreground cube.
	frontY := make([]float64, subW)
	backY := make([]float64, subW)
	cubeWake := make([]float64, subW)
	for x := 0; x < subW; x++ {
		u := (float64(x) + 0.5) / fW
		fy := frontWaveY(u, phase) * fH
		var wake float64
		for i := range cubes {
			if cubes[i].backRow {
				continue
			}
			dx := (float64(x) + 0.5 - cubes[i].cx) / math.Max(1, cubes[i].radius*1.25)
			if math.Abs(dx) < 2.2 {
				fy += 0.95 * math.Cos(dx*math.Pi*0.85) * math.Exp(-dx*dx*0.65)
				wake = math.Max(wake, math.Exp(-dx*dx*1.15))
			}
		}
		frontY[x] = fy
		backY[x] = backWaveY(u, phase) * fH
		cubeWake[x] = wake
	}

	// Pure cold glacial color hierarchy (ZERO muddy pink smudges in water):
	// - Ice cubes: pure sparkling crystal-white edges, bright frosted top, luminous sky-blue front, deep sapphire side!
	// - Water: crisp oceanic cyan swells fading smoothly through arctic teal to serene indigo depth.
	var (
		iceEdge   style.Color
		iceTop    style.Color
		iceLit    style.Color
		iceShade  style.Color
		backIce   style.Color
		subIce    style.Color
		foamCol   style.Color
		crestCol  style.Color
		midWater  style.Color
		deepWater style.Color
		backWave  style.Color
	)
	if t.Scheme == style.Light {
		iceEdge = style.RGB(12, 74, 110)     // crisp arctic navy cube edges
		iceTop = style.RGB(2, 132, 199)      // clear bright glacier top
		iceLit = style.RGB(14, 165, 233)     // luminous sky lit face
		iceShade = style.RGB(7, 89, 133)     // deep shadowed side face
		backIce = style.RGB(56, 189, 248)    // atmospheric distant cube
		subIce = style.RGB(3, 105, 161)      // submerged refracted keel
		foamCol = style.RGB(12, 74, 110)     // selective crest & wake foam
		crestCol = style.RGB(2, 132, 199)    // crisp cyan wave line
		midWater = style.RGB(56, 189, 248)   // translucent ocean body
		deepWater = style.RGB(125, 211, 252) // calm pale lower water
		backWave = style.RGB(125, 211, 252)  // distant horizon swell
	} else {
		iceEdge = style.RGB(248, 252, 255)   // razor-bright pure crystal white edges
		iceTop = style.RGB(224, 242, 254)    // bright frosted ice top face
		iceLit = style.RGB(125, 211, 252)    // sunlit translucent ice-blue face
		iceShade = style.RGB(14, 116, 178)   // deep sapphire 3D shadow face
		backIce = style.RGB(125, 196, 235)   // soft atmospheric rear cube
		subIce = style.RGB(56, 176, 224)     // refracted submerged keel
		foamCol = style.RGB(204, 240, 255)   // selective crest & cube-wake sparkle
		crestCol = style.RGB(34, 182, 238)   // vibrant ocean-cyan foreground wave
		midWater = style.RGB(14, 108, 144)   // rich deep arctic teal
		deepWater = style.RGB(18, 48, 78)    // calm abyssal indigo floor
		backWave = style.RGB(26, 88, 126)    // distant atmospheric background swell
	}

	for cy := 0; cy < h; cy++ {
		for cx := 0; cx < w; cx++ {
			var mask rune
			var edgeHits, topHits, litHits, shadeHits, backIceHits, subHits, foamHits, crestHits, backWaveHits, waterHits int
			var waterDepthSum float64

			for sy := 0; sy < 4; sy++ {
				y := cy*4 + sy
				py := float64(y) + 0.5
				for sx := 0; sx < 2; sx++ {
					x := cx*2 + sx
					px := float64(x) + 0.5
					fy := frontY[x]
					by := backY[x]
					wake := cubeWake[x]
					bayer := bayer4[y&3][x&3]

					// 1. Sample 3D projected ice cubes (Z-buffered across faces & cubes)
					var hitFace *projectedFace
					bestZ := -1e9
					edgeDist := 0.0
					inFrontWater := py > fy+0.55

					sampleX := px
					if inFrontWater {
						// Subtle liquid refraction shimmer on submerged lower keel
						sampleX += 0.90 * math.Sin(py*0.48-phase*2.5+px*0.03)
					}

					for ci := range cubes {
						c := &cubes[ci]
						if math.Abs(sampleX-c.cx) > c.radius*2.0 || math.Abs(py-c.cy) > c.radius*2.0 {
							continue
						}
						inSil, silDist := roundedSilhouetteDist(sampleX, py, c.innerHull, c.cornerRad)
						if !inSil {
							continue
						}
						for fi := range c.faces {
							f := &c.faces[fi]
							if f.avgZ <= bestZ {
								continue
							}
							if ok, d := pointInConvexQuad(sampleX, py, f.pts); ok {
								bestZ = f.avgZ
								hitFace = f
								edgeDist = math.Min(d, silDist)
							}
						}
					}

					// 2. Sleek foreground wave crest wraps IN FRONT OF submerged cube keels & rear cubes!
					dFront := py - fy
					if dFront >= -0.60 && dFront <= 0.80 {
						mask |= brailleBit[sy][sx]
						isPeak := fy < 0.53*fH
						if (isPeak && bayer < 0.50) || (wake > 0.45 && bayer < 0.65) {
							foamHits++
						} else {
							crestHits++
						}
						continue
					}

					// 3. Dry exposed 3D cube faces above their respective waterline
					if hitFace != nil && !inFrontWater {
						isDryBack := hitFace.backRow && py <= by+0.4
						if !hitFace.backRow || isDryBack {
							if hitFace.backRow {
								if edgeDist < 0.95 || (hitFace.isTop && bayer < 0.55) || bayer < 0.25 {
									mask |= brailleBit[sy][sx]
									backIceHits++
								}
								continue
							}
							// FOREGROUND HERO 3D CUBES — crisp 1-subpx crystal edges + cleanly separated 3-tone faces!
							if edgeDist < 0.98 {
								mask |= brailleBit[sy][sx]
								edgeHits++
								continue
							}
							if hitFace.isTop {
								// Bright frosted flat top plane
								if bayer < 0.78 {
									mask |= brailleBit[sy][sx]
									topHits++
								}
								continue
							}
							if hitFace.shade > 0.50 {
								// Broad sunlit translucent front-left ice face + diagonal crystal gleam
								refract := math.Sin((px-hitFace.cubeCx)*0.40 - (py-hitFace.cubeSurf)*0.40)
								if refract > 0.64 || bayer < 0.46 {
									mask |= brailleBit[sy][sx]
									litHits++
								}
								continue
							}
							// Crisp deep-sapphire shaded side wall (dense enough to read as solid 3D volume!)
							if bayer < 0.52 {
								mask |= brailleBit[sy][sx]
								shadeHits++
							}
							continue
						}
					}

					// 4. Rolling distant background swell (behind foreground cubes, above foreground wave)
					if py < fy-0.60 && py >= by-0.55 {
						dBack := py - by
						if dBack <= 0.70 {
							mask |= brailleBit[sy][sx]
							backWaveHits++
							continue
						}
						if bayer < 0.20-0.011*dBack {
							mask |= brailleBit[sy][sx]
							backWaveHits++
							continue
						}
					}

					// 5. Submerged refracted cube keel glowing softly beneath foreground wave
					if hitFace != nil && inFrontWater && !hitFace.backRow {
						subDepth := math.Min(1.0, (py-fy)/math.Max(2.0, fH-fy))
						if edgeDist < 1.05 && bayer < 0.62-0.35*subDepth {
							mask |= brailleBit[sy][sx]
							subHits++
							continue
						}
					}

					// 6. Lush layered ocean/bathtub volume: contour ripples + caustics + smooth depth + micro-bubbles
					if py > fy+0.80 {
						depth := math.Min(1.0, (py-fy)/math.Max(2.0, fH-fy))
						ribbon := math.Abs(math.Sin((py-fy)*0.52 + math.Sin(px*0.04-phase*1.1)*0.6))
						caustic := 0.5 + 0.5*math.Sin(px*0.085-py*0.15-phase*1.5)*math.Cos(px*0.048+py*0.10+phase*0.85)
						density := (0.58 - 0.42*depth) + 0.22*caustic*(1.0-0.45*depth) + 0.14*(1.0-ribbon)*(1.0-depth)

						bubY := math.Mod(py+phase*3.4+math.Sin(px*0.25)*3.0, 13.0)
						isBubble := wake > 0.25 && bubY < 1.0 && math.Sin(px*1.7+float64(cy)*2.1) > 0.86 && depth < 0.72

						if isBubble || bayer < density {
							mask |= brailleBit[sy][sx]
							if isBubble {
								foamHits++
							} else {
								waterHits++
								waterDepthSum += depth
							}
						}
					}
				}
			}

			if mask == 0 {
				b.Set(style.Point{X: cx, Y: cy}, graphics.Cell{Text: " ", Width: 1})
				continue
			}

			// Dominant-face cell color resolution so white edges NEVER bleed across blue side faces!
			faceHits := topHits + litHits + shadeHits
			var fg style.Color
			switch {
			case edgeHits >= 4 || (edgeHits >= 2 && faceHits <= 2):
				fg = iceEdge
			case topHits > 0 && topHits >= litHits && topHits >= shadeHits:
				if edgeHits > 0 {
					fg = style.Mix(iceTop, iceEdge, 0.45)
				} else {
					fg = iceTop
				}
			case litHits > 0 && litHits >= shadeHits:
				if edgeHits > 0 {
					fg = style.Mix(iceLit, iceEdge, 0.35)
				} else {
					fg = iceLit
				}
			case shadeHits > 0:
				if edgeHits > 0 {
					fg = style.Mix(iceShade, iceLit, 0.45)
				} else {
					fg = iceShade
				}
			case edgeHits > 0:
				fg = iceEdge
			case backIceHits > 0:
				fg = backIce
			case foamHits > 0:
				fg = style.Mix(crestCol, foamCol, math.Min(1.0, float64(foamHits)/2.2))
			case crestHits > 0:
				fg = crestCol
			case subHits > 0:
				fg = subIce
			case backWaveHits > 0 && waterHits == 0:
				fg = backWave
			default:
				avgD := waterDepthSum / math.Max(1, float64(waterHits))
				if avgD < 0.38 {
					fg = style.Mix(crestCol, midWater, avgD/0.38)
				} else {
					fg = style.Mix(midWater, deepWater, (avgD-0.38)/0.62)
				}
			}

			b.Set(style.Point{X: cx, Y: cy}, graphics.Cell{
				Text:  string(0x2800 | mask),
				Width: 1,
				Ink:   style.Ink{FG: fg},
			})
		}
	}
}

// DrawIceBathPixels renders progressive Pixel-Mode parity of the exact same 3D ice-cube + water physics simulation.
func DrawIceBathPixels(fb *graphics.Framebuffer, t style.Theme, phase float64) {
	w, h := fb.Bounds().Dx(), fb.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return
	}
	fb.Clear(style.NoColor)
	fW, fH := float64(w), float64(h)
	cubes := buildProjectedCubes(fW, fH, phase)

	crest := style.RGB(56, 189, 248)
	deep := style.RGB(14, 116, 144)
	iceEdge := style.RGB(248, 252, 255)
	iceFill := style.RGB(125, 211, 252)
	if t.Scheme == style.Light {
		crest = style.RGB(2, 132, 199)
		deep = style.RGB(56, 189, 248)
		iceEdge = style.RGB(12, 74, 110)
		iceFill = style.RGB(14, 165, 233)
	}

	steps := max(72, w/3)
	var prev graphics.Vec
	for i := 0; i <= steps; i++ {
		u := float64(i) / float64(steps)
		cur := graphics.Vec{X: u * fW, Y: backWaveY(u, phase) * fH}
		if i > 0 {
			fb.Stroke(graphics.Line(prev, cur), 1.5, deep)
		}
		prev = cur
	}

	for _, c := range cubes {
		for _, f := range c.faces {
			col := iceFill
			if f.isTop {
				col = style.Mix(iceFill, iceEdge, 0.55)
			}
			for k := 0; k < 4; k++ {
				a := graphics.Vec{X: f.pts[k].x, Y: f.pts[k].y}
				b := graphics.Vec{X: f.pts[(k+1)&3].x, Y: f.pts[(k+1)&3].y}
				fb.Stroke(graphics.Line(a, b), 2.0, style.Mix(col, iceEdge, 0.65))
			}
		}
	}

	for i := 0; i <= steps; i++ {
		u := float64(i) / float64(steps)
		cur := graphics.Vec{X: u * fW, Y: frontWaveY(u, phase) * fH}
		if i > 0 {
			fb.Stroke(graphics.Line(prev, cur), 2.4, crest)
		}
		prev = cur
	}
}

// DrawActivityWaveBraille renders a full-width 1-row (2x4 subpixel) icy heartbeat/wave scanner
// inside the chat composer during agent activity. energy in [0.35..1.0] dynamically modulates
// sweep speed, wave-packet crest amplitude, and trailing icy wake length.
func DrawActivityWaveBraille(b *graphics.Buffer, t style.Theme, phase, energy float64) {
	w := b.W
	if w < 4 || b.H <= 0 {
		return
	}
	energy = math.Max(0.35, math.Min(1.0, energy))
	subW := w * 2
	fW := float64(subW)

	// Continuous left-to-right cyclic sweep with tight margin so a luminous icy crest is always present.
	margin := 4.0
	span := fW + 2.0*margin
	speed := 1.60 + 1.50*energy
	head := math.Mod(phase*speed+span*0.34, span) - margin

	cyclicD := func(fx, center float64) float64 {
		d := fx - center
		if d > span*0.5 {
			d -= span
		} else if d < -span*0.5 {
			d += span
		}
		return d
	}

	// Banner-matched 3-stop glacial palette (zero harsh solid white slabs, zero chunky bar charts).
	var deepCol, cyanCol, frostCol style.Color
	if t.Scheme == style.Light {
		deepCol = style.RGB(130, 174, 204)
		cyanCol = style.RGB(2, 132, 199)
		frostCol = style.RGB(12, 74, 110)
	} else {
		deepCol = style.RGB(34, 72, 102)
		cyanCol = style.RGB(34, 182, 238)
		frostCol = style.RGB(204, 240, 255)
	}

	ys := make([]float64, subW)
	glows := make([]float64, subW)
	for x := 0; x < subW; x++ {
		fx := float64(x) + 0.5
		edge := math.Min(1.0, math.Min(fx/5.0, (fW-fx)/5.0))

		d := cyclicD(fx, head)
		crestEnv := math.Exp(-math.Pow(d/3.2, 2))
		reboundEnv := math.Exp(-math.Pow((d+9.0)/4.4, 2))
		sigmaWake := 12.0 + 7.0*energy
		wakeEnv := math.Exp(-math.Pow(d/sigmaWake, 2))

		// Calm rolling water baseline (attenuated under the crest so the peak always reaches sy=0 sharply).
		swell := (0.36+0.16*energy)*math.Sin(fx*0.24-phase*0.45) + 0.18*math.Sin(fx*0.51+phase*0.28)
		swell *= (1.0 - 0.80*crestEnv)

		// Sharp icy heartbeat-wave crest + lively secondary rebound + decaying wake ripple.
		crest := -(2.15 + 0.90*energy) * crestEnv * math.Cos(d*0.46)
		rebound := -(1.15 + 0.55*energy) * reboundEnv * math.Cos((d+9.0)*0.36)
		wakeRipple := 0.0
		if d < -2.0 {
			wakeRipple = -0.55 * energy * wakeEnv * math.Sin(d*0.60-phase*0.35)
		}

		ys[x] = 2.45 + edge*(swell+crest+rebound+wakeRipple)

		sigmaGlow := 6.0
		if d < 0 {
			sigmaGlow = 15.0 + 7.0*energy
		}
		g := math.Exp(-math.Pow(d/sigmaGlow, 2))
		glows[x] = math.Min(1.0, edge*(0.12+0.88*math.Max(g, 0.55*reboundEnv)))
	}

	for cx := 0; cx < w; cx++ {
		var mask rune
		var glowSum float64
		for sx := 0; sx < 2; sx++ {
			x := cx*2 + sx
			sy := max(0, min(3, int(math.Round(ys[x]))))
			mask |= brailleBit[sy][sx]
			// Bridge steep vertical climbs (>=2 subpixels) cleanly so the wave line never fractures.
			if x > 0 {
				prev := max(0, min(3, int(math.Round(ys[x-1]))))
				if diff := sy - prev; diff >= 2 || diff <= -2 {
					lo, hi := min(sy, prev), max(sy, prev)
					for mid := lo + 1; mid < hi; mid++ {
						mask |= brailleBit[mid][sx]
					}
				}
			}
			// Delicate banner-style ordered-dithered under-crest froth strictly at active crest peaks.
			if sy <= 1 && glows[x] > 0.62 {
				for below := sy + 1; below < 4; below++ {
					if bayer4[below][x&3] < 0.22*glows[x] {
						mask |= brailleBit[below][sx]
					}
				}
			}
			glowSum += glows[x]
		}

		lum := glowSum * 0.5
		var fg style.Color
		switch {
		case lum >= 0.76:
			fg = style.Mix(cyanCol, frostCol, (lum-0.76)/0.24)
		case lum >= 0.26:
			fg = style.Mix(deepCol, cyanCol, (lum-0.26)/0.50)
		default:
			fg = deepCol
		}
		b.Set(style.Point{X: cx, Y: 0}, graphics.Cell{
			Text:  string(0x2800 | mask),
			Width: 1,
			Ink:   style.Ink{FG: fg},
		})
	}
}

// DrawActivityWavePixels renders progressive Pixel-Mode parity of the full-width icy heartbeat/wave scanner.
func DrawActivityWavePixels(fb *graphics.Framebuffer, t style.Theme, phase, energy float64) {
	w, h := fb.Bounds().Dx(), fb.Bounds().Dy()
	fb.Clear(style.NoColor)
	if w < 16 || h <= 0 {
		return
	}
	energy = math.Max(0.35, math.Min(1.0, energy))
	fW, fH := float64(w), float64(h)

	var deepCol, cyanCol, frostCol style.Color
	if t.Scheme == style.Light {
		deepCol = style.RGB(130, 174, 204)
		cyanCol = style.RGB(2, 132, 199)
		frostCol = style.RGB(12, 74, 110)
	} else {
		deepCol = style.RGB(34, 72, 102)
		cyanCol = style.RGB(34, 182, 238)
		frostCol = style.RGB(204, 240, 255)
	}

	steps := max(48, w/2)
	subScale := float64(max(8, w/5))
	margin := 4.0
	span := subScale + 2.0*margin
	speed := 1.60 + 1.50*energy
	head := math.Mod(phase*speed+span*0.34, span) - margin

	var prev graphics.Vec
	for i := 0; i <= steps; i++ {
		u := float64(i) / float64(steps)
		fx := u * subScale
		edge := math.Min(1.0, math.Min(fx/5.0, (subScale-fx)/5.0))
		d := fx - head
		if d > span*0.5 {
			d -= span
		} else if d < -span*0.5 {
			d += span
		}
		crestEnv := math.Exp(-math.Pow(d/3.2, 2))
		reboundEnv := math.Exp(-math.Pow((d+9.0)/4.4, 2))
		sigmaWake := 12.0 + 7.0*energy
		wakeEnv := math.Exp(-math.Pow(d/sigmaWake, 2))
		swell := ((0.36+0.16*energy)*math.Sin(fx*0.24-phase*0.45) + 0.18*math.Sin(fx*0.51+phase*0.28)) * (1.0 - 0.80*crestEnv)
		crest := -(2.15 + 0.90*energy) * crestEnv * math.Cos(d*0.46)
		rebound := -(1.15 + 0.55*energy) * reboundEnv * math.Cos((d+9.0)*0.36)
		wakeRipple := 0.0
		if d < -2.0 {
			wakeRipple = -0.55 * energy * wakeEnv * math.Sin(d*0.60-phase*0.35)
		}
		normY := math.Max(0.08, math.Min(0.92, (2.45+edge*(swell+crest+rebound+wakeRipple))/3.2))
		cur := graphics.Vec{X: u * fW, Y: normY * fH}

		sigmaGlow := 6.0
		if d < 0 {
			sigmaGlow = 15.0 + 7.0*energy
		}
		glow := math.Min(1.0, edge*(0.12+0.88*math.Max(math.Exp(-math.Pow(d/sigmaGlow, 2)), 0.55*reboundEnv)))
		var col style.Color
		switch {
		case glow >= 0.76:
			col = style.Mix(cyanCol, frostCol, (glow-0.76)/0.24)
		case glow >= 0.26:
			col = style.Mix(deepCol, cyanCol, (glow-0.26)/0.50)
		default:
			col = deepCol
		}
		if i > 0 {
			fb.Stroke(graphics.Line(prev, cur), 1.5+0.7*glow, col)
		}
		prev = cur
	}
}
