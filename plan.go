package main

import "math"

// The order rule below is a port of plan() in the forecasting app's web/src/order.ts.
// Keep the two in step: both must give the same answer for the same forecast.

const weeksPerMonth = 52.0 / 12

type order struct {
	Expected  float64  // demand until the next delivery after this one would arrive
	Margin    float64  // safety stock on top
	Order     int      // packets to order now, never negative
	RunsOutIn *float64 // months from now until the shelf is empty, nil if not within the forecast
}

// over totals the monthly forecast across a span that need not be whole months.
func over(monthly []float64, span float64) float64 {
	sum := 0.0
	for i, v := range monthly {
		sum += v * math.Max(0, math.Min(1, span-float64(i)))
	}
	return sum
}

// plan says how much to order. buffer[k] is the safety margin for the first k+1 months.
func plan(stock float64, forecast, buffer []float64, deliveryWeeks, coverMonths float64) order {
	span := math.Min(float64(len(forecast)), deliveryWeeks/weeksPerMonth+coverMonths)
	expected := over(forecast, span)
	whole := int(math.Floor(span))
	at := func(i int) float64 { // margin for the first i months, 0 when none or off the end
		if i <= 0 || len(buffer) == 0 {
			return 0
		}
		return buffer[min(i, len(buffer))-1]
	}
	below := at(whole)
	margin := below + (at(whole+1)-below)*(span-float64(whole))

	left := stock
	var runsOut *float64
	if stock <= 0 {
		zero := 0.0
		runsOut = &zero
	}
	for i := 0; i < len(forecast) && runsOut == nil; i++ {
		if forecast[i] > 0 && forecast[i] >= left {
			v := float64(i) + left/forecast[i]
			runsOut = &v
		}
		left -= forecast[i]
	}
	return order{expected, margin, int(math.Max(0, math.Ceil(expected+margin-stock-1e-9))), runsOut}
}
