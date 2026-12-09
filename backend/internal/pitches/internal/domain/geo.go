package domain

import "math"

// earthRadiusM — средний радиус Земли (IUGG, R₁), м.
const earthRadiusM = 6_371_008.8

// DistanceM — расстояние по дуге большого круга между точками (гаверсинус), м. Разность долгот входит через
// sin², поэтому точки по разные стороны антимеридиана (179.999° и −179.999°) — рядом, а не через пол-Земли.
func DistanceM(a, b Point) float64 {
	φ1, φ2 := a.Lat*math.Pi/180, b.Lat*math.Pi/180
	dφ, dλ := φ2-φ1, (b.Lon-a.Lon)*math.Pi/180
	sφ, sλ := math.Sin(dφ/2), math.Sin(dλ/2)
	h := sφ*sφ + math.Cos(φ1)*math.Cos(φ2)*sλ*sλ
	return 2 * earthRadiusM * math.Asin(math.Sqrt(min(h, 1)))
}

// TooFar — точка дальше MaxFromCenterM от центра города (спека §3.3; 75 000 м ровно — ещё можно). Сравнение — в
// целых миллиметрах: погрешность float64 при переводе градусов в радианы даёт на границе 75 000,000000001 м, и
// «ровно 75 км» иначе зависело бы от последнего бита.
func TooFar(center, p Point) bool { return math.Round(DistanceM(center, p)*1000) > MaxFromCenterM*1000 }
