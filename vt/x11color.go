package vt

// X11 device-independent color specs (CIEXYZ, CIEuvY, CIExyY, CIELab, CIELuv,
// TekHVC) and rgbi, converted exactly the way xterm does it through Xlib's
// Xcms: the default linear-RGB screen characterization, D65-like white point
// derived from the default matrices, TekHVC gamut compression, and the
// intensity tables for the final 16-bit values. Keeping the same math matters
// because applications probe and round-trip these colors.

import (
	"math"
	"strconv"
	"strings"
)

// x11White is the screen white point implied by the default RGB-to-XYZ matrix
// (the column sums), as Xcms computes it.
var x11White = x11XYZ{
	X: x11RGBToXYZ[0][0] + x11RGBToXYZ[0][1] + x11RGBToXYZ[0][2],
	Y: x11RGBToXYZ[1][0] + x11RGBToXYZ[1][1] + x11RGBToXYZ[1][2],
	Z: x11RGBToXYZ[2][0] + x11RGBToXYZ[2][1] + x11RGBToXYZ[2][2],
}

// x11WhiteUV is the same white point in CIEuvY form, and x11ThetaOffset is its
// hue offset from Tek "best red". Both are set in init because the conversion
// helpers fall back to the white point.
var (
	x11WhiteUV     x11UVY
	x11ThetaOffset float64
)

func init() {
	x11WhiteUV = x11XYZToUVY(x11White)
	div := x11BestRedU - x11WhiteUV.U
	slope := (x11BestRedV - x11WhiteUV.V) / div
	x11ThetaOffset = math.Atan(slope) * 180 / math.Pi
}

const (
	x11BestRedU = 0.7127
	x11BestRedV = 0.4931
	x11Chroma   = 7.50725
	x11Eps      = 0.001
)

// Default linear-RGB screen characterization (libX11 src/xcms/LRGB.c).
var x11XYZToRGB = [3][3]float64{
	{3.48340481253539000, -1.52176374927285200, -0.55923133354049780},
	{-1.07152751306193600, 1.96593795204372400, 0.03673691339553462},
	{0.06351179790497788, -0.20020501000496480, 0.81070942031648220},
}

var x11RGBToXYZ = [3][3]float64{
	{0.38106149108714790, 0.32025712365352110, 0.24834578525933100},
	{0.20729745115140850, 0.68054638776373240, 0.11215616108485920},
	{0.02133944350088028, 0.14297193020246480, 1.24172892629665500},
}

type x11XYZ struct{ X, Y, Z float64 }

type x11UVY struct{ U, V, Y float64 }

type x11HVC struct{ H, V, C float64 }

type x11Intensity struct {
	value     uint16
	intensity float64
}

// Intensity tables: Tektronix 19" CRT defaults (libX11 LRGB.c).
var x11RedTable = []x11Intensity{
	{0x0000, 0.000000},
	{0x0909, 0.000000},
	{0x0a0a, 0.000936},
	{0x0f0f, 0.001481},
	{0x1414, 0.002329},
	{0x1919, 0.003529},
	{0x1e1e, 0.005127},
	{0x2323, 0.007169},
	{0x2828, 0.009699},
	{0x2d2d, 0.012759},
	{0x3232, 0.016392},
	{0x3737, 0.020637},
	{0x3c3c, 0.025533},
	{0x4141, 0.031119},
	{0x4646, 0.037431},
	{0x4b4b, 0.044504},
	{0x5050, 0.052373},
	{0x5555, 0.061069},
	{0x5a5a, 0.070624},
	{0x5f5f, 0.081070},
	{0x6464, 0.092433},
	{0x6969, 0.104744},
	{0x6e6e, 0.118026},
	{0x7373, 0.132307},
	{0x7878, 0.147610},
	{0x7d7d, 0.163958},
	{0x8282, 0.181371},
	{0x8787, 0.199871},
	{0x8c8c, 0.219475},
	{0x9191, 0.240202},
	{0x9696, 0.262069},
	{0x9b9b, 0.285089},
	{0xa0a0, 0.309278},
	{0xa5a5, 0.334647},
	{0xaaaa, 0.361208},
	{0xafaf, 0.388971},
	{0xb4b4, 0.417945},
	{0xb9b9, 0.448138},
	{0xbebe, 0.479555},
	{0xc3c3, 0.512202},
	{0xc8c8, 0.546082},
	{0xcdcd, 0.581199},
	{0xd2d2, 0.617552},
	{0xd7d7, 0.655144},
	{0xdcdc, 0.693971},
	{0xe1e1, 0.734031},
	{0xe6e6, 0.775322},
	{0xebeb, 0.817837},
	{0xf0f0, 0.861571},
	{0xf5f5, 0.906515},
	{0xfafa, 0.952662},
	{0xffff, 1.000000},
}

