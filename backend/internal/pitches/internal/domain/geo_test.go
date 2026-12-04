package domain

import (
	"math"
	"testing"
)

// north — точка в d метрах к северу от p по меридиану (дуга R·Δφ).
func north(p Point, d float64) Point {
	return Point{Lat: p.Lat + d/earthRadiusM*180/math.Pi, Lon: p.Lon}
}

func TestDistanceAndTooFar(t *testing.T) {
	center := Point{Lat: 55.7558, Lon: 37.6173}
	for _, c := range []struct {
		d   float64
		far bool
	}{
		{0, false},
		{74_999, false},
		{75_000, false}, // граница включительно
		{75_001, true},
	} {
		p := north(center, c.d)
		if got := DistanceM(center, p); math.Abs(got-c.d) > 0.5 {
			t.Errorf("DistanceM на %v м = %v", c.d, got)
		}
		if got := TooFar(center, p); got != c.far {
			t.Errorf("TooFar на %v м = %v, ждали %v", c.d, got, c.far)
		}
	}

	// симметрия и известное расстояние: градус дуги по экватору — R·π/180 ≈ 111 195,08 м
	if got := DistanceM(Point{0, 0}, Point{0, 1}); math.Abs(got-111_195.08) > 0.5 {
		t.Errorf("градус экватора = %v", got)
	}
	a, b := Point{55.75, 37.61}, Point{59.93, 30.31}
	if DistanceM(a, b) != DistanceM(b, a) {
		t.Error("DistanceM несимметрично")
	}

	// антимеридиан: 179.999° и −179.999° на одной широте — сотни метров, а не пол-окружности Земли
	if got := DistanceM(Point{0, 179.999}, Point{0, -179.999}); got < 200 || got > 250 {
		t.Errorf("через антимеридиан = %v м, ждали ≈ 222", got)
	}
	if got := DistanceM(Point{64.7, 179.999}, Point{64.7, -179.999}); got < 50 || got > 150 {
		t.Errorf("через антимеридиан на 64.7° = %v м, ждали ≈ 95", got)
	}
	// полюс: долгота не важна
	if got := DistanceM(Point{90, 0}, Point{90, 120}); got > 1e-6 {
		t.Errorf("полюс = %v м", got)
	}
}
