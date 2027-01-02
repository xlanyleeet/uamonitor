package main

func (s *Store) observationSeconds() float64 {
	if s.pollInterval <= 0 {
		return 600
	}
	return s.pollInterval.Seconds()
}

// Two missed polls, but never less than one poll plus ten minutes for slow cycles.
func (s *Store) staleAfterSeconds() int {
	interval := int(s.observationSeconds())
	return max(2*interval, interval+600)
}

func summarizeUptime(days int, known, online float64) Uptime {
	result := Uptime{Days: days}
	if known <= 0 {
		return result
	}
	percent := online / known * 100
	result.Percent = &percent
	result.Coverage = known / float64(days*24*60*60) * 100
	return result
}