var x11GreenTable = []x11Intensity{
	{0x0000, 0.000000},
	{0x1313, 0.000000},
	{0x1414, 0.000832},
	{0x1919, 0.001998},
	{0x1e1e, 0.003612},
	{0x2323, 0.005736},
	{0x2828, 0.008428},
	{0x2d2d, 0.011745},
	{0x3232, 0.015740},
	{0x3737, 0.020463},
	{0x3c3c, 0.025960},
	{0x4141, 0.032275},
	{0x4646, 0.039449},
	{0x4b4b, 0.047519},
	{0x5050, 0.056520},
	{0x5555, 0.066484},
	{0x5a5a, 0.077439},
	{0x5f5f, 0.089409},
	{0x6464, 0.102418},
	{0x6969, 0.116485},
	{0x6e6e, 0.131625},
	{0x7373, 0.147853},
	{0x7878, 0.165176},
	{0x7d7d, 0.183604},
	{0x8282, 0.203140},
	{0x8787, 0.223783},
	{0x8c8c, 0.245533},
	{0x9191, 0.268384},
	{0x9696, 0.292327},
	{0x9b9b, 0.317351},
	{0xa0a0, 0.343441},
	{0xa5a5, 0.370580},
	{0xaaaa, 0.398747},
	{0xafaf, 0.427919},
	{0xb4b4, 0.458068},
	{0xb9b9, 0.489165},
	{0xbebe, 0.521176},
	{0xc3c3, 0.554067},
	{0xc8c8, 0.587797},
	{0xcdcd, 0.622324},
	{0xd2d2, 0.657604},
	{0xd7d7, 0.693588},
	{0xdcdc, 0.730225},
	{0xe1e1, 0.767459},
	{0xe6e6, 0.805235},
	{0xebeb, 0.843491},
	{0xf0f0, 0.882164},
	{0xf5f5, 0.921187},
	{0xfafa, 0.960490},
	{0xffff, 1.000000},
}

var x11BlueTable = []x11Intensity{
	{0x0000, 0.000000},
	{0x0e0e, 0.000000},
	{0x0f0f, 0.001341},
	{0x1414, 0.002080},
	{0x1919, 0.003188},
	{0x1e1e, 0.004729},
	{0x2323, 0.006766},
	{0x2828, 0.009357},
	{0x2d2d, 0.012559},
	{0x3232, 0.016424},
	{0x3737, 0.021004},
	{0x3c3c, 0.026344},
	{0x4141, 0.032489},
	{0x4646, 0.039481},
	{0x4b4b, 0.047357},
	{0x5050, 0.056154},
	{0x5555, 0.065903},
	{0x5a5a, 0.076634},
	{0x5f5f, 0.088373},
	{0x6464, 0.101145},
	{0x6969, 0.114968},
	{0x6e6e, 0.129862},
	{0x7373, 0.145841},
	{0x7878, 0.162915},
	{0x7d7d, 0.181095},
	{0x8282, 0.200386},
	{0x8787, 0.220791},
	{0x8c8c, 0.242309},
	{0x9191, 0.264937},
	{0x9696, 0.288670},
	{0x9b9b, 0.313499},
	{0xa0a0, 0.339410},
	{0xa5a5, 0.366390},
	{0xaaaa, 0.394421},
	{0xafaf, 0.423481},
	{0xb4b4, 0.453547},
	{0xb9b9, 0.484592},
	{0xbebe, 0.516587},
	{0xc3c3, 0.549498},
	{0xc8c8, 0.583291},
	{0xcdcd, 0.617925},
	{0xd2d2, 0.653361},
	{0xd7d7, 0.689553},
	{0xdcdc, 0.726454},
	{0xe1e1, 0.764013},
	{0xe6e6, 0.802178},
	{0xebeb, 0.840891},
	{0xf0f0, 0.880093},
	{0xf5f5, 0.919723},
	{0xfafa, 0.959715},
	{0xffff, 1.000000},
}

