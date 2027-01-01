package loadtest

import "time"

// Rates are the request counts of one window of time.
type Rates struct {
	Seconds       float64
	Requests      int64
	PeakPerSecond int64
	MeanPerSecond float64
}

// ReadStats counts the objects that were read since a time, and those whose last read is older than a bound.
type ReadStats struct {
	ReadSince int
	Stale     int
}

// Window returns the requests received between from and to. The peak is the largest count of one second, and the
// mean divides the count by the exact length of the window, so that its first and last second count whole.
func (f *FakeAPI) Window(from, to time.Time) Rates {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out Rates
	for i := f.second(from); i <= f.second(to) && i < len(f.series); i++ {
		out.Requests += f.series[i]
		out.PeakPerSecond = max(out.PeakPerSecond, f.series[i])
	}
	out.Seconds = max(to.Sub(from).Seconds(), 0)
	if out.Seconds > 0 {
		out.MeanPerSecond = float64(out.Requests) / out.Seconds
	}
	return out
}

// ReadStats counts the items read at or after since, and the items not read within maxAge before now. An item that
// was never read is stale.
func (f *FakeAPI) ReadStats(since, now time.Time, maxAge time.Duration) ReadStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out ReadStats
	for _, it := range f.items {
		if !it.lastRead.Before(since) && !it.lastRead.IsZero() {
			out.ReadSince++
		}
		if now.Sub(it.lastRead) > maxAge {
			out.Stale++
		}
	}
	return out
}