func x11MatVec(m *[3][3]float64, v [3]float64) [3]float64 {
	var out [3]float64
	for i := 0; i < 3; i++ {
		out[i] = m[i][0]*v[0] + m[i][1]*v[1] + m[i][2]*v[2]
	}
	return out
}

func x11XYZToRGBi(c x11XYZ) [3]float64 {
	return x11MatVec(&x11XYZToRGB, [3]float64{c.X, c.Y, c.Z})
}

func x11RGBiToXYZ(r, g, b float64) x11XYZ {
	v := x11MatVec(&x11RGBToXYZ, [3]float64{r, g, b})
	return x11XYZ{v[0], v[1], v[2]}
}

// x11IntensityValue converts an RGB intensity to a 16-bit value with 8
// significant bits, matching Xcms's _XcmsIntensityInterpolation.
func x11IntensityValue(inten float64, table []x11Intensity) uint16 {
	if inten <= table[0].intensity {
		return table[0].value >> 8
	}
	lo, hi := 0, len(table)-1
	for lo+1 < hi {
		mid := (lo + hi) / 2
		switch {
		case inten == table[mid].intensity:
			return table[mid].value >> 8
		case inten < table[mid].intensity:
			hi = mid
		default:
			lo = mid
		}
	}
	if inten == table[hi].intensity {
		return table[hi].value >> 8
	}
	ratio := (inten - table[lo].intensity) / (table[hi].intensity - table[lo].intensity)
	target := int64(float64(int64(table[hi].value)-int64(table[lo].value))*ratio) + int64(table[lo].value)
	const shift = 8
	const maxColor = 255
	up := (target >> shift) * 0xffff / maxColor
	var down int64
	if up < target {
		down = up
		next := (down >> shift) + 1
		if next > maxColor {
			next = maxColor
		}
		up = next * 0xffff / maxColor
	} else {
		prev := (up >> shift) - 1
		if prev < 0 {
			prev = 0
		}
		down = prev * 0xffff / maxColor
	}
	value := down
	if up-target < target-down {
		value = up
	}
	return uint16(value&0xff00) >> 8
}

func x11RGBiToRGB(r, g, b float64) Color {
	return RGBColor(
		uint8(x11IntensityValue(r, x11RedTable)),
		uint8(x11IntensityValue(g, x11GreenTable)),
		uint8(x11IntensityValue(b, x11BlueTable)),
	)
}

func x11XYZToUVY(c x11XYZ) x11UVY {
	div := c.X + 15.0*c.Y + 3.0*c.Z
	if div == 0.0 {
		return x11UVY{x11WhiteUV.U, x11WhiteUV.V, c.Y}
	}
	return x11UVY{4.0 * c.X / div, 9.0 * c.Y / div, c.Y}
}

func x11UVYToXYZ(c x11UVY) x11XYZ {
	div := 6.0*c.U - 16.0*c.V + 12.0
	u, v := c.U, c.V
	if div == 0.0 {
		u, v = x11WhiteUV.U, x11WhiteUV.V
		div = 6.0*u - 16.0*v + 12.0
	}
	x := 9.0 * u / div
	y := 4.0 * v / div
	z := 1.0 - x - y
	if y != 0.0 {
		return x11XYZ{x * c.Y / y, c.Y, z * c.Y / y}
	}
	return x11XYZ{x, c.Y, z}
}

func x11HVCToUVY(c x11HVC) x11UVY {
	if c.V == 0.0 || c.V == 100.0 {
		y := 0.0
		if c.V == 100.0 {
			y = 1.0
		}
		return x11UVY{x11WhiteUV.U, x11WhiteUV.V, y}
	}
	// math.Mod keeps a huge hue from spinning the correction loops for
	// billions of iterations; the single correction handles a negative result.
	hue := math.Mod(c.H+x11ThetaOffset, 360.0)
	if hue < 0.0 {
		hue += 360.0
	}
	rad := hue * math.Pi / 180.0
	u := math.Cos(rad) * c.C / (c.V * x11Chroma)
	v := math.Sin(rad) * c.C / (c.V * x11Chroma)
	var y float64
	if c.V < 7.99953624 {
		y = c.V / 903.29
	} else {
		t := (c.V + 16.0) / 116.0
		y = t * t * t
	}
	return x11UVY{u + x11WhiteUV.U, v + x11WhiteUV.V, y}
}

func x11UVYToHVC(c x11UVY) x11HVC {
	u := c.U - x11WhiteUV.U
	v := c.V - x11WhiteUV.V
	var theta float64
	if u != 0.0 {
		theta = math.Atan(v/u) * 180 / math.Pi
	}
	lo, hi := 0.0, 360.0
	switch {
	case u > 0.0 && v > 0.0:
		lo, hi = 0.0, 90.0
	case u < 0.0 && v > 0.0:
		lo, hi = 90.0, 180.0
	case u < 0.0 && v < 0.0:
		lo, hi = 180.0, 270.0
	case u > 0.0 && v < 0.0:
		lo, hi = 270.0, 360.0
	}
	for theta < lo {
		theta += 90.0
	}
	for theta >= hi {
		theta -= 90.0
	}
	var l2 float64
	if c.Y < 0.008856 {
		l2 = c.Y * 903.29
	} else {
		l2 = math.Cbrt(c.Y)*116.0 - 16.0
	}
	chroma := l2 * x11Chroma * math.Sqrt(u*u+v*v)
	if chroma < 0.0 {
		theta = 0.0
	}
	h := theta - x11ThetaOffset
	for h < -x11Eps {
		h += 360.0
	}
	for h >= 360.0+x11Eps {
		h -= 360.0
	}
	return x11HVC{h, l2, chroma}
}

// x11QueryMaxVC returns the maximum value and chroma for a hue, along with the
// normalized RGB intensities reached at that point.
func x11QueryMaxVC(hue float64) (x11HVC, [3]float64) {
	rgb := x11XYZToRGBi(x11UVYToXYZ(x11HVCToUVY(x11HVC{hue, 40.0, 120.0})))
	small := math.Min(rgb[0], math.Min(rgb[1], rgb[2]))
	rgb[0] -= small
	rgb[1] -= small
	rgb[2] -= small
	large := math.Max(rgb[0], math.Max(rgb[1], rgb[2]))
	rgb[0] /= large
	rgb[1] /= large
	rgb[2] /= large
	saved := rgb
	hvc := x11UVYToHVC(x11XYZToUVY(x11RGBiToXYZ(rgb[0], rgb[1], rgb[2])))
	hvc.H = hue
	return hvc, saved
}

// x11QueryMaxC returns the maximum in-gamut chroma for a hue and value.
func x11QueryMaxC(hue, value float64) x11HVC {
	maxVC, saved := x11QueryMaxVC(hue)
	if value <= maxVC.V {
		return x11HVC{hue, value, value * maxVC.C / maxVC.V}
	}
	nValue := value
	savedValue := value
	lastChroma := -1.0
	lastValue := -1.0
	maxDist := 100.0 - maxVC.V
	rFactor := 1.0
	tmp := x11HVC{hue, value, 100.0}
	var prevValue float64
	for nCount := 0; nCount < 100; nCount++ {
		prevValue = lastValue
		lastValue = tmp.V
		lastChroma = tmp.C
		nT := (nValue - maxVC.V) / maxDist * rFactor
		r := saved[0]*(1.0-nT) + nT
		g := saved[1]*(1.0-nT) + nT
		b := saved[2]*(1.0-nT) + nT
		tmp = x11UVYToHVC(x11XYZToUVY(x11RGBiToXYZ(r, g, b)))
		if tmp.V <= savedValue+x11Eps && tmp.V >= savedValue-x11Eps {
			tmp.H = hue
			return tmp
		}
		nValue += savedValue - tmp.V
		switch {
		case nValue < maxVC.V:
			nValue = maxVC.V
			rFactor *= 0.5
		case nValue > 100.0:
			if math.Abs(lastValue-savedValue) < math.Abs(tmp.V-savedValue) {
				tmp.V = lastValue
				tmp.C = lastChroma
			}
			tmp.H = hue
			return tmp
		case tmp.V <= prevValue+x11Eps && tmp.V >= prevValue-x11Eps:
			rFactor *= 0.5
		}
	}
	if math.Abs(lastValue-savedValue) < math.Abs(tmp.V-savedValue) {
		tmp.V = lastValue
		tmp.C = lastChroma
	}
	tmp.H = hue
	return tmp
}

// x11GamutCompress implements XcmsTekHVCClipC: reduce chroma at the given hue
// and value until the color is displayable.
func x11GamutCompress(c x11XYZ) x11XYZ {
	hvc := x11UVYToHVC(x11XYZToUVY(c))
	return x11UVYToXYZ(x11HVCToUVY(x11QueryMaxC(hvc.H, hvc.V)))
}

// x11XYZToColor converts a device-independent XYZ color to RGB, compressing
// the gamut when needed. The second result is false when xterm's conversion
// would fail (the compressed color is still out of gamut).
func x11XYZToColor(c x11XYZ) (Color, bool) {
	rgb := x11XYZToRGBi(c)
	if math.Min(rgb[0], math.Min(rgb[1], rgb[2])) < -x11Eps ||
		math.Max(rgb[0], math.Max(rgb[1], rgb[2])) > 1.0+x11Eps {
		rgb = x11XYZToRGBi(x11GamutCompress(c))
		if math.Min(rgb[0], math.Min(rgb[1], rgb[2])) < -x11Eps ||
			math.Max(rgb[0], math.Max(rgb[1], rgb[2])) > 1.0+x11Eps {
			return Color{}, false
		}
	}
	return x11RGBiToRGB(rgb[0], rgb[1], rgb[2]), true
}

// x11CIEXYZToColor validates and converts CIEXYZ.
func x11CIEXYZToColor(v [3]float64) (Color, bool) {
	if v[0] < 0 || v[0] > 1 || v[1] < 0 || v[1] > 1 || v[2] < 0 || v[2] > 1 {
		return Color{}, false
	}
	return x11XYZToColor(x11XYZ{v[0], v[1], v[2]})
}

// x11CIEuvYToColor converts CIEu'v'Y.
func x11CIEuvYToColor(v [3]float64) (Color, bool) {
	if v[0] < 0 || v[0] > 1 || v[1] < 0 || v[1] > 1 || v[2] < 0 || v[2] > 1 {
		return Color{}, false
	}
	return x11XYZToColor(x11UVYToXYZ(x11UVY{v[0], v[1], v[2]}))
}

// x11CIExyYToColor converts CIExyY.
func x11CIExyYToColor(v [3]float64) (Color, bool) {
	x, y, bigY := v[0], v[1], v[2]
	if x < 0 || x > 1 || y < 0 || y > 1 || bigY < 0 || bigY > 1 {
		return Color{}, false
	}
	div := -2*x + 12*y + 3
	if div == 0.0 {
		return x11XYZToColor(x11XYZ{})
	}
	u := 4 * x / div
	vv := 9 * y / div
	div = 6.0*u - 16.0*vv + 12.0
	var xx, yy float64
	if div == 0.0 {
		div = 6.0*x11WhiteUV.U - 16.0*x11WhiteUV.V + 12.0
		if div == 0.0 {
			div = x11Eps
		}
		xx = 9.0 * x11WhiteUV.U / div
		yy = 4.0 * x11WhiteUV.U / div
	} else {
		xx = 9.0 * u / div
		yy = 4.0 * vv / div
	}
	z := 1.0 - xx - yy
	if yy == 0.0 {
		yy = x11Eps
	}
	return x11XYZToColor(x11XYZ{xx * bigY / yy, bigY, z * bigY / yy})
}

// x11CIELabToColor converts CIEL*a*b*.
func x11CIELabToColor(v [3]float64) (Color, bool) {
	l, a, b := v[0], v[1], v[2]
	if l < 0 || l > 100 {
		return Color{}, false
	}
	tmpL := (l + 16.0) / 116.0
	y := tmpL * tmpL * tmpL
	var x, z float64
	if y < 0.008856 {
		tmpL = l / 9.03292
		x = x11White.X * ((a / 3893.5) + tmpL)
		y = tmpL
		z = x11White.Z * (tmpL - (b / 1557.4))
	} else {
		t := tmpL + (a / 5.0)
		x = x11White.X * t * t * t
		t = tmpL - (b / 2.0)
		z = x11White.Z * t * t * t
	}
	return x11XYZToColor(x11XYZ{x, y, z})
}

// x11CIELuvToColor converts CIEL*u*v*.
func x11CIELuvToColor(v [3]float64) (Color, bool) {
	l, u, vv := v[0], v[1], v[2]
	if l < 0 || l > 100 || u < -134 || u > 220 || vv < -140 || vv > 122 {
		return Color{}, false
	}
	var y float64
	if l < 7.99953624 {
		y = l / 903.29
	} else {
		t := (l + 16.0) / 116.0
		y = t * t * t
	}
	var uv x11UVY
	if l == 0.0 {
		uv = x11UVY{x11WhiteUV.U, x11WhiteUV.V, y}
	} else {
		t := 13.0 * (l / 100.0)
		uv = x11UVY{u/t + x11WhiteUV.U, vv/t + x11WhiteUV.V, y}
	}
	return x11XYZToColor(x11UVYToXYZ(uv))
}

// x11TekHVCToColor converts TekHVC.
func x11TekHVCToColor(v [3]float64) (Color, bool) {
	h, val, c := v[0], v[1], v[2]
	if val < 0 || val > 100 || c < 0 {
		return Color{}, false
	}
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	return x11XYZToColor(x11UVYToXYZ(x11HVCToUVY(x11HVC{h, val, c})))
}

// x11RGBIToColor converts rgbi intensities.
func x11RGBIToColor(v [3]float64) (Color, bool) {
	if v[0] < 0 || v[0] > 1 || v[1] < 0 || v[1] > 1 || v[2] < 0 || v[2] > 1 {
		return Color{}, false
	}
	return x11RGBiToRGB(v[0], v[1], v[2]), true
}

// x11ParseFloats parses the three slash-separated components of an X11 color
// spec (after the prefix).
func x11ParseFloats(s string) ([3]float64, bool) {
	var out [3]float64
	parts := strings.Split(s, "/")
	if len(parts) != 3 {
		return out, false
	}
	for i, part := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			// NaN passes every v < 0 || v > 1 range check downstream; it must
			// be rejected here or the spec silently sets a garbage color.
			return out, false
		}
		out[i] = f
	}
	return out, true
}

// parseX11ColorSpec parses the Xcms color spaces xterm accepts. The caller
// passes the lowercased spec.
func parseX11ColorSpec(s string) (Color, bool) {
	prefixes := []struct {
		prefix string
		conv   func([3]float64) (Color, bool)
	}{
		{"ciexyz:", x11CIEXYZToColor},
		{"cieuvy:", x11CIEuvYToColor},
		{"ciexyy:", x11CIExyYToColor},
		{"cielab:", x11CIELabToColor},
		{"cieluv:", x11CIELuvToColor},
		{"tekhvc:", x11TekHVCToColor},
		{"rgbi:", x11RGBIToColor},
	}
	for _, p := range prefixes {
		if strings.HasPrefix(s, p.prefix) {
			v, ok := x11ParseFloats(s[len(p.prefix):])
			if !ok {
				return Color{}, false
			}
			return p.conv(v)
		}
	}
	return Color{}, false
}
